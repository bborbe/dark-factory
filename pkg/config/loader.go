// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package config

import (
	"context"
	"log/slog"
	"os"

	"github.com/bborbe/errors"
	"gopkg.in/yaml.v3"
)

//counterfeiter:generate -o ../../mocks/config-loader.go --fake-name Loader . Loader

// Loader loads configuration from a file.
type Loader interface {
	Load(ctx context.Context) (Config, error)
}

// NewLoader creates a Loader that reads from .dark-factory.yaml in the current directory.
func NewLoader() Loader {
	return &fileLoader{
		configPath: ".dark-factory.yaml",
	}
}

// LayeredProjectOverrides reports which of the 4 layered user-pref fields were
// explicitly set in .dark-factory.yaml. nil means the field was absent from the file
// (so the default or global value applies). Non-nil means project explicitly set it.
type LayeredProjectOverrides struct {
	HideGit             *bool
	AutoRelease         *bool
	DirtyFileThreshold  *int
	Model               *string
	MaxContainers       *int      // included for completeness; maxContainers uses its own precedence path
	Workflow            *Workflow // non-nil when .dark-factory.yaml explicitly sets workflow
	PR                  *bool     // non-nil when .dark-factory.yaml explicitly sets pr
	AutoMerge           *bool     // non-nil when .dark-factory.yaml explicitly sets autoMerge
	AutoApprovePrompts  *bool     // non-nil when .dark-factory.yaml explicitly sets autoApprovePrompts
	AutoGeneratePrompts *bool     // non-nil when .dark-factory.yaml explicitly sets autoGeneratePrompts
	HealthcheckEnabled  *bool     // non-nil when .dark-factory.yaml explicitly sets healthcheckEnabled
	PipelineGate        *bool     // non-nil when .dark-factory.yaml explicitly sets pipelineGate
	HealthcheckInterval *string   // non-nil when .dark-factory.yaml explicitly sets healthcheckInterval
	Backend             *Backend  // non-nil when .dark-factory.yaml explicitly sets backend
}

// LoadResult bundles the merged project config with information about which
// of the 4 layered user-pref fields the project explicitly set.
type LoadResult struct {
	Config    Config
	Overrides LayeredProjectOverrides
}

// LoadWithOverrides reads .dark-factory.yaml, merges with defaults, validates,
// and returns the merged config plus project override detection data.
// Use this when global-config layering is needed (e.g. in main.run()).
// Existing callers that use NewLoader().Load() are unaffected.
func LoadWithOverrides(ctx context.Context) (LoadResult, error) {
	return (&fileLoader{configPath: ".dark-factory.yaml"}).loadWithOverrides(ctx)
}

// fileLoader implements Loader by reading from a file.
type fileLoader struct {
	configPath string
}

// partialPromptsConfig is used for YAML unmarshaling of the prompts section.
type partialPromptsConfig struct {
	InboxDir      *string `yaml:"inboxDir"`
	InProgressDir *string `yaml:"inProgressDir"`
	CompletedDir  *string `yaml:"completedDir"`
	LogDir        *string `yaml:"logDir"`
}

// partialSpecsConfig is used for YAML unmarshaling of the specs section.
type partialSpecsConfig struct {
	InboxDir      *string `yaml:"inboxDir"`
	InProgressDir *string `yaml:"inProgressDir"`
	CompletedDir  *string `yaml:"completedDir"`
	LogDir        *string `yaml:"logDir"`
}

// partialConfig is used for YAML unmarshaling to distinguish between
// explicitly set zero values and missing fields.
type partialConfig struct {
	Workflow          *Workflow             `yaml:"workflow"`
	PR                *bool                 `yaml:"pr"`
	Worktree          *bool                 `yaml:"worktree"`
	ProjectName       *string               `yaml:"projectName"`
	Project           *string               `yaml:"project,omitempty"`
	DefaultBranch     *string               `yaml:"defaultBranch"`
	Prompts           *partialPromptsConfig `yaml:"prompts"`
	Specs             *partialSpecsConfig   `yaml:"specs"`
	ContainerImage    *string               `yaml:"containerImage"`
	NetrcFile         *string               `yaml:"netrcFile"`
	GitconfigFile     *string               `yaml:"gitconfigFile"`
	Model             *string               `yaml:"model"`
	ValidationCommand *string               `yaml:"validationCommand"`
	ValidationPrompt  *string               `yaml:"validationPrompt"`
	TestCommand       *string               `yaml:"testCommand"`
	DebounceMs        *int                  `yaml:"debounceMs"`
	ServerPort        *int                  `yaml:"serverPort"`
	AutoMerge         *bool                 `yaml:"autoMerge"`
	AutoRelease       *bool                 `yaml:"autoRelease"`
	VerificationGate  *bool                 `yaml:"verificationGate"`
	// Removed fields kept as sentinels to detect legacy configs.
	// loadWithOverrides returns a friendly error if any of these is set.
	AutoReview             *bool                `yaml:"autoReview"`
	AllowedReviewers       []string             `yaml:"allowedReviewers,omitempty"`
	UseCollaborators       *bool                `yaml:"useCollaborators"`
	GitHub                 *GitHubConfig        `yaml:"github"`
	Provider               *Provider            `yaml:"provider"`
	Bitbucket              *BitbucketConfig     `yaml:"bitbucket"`
	Notifications          *NotificationsConfig `yaml:"notifications"`
	Env                    map[string]string    `yaml:"env,omitempty"`
	ExtraMounts            []ExtraMount         `yaml:"extraMounts,omitempty"`
	ClaudeDir              *string              `yaml:"claudeDir"`
	GenerateCommand        *string              `yaml:"generateCommand"`
	AdditionalInstructions *string              `yaml:"additionalInstructions,omitempty"`
	MaxContainers          *int                 `yaml:"maxContainers,omitempty"`
	DirtyFileThreshold     *int                 `yaml:"dirtyFileThreshold,omitempty"`
	AutoApprovePrompts     *bool                `yaml:"autoApprovePrompts"`
	AutoGeneratePrompts    *bool                `yaml:"autoGeneratePrompts"`
	SpecScope              []string             `yaml:"specScope,omitempty"`
	Backend                *Backend             `yaml:"backend"`
	MaxPromptDuration      *string              `yaml:"maxPromptDuration"`
	AutoRetryLimit         *int                 `yaml:"autoRetryLimit"`
	HideGit                *bool                `yaml:"hideGit"`
	PreflightCommand       *string              `yaml:"preflightCommand"`
	PreflightInterval      *string              `yaml:"preflightInterval"`
	HealthcheckEnabled     *bool                `yaml:"healthcheckEnabled"`
	PipelineGate           *bool                `yaml:"pipelineGate"`
	HealthcheckInterval    *string              `yaml:"healthcheckInterval"`
	QueueInterval          *string              `yaml:"queueInterval"`
	SweepInterval          *string              `yaml:"sweepInterval"`
	IdleLogInterval        *string              `yaml:"idleLogInterval"`
}

// Load reads the config file, merges with defaults, validates, and returns the config.
func (l *fileLoader) Load(ctx context.Context) (Config, error) {
	result, err := l.loadWithOverrides(ctx)
	if err != nil {
		return Config{}, err
	}
	return result.Config, nil
}

// loadWithOverrides reads the config file, merges with defaults, validates, and returns
// both the merged config and project override detection data.
//
//nolint:funlen,gocognit // captures overrides before merge; splitting would obscure the capture-before-merge ordering invariant
func (l *fileLoader) loadWithOverrides(ctx context.Context) (LoadResult, error) {
	// Start with defaults
	cfg := Defaults()

	// Try to read config file
	// #nosec G304 -- configPath is hardcoded, not user input
	data, err := os.ReadFile(l.configPath)
	if err != nil {
		if os.IsNotExist(err) {
			// File doesn't exist - return defaults, no overrides
			return LoadResult{Config: cfg}, nil
		}
		return LoadResult{}, errors.Wrap(ctx, err, "read config file")
	}

	// Check file permissions
	fileInfo, statErr := os.Stat(l.configPath)
	if statErr != nil {
		slog.Warn("failed to stat config file", "path", l.configPath, "error", statErr)
	} else if fileInfo.Mode()&0004 != 0 {
		slog.Warn("config file is world-readable, consider: chmod 600", "path", l.configPath)
	}

	// Parse YAML into partial config to preserve defaults for missing fields
	var partial partialConfig
	if err := yaml.Unmarshal(data, &partial); err != nil {
		return LoadResult{}, errors.Wrap(ctx, err, "parse config file")
	}

	// Capture the 4 layered user-pref fields before merging (pointer = explicitly set in project)
	overrides := LayeredProjectOverrides{
		HideGit:             partial.HideGit,
		AutoRelease:         partial.AutoRelease,
		DirtyFileThreshold:  partial.DirtyFileThreshold,
		Model:               partial.Model,
		MaxContainers:       partial.MaxContainers,
		Workflow:            partial.Workflow,
		PR:                  partial.PR,
		AutoMerge:           partial.AutoMerge,
		AutoApprovePrompts:  partial.AutoApprovePrompts,
		AutoGeneratePrompts: partial.AutoGeneratePrompts,
		HealthcheckEnabled:  partial.HealthcheckEnabled,
		PipelineGate:        partial.PipelineGate,
		HealthcheckInterval: partial.HealthcheckInterval,
		Backend:             partial.Backend,
	}

	// Detect removed config fields and return actionable errors.
	if partial.AutoReview != nil {
		return LoadResult{}, errors.Errorf(ctx,
			"unknown field %q — autoReview was removed in v0.151.0; "+
				"configure GitHub branch protection on the repo to enforce review requirements",
			"autoReview",
		)
	}
	if len(partial.AllowedReviewers) > 0 {
		return LoadResult{}, errors.Errorf(ctx,
			"unknown field %q — allowedReviewers was removed in v0.151.0; "+
				"configure GitHub branch protection on the repo to enforce review requirements",
			"allowedReviewers",
		)
	}
	if partial.UseCollaborators != nil {
		return LoadResult{}, errors.Errorf(ctx,
			"unknown field %q — useCollaborators was removed in v0.151.0; "+
				"configure GitHub branch protection on the repo to enforce review requirements",
			"useCollaborators",
		)
	}

	// Merge non-nil values onto defaults
	mergePartial(&cfg, &partial)

	// Step A — workflow: pr legacy enum mapping
	if partial.Workflow != nil && *partial.Workflow == WorkflowPR {
		cfg.Workflow = WorkflowClone
		cfg.PR = true
		slog.Info(
			"'workflow: pr' is deprecated; use 'workflow: clone' with 'pr: true' instead",
			"resolved", "workflow: clone, pr: true",
		)
	} else if partial.Workflow != nil && partial.Worktree != nil {
		// Step B — new workflow value alongside legacy worktree: bool
		slog.Warn(
			"'worktree' is ignored when 'workflow' is set; remove 'worktree' from .dark-factory.yaml",
			"workflow", cfg.Workflow,
		)
	} else if partial.Workflow == nil && partial.Worktree != nil {
		// Step C — legacy worktree: bool mapping (no workflow field)
		switch {
		case !cfg.Worktree && !cfg.PR:
			cfg.Workflow = WorkflowDirect
			cfg.PR = false
			slog.Info(
				"'worktree' is deprecated in .dark-factory.yaml; use 'workflow' instead",
				"resolved_workflow", cfg.Workflow, "resolved_pr", cfg.PR,
			)
		case !cfg.Worktree && cfg.PR:
			cfg.Workflow = WorkflowBranch
			cfg.PR = true
			slog.Info(
				"'worktree' is deprecated in .dark-factory.yaml; use 'workflow' instead",
				"resolved_workflow", cfg.Workflow, "resolved_pr", cfg.PR,
			)
		case cfg.Worktree && cfg.PR:
			cfg.Workflow = WorkflowClone
			cfg.PR = true
			slog.Info(
				"'worktree' is deprecated in .dark-factory.yaml; use 'workflow' instead",
				"resolved_workflow", cfg.Workflow, "resolved_pr", cfg.PR,
			)
		case cfg.Worktree && !cfg.PR:
			cfg.Workflow = WorkflowClone
			cfg.PR = true
			slog.Info(
				"'worktree' is deprecated in .dark-factory.yaml; use 'workflow' instead",
				"resolved_workflow", cfg.Workflow, "resolved_pr", cfg.PR,
			)
			slog.Warn(
				"'worktree: true, pr: false' overrides pr to true for compatibility; set 'pr: true' explicitly to silence this warning",
			)
		}
	}
	// Step D — zero out cfg.Worktree unconditionally
	cfg.Worktree = false

	// Validate merged config
	if err := cfg.Validate(ctx); err != nil {
		return LoadResult{}, errors.Wrap(ctx, err, "validate config")
	}

	return LoadResult{Config: cfg, Overrides: overrides}, nil
}

// mergePartial applies non-nil fields from partial onto cfg.
func mergePartial(cfg *Config, partial *partialConfig) {
	mergePartialWorkflow(cfg, partial)
	mergePartialContainer(cfg, partial)
	mergePartialProviders(cfg, partial)
	mergePartialLimits(cfg, partial)
}

// mergePartialWorkflow merges workflow/PR/branch fields.
func mergePartialWorkflow(cfg *Config, partial *partialConfig) {
	if partial.Workflow != nil {
		cfg.Workflow = *partial.Workflow
	}
	if partial.PR != nil {
		cfg.PR = *partial.PR
	}
	if partial.Worktree != nil {
		cfg.Worktree = *partial.Worktree
	}
	if partial.ProjectName != nil {
		cfg.ProjectName = *partial.ProjectName
	}
	if partial.Project != nil {
		cfg.Project = partial.Project
	}
	if partial.DefaultBranch != nil {
		cfg.DefaultBranch = *partial.DefaultBranch
	}
	mergePartialPrompts(&cfg.Prompts, partial.Prompts)
	mergePartialSpecs(&cfg.Specs, partial.Specs)
}

// mergePartialContainer merges container image, files, commands, and runtime settings.
func mergePartialContainer(cfg *Config, partial *partialConfig) {
	if partial.ContainerImage != nil {
		cfg.ContainerImage = *partial.ContainerImage
	}
	if partial.NetrcFile != nil {
		cfg.NetrcFile = *partial.NetrcFile
	}
	if partial.GitconfigFile != nil {
		cfg.GitconfigFile = *partial.GitconfigFile
	}
	if partial.Model != nil {
		cfg.Model = *partial.Model
	}
	mergePartialValidation(cfg, partial)
	mergePartialRuntime(cfg, partial)
	mergePartialEnvAndMounts(cfg, partial)
	mergePartialSecurity(cfg, partial)
	mergePartialTimings(cfg, partial)
}

func mergePartialValidation(cfg *Config, partial *partialConfig) {
	if partial.ValidationCommand != nil {
		cfg.ValidationCommand = *partial.ValidationCommand
	}
	if partial.ValidationPrompt != nil {
		cfg.ValidationPrompt = *partial.ValidationPrompt
	}
	if partial.TestCommand != nil {
		cfg.TestCommand = *partial.TestCommand
	}
	if partial.DebounceMs != nil {
		cfg.DebounceMs = *partial.DebounceMs
	}
	if partial.ServerPort != nil {
		cfg.ServerPort = *partial.ServerPort
	}
}

func mergePartialRuntime(cfg *Config, partial *partialConfig) {
	if partial.AutoMerge != nil {
		cfg.AutoMerge = *partial.AutoMerge
	}
	if partial.AutoRelease != nil {
		cfg.AutoRelease = *partial.AutoRelease
	}
	if partial.VerificationGate != nil {
		cfg.VerificationGate = *partial.VerificationGate
	}
	if partial.ClaudeDir != nil {
		cfg.ClaudeDir = *partial.ClaudeDir
	}
	if partial.GenerateCommand != nil {
		cfg.GenerateCommand = *partial.GenerateCommand
	}
	if partial.AdditionalInstructions != nil {
		cfg.AdditionalInstructions = *partial.AdditionalInstructions
	}
}

func mergePartialEnvAndMounts(cfg *Config, partial *partialConfig) {
	if partial.Env != nil {
		cfg.Env = partial.Env
	}
	if partial.ExtraMounts != nil {
		cfg.ExtraMounts = partial.ExtraMounts
	}
}

func mergePartialSecurity(cfg *Config, partial *partialConfig) {
	if partial.HideGit != nil {
		cfg.HideGit = *partial.HideGit
	}
	if partial.AutoGeneratePrompts != nil {
		cfg.AutoGeneratePrompts = *partial.AutoGeneratePrompts
	}
	if len(partial.SpecScope) > 0 {
		cfg.SpecScope = partial.SpecScope
	}
}

func mergePartialTimings(cfg *Config, partial *partialConfig) {
	if partial.PreflightCommand != nil {
		cfg.PreflightCommand = *partial.PreflightCommand
	}
	if partial.PreflightInterval != nil {
		cfg.PreflightInterval = *partial.PreflightInterval
	}
	if partial.HealthcheckEnabled != nil {
		cfg.HealthcheckEnabled = partial.HealthcheckEnabled
	}
	if partial.PipelineGate != nil {
		cfg.PipelineGate = partial.PipelineGate
	}
	if partial.HealthcheckInterval != nil {
		cfg.HealthcheckInterval = *partial.HealthcheckInterval
	}
}

// mergePartialProviders merges provider and notification settings.
func mergePartialProviders(cfg *Config, partial *partialConfig) {
	if partial.GitHub != nil {
		cfg.GitHub = *partial.GitHub
	}
	if partial.Provider != nil {
		cfg.Provider = *partial.Provider
	}
	if partial.Bitbucket != nil {
		cfg.Bitbucket = *partial.Bitbucket
	}
	if partial.Notifications != nil {
		cfg.Notifications = *partial.Notifications
	}
}

// mergePartialLimits merges resource limit and duration settings.
func mergePartialLimits(cfg *Config, partial *partialConfig) {
	if partial.Backend != nil {
		cfg.Backend = *partial.Backend
	}
	if partial.MaxContainers != nil {
		cfg.MaxContainers = *partial.MaxContainers
	}
	if partial.DirtyFileThreshold != nil {
		cfg.DirtyFileThreshold = *partial.DirtyFileThreshold
	}
	if partial.AutoApprovePrompts != nil {
		cfg.AutoApprovePrompts = *partial.AutoApprovePrompts
	}
	if partial.MaxPromptDuration != nil {
		cfg.MaxPromptDuration = *partial.MaxPromptDuration
	}
	if partial.AutoRetryLimit != nil {
		cfg.AutoRetryLimit = *partial.AutoRetryLimit
	}
	if partial.QueueInterval != nil {
		cfg.QueueInterval = *partial.QueueInterval
	}
	if partial.SweepInterval != nil {
		cfg.SweepInterval = *partial.SweepInterval
	}
	if partial.IdleLogInterval != nil {
		cfg.IdleLogInterval = *partial.IdleLogInterval
	}
}

// mergePartialPrompts applies non-nil fields from src onto dst.
func mergePartialPrompts(dst *PromptsConfig, src *partialPromptsConfig) {
	if src == nil {
		return
	}
	if src.InboxDir != nil {
		dst.InboxDir = *src.InboxDir
	}
	if src.InProgressDir != nil {
		dst.InProgressDir = *src.InProgressDir
	}
	if src.CompletedDir != nil {
		dst.CompletedDir = *src.CompletedDir
	}
	if src.LogDir != nil {
		dst.LogDir = *src.LogDir
	}
}

// mergePartialSpecs applies non-nil fields from src onto dst.
func mergePartialSpecs(dst *SpecsConfig, src *partialSpecsConfig) {
	if src == nil {
		return
	}
	if src.InboxDir != nil {
		dst.InboxDir = *src.InboxDir
	}
	if src.InProgressDir != nil {
		dst.InProgressDir = *src.InProgressDir
	}
	if src.CompletedDir != nil {
		dst.CompletedDir = *src.CompletedDir
	}
	if src.LogDir != nil {
		dst.LogDir = *src.LogDir
	}
}
