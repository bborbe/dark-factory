// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package runner

import (
	"context"
	"log/slog"

	"github.com/bborbe/errors"
	libtime "github.com/bborbe/time"

	"github.com/bborbe/dark-factory/pkg/executor"
	"github.com/bborbe/dark-factory/pkg/generator"
	"github.com/bborbe/dark-factory/pkg/lock"
	"github.com/bborbe/dark-factory/pkg/processor"
	"github.com/bborbe/dark-factory/pkg/slugmigrator"
)

// OneShotRunner processes all queued prompts and exits cleanly.
type OneShotRunner interface {
	Run(ctx context.Context) error
}

// NewOneShotRunner creates a new OneShotRunner.
// startupLogger is an optional func called after lock acquisition to emit the effective-config log line.
// Pass nil to skip the startup log.
func NewOneShotRunner(
	inboxDir string,
	inProgressDir string,
	completedDir string,
	logDir string,
	specsInboxDir string,
	specsInProgressDir string,
	specsCompletedDir string,
	specsLogDir string,
	promptManager PromptManager,
	locker lock.Locker,
	proc processor.Processor,
	specGen generator.SpecGenerator,
	currentDateTimeGetter libtime.CurrentDateTimeGetter,
	executionChecker executor.ExecutionChecker,
	autoApprove bool,
	slugMigrator slugmigrator.Migrator,
	hideGit bool,
	startupLogger func(),
) OneShotRunner {
	return &oneShotRunner{
		inboxDir:              inboxDir,
		inProgressDir:         inProgressDir,
		completedDir:          completedDir,
		logDir:                logDir,
		specsInboxDir:         specsInboxDir,
		specsInProgressDir:    specsInProgressDir,
		specsCompletedDir:     specsCompletedDir,
		specsLogDir:           specsLogDir,
		promptManager:         promptManager,
		locker:                locker,
		processor:             proc,
		specGenerator:         specGen,
		currentDateTimeGetter: currentDateTimeGetter,
		executionChecker:      executionChecker,
		autoApprove:           autoApprove,
		slugMigrator:          slugMigrator,
		hideGit:               hideGit,
		startupLogger:         startupLogger,
	}
}

// oneShotRunner processes all queued prompts and exits.
type oneShotRunner struct {
	inboxDir              string
	inProgressDir         string
	completedDir          string
	logDir                string
	specsInboxDir         string
	specsInProgressDir    string
	specsCompletedDir     string
	specsLogDir           string
	promptManager         PromptManager
	locker                lock.Locker
	processor             processor.Processor
	specGenerator         generator.SpecGenerator
	currentDateTimeGetter libtime.CurrentDateTimeGetter
	executionChecker      executor.ExecutionChecker
	autoApprove           bool
	slugMigrator          slugmigrator.Migrator
	hideGit               bool
	startupLogger         func()
}

// Run acquires the lock, runs startup steps, then delegates to processor.Process.
// The onIdle callback injected into the processor drives exit for one-shot mode.
func (r *oneShotRunner) Run(ctx context.Context) error {
	// Acquire instance lock
	if err := r.locker.Acquire(ctx); err != nil {
		return errors.Wrap(ctx, err, "acquire lock")
	}
	defer func() {
		if err := r.locker.Release(context.WithoutCancel(ctx)); err != nil {
			slog.Info("failed to release lock", "error", err)
		}
	}()

	slog.Info("acquired lock", "file", ".dark-factory.lock")

	// Git safety checks — skip when hideGit is enabled (container won't use git).
	// 1. Refuse to start from a worktree or submodule CWD — the .git pointer
	//    points to the parent repo's worktrees/ directory, which is not mounted.
	// 2. Abort if .git/index.lock exists — all git operations will fail.
	if err := CheckGitSafety(ctx, r.hideGit); err != nil {
		return errors.Wrap(ctx, err, "git safety check failed")
	}

	if r.startupLogger != nil {
		r.startupLogger()
	}

	// Run the five shared startup steps (migrateQueueDir, createDirectories,
	// resumeOrResetExecuting, normalizeFilenames, migrateSpecSlugs).
	if err := startupSequence(ctx, r.startupDeps()); err != nil {
		return errors.Wrap(ctx, err, "startup sequence")
	}

	// Loop: generate from approved specs, then drain queue; repeat until idle.
	// The processor returns nil on ctx.Done (the daemon relies on that for a clean
	// exit). A one-shot run cancelled by a signal is not a successful run: report
	// the cancellation so main exits non-zero. Idle exit cancels only the
	// processor's derived context, so the parent ctx stays live on a normal finish.
	if err := r.drainLoop(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return errors.Wrap(ctx, err, "one-shot run cancelled")
	}
	return nil
}

// drainLoop delegates to the processor's event loop. The onIdle callback (injected via factory)
// drives exit: daemon mode logs on idle ticks; one-shot mode cancels the context to exit.
func (r *oneShotRunner) drainLoop(ctx context.Context) error {
	return r.processor.Process(ctx)
}

// startupDeps builds a StartupDeps from this runner's fields.
func (r *oneShotRunner) startupDeps() StartupDeps {
	return StartupDeps{
		InboxDir:              r.inboxDir,
		InProgressDir:         r.inProgressDir,
		CompletedDir:          r.completedDir,
		LogDir:                r.logDir,
		SpecsInboxDir:         r.specsInboxDir,
		SpecsInProgressDir:    r.specsInProgressDir,
		SpecsCompletedDir:     r.specsCompletedDir,
		SpecsLogDir:           r.specsLogDir,
		PromptManager:         r.promptManager,
		ExecutionChecker:      r.executionChecker,
		Notifier:              nil, // oneshot has no notifier field
		ProjectName:           "",  // oneshot has no projectName field
		SlugMigrator:          r.slugMigrator,
		CurrentDateTimeGetter: r.currentDateTimeGetter,
	}
}
