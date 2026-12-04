// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package config

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/bborbe/errors"
	"github.com/bborbe/validation"

	"github.com/bborbe/dark-factory/pkg"
	"github.com/bborbe/dark-factory/pkg/claudeargv"
)

// GitHubConfig holds GitHub-specific configuration.
type GitHubConfig struct {
	Token string `yaml:"token"`
}

// TelegramConfig holds Telegram notification configuration.
type TelegramConfig struct {
	BotTokenEnv string `yaml:"botTokenEnv"`
	ChatIDEnv   string `yaml:"chatIDEnv"`
}

// DiscordConfig holds Discord notification configuration.
type DiscordConfig struct {
	WebhookEnv string `yaml:"webhookEnv"`
}

// NotificationsConfig holds notification channel configuration.
type NotificationsConfig struct {
	Telegram TelegramConfig `yaml:"telegram"`
	Discord  DiscordConfig  `yaml:"discord"`
}

// BitbucketConfig holds Bitbucket Server-specific configuration.
type BitbucketConfig struct {
	BaseURL  string `yaml:"baseURL"`
	TokenEnv string `yaml:"tokenEnv"`
}

// PromptsConfig holds directories for the prompt lifecycle.
type PromptsConfig struct {
	InboxDir      string `yaml:"inboxDir"`
	InProgressDir string `yaml:"inProgressDir"`
	CompletedDir  string `yaml:"completedDir"`
	RejectedDir   string `yaml:"rejectedDir"`
	CancelledDir  string `yaml:"cancelledDir"`
	LogDir        string `yaml:"logDir"`
}

// SpecsConfig holds directories for the spec lifecycle.
type SpecsConfig struct {
	InboxDir      string `yaml:"inboxDir"`
	InProgressDir string `yaml:"inProgressDir"`
	CompletedDir  string `yaml:"completedDir"`
	RejectedDir   string `yaml:"rejectedDir"`
	LogDir        string `yaml:"logDir"`
}

// ExtraMount describes an additional volume mount to inject into the YOLO container.
type ExtraMount struct {
	Src      string `yaml:"src"`
	Dst      string `yaml:"dst"`
	ReadOnly *bool  `yaml:"readOnly,omitempty"` // nil defaults to false (read-write)
}

// IsReadonly returns true if the mount is read-only (default when ReadOnly is nil is false = read-write).
func (m ExtraMount) IsReadonly() bool {
	if m.ReadOnly == nil {
		return false
	}
	return *m.ReadOnly
}

// Config holds the dark-factory configuration.
type Config struct {
	ProjectName            string              `yaml:"projectName"`
	Project                *string             `yaml:"project,omitempty"`
	Workflow               Workflow            `yaml:"workflow"`
	PR                     bool                `yaml:"pr,omitempty"`
	Worktree               bool                `yaml:"worktree,omitempty"`
	HideGit                bool                `yaml:"hideGit,omitempty"`
	DefaultBranch          string              `yaml:"defaultBranch"`
	Prompts                PromptsConfig       `yaml:"prompts"`
	Specs                  SpecsConfig         `yaml:"specs"`
	ContainerImage         string              `yaml:"containerImage"`
	NetrcFile              string              `yaml:"netrcFile"`
	GitconfigFile          string              `yaml:"gitconfigFile"`
	Model                  string              `yaml:"model"`
	ValidationCommand      string              `yaml:"validationCommand"`
	ValidationPrompt       string              `yaml:"validationPrompt"`
	TestCommand            string              `yaml:"testCommand"`
	DebounceMs             int                 `yaml:"debounceMs"`
	ServerPort             int                 `yaml:"serverPort"`
	AutoMerge              bool                `yaml:"autoMerge"`
	AutoRelease            bool                `yaml:"autoRelease"`
	VerificationGate       bool                `yaml:"verificationGate"`
	GitHub                 GitHubConfig        `yaml:"github"`
	Provider               Provider            `yaml:"provider"`
	Bitbucket              BitbucketConfig     `yaml:"bitbucket"`
	Notifications          NotificationsConfig `yaml:"notifications"`
	Env                    map[string]string   `yaml:"env,omitempty"`
	ExtraMounts            []ExtraMount        `yaml:"extraMounts,omitempty"`
	ClaudeDir              string              `yaml:"claudeDir"`
	GenerateCommand        string              `yaml:"generateCommand"`
	AdditionalInstructions string              `yaml:"additionalInstructions,omitempty"`
	MaxContainers          int                 `yaml:"maxContainers,omitempty"`
	DirtyFileThreshold     int                 `yaml:"dirtyFileThreshold,omitempty"`
	AutoApprovePrompts     bool                `yaml:"autoApprovePrompts,omitempty"`
	AutoGeneratePrompts    bool                `yaml:"autoGeneratePrompts,omitempty"`
	// SpecScope limits the daemon's spec-watcher to the named spec ids (filename
	// stems). Empty = no limit (process every approved spec). Set via
	// `--set specScope=<id>,<id>`; the agent passes its matched specs so a run
	// generates/executes only the specs its task owns, never unrelated approved
	// specs that happen to share the repo.
	SpecScope              []string            `yaml:"specScope,omitempty"`
	MaxPromptDuration      string              `yaml:"maxPromptDuration"`
	AutoRetryLimit         int                 `yaml:"autoRetryLimit"`
	PreflightCommand       string              `yaml:"preflightCommand"`
	PreflightInterval      string              `yaml:"preflightInterval"`
	HealthcheckEnabled     *bool               `yaml:"healthcheckEnabled,omitempty"`
	PipelineGate           *bool               `yaml:"pipelineGate,omitempty"`
	HealthcheckInterval    string              `yaml:"healthcheckInterval"`
	QueueInterval          string              `yaml:"queueInterval"`
	SweepInterval          string              `yaml:"sweepInterval"`
	IdleLogInterval        string              `yaml:"idleLogInterval"`
	Backend                Backend             `yaml:"backend,omitempty"`
}

// Defaults returns a Config with all default values.
func Defaults() Config {
	return Config{
		Workflow: WorkflowDirect,
		PR:       false,
		Worktree: false,
		Prompts: PromptsConfig{
			InboxDir:      "prompts",
			InProgressDir: "prompts/in-progress",
			CompletedDir:  "prompts/completed",
			RejectedDir:   "prompts/rejected",
			CancelledDir:  "prompts/cancelled",
			LogDir:        "prompts/log",
		},
		Specs: SpecsConfig{
			InboxDir:      "specs",
			InProgressDir: "specs/in-progress",
			CompletedDir:  "specs/completed",
			RejectedDir:   "specs/rejected",
			LogDir:        "specs/log",
		},
		ContainerImage:      pkg.DefaultContainerImage,
		Model:               "claude-sonnet-4-6",
		ValidationCommand:   "make precommit",
		TestCommand:         "make test",
		DebounceMs:          500,
		ServerPort:          0,
		AutoMerge:           false,
		AutoRelease:         false,
		GitHub:              GitHubConfig{},
		Provider:            ProviderGitHub,
		Bitbucket:           BitbucketConfig{TokenEnv: "BITBUCKET_TOKEN"},
		ClaudeDir:           "~/.claude-yolo",
		GenerateCommand:     "/dark-factory:generate-prompts-for-spec",
		PreflightCommand:    "make precommit",
		PreflightInterval:   "8h",
		HealthcheckInterval: "8h",
		QueueInterval:       "5s",
		SweepInterval:       "60s",
		IdleLogInterval:     "1m",
		Backend:             BackendDocker,
	}
}

// Validate validates the config fields.
//
//nolint:funlen // composition root: registers all config field validators; splitting would obscure coverage
func (c Config) Validate(ctx context.Context) error {
	return validation.All{
		validation.Name("workflow", c.Workflow),
		validation.Name("project", validation.HasValidationFunc(c.validateProject)),
		validation.Name("inboxDir", validation.NotEmptyString(c.Prompts.InboxDir)),
		validation.Name("inProgressDir", validation.NotEmptyString(c.Prompts.InProgressDir)),
		validation.Name("completedDir", validation.NotEmptyString(c.Prompts.CompletedDir)),
		validation.Name("logDir", validation.NotEmptyString(c.Prompts.LogDir)),
		validation.Name("containerImage", validation.NotEmptyString(c.ContainerImage)),
		validation.Name("model", validation.HasValidationFunc(c.validateModel)),
		validation.Name("debounceMs", validation.HasValidationFunc(func(ctx context.Context) error {
			if c.DebounceMs <= 0 {
				return errors.Errorf(ctx, "debounceMs must be positive, got %d", c.DebounceMs)
			}
			return nil
		})),
		validation.Name("serverPort", validation.HasValidationFunc(c.validateServerPort)),
		validation.Name(
			"completedDir",
			validation.HasValidationFunc(func(ctx context.Context) error {
				if c.Prompts.CompletedDir == c.Prompts.InProgressDir {
					return errors.Errorf(ctx, "completedDir cannot equal inProgressDir")
				}
				if c.Prompts.CompletedDir == c.Prompts.InboxDir {
					return errors.Errorf(ctx, "completedDir cannot equal inboxDir")
				}
				return nil
			}),
		),
		validation.Name("workflow", validation.HasValidationFunc(c.validateWorkflowPR)),
		validation.Name("autoMerge", validation.HasValidationFunc(func(ctx context.Context) error {
			if c.AutoMerge && !c.PR {
				return errors.Errorf(ctx, "autoMerge requires pr: true")
			}
			return nil
		})),
		validation.Name(
			"autoRelease",
			validation.HasValidationFunc(c.validateAutoReleaseAutoMerge),
		),
		validation.Name("provider", validation.HasValidationFunc(func(ctx context.Context) error {
			provider := c.Provider
			if provider == "" {
				provider = ProviderGitHub
			}
			return provider.Validate(ctx)
		})),
		validation.Name("bitbucket", validation.HasValidationFunc(c.validateBitbucketConfig)),
		validation.Name("netrcFile", validation.HasValidationFunc(c.validateNetrcFile)),
		validation.Name("gitconfigFile", validation.HasValidationFunc(c.validateGitconfigFile)),
		validation.Name("env", validation.HasValidationFunc(c.validateEnv)),
		validation.Name("extraMounts", validation.HasValidationFunc(c.validateExtraMounts)),
		validation.Name("notifications", validation.HasValidationFunc(c.validateNotifications)),
		validation.Name("github.token", validation.HasValidationFunc(c.validateGitHubToken)),
		validation.Name(
			"validationPrompt",
			validation.HasValidationFunc(c.validateValidationPrompt),
		),
		validation.Name("maxContainers", validation.HasValidationFunc(c.validateMaxContainers)),
		validation.Name(
			"dirtyFileThreshold",
			validation.HasValidationFunc(c.validateDirtyFileThreshold),
		),
		validation.Name(
			"maxPromptDuration",
			validation.HasValidationFunc(c.validateMaxPromptDuration),
		),
		validation.Name("autoRetryLimit", validation.HasValidationFunc(c.validateAutoRetryLimit)),
		validation.Name(
			"preflightInterval",
			validation.HasValidationFunc(c.validatePreflightInterval),
		),
		validation.Name(
			"preflightCommand",
			validation.HasValidationFunc(c.validatePreflightCommand),
		),
		validation.Name(
			"healthcheckInterval",
			validation.HasValidationFunc(c.validateHealthcheckInterval),
		),
		validation.Name("queueInterval", validation.HasValidationFunc(c.validateQueueInterval)),
		validation.Name("sweepInterval", validation.HasValidationFunc(c.validateSweepInterval)),
		validation.Name("idleLogInterval", validation.HasValidationFunc(c.validateIdleLogInterval)),
		validation.Name("backend", c.Backend),
	}.Validate(ctx)
}

// ResolvedProjectOverride returns the effective project name override string for project.Resolve().
// The explicit `project:` field takes precedence over the legacy `projectName:` field.
// Returns an empty string when neither is set; project.Resolve() handles the git-root fallback.
func (c Config) ResolvedProjectOverride() string {
	if c.Project != nil && strings.TrimSpace(*c.Project) != "" {
		return *c.Project
	}
	return c.ProjectName
}

// ParsedPreflightInterval returns the parsed duration from PreflightInterval.
// Returns 0 when PreflightInterval is empty (disables interval-based caching).
// Safe to call at any time — returns 0 on error, never panics.
func (c Config) ParsedPreflightInterval() time.Duration {
	if c.PreflightInterval == "" {
		return 0
	}
	d, err := time.ParseDuration(c.PreflightInterval)
	if err != nil {
		return 0
	}
	return d
}

// HealthcheckEnabledValue reports whether the healthcheck startup gate is enabled.
// nil HealthcheckEnabled means enabled (the default); only an explicit false disables it.
func (c Config) HealthcheckEnabledValue() bool {
	if c.HealthcheckEnabled == nil {
		return true
	}
	return *c.HealthcheckEnabled
}

// PipelineGateEnabledValue reports whether the daemon-startup pipeline gate is
// enabled.
//
// The default is the OPPOSITE of HealthcheckEnabledValue above, deliberately:
// nil means DISABLED, and only an explicit true arms the gate. Read them
// together before changing either — the symmetry of the field names hides the
// asymmetry of the defaults.
//
// The reason is blast radius. A healthcheck that fails stops one daemon whose
// container is genuinely broken. This gate refuses startup on pre-existing
// pipeline state that no new work introduced, so defaulting it on would stop
// every daemon in every repo carrying a leftover — measured at the time as
// 2 of 81 repos under the category filter, but the mechanism is fleet-wide and
// arming must stay a deliberate, per-repo act.
func (c Config) PipelineGateEnabledValue() bool {
	if c.PipelineGate == nil {
		return false
	}
	return *c.PipelineGate
}

// EffectiveHideGit reports whether the container should hide the project's
// `.git` directory. The container can't follow a worktree's `.git` pointer
// file, so worktree workflows ALWAYS hide git; explicit HideGit also hides
// it regardless of workflow.
//
// Use this method at every site that builds a launchpolicy.Policy or
// passes a hideGit flag downstream — never inline
// `cfg.Workflow == config.WorkflowWorktree || cfg.HideGit`. The
// `scripts/hotpath-hidegit-check.sh` gate (run by `make precommit`)
// rejects the inline formula in pkg/ to prevent the regression class
// that caused the 2026-06-26 silent minimax healthcheck failure (helper
// existed, was applied at 1 of 3 sites; the inline copies drifted
// silently).
func (c Config) EffectiveHideGit() bool {
	return c.Workflow == WorkflowWorktree || c.HideGit
}

// ParsedHealthcheckInterval returns the parsed duration from HealthcheckInterval.
// Returns 0 when HealthcheckInterval is empty (disables interval-based caching).
// Safe to call at any time — returns 0 on error, never panics.
func (c Config) ParsedHealthcheckInterval() time.Duration {
	if c.HealthcheckInterval == "" {
		return 0
	}
	d, err := time.ParseDuration(c.HealthcheckInterval)
	if err != nil {
		return 0
	}
	return d
}

// ParsedMaxPromptDuration returns the parsed duration from MaxPromptDuration.
// Returns 0 when MaxPromptDuration is empty or unparseable (disables timeout).
// Safe to call at any time — returns 0 on error, never panics.
func (c Config) ParsedMaxPromptDuration() time.Duration {
	if c.MaxPromptDuration == "" {
		return 0
	}
	d, err := time.ParseDuration(c.MaxPromptDuration)
	if err != nil {
		return 0
	}
	return d
}

func (c Config) validateProject(ctx context.Context) error {
	if c.Project == nil {
		return nil
	}
	if strings.TrimSpace(*c.Project) == "" {
		return errors.Errorf(ctx, "project must not be empty or whitespace-only when set")
	}
	return nil
}

func (c Config) validateModel(ctx context.Context) error {
	if c.Model == "" {
		return errors.Errorf(ctx, "model must not be empty")
	}
	if !modelRegex.MatchString(c.Model) {
		return errors.Errorf(
			ctx,
			"model %q does not match required pattern %s",
			c.Model,
			modelPattern,
		)
	}
	return nil
}

// validateServerPort rejects out-of-range server port values.
func (c Config) validateServerPort(ctx context.Context) error {
	if c.ServerPort < 0 || c.ServerPort > 65535 {
		return errors.Errorf(
			ctx,
			"serverPort must be 0 (disabled) or 1-65535, got %d",
			c.ServerPort,
		)
	}
	return nil
}

// validateMaxContainers rejects negative maxContainers values.
func (c Config) validateMaxContainers(ctx context.Context) error {
	if c.MaxContainers < 0 {
		return errors.Errorf(ctx, "maxContainers must not be negative, got %d", c.MaxContainers)
	}
	return nil
}

// validateMaxPromptDuration rejects unparseable duration strings.
func (c Config) validateMaxPromptDuration(ctx context.Context) error {
	if c.MaxPromptDuration == "" {
		return nil
	}
	if _, err := time.ParseDuration(c.MaxPromptDuration); err != nil {
		return errors.Errorf(
			ctx,
			"maxPromptDuration %q is not a valid duration: %v",
			c.MaxPromptDuration,
			err,
		)
	}
	return nil
}

// preflightCommandPattern allows alphanumeric characters, dashes, underscores, slashes, colons, dots, equals signs, and spaces.
// Shell metacharacters like |, ;, &, <, >, $, `, ", ', \, (, ), *, ?, [, ], {, }, !, #, %, ^, and newline are rejected.
const preflightCommandPattern = `^[a-zA-Z0-9_\-/:.= ]+$`

var preflightCommandRegex = regexp.MustCompile(preflightCommandPattern)

// validatePreflightCommand rejects shell metacharacters in preflightCommand.
func (c Config) validatePreflightCommand(ctx context.Context) error {
	if c.PreflightCommand == "" {
		return nil
	}
	if !preflightCommandRegex.MatchString(c.PreflightCommand) {
		return errors.Errorf(
			ctx,
			"preflightCommand %q contains invalid characters; only alphanumeric, dash, underscore, slash, colon, dot, equals, and space are allowed",
			c.PreflightCommand,
		)
	}
	return nil
}

// validatePreflightInterval rejects unparseable duration strings for preflightInterval.
func (c Config) validatePreflightInterval(ctx context.Context) error {
	if c.PreflightInterval == "" {
		return nil
	}
	if _, err := time.ParseDuration(c.PreflightInterval); err != nil {
		return errors.Errorf(
			ctx,
			"preflightInterval %q is not a valid duration: %v",
			c.PreflightInterval,
			err,
		)
	}
	return nil
}

// validateHealthcheckInterval rejects unparseable duration strings for healthcheckInterval.
func (c Config) validateHealthcheckInterval(ctx context.Context) error {
	if c.HealthcheckInterval == "" {
		return nil
	}
	if _, err := time.ParseDuration(c.HealthcheckInterval); err != nil {
		return errors.Errorf(
			ctx,
			"healthcheckInterval %q is not a valid duration: %v",
			c.HealthcheckInterval,
			err,
		)
	}
	return nil
}

// ParsedQueueInterval returns the parsed duration from QueueInterval.
// Returns 5 * time.Second when QueueInterval is empty or unparseable (preserves default behaviour).
// Safe to call at any time — never panics.
func (c Config) ParsedQueueInterval() time.Duration {
	if c.QueueInterval == "" {
		return 5 * time.Second
	}
	d, err := time.ParseDuration(c.QueueInterval)
	if err != nil {
		return 5 * time.Second
	}
	return d
}

// ParsedSweepInterval returns the parsed duration from SweepInterval.
// Returns 60 * time.Second when SweepInterval is empty or unparseable (preserves default behaviour).
// Safe to call at any time — never panics.
func (c Config) ParsedSweepInterval() time.Duration {
	if c.SweepInterval == "" {
		return 60 * time.Second
	}
	d, err := time.ParseDuration(c.SweepInterval)
	if err != nil {
		return 60 * time.Second
	}
	return d
}

// validateQueueInterval rejects unparseable or non-positive duration strings for queueInterval.
func (c Config) validateQueueInterval(ctx context.Context) error {
	if c.QueueInterval == "" {
		return nil
	}
	d, err := time.ParseDuration(c.QueueInterval)
	if err != nil {
		return errors.Errorf(
			ctx,
			"queueInterval %q is not a valid duration: %v",
			c.QueueInterval,
			err,
		)
	}
	if d <= 0 {
		return errors.Errorf(ctx, "queueInterval must be positive, got %s", c.QueueInterval)
	}
	return nil
}

// validateSweepInterval rejects unparseable or non-positive duration strings for sweepInterval.
func (c Config) validateSweepInterval(ctx context.Context) error {
	if c.SweepInterval == "" {
		return nil
	}
	d, err := time.ParseDuration(c.SweepInterval)
	if err != nil {
		return errors.Errorf(
			ctx,
			"sweepInterval %q is not a valid duration: %v",
			c.SweepInterval,
			err,
		)
	}
	if d <= 0 {
		return errors.Errorf(ctx, "sweepInterval must be positive, got %s", c.SweepInterval)
	}
	return nil
}

// ParsedIdleLogInterval returns the parsed duration from IdleLogInterval.
// Returns time.Minute when IdleLogInterval is empty or unparseable (preserves default behaviour).
// Returns 0 when IdleLogInterval is "0" (heartbeat disabled).
// Safe to call at any time — never panics.
func (c Config) ParsedIdleLogInterval() time.Duration {
	if c.IdleLogInterval == "" {
		return time.Minute
	}
	d, err := time.ParseDuration(c.IdleLogInterval)
	if err != nil {
		return time.Minute
	}
	return d
}

// validateIdleLogInterval rejects unparseable or negative duration strings for idleLogInterval.
// Zero is valid and disables the heartbeat.
func (c Config) validateIdleLogInterval(ctx context.Context) error {
	if c.IdleLogInterval == "" {
		return nil
	}
	d, err := time.ParseDuration(c.IdleLogInterval)
	if err != nil {
		return errors.Errorf(
			ctx,
			"idleLogInterval %q is not a valid duration: %v",
			c.IdleLogInterval,
			err,
		)
	}
	if d < 0 {
		return errors.Errorf(ctx, "idleLogInterval must not be negative, got %s", c.IdleLogInterval)
	}
	return nil
}

// validateAutoRetryLimit rejects negative autoRetryLimit values.
func (c Config) validateAutoRetryLimit(ctx context.Context) error {
	if c.AutoRetryLimit < 0 {
		return errors.Errorf(ctx, "autoRetryLimit must not be negative, got %d", c.AutoRetryLimit)
	}
	return nil
}

// validateDirtyFileThreshold rejects negative dirtyFileThreshold values.
func (c Config) validateDirtyFileThreshold(ctx context.Context) error {
	if c.DirtyFileThreshold < 0 {
		return errors.Errorf(
			ctx,
			"dirtyFileThreshold must not be negative, got %d",
			c.DirtyFileThreshold,
		)
	}
	return nil
}

// validateWorkflowPR rejects the combination of workflow: direct and pr: true.
func (c Config) validateWorkflowPR(ctx context.Context) error {
	if c.Workflow == WorkflowDirect && c.PR {
		return errors.Errorf(
			ctx,
			"workflow 'direct' is incompatible with pr: true (no feature branch exists to open a PR from)",
		)
	}
	return nil
}

// validateAutoReleaseAutoMerge rejects the combination of pr: true, autoMerge: false,
// and autoRelease: true. autoRelease requires tagging the merged commit on master, but
// autoMerge: false means the feature branch is never merged automatically — so there is
// no commit on master to tag.
func (c Config) validateAutoReleaseAutoMerge(ctx context.Context) error {
	if c.PR && !c.AutoMerge && c.AutoRelease {
		return errors.Errorf(
			ctx,
			"autoRelease: true with pr: true and autoMerge: false is invalid"+
				" (autoRelease cannot tag a commit that hasn't been merged to master);"+
				" set autoMerge: true, or set autoRelease: false, or set pr: false",
		)
	}
	return nil
}

// validateBitbucketConfig validates the bitbucket configuration when provider is bitbucket-server.
func (c Config) validateBitbucketConfig(ctx context.Context) error {
	provider := c.Provider
	if provider == "" {
		provider = ProviderGitHub
	}
	if provider != ProviderBitbucketServer {
		return nil
	}
	if c.Bitbucket.BaseURL == "" {
		return errors.Errorf(ctx, "bitbucket.baseURL is required when provider is bitbucket-server")
	}
	return nil
}

// validateNetrcFile validates the netrcFile configuration.
func (c Config) validateNetrcFile(ctx context.Context) error {
	if c.NetrcFile == "" {
		return nil
	}
	resolved := resolveFilePath(c.NetrcFile)
	if _, err := os.Stat(resolved); err != nil {
		return errors.Errorf(ctx, "netrcFile %q does not exist: %v", resolved, err)
	}
	return nil
}

// validateGitconfigFile validates the gitconfigFile configuration.
func (c Config) validateGitconfigFile(ctx context.Context) error {
	if c.GitconfigFile == "" {
		return nil
	}
	resolved := resolveFilePath(c.GitconfigFile)
	if _, err := os.Stat(resolved); err != nil {
		return errors.Errorf(ctx, "gitconfigFile %q does not exist: %v", resolved, err)
	}
	return nil
}

// envKeyPattern is the required format for environment variable key names.
const envKeyPattern = `^[A-Z_][A-Z0-9_]*$`

// envKeyRegexp validates environment variable key names.
var envKeyRegexp = regexp.MustCompile(envKeyPattern)

// reservedEnvKeys are env var names set internally by the executor /
// factory and cannot be overridden by operator `env:` blocks. Sourced
// from pkg/claudeargv (the single owner of these key strings) so
// updating the reservation policy is one edit.
var reservedEnvKeys = claudeargv.ReservedKeys()

// validateEnv validates the env map keys and values.
func (c Config) validateEnv(ctx context.Context) error {
	for k, v := range c.Env {
		if k == "" {
			return errors.Errorf(ctx, "env key must not be empty")
		}
		if !envKeyRegexp.MatchString(k) {
			return errors.Errorf(
				ctx,
				"env key %q does not match required pattern %s",
				k,
				envKeyPattern,
			)
		}
		for _, reserved := range reservedEnvKeys {
			if k == reserved {
				return errors.Errorf(ctx, "env key %q is reserved and cannot be overridden", k)
			}
		}
		if strings.ContainsAny(v, "\x00\n\r") {
			return errors.Errorf(ctx, "env value for %q contains invalid characters", k)
		}
	}
	return nil
}

// validateExtraMounts validates each extra mount entry.
func (c Config) validateExtraMounts(ctx context.Context) error {
	for i, m := range c.ExtraMounts {
		if m.Src == "" {
			return errors.Errorf(ctx, "extraMounts[%d].src must not be empty", i)
		}
		if m.Dst == "" {
			return errors.Errorf(ctx, "extraMounts[%d].dst must not be empty", i)
		}
	}
	return nil
}

// modelPattern is the regex for validating model identifiers at the project config layer.
// Must stay in sync with globalconfig.ModelPattern — duplication is intentional (no cross-package import).
// Square brackets allowed for provider variant suffixes (e.g. claude-sonnet-4-5[1m]).
const modelPattern = `^[a-zA-Z0-9._:/[\]-]{1,256}$`

var modelRegex = regexp.MustCompile(modelPattern)

var envVarPattern = regexp.MustCompile(`^\$\{([A-Z_][A-Z0-9_]*)\}$`)

var githubTokenEnvVarPattern = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*\}$`)

// resolveEnvVar resolves environment variable references in the form ${VAR_NAME}.
// If the value matches the pattern, it returns the environment variable value.
// Otherwise, it returns the value as-is.
func resolveEnvVar(value string) string {
	matches := envVarPattern.FindStringSubmatch(value)
	if len(matches) == 2 {
		return os.Getenv(matches[1])
	}
	return value
}

// validateGitHubToken validates that the GitHub token is either empty or an env var reference.
func (c Config) validateGitHubToken(ctx context.Context) error {
	if c.GitHub.Token == "" {
		return nil
	}
	if githubTokenEnvVarPattern.MatchString(c.GitHub.Token) {
		return nil
	}
	return errors.Errorf(
		ctx,
		"github.token must be an env var reference like ${GITHUB_TOKEN}, not a literal value",
	)
}

// resolveFilePath resolves a file path by expanding ${VAR} env vars and leading ~/ to home dir.
func resolveFilePath(value string) string {
	value = resolveEnvVar(value)
	if strings.HasPrefix(value, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			value = home + value[1:]
		}
	}
	return value
}

// ResolvedClaudeDir returns the claude-yolo config directory with ~ expanded.
func (c Config) ResolvedClaudeDir() string {
	return resolveFilePath(c.ClaudeDir)
}

// ResolvedGitHubToken returns the GitHub token with environment variables resolved.
// Returns empty string when not configured, letting gh use its own auth.
func (c Config) ResolvedGitHubToken() string {
	if c.GitHub.Token == "" {
		return ""
	}
	token := resolveEnvVar(c.GitHub.Token)
	if token == "" {
		slog.Warn("token env var not set; falling back to default auth")
	}
	return token
}

// ResolvedBitbucketToken reads the Bitbucket token from the env var named in TokenEnv.
// Returns empty string when not configured or env var is empty.
// Uses os.Getenv directly (not resolveEnvVar) because tokenEnv holds the env var name
// (e.g. "BITBUCKET_TOKEN"), not a ${VAR} reference that resolveEnvVar expects.
func (c Config) ResolvedBitbucketToken() string {
	if c.Bitbucket.TokenEnv == "" {
		return ""
	}
	token := os.Getenv(c.Bitbucket.TokenEnv)
	if token == "" {
		slog.Warn(
			"token env var not set; falling back to default auth",
			"env",
			c.Bitbucket.TokenEnv,
		)
	}
	return token
}

// ResolvedTelegramBotToken reads the Telegram bot token from the env var named in BotTokenEnv.
// Returns empty string when not configured or env var is empty.
func (c Config) ResolvedTelegramBotToken() string {
	if c.Notifications.Telegram.BotTokenEnv == "" {
		return ""
	}
	return os.Getenv(c.Notifications.Telegram.BotTokenEnv)
}

// ResolvedTelegramChatID reads the Telegram chat ID from the env var named in ChatIDEnv.
// Returns empty string when not configured or env var is empty.
func (c Config) ResolvedTelegramChatID() string {
	if c.Notifications.Telegram.ChatIDEnv == "" {
		return ""
	}
	return os.Getenv(c.Notifications.Telegram.ChatIDEnv)
}

// ResolvedDiscordWebhook reads the Discord webhook URL from the env var named in WebhookEnv.
// Returns empty string when not configured or env var is empty.
func (c Config) ResolvedDiscordWebhook() string {
	if c.Notifications.Discord.WebhookEnv == "" {
		return ""
	}
	return os.Getenv(c.Notifications.Discord.WebhookEnv)
}

// validateValidationPrompt rejects absolute paths and paths that traverse outside the project root.
func (c Config) validateValidationPrompt(ctx context.Context) error {
	v := c.ValidationPrompt
	if v == "" {
		return nil
	}
	if filepath.IsAbs(v) {
		return errors.Errorf(
			ctx,
			"validationPrompt must be a relative path or inline text, got absolute path: %q",
			v,
		)
	}
	// Reject paths with .. that would escape the project root
	cleaned := filepath.Clean(v)
	if strings.HasPrefix(cleaned, "..") {
		return errors.Errorf(
			ctx,
			"validationPrompt path must not traverse outside the project root: %q",
			v,
		)
	}
	return nil
}

// validateNotifications validates the notifications configuration.
func (c Config) validateNotifications(ctx context.Context) error {
	webhook := c.ResolvedDiscordWebhook()
	if webhook != "" && !strings.HasPrefix(webhook, "https://") {
		return errors.Errorf(ctx, "discord webhook URL must use HTTPS")
	}
	return nil
}
