// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package generator

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bborbe/errors"
	libtime "github.com/bborbe/time"

	"github.com/bborbe/dark-factory/pkg/executor"
	"github.com/bborbe/dark-factory/pkg/project"
	"github.com/bborbe/dark-factory/pkg/prompt"
	"github.com/bborbe/dark-factory/pkg/slugmigrator"
	"github.com/bborbe/dark-factory/pkg/spec"
)

//counterfeiter:generate -o ../../mocks/spec-generator.go --fake-name SpecGenerator . SpecGenerator

// SpecGenerator generates prompt files from a spec file.
type SpecGenerator interface {
	Generate(ctx context.Context, specPath string) error
}

//counterfeiter:generate -o ../../mocks/branch-switcher.go --fake-name BranchSwitcher . BranchSwitcher

// BranchSwitcher switches the shared worktree between branches. The branch
// workflow's processor switches the worktree to the feature branch while a
// prompt executes and restores the default branch when it completes, so the
// auto-approve loop must resolve the branch that owns a prompt before it
// touches the prompt's file.
type BranchSwitcher interface {
	CurrentBranch(ctx context.Context) (string, error)
	Switch(ctx context.Context, name string) error
}

// dockerSpecGenerator implements SpecGenerator using the Docker executor.
type dockerSpecGenerator struct {
	projectName            project.Name
	executor               executor.Executor
	executionChecker       executor.ExecutionChecker
	inboxDir               string
	completedDir           string
	specsDir               string
	logDir                 string
	currentDateTimeGetter  libtime.CurrentDateTimeGetter
	slugMigrator           slugmigrator.Migrator
	generateCommand        string
	additionalInstructions string
	maxPromptDuration      time.Duration
	promptManager          PromptManager
	autoApprovePrompts     bool
	queueDir               string // in-progress dir; prompts are approved into here
	brancher               BranchSwitcher
}

// NewSpecGenerator creates a new SpecGenerator that runs the /generate-prompts-for-spec command.
// executionChecker is used to detect whether a generation execution is already running on restart.
func NewSpecGenerator(
	executor executor.Executor,
	executionChecker executor.ExecutionChecker,
	inboxDir string,
	completedDir string,
	specsDir string,
	logDir string,
	currentDateTimeGetter libtime.CurrentDateTimeGetter,
	slugMigrator slugmigrator.Migrator,
	generateCommand string,
	additionalInstructions string,
	maxPromptDuration time.Duration,
	pm PromptManager,
	autoApprovePrompts bool,
	queueDir string,
	projectName project.Name,
	brancher BranchSwitcher,
) SpecGenerator {
	return &dockerSpecGenerator{
		projectName:            projectName,
		executor:               executor,
		executionChecker:       executionChecker,
		inboxDir:               inboxDir,
		completedDir:           completedDir,
		specsDir:               specsDir,
		logDir:                 logDir,
		currentDateTimeGetter:  currentDateTimeGetter,
		slugMigrator:           slugMigrator,
		generateCommand:        generateCommand,
		additionalInstructions: additionalInstructions,
		maxPromptDuration:      maxPromptDuration,
		promptManager:          pm,
		autoApprovePrompts:     autoApprovePrompts,
		queueDir:               queueDir,
		brancher:               brancher,
	}
}

// buildPromptContent assembles the full prompt content for spec generation,
// prepending additionalInstructions when set.
func (g *dockerSpecGenerator) buildPromptContent(specPath string) string {
	content := g.generateCommand + " " + specPath
	if g.additionalInstructions != "" {
		content = g.additionalInstructions + "\n\n" + content
	}
	return content
}

// Generate runs the /generate-prompts-for-spec slash command for the given spec file,
// then transitions the spec status to prompted if new prompt files were created.
func (g *dockerSpecGenerator) Generate(ctx context.Context, specPath string) error {
	if g.isGitLocked() {
		return nil
	}

	promptContent := g.buildPromptContent(specPath)
	specBasename := strings.TrimSuffix(filepath.Base(specPath), ".md")
	executionID := string(
		prompt.ContainerName(string(g.projectName) + "-gen-" + specBasename).Sanitize(),
	)
	logFile := filepath.Join(g.logDir, "gen-"+specBasename+".log")

	handled, err := g.isGenerationRunning(ctx, specPath, specBasename, executionID, logFile)
	if err != nil {
		return err
	}
	if handled {
		return nil
	}

	if err := g.markSpecGenerating(ctx, specPath); err != nil {
		return errors.Wrap(ctx, err, "mark spec generating")
	}

	prompted, err := g.executeAndFinalize(
		ctx,
		specPath,
		specBasename,
		promptContent,
		logFile,
		executionID,
	)
	if err != nil {
		if !prompted && ctx.Err() == nil {
			g.resetSpecToApproved(ctx, specPath)
		}
		return errors.Wrap(ctx, err, "execute and finalize")
	}
	if !prompted && ctx.Err() == nil {
		g.resetSpecToApproved(ctx, specPath)
	}
	return nil
}

// isGitLocked returns true if .git/index.lock exists.
func (g *dockerSpecGenerator) isGitLocked() bool {
	if _, err := os.Stat(filepath.Join(".", ".git", "index.lock")); err == nil {
		slog.Warn("git index lock exists, skipping spec generation — will retry next cycle")
		return true
	}
	return false
}

// isGenerationRunning checks if the generation container is already running and
// reattaches if so. Returns (true, nil) if reattached, (false, nil) if not running,
// (false, err) on error checking.
func (g *dockerSpecGenerator) isGenerationRunning(
	ctx context.Context,
	specPath string,
	specBasename string,
	executionID string,
	logFile string,
) (bool, error) {
	running, err := g.executionChecker.IsRunning(ctx, executionID)
	if err != nil {
		slog.Warn("failed to check container liveness, starting fresh generation",
			"container", executionID, "error", err)
		return false, nil
	}
	if running {
		if err := g.reattachAndFinalize(ctx, specPath, specBasename, executionID, logFile); err != nil {
			return false, errors.Wrap(ctx, err, "reattach to spec generation container")
		}
		return true, nil
	}
	return false, nil
}

// markSpecGenerating loads the spec and sets its status to generating.
func (g *dockerSpecGenerator) markSpecGenerating(ctx context.Context, specPath string) error {
	sf, err := spec.Load(ctx, specPath, g.currentDateTimeGetter)
	if err != nil {
		return errors.Wrap(ctx, err, "load spec file before generation")
	}
	sf.SetStatus(string(spec.StatusGenerating))
	return errors.Wrap(ctx, sf.Save(ctx), "save spec file as generating")
}

// executeAndFinalize runs the executor, collects new prompt files, and marks the spec as prompted.
// Returns (prompted, error): prompted=true means the spec was successfully set to prompted status.
func (g *dockerSpecGenerator) executeAndFinalize(
	ctx context.Context,
	specPath string,
	specBasename string,
	promptContent string,
	logFile string,
	executionID string,
) (bool, error) {
	// Snapshot .md files in inboxDir before execution
	beforeFiles, err := listMDFiles(g.inboxDir)
	if err != nil {
		return false, errors.Wrap(ctx, err, "count inbox files before")
	}

	// Execute via executor
	if err := g.executor.Execute(ctx, promptContent, logFile, executionID); err != nil {
		return false, errors.Wrap(ctx, err, "execute spec generator")
	}

	// Snapshot .md files in inboxDir after execution
	afterFiles, err := listMDFiles(g.inboxDir)
	if err != nil {
		return false, errors.Wrap(ctx, err, "count inbox files after")
	}

	newFiles := diffFiles(beforeFiles, afterFiles)

	// Resolve bare spec number refs to full slugs in newly generated prompts.
	if err := g.slugMigrator.MigrateDirs(ctx, []string{g.inboxDir}); err != nil {
		slog.Warn("failed to migrate spec slugs in inbox", "error", err)
	}

	if len(newFiles) == 0 {
		return false, g.handleNoNewFiles(ctx, specBasename)
	}

	// Report the error with prompted=false so Generate resets the spec to approved: a
	// finalize failure must not leave the spec stamped `generating`.
	if err := g.finalizePrompted(ctx, specPath, newFiles); err != nil {
		return false, err
	}
	return true, nil
}

// handleNoNewFiles returns nil if completed prompts already exist for this spec, or an error otherwise.
func (g *dockerSpecGenerator) handleNoNewFiles(ctx context.Context, specBasename string) error {
	count, err := countCompletedPromptsForSpec(
		ctx,
		g.completedDir,
		specBasename,
		g.promptManager,
	)
	if err != nil {
		return errors.Wrap(ctx, err, "count completed prompts for spec")
	}
	if count > 0 {
		slog.Info("spec already has completed prompts, skipping generation",
			"spec", specBasename, "count", count)
		return nil
	}
	return errors.New(ctx, "generation produced no prompt files")
}

// finalizePrompted loads the spec, inherits metadata to new prompts, and sets status to prompted.
func (g *dockerSpecGenerator) finalizePrompted(
	ctx context.Context,
	specPath string,
	newFiles []string,
) error {
	sf, err := spec.Load(ctx, specPath, g.currentDateTimeGetter)
	if err != nil {
		return errors.Wrap(ctx, err, "load spec file")
	}

	specBranch := sf.Frontmatter.Branch
	specIssue := sf.Frontmatter.Issue
	specTask := sf.Frontmatter.Task
	if specBranch != "" || specIssue != "" || specTask != "" {
		if err := inheritFromSpec(ctx, newFiles, specBranch, specIssue, specTask, g.promptManager); err != nil {
			return errors.Wrap(ctx, err, "inherit spec metadata to prompts")
		}
	}

	specBasename := strings.TrimSuffix(filepath.Base(specPath), ".md")
	linked, err := g.linkPromptsToSpec(ctx, newFiles, specBasename)
	if err != nil {
		return errors.Wrap(ctx, err, "link generated prompts to spec")
	}
	if !linked {
		// Marking the spec prompted here would strand it: the sweeper advances a spec only
		// when prompts carrying the link are complete, so a spec with none sits at prompted
		// forever while the caller waits for a transition that can never come.
		return errors.Errorf(
			ctx,
			"generation produced no prompt linked to spec %q — refusing to mark it prompted",
			specBasename,
		)
	}

	sf.SetStatus(string(spec.StatusPrompted))
	if err := sf.Save(ctx); err != nil {
		return errors.Wrap(ctx, err, "save spec file")
	}

	// Auto-approve generated prompts if configured. Runs AFTER spec is "prompted" so audit
	// failure leaves the spec visible to the user in "prompted" state. No-op when disabled.
	g.autoApproveGeneratedPrompts(ctx, specBasename, specBranch, newFiles)

	return nil
}

// linkPromptsToSpec makes every new prompt file carry the spec link and reports whether at
// least one of them ended up linked to specID.
//
// An empty `spec:` list is unambiguous — the file was produced by this generation for this
// spec — so the link is backfilled and the omission logged at ERROR: the prompt-creator is
// required to write it, which makes a repair a contract violation rather than a routine
// path. A non-empty list that omits specID is left untouched and only warned about, because
// newFiles is a whole-inbox diff and may hold a concurrent generation's prompt.
func (g *dockerSpecGenerator) linkPromptsToSpec(
	ctx context.Context,
	paths []string,
	specID string,
) (bool, error) {
	linked := false
	readable := 0
	for _, path := range paths {
		// Each iteration does file I/O, so a cancelled context aborts the loop instead of
		// walking it to completion — the same rule pkg/specsweeper applies per spec.
		select {
		case <-ctx.Done():
			return false, errors.Wrap(ctx, ctx.Err(), "link prompts to spec")
		default:
		}

		pf, err := g.promptManager.Load(ctx, path)
		if err != nil || pf == nil {
			// The file left the inbox between the diff and here (a concurrent approve, or
			// the slug migrator removing it). Nothing is left in the inbox to strand, so
			// skip it instead of failing the whole generation.
			slog.Warn(
				"cannot read generated prompt — skipping spec-link check",
				"file",
				path,
				"error",
				err,
			)
			continue
		}
		readable++
		if pf.Frontmatter.HasSpec(specID) {
			linked = true
			continue
		}
		if len(pf.Frontmatter.Specs) > 0 {
			slog.Warn(
				"generated prompt links a different spec — leaving it untouched",
				"file",
				path,
				"spec",
				specID,
				"linked",
				[]string(pf.Frontmatter.Specs),
			)
			continue
		}
		pf.Frontmatter.Specs = prompt.SpecList{specID}
		if err := pf.Save(ctx); err != nil {
			return false, errors.Wrapf(ctx, err, "backfill spec link in %s", path)
		}
		slog.Error("generated prompt has no spec link — backfilled", "file", path, "spec", specID)
		linked = true
	}
	if readable == 0 {
		// Every new file disappeared before it could be read. A concurrent actor already
		// took them, so there is no prompt here to strand the spec.
		return true, nil
	}
	return linked, nil
}

// autoApproveGeneratedPrompts audits and approves each newly generated prompt.
// It runs the /dark-factory:audit-prompt slash command via the existing YOLO executor.
// On audit pass: moves the prompt from inbox to queue and marks it approved.
// On audit failure: logs the failure and stops processing remaining prompts for this spec.
// Returns nothing — audit failure is non-fatal; the spec stays in "prompted" state.
//
// The processor shares this worktree with the generator: on the branch workflow it
// switches the worktree to the feature branch while a prompt executes and restores
// the default branch when that prompt completes. A generated prompt therefore lives
// on the branch that owns it (the spec's branch), not necessarily on the branch
// currently checked out, so each iteration switches the worktree to the owning
// branch before it touches the prompt's file and the loop restores the branch it
// started on when it ends.
func (g *dockerSpecGenerator) autoApproveGeneratedPrompts(
	ctx context.Context,
	specBasename string,
	specBranch string,
	newFiles []string,
) {
	if !g.autoApprovePrompts {
		return
	}
	startBranch := g.currentBranch(ctx)
	defer g.restoreWorktreeBranch(ctx, startBranch)
	for i, promptPath := range newFiles {
		// Each iteration launches an audit subprocess via the YOLO executor.
		// Stop launching new containers once the caller has cancelled; this
		// matches the existing "stop processing remaining prompts" behaviour
		// on audit failure documented above.
		if ctx.Err() != nil {
			slog.Info(
				"auto-approve: cancelled, skipping remaining prompts",
				"spec", specBasename,
				"remaining", len(newFiles)-i,
			)
			return
		}
		promptBasename := filepath.Base(promptPath)

		g.switchToOwningBranch(ctx, specBranch, promptBasename)

		if _, statErr := os.Stat(promptPath); os.IsNotExist(statErr) {
			slog.Info(
				"auto-approve: prompt no longer in inbox, skipping (likely manually approved)",
				"prompt", promptBasename,
			)
			continue
		}

		auditContainerName := "dark-factory-audit-" + specBasename + "-" +
			strings.TrimSuffix(promptBasename, ".md")
		auditLogFile := filepath.Join(
			g.logDir,
			"audit-"+specBasename+"-"+promptBasename+".log",
		)
		auditContent := "/dark-factory:audit-prompt " + promptPath

		slog.Info("auto-approve: auditing generated prompt", "prompt", promptBasename)
		if err := g.executor.Execute(ctx, auditContent, auditLogFile, auditContainerName); err != nil {
			slog.Error(
				"auto-approve: audit FAILED for generated prompt — remaining prompts for spec will not be auto-approved",
				"spec",
				specBasename,
				"prompt",
				promptBasename,
				"error",
				err,
			)
			return
		}

		// The audit runs for minutes; the processor may restore the default branch
		// while it is in flight. Re-resolve the owning branch before touching the
		// prompt file so the approve step lands on the branch that owns it.
		g.switchToOwningBranch(ctx, specBranch, promptBasename)

		if approveErr := g.approvePromptFromInbox(ctx, promptPath, promptBasename); approveErr != nil {
			slog.Error(
				"auto-approve: approve step failed after audit pass",
				"spec", specBasename,
				"prompt", promptBasename,
				"error", approveErr,
			)
			return
		}

		slog.Info("auto-approve: approved generated prompt", "prompt", promptBasename)
	}
}

// currentBranch returns the branch currently checked out in the worktree, or ""
// when no brancher is configured or the branch cannot be resolved.
func (g *dockerSpecGenerator) currentBranch(ctx context.Context) string {
	if g.brancher == nil {
		return ""
	}
	branch, err := g.brancher.CurrentBranch(ctx)
	if err != nil {
		slog.Warn("auto-approve: resolve current branch failed", "error", err)
		return ""
	}
	return branch
}

// switchToOwningBranch switches the shared worktree to the branch that owns the
// prompt when the worktree is checked out on a different branch — the processor
// switched it to the feature branch or restored the default branch while the
// auto-approve loop was running.
func (g *dockerSpecGenerator) switchToOwningBranch(
	ctx context.Context,
	owningBranch string,
	promptBasename string,
) {
	if g.brancher == nil || owningBranch == "" {
		return
	}
	current := g.currentBranch(ctx)
	if current == "" || current == owningBranch {
		return
	}
	if err := g.brancher.Switch(ctx, owningBranch); err != nil {
		slog.Warn(
			"auto-approve: switch to owning branch failed",
			"branch", owningBranch,
			"prompt", promptBasename,
			"error", err,
		)
		return
	}
	slog.Info(
		"auto-approve: switched to branch that owns the prompt",
		"branch", owningBranch,
		"prompt", promptBasename,
	)
}

// restoreWorktreeBranch switches the worktree back to the branch it was on when
// the auto-approve loop started, so the loop leaves the worktree as it found it.
func (g *dockerSpecGenerator) restoreWorktreeBranch(ctx context.Context, branch string) {
	if g.brancher == nil || branch == "" {
		return
	}
	current := g.currentBranch(ctx)
	if current == "" || current == branch {
		return
	}
	if err := g.brancher.Switch(ctx, branch); err != nil {
		slog.Warn("auto-approve: restore worktree branch failed", "branch", branch, "error", err)
		return
	}
	slog.Info("auto-approve: restored worktree branch", "branch", branch)
}

// approvePromptFromInbox moves a prompt from inbox to the queue and marks it approved.
// Delegates the rename + load + mark + save sequence to prompt.ApproveFromInbox
// (shared with pkg/cmd.approveFromInbox). The post-approve NormalizeFilenames
// step stays here because the spec-generator path tolerates a normalize-only
// failure (auto-approve is best-effort; partial state is acceptable) where the
// CLI path returns the error. Phase-2 cleanup of [[Harden Dark Factory
// Architecture]], 2026-06-27.
func (g *dockerSpecGenerator) approvePromptFromInbox(
	ctx context.Context,
	inboxPath string,
	promptBasename string,
) error {
	if _, err := prompt.ApproveFromInbox(
		ctx, inboxPath, g.queueDir, g.promptManager,
	); err != nil {
		return errors.Wrapf(ctx, err, "approve prompt %s from inbox", promptBasename)
	}
	if _, err := g.promptManager.NormalizeFilenames(ctx, g.queueDir); err != nil {
		slog.Warn("auto-approve: normalize filenames failed after approve", "error", err)
	}
	return nil
}

// inheritFromSpec copies branch, issue and task from the spec into each newly
// created prompt file, without overwriting existing values.
func inheritFromSpec(
	ctx context.Context,
	paths []string,
	specBranch string,
	specIssue string,
	specTask string,
	pm PromptManager,
) error {
	for _, p := range paths {
		pf, err := pm.Load(ctx, p)
		if err != nil {
			return errors.Wrap(ctx, err, "load prompt for inheritance")
		}
		pf.SetBranchIfEmpty(specBranch)
		pf.SetIssueIfEmpty(specIssue)
		pf.SetTaskIfEmpty(specTask)
		if err := pf.Save(ctx); err != nil {
			return errors.Wrap(ctx, err, "save prompt after inheritance")
		}
	}
	return nil
}

// countCompletedPromptsForSpec counts prompts in completedDir that have specID in their spec field.
func countCompletedPromptsForSpec(
	ctx context.Context,
	completedDir string,
	specID string,
	pm PromptManager,
) (int, error) {
	entries, err := os.ReadDir(completedDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	count := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		path := filepath.Join(completedDir, entry.Name())
		pf, err := pm.Load(ctx, path)
		if err != nil || pf == nil {
			slog.Warn("skipping prompt during spec scan", "file", entry.Name(), "error", err)
			continue
		}
		if pf.Frontmatter.HasSpec(specID) {
			count++
		}
	}
	return count, nil
}

// listMDFiles returns a set of full .md file paths in the given directory.
// Returns an empty map (not error) when the directory does not exist.
func listMDFiles(dir string) (map[string]struct{}, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]struct{}{}, nil
		}
		return nil, err
	}
	files := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
			files[filepath.Join(dir, entry.Name())] = struct{}{}
		}
	}
	return files, nil
}

// reattachAndFinalize connects to a running spec generation container, waits for it to finish,
// then scans the inbox for new prompt files and transitions the spec to prompted status.
func (g *dockerSpecGenerator) reattachAndFinalize(
	ctx context.Context,
	specPath string,
	specBasename string,
	executionID string,
	logFile string,
) error {
	slog.Info("reattaching to running spec generation container", "container", executionID)
	if err := g.executor.Reattach(ctx, logFile, executionID, g.maxPromptDuration); err != nil {
		return errors.Wrap(ctx, err, "reattach to spec generation container")
	}
	slog.Info("spec generation container exited via reattach", "container", executionID)

	newFiles, err := g.listPromptsForSpec(ctx, g.inboxDir, specBasename)
	if err != nil {
		return errors.Wrap(ctx, err, "list prompts for spec after reattach")
	}
	if len(newFiles) == 0 {
		slog.Info("no prompt files found in inbox for spec after reattach", "spec", specBasename)
		return nil
	}

	// Resolve bare spec number refs to full slugs in newly generated prompts.
	if err := g.slugMigrator.MigrateDirs(ctx, []string{g.inboxDir}); err != nil {
		slog.Warn("failed to migrate spec slugs in inbox", "error", err)
	}

	sf, err := spec.Load(ctx, specPath, g.currentDateTimeGetter)
	if err != nil {
		return errors.Wrap(ctx, err, "load spec file after reattach")
	}
	specBranch := sf.Frontmatter.Branch
	specIssue := sf.Frontmatter.Issue
	specTask := sf.Frontmatter.Task
	if specBranch != "" || specIssue != "" || specTask != "" {
		if err := inheritFromSpec(ctx, newFiles, specBranch, specIssue, specTask, g.promptManager); err != nil {
			return errors.Wrap(ctx, err, "inherit spec metadata to prompts after reattach")
		}
	}
	sf.SetStatus(string(spec.StatusPrompted))
	if err := sf.Save(ctx); err != nil {
		return errors.Wrap(ctx, err, "save spec file after reattach")
	}
	return nil
}

// listPromptsForSpec scans dir for .md files whose spec frontmatter matches specID.
// Files whose frontmatter cannot be parsed are skipped silently.
// Returns an empty slice (not an error) when the directory does not exist.
func (g *dockerSpecGenerator) listPromptsForSpec(
	ctx context.Context,
	dir string,
	specID string,
) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var files []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		pf, err := g.promptManager.Load(ctx, path)
		if err != nil {
			slog.Debug(
				"listPromptsForSpec: skipping unparseable file",
				"file",
				entry.Name(),
				"error",
				err,
			)
			continue
		}
		if pf.Frontmatter.HasSpec(specID) {
			files = append(files, path)
		}
	}
	return files, nil
}

// resetSpecToApproved reloads the spec file and resets its status to approved.
func (g *dockerSpecGenerator) resetSpecToApproved(ctx context.Context, specPath string) {
	specBasename := strings.TrimSuffix(filepath.Base(specPath), ".md")
	if err := g.doResetSpecToApproved(ctx, specPath); err != nil {
		slog.Warn("failed to reset spec to approved after generation",
			"spec", specBasename, "error", err)
	}
}

func (g *dockerSpecGenerator) doResetSpecToApproved(ctx context.Context, specPath string) error {
	sf, err := spec.Load(ctx, specPath, g.currentDateTimeGetter)
	if err != nil {
		return errors.Wrap(ctx, err, "load spec for reset")
	}
	sf.SetStatus(string(spec.StatusApproved))
	return errors.Wrap(ctx, sf.Save(ctx), "save spec after reset")
}

// orderPrefixRegexp matches the execution-order prefix a prompt-creator writes on a
// generated prompt filename ("2-spec-040-route.md" → 2).
var orderPrefixRegexp = regexp.MustCompile(`^(\d+)-`)

// diffFiles returns full paths of files present in after but not in before, ordered by
// the execution-order prefix the prompt-creator wrote on each filename.
//
// The order decides the execution numbers. finalizePrompted hands this slice to
// autoApproveGeneratedPrompts, which approves the prompts one at a time;
// prompt.ApproveFromInbox strips the prefix and prompt.Manager.NormalizeFilenames then
// assigns the next free number, so the approval order IS the execution order
// (docs/rules/prompt-writing.md § Ordering prefix for dependent prompts). Ranging over
// the after map instead approved them in a random order, which is how spec-040's
// hardening prompt was numbered before the service prompt it exercises.
//
// Unprefixed prompts sort after prefixed ones, and ties fall back to the full path, so
// the result is a total order rather than merely "usually deterministic".
func diffFiles(before, after map[string]struct{}) []string {
	newFiles := make([]string, 0, len(after))
	for path := range after {
		if _, exists := before[path]; !exists {
			newFiles = append(newFiles, path)
		}
	}
	sort.Slice(newFiles, func(i, j int) bool {
		return lessPromptPath(newFiles[i], newFiles[j])
	})
	return newFiles
}

// lessPromptPath orders two prompt paths by the creator's execution-order prefix, then by
// full path. Prefixed prompts come before unprefixed ones.
func lessPromptPath(a, b string) bool {
	aNum, aPrefixed := orderPrefix(a)
	bNum, bPrefixed := orderPrefix(b)
	if aPrefixed != bPrefixed {
		return aPrefixed
	}
	if aPrefixed && aNum != bNum {
		return aNum < bNum
	}
	return a < b
}

// orderPrefix returns the execution-order prefix of a prompt path's basename, and whether
// the filename carries one at all.
func orderPrefix(path string) (int, bool) {
	matches := orderPrefixRegexp.FindStringSubmatch(filepath.Base(path))
	if matches == nil {
		return 0, false
	}
	num, err := strconv.Atoi(matches[1])
	if err != nil {
		return 0, false
	}
	return num, true
}
