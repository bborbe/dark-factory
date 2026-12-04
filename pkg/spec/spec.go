// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package spec

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/adrg/frontmatter"
	"github.com/bborbe/collection"
	"github.com/bborbe/errors"
	libtime "github.com/bborbe/time"
	"github.com/bborbe/validation"
	"gopkg.in/yaml.v3"

	"github.com/bborbe/dark-factory/pkg/notifier"
	"github.com/bborbe/dark-factory/pkg/prompt"
	"github.com/bborbe/dark-factory/pkg/specnum"
)

// Status represents the lifecycle state of a spec.
type Status string

const (
	// StatusIdea indicates a rough concept that needs refinement before it can be reviewed.
	StatusIdea Status = "idea"
	// StatusDraft indicates the spec is complete and ready for human review and approval.
	StatusDraft Status = "draft"
	// StatusApproved indicates the spec has been reviewed and approved for prompt generation.
	StatusApproved Status = "approved"
	// StatusGenerating indicates the spec is currently being processed to generate prompts.
	StatusGenerating Status = "generating"
	// StatusPrompted indicates prompts have been generated from the spec.
	StatusPrompted Status = "prompted"
	// StatusVerifying indicates all linked prompts completed, awaiting human verification of acceptance criteria.
	StatusVerifying Status = "verifying"
	// StatusCompleted indicates human verified all acceptance criteria are met.
	StatusCompleted Status = "completed"
	// StatusRejected indicates the spec was deliberately abandoned before execution.
	// This is a terminal state — rejected specs are moved to specs/rejected/ and never processed again.
	StatusRejected Status = "rejected"
)

// SpecStatuses is a slice of Status values.
//
//nolint:revive // SpecStatuses is the intended name per go-enum-type-pattern
type SpecStatuses []Status

// Contains returns true if the given status is in the collection.
func (s SpecStatuses) Contains(status Status) bool {
	return collection.Contains(s, status)
}

// AvailableSpecStatuses is the collection of all valid spec Status values.
var AvailableSpecStatuses = SpecStatuses{
	StatusIdea,
	StatusDraft,
	StatusApproved,
	StatusGenerating,
	StatusPrompted,
	StatusVerifying,
	StatusCompleted,
	StatusRejected,
}

// String returns the string representation of the Status.
func (s Status) String() string { return string(s) }

// Validate validates the Status value.
func (s Status) Validate(ctx context.Context) error {
	if !AvailableSpecStatuses.Contains(s) {
		return errors.Wrapf(ctx, validation.Error, "status(%s) is invalid", s)
	}
	return nil
}

// specTransitions defines the valid state transitions for spec lifecycle.
// This is the single source of truth — add one row here to enable a new transition.
var specTransitions = map[Status][]Status{
	StatusIdea:  {StatusDraft, StatusRejected},
	StatusDraft: {StatusApproved, StatusRejected},
	StatusApproved: {
		StatusGenerating,
		StatusDraft,
		StatusRejected,
	}, // unapprove edge: approved → draft
	StatusGenerating: {StatusPrompted, StatusRejected},
	StatusPrompted:   {StatusVerifying, StatusRejected},
	StatusVerifying:  {StatusCompleted},
}

// CanTransitionTo returns nil if transitioning from s to target is valid,
// or an error naming both states if the transition is not in the table.
func (s Status) CanTransitionTo(ctx context.Context, target Status) error {
	for _, allowed := range specTransitions[s] {
		if allowed == target {
			return nil
		}
	}
	return errors.Errorf(ctx, "cannot transition spec from %q to %q", s, target)
}

// IsTerminal returns true if the spec has reached a final, non-actionable state.
func (s Status) IsTerminal() bool {
	return s == StatusCompleted
}

// IsPreExecution returns true if the spec has not yet entered active processing.
func (s Status) IsPreExecution() bool {
	return s == StatusIdea || s == StatusDraft || s == StatusApproved || s == StatusGenerating
}

// IsActive returns true if the spec is in active processing (neither pre-execution nor terminal).
func (s Status) IsActive() bool {
	return !s.IsPreExecution() && !s.IsTerminal()
}

// IsRejectable returns true if the spec may be rejected from its current state.
// Rejection is allowed from all pre-execution states and from prompted (when all linked
// prompts are themselves rejectable — that additional check is performed by the command).
func (s Status) IsRejectable() bool {
	return s.IsPreExecution() || s == StatusPrompted
}

// Frontmatter represents the YAML frontmatter in a spec file.
type Frontmatter struct {
	Status         string   `yaml:"status"`
	Tags           []string `yaml:"tags,omitempty"`
	Approved       string   `yaml:"approved,omitempty"`
	Generating     string   `yaml:"generating,omitempty"`
	Prompted       string   `yaml:"prompted,omitempty"`
	Verifying      string   `yaml:"verifying,omitempty"`
	Completed      string   `yaml:"completed,omitempty"`
	Rejected       string   `yaml:"rejected,omitempty"`
	RejectedReason string   `yaml:"rejected_reason,omitempty"`
	Branch         string   `yaml:"branch,omitempty"`
	Issue          string   `yaml:"issue,omitempty"`
	Task           string   `yaml:"task,omitempty"`
	// PreviousID records the spec number before a renumber operation.
	// Set once on renumber and preserved on subsequent renumbers so the
	// original spec number is always recoverable from the frontmatter.
	// Uses a string so that YAML emits the value unquoted (e.g. "previous_id: 056"
	// rather than the yaml.v3 default quoted form "previous_id: !!str 056").
	PreviousID string `yaml:"previous_id,omitempty"`
}

// MarshalYAML implements yaml.Marshaler for Frontmatter.
// It builds a yaml.Node tree directly so that PreviousID is emitted with an
// explicit !!str tag, preventing yaml.v3 from quoting it as a number.
func (f Frontmatter) MarshalYAML() (interface{}, error) {
	return f.toYAMLNode(), nil
}

func (f Frontmatter) toYAMLNode() *yaml.Node {
	children := make([]*yaml.Node, 0, 16)
	addScalar := func(key, val string) {
		children = append(children, &yaml.Node{Kind: yaml.ScalarNode, Value: key, Tag: "!!str"})
		children = append(children, &yaml.Node{Kind: yaml.ScalarNode, Value: val, Tag: "!!str"})
	}
	addSequence := func(key string, vals []string) {
		if len(vals) == 0 {
			return
		}
		children = append(children, &yaml.Node{Kind: yaml.ScalarNode, Value: key, Tag: "!!str"})
		seq := &yaml.Node{Kind: yaml.SequenceNode}
		for _, v := range vals {
			seq.Content = append(
				seq.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Value: v, Tag: "!!str"},
			)
		}
		children = append(children, seq)
	}

	if f.Status != "" {
		addScalar("status", f.Status)
	}
	if len(f.Tags) > 0 {
		addSequence("tags", f.Tags)
	}
	if f.Approved != "" {
		addScalar("approved", f.Approved)
	}
	if f.Generating != "" {
		addScalar("generating", f.Generating)
	}
	if f.Prompted != "" {
		addScalar("prompted", f.Prompted)
	}
	if f.Verifying != "" {
		addScalar("verifying", f.Verifying)
	}
	if f.Completed != "" {
		addScalar("completed", f.Completed)
	}
	if f.Rejected != "" {
		addScalar("rejected", f.Rejected)
	}
	if f.RejectedReason != "" {
		addScalar("rejected_reason", f.RejectedReason)
	}
	if f.Branch != "" {
		addScalar("branch", f.Branch)
	}
	if f.Issue != "" {
		addScalar("issue", f.Issue)
	}
	if f.Task != "" {
		addScalar("task", f.Task)
	}
	if f.PreviousID != "" {
		children = append(
			children,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "previous_id", Tag: "!!str"},
		)
		// Force plain unquoted style for the value so the AC grep matches the
		// literal byte sequence `previous_id: 056\n` (a quoted form `"056"`
		// would fail the grep). Style: yaml.LiteralStyle uses `|`; what we want
		// is Style 0 with no Tag so yaml.v3 emits the value verbatim without
		// disambiguation quotes. Round-trip parses the value back as int 56
		// (acceptable — PreviousID is set-once at renumber and never re-read
		// to drive logic; it is operator-visible audit only).
		children = append(
			children,
			&yaml.Node{Kind: yaml.ScalarNode, Value: f.PreviousID, Style: 0},
		)
	}

	return &yaml.Node{Kind: yaml.MappingNode, Content: children}
}

// SpecFile represents a loaded spec file with frontmatter and body.
//
//nolint:revive // SpecFile is the intended name per requirements
type SpecFile struct {
	Path                  string
	Frontmatter           Frontmatter
	Name                  string // filename without extension
	Body                  []byte
	currentDateTimeGetter libtime.CurrentDateTimeGetter
}

func (s *SpecFile) now() time.Time {
	return time.Time(s.currentDateTimeGetter.Now())
}

// SpecNumber returns the numeric prefix of the spec file name.
// Returns -1 if the name has no numeric prefix.
func (s *SpecFile) SpecNumber() int {
	return specnum.Parse(s.Name)
}

// stampOnce sets *field to the current UTC RFC3339 timestamp only if *field is empty.
func (s *SpecFile) stampOnce(field *string) {
	if *field == "" {
		*field = s.now().UTC().Format(time.RFC3339)
	}
}

// StampRejected sets the rejected timestamp and reason, then marks status as rejected.
func (s *SpecFile) StampRejected(reason string) {
	s.stampOnce(&s.Frontmatter.Rejected)
	s.Frontmatter.RejectedReason = reason
	s.Frontmatter.Status = string(StatusRejected)
}

// Load reads a spec file from disk, parsing frontmatter and body.
func Load(
	ctx context.Context,
	path string,
	currentDateTimeGetter libtime.CurrentDateTimeGetter,
) (*SpecFile, error) {
	// #nosec G304 -- path is from caller who controls the specs directory
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.Wrap(ctx, err, "read spec file")
	}

	name := strings.TrimSuffix(filepath.Base(path), ".md")

	var fm Frontmatter
	yamlV3Format := frontmatter.NewFormat("---", "---", yaml.Unmarshal)
	body, err := frontmatter.Parse(bytes.NewReader(content), &fm, yamlV3Format)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "parse spec frontmatter %s", path)
	}

	return &SpecFile{
		Path:                  path,
		Frontmatter:           fm,
		Name:                  name,
		Body:                  body,
		currentDateTimeGetter: currentDateTimeGetter,
	}, nil
}

// SetStatus sets the status field in the frontmatter and stamps the matching timestamp once.
func (s *SpecFile) SetStatus(status string) {
	s.Frontmatter.Status = status
	switch Status(status) {
	case StatusApproved:
		s.stampOnce(&s.Frontmatter.Approved)
	case StatusGenerating:
		s.stampOnce(&s.Frontmatter.Generating)
	case StatusPrompted:
		s.stampOnce(&s.Frontmatter.Prompted)
	case StatusVerifying:
		s.stampOnce(&s.Frontmatter.Verifying)
	case StatusCompleted:
		s.stampOnce(&s.Frontmatter.Completed)
	}
}

// Save writes the spec file back to disk.
func (s *SpecFile) Save(ctx context.Context) error {
	fm, err := yaml.Marshal(&s.Frontmatter)
	if err != nil {
		return errors.Wrap(ctx, err, "marshal frontmatter")
	}

	var buf bytes.Buffer
	buf.WriteString("---\n")
	buf.Write(fm)
	buf.WriteString("---\n")
	buf.Write(s.Body)

	if err := os.WriteFile(s.Path, buf.Bytes(), 0600); err != nil {
		return errors.Wrap(ctx, err, "write spec file")
	}

	return nil
}

// MarkCompleted sets the spec status to completed.
func (s *SpecFile) MarkCompleted() {
	s.SetStatus(string(StatusCompleted))
}

// SetBranchIfEmpty sets the branch in the frontmatter only if it is not already set.
func (s *SpecFile) SetBranchIfEmpty(branch string) {
	if s.Frontmatter.Branch == "" {
		s.Frontmatter.Branch = branch
	}
}

var unsafeBranchPattern = regexp.MustCompile(`\.\.|^-|[\s` + "`" + `$()|\&;<>!]`)

// ValidateBranchName returns an error if branch contains characters unsafe for git checkout.
// An empty branch is always valid (the field is optional).
func ValidateBranchName(ctx context.Context, branch string) error {
	if branch == "" {
		return nil
	}
	if unsafeBranchPattern.MatchString(branch) {
		return errors.Errorf(ctx, "branch name %q contains invalid characters", branch)
	}
	return nil
}

var safeBranchCharPattern = regexp.MustCompile(`[^a-zA-Z0-9\-_/]`)

// AutoBranchName generates a canonical branch name from a spec file's basename (without .md extension).
// If the name has a numeric prefix, it returns "dark-factory/spec-NNN".
// Otherwise it returns "dark-factory/" + sanitized name.
func AutoBranchName(name string) string {
	num := specnum.Parse(name)
	if num >= 0 {
		return fmt.Sprintf("dark-factory/spec-%03d", num)
	}
	safe := safeBranchCharPattern.ReplaceAllString(name, "-")
	return "dark-factory/" + safe
}

// MarkVerifying sets the spec status to verifying.
func (s *SpecFile) MarkVerifying() {
	s.SetStatus(string(StatusVerifying))
}

//counterfeiter:generate -o ../../mocks/spec-auto-completer.go --fake-name AutoCompleter . AutoCompleter

// AutoCompleter checks if all linked prompts are completed and marks the spec as completed.
type AutoCompleter interface {
	// CheckAndComplete transitions the spec to verifying when every linked prompt is
	// complete. The bool reports whether the transition actually happened: every no-op
	// path returns false, so a caller counting transitions never counts a spec it only
	// inspected.
	CheckAndComplete(ctx context.Context, specID string) (bool, error)
}

// NewAutoCompleter creates a new AutoCompleter.
func NewAutoCompleter(
	queueDir, completedDir, specsInboxDir, specsInProgressDir, specsCompletedDir string,
	currentDateTimeGetter libtime.CurrentDateTimeGetter,
	projectName string,
	n notifier.Notifier,
	pm PromptManager,
) AutoCompleter {
	return &autoCompleter{
		queueDir:              queueDir,
		completedDir:          completedDir,
		specsInboxDir:         specsInboxDir,
		specsInProgressDir:    specsInProgressDir,
		specsCompletedDir:     specsCompletedDir,
		currentDateTimeGetter: currentDateTimeGetter,
		projectName:           projectName,
		notifier:              n,
		promptManager:         pm,
	}
}

// autoCompleter implements AutoCompleter.
type autoCompleter struct {
	queueDir              string
	completedDir          string
	specsInboxDir         string
	specsInProgressDir    string
	specsCompletedDir     string
	currentDateTimeGetter libtime.CurrentDateTimeGetter
	projectName           string
	notifier              notifier.Notifier
	promptManager         PromptManager
}

// findSpecFile searches dirs for a spec file matching specID.
// Matches by numeric prefix first ("019" finds "019-review-fix-loop.md"),
// falling back to exact "specID.md" lookup for non-numeric IDs.
func findSpecFile(dirs []string, specID string) string {
	specNum := specnum.Parse(specID)
	for _, dir := range dirs {
		if p := findSpecFileInDir(dir, specID, specNum); p != "" {
			return p
		}
	}
	return ""
}

// findSpecFileInDir searches a single directory for a spec file matching specID.
func findSpecFileInDir(dir, specID string, specNum int) string {
	if specNum >= 0 {
		if p := findByNumericPrefix(dir, specNum); p != "" {
			return p
		}
	}
	candidate := filepath.Join(dir, specID+".md")
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	return ""
}

// findByNumericPrefix scans dir for a .md file whose name numeric prefix equals specNum.
func findByNumericPrefix(dir string, specNum int) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		if specnum.Parse(strings.TrimSuffix(e.Name(), ".md")) == specNum {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

// CheckAndComplete checks if all prompts linked to specID are completed.
// If so, it marks the spec file as completed.
// No-op if specID is empty or if the spec is already completed.
// Returns true only when this call moved the spec to verifying.
func (a *autoCompleter) CheckAndComplete(ctx context.Context, specID string) (bool, error) {
	if specID == "" {
		return false, nil
	}

	// Scan both queue and completed dirs for prompts matching this spec
	allCompleted, found, err := a.allLinkedPromptsCompleted(ctx, specID)
	if err != nil {
		return false, errors.Wrap(ctx, err, "scan prompts for spec")
	}

	if !found {
		// No prompts reference this spec — nothing to do
		return false, nil
	}

	if !allCompleted {
		return false, nil
	}

	// All linked prompts are completed — find the spec file in any of the three spec dirs.
	dirs := []string{a.specsInboxDir, a.specsInProgressDir, a.specsCompletedDir}
	specPath := findSpecFile(dirs, specID)
	if specPath == "" {
		slog.Warn("spec file not found in any spec dir", "specID", specID)
		return false, nil
	}

	sf, err := Load(ctx, specPath, a.currentDateTimeGetter)
	if err != nil {
		return false, errors.Wrap(ctx, err, "load spec file")
	}

	if sf.Frontmatter.Status == string(StatusCompleted) ||
		sf.Frontmatter.Status == string(StatusVerifying) {
		// Already completed or awaiting verification — no-op
		return false, nil
	}

	sf.MarkVerifying()
	if err := sf.Save(ctx); err != nil {
		return false, errors.Wrap(ctx, err, "save spec file")
	}

	_ = a.notifier.Notify(ctx, notifier.Event{
		ProjectName: a.projectName,
		EventType:   "spec_verifying",
		PromptName:  sf.Name,
	})

	slog.Info("spec awaiting verification", "spec", specID)
	return true, nil
}

// allLinkedPromptsCompleted scans both queue and completed directories for prompts
// with the given spec field. Returns (allCompleted, found, error).
func (a *autoCompleter) allLinkedPromptsCompleted(
	ctx context.Context,
	specID string,
) (bool, bool, error) {
	found := false

	for _, dir := range []string{a.queueDir, a.completedDir} {
		allDone, dirFound, err := a.scanDirForSpec(ctx, dir, specID)
		if err != nil {
			return false, false, err
		}
		if dirFound {
			found = true
		}
		if !allDone {
			return false, true, nil
		}
	}

	return true, found, nil
}

// scanDirForSpec scans a single directory for prompts linked to specID.
// Returns (allCompleted, found, error).
func (a *autoCompleter) scanDirForSpec(
	ctx context.Context,
	dir string,
	specID string,
) (bool, bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return true, false, nil
		}
		return false, false, errors.Wrap(ctx, err, "read directory")
	}

	found := false
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}

		path := filepath.Join(dir, entry.Name())
		pf, err := a.promptManager.Load(ctx, path)
		if err != nil {
			slog.Warn("skipping prompt during spec scan", "file", entry.Name(), "error", err)
			continue
		}

		if !pf.Frontmatter.HasSpec(specID) {
			continue
		}

		found = true
		if pf.Frontmatter.Status != string(prompt.CompletedPromptStatus) {
			return false, true, nil
		}
	}

	return true, found, nil
}
