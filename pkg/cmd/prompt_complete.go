// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/bborbe/errors"

	"github.com/bborbe/dark-factory/pkg/git"
	"github.com/bborbe/dark-factory/pkg/prompt"
)

//counterfeiter:generate -o ../../mocks/prompt-complete-command.go --fake-name PromptCompleteCommand . PromptCompleteCommand

// PromptCompleteCommand executes the prompt complete subcommand.
type PromptCompleteCommand interface {
	Run(ctx context.Context, args []string) error
}

// promptCompleteCommand implements PromptCompleteCommand.
type promptCompleteCommand struct {
	queueDir      string
	completedDir  string
	promptManager PromptManager
	releaser      git.Releaser
	pr            bool
	brancher      git.Brancher
	prCreator     git.PRCreator
	autoRelease   bool
	forceRelease  bool
}

// NewPromptCompleteCommand creates a new PromptCompleteCommand.
func NewPromptCompleteCommand(
	queueDir string,
	completedDir string,
	promptManager PromptManager,
	releaser git.Releaser,
	pr bool,
	brancher git.Brancher,
	prCreator git.PRCreator,
	autoRelease bool,
	forceRelease bool,
) PromptCompleteCommand {
	return &promptCompleteCommand{
		queueDir:      queueDir,
		completedDir:  completedDir,
		promptManager: promptManager,
		releaser:      releaser,
		pr:            pr,
		brancher:      brancher,
		prCreator:     prCreator,
		autoRelease:   autoRelease,
		forceRelease:  forceRelease,
	}
}

// Run executes the prompt complete command.
func (c *promptCompleteCommand) Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.Errorf(ctx, "usage: dark-factory prompt complete <file>")
	}

	path, err := FindPromptFile(ctx, c.queueDir, args[0])
	if err != nil {
		return errors.Wrap(ctx, err, "find prompt file")
	}

	pf, err := c.promptManager.Load(ctx, path)
	if err != nil {
		return errors.Wrap(ctx, err, "load prompt")
	}

	switch prompt.PromptStatus(pf.Frontmatter.Status) {
	case prompt.PendingVerificationPromptStatus,
		prompt.FailedPromptStatus,
		prompt.InReviewPromptStatus,
		prompt.ExecutingPromptStatus:
		// acceptable states — proceed
	default:
		return errors.Errorf(
			ctx,
			"prompt cannot be completed (current status: %s)",
			pf.Frontmatter.Status,
		)
	}

	title := pf.Title()
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(path), ".md")
	}

	completedPath := filepath.Join(c.completedDir, filepath.Base(path))

	gitCtx := context.WithoutCancel(ctx)

	// Decide the workflow and refuse an untaskable prompt BEFORE mutating anything.
	// The PR path cannot open a PR from a prompt with no task identifier, and that
	// refusal must not leave the prompt moved to completed with its move committed —
	// a half-state with no PR and no way back. Evaluating the release gate first is
	// read-only: it only asks the branch.
	branch, shouldRelease, err := c.evaluateReleaseGate(gitCtx)
	if err != nil {
		return errors.Wrap(ctx, err, "detect current branch")
	}
	if err := c.refuseUntaskablePRPrompt(ctx, pf, shouldRelease); err != nil {
		return err
	}

	if err := c.promptManager.MoveToCompleted(ctx, path); err != nil {
		return errors.Wrap(ctx, err, "move to completed")
	}

	if err := c.releaser.CommitCompletedFile(gitCtx, completedPath); err != nil {
		return errors.Wrap(ctx, err, "commit completed file")
	}

	if !shouldRelease {
		reason := "autoRelease=false"
		if c.autoRelease && !c.forceRelease && branch != "master" {
			reason = fmt.Sprintf("branch is %q, pass --release to force release", branch)
		}
		slog.Info("prompt complete: commit-only", "reason", reason, "branch", branch)
		if err := c.releaser.CommitOnly(gitCtx, title); err != nil {
			return errors.Wrap(ctx, err, "commit")
		}
		fmt.Printf("completed: %s\n", filepath.Base(path))
		return nil
	}

	if !c.pr {
		if err := c.completeDirectWorkflow(gitCtx, ctx, title); err != nil {
			return errors.Wrap(ctx, err, "complete direct workflow")
		}
	} else {
		if err := c.completePRWorkflow(gitCtx, ctx, pf, title, completedPath); err != nil {
			return errors.Wrap(ctx, err, "complete PR workflow")
		}
	}

	fmt.Printf("completed: %s\n", filepath.Base(path))
	return nil
}

// refuseUntaskablePRPrompt refuses, before anything is mutated, a prompt that would
// reach the PR-opening path with no task identifier. The PR body would carry no
// `Task:` line and read unowned, and refusing after the move would leave the prompt
// completed with no PR.
func (c *promptCompleteCommand) refuseUntaskablePRPrompt(
	ctx context.Context,
	pf *prompt.PromptFile,
	shouldRelease bool,
) error {
	if !shouldRelease || !c.pr {
		return nil
	}
	if err := pf.ValidateTaskForPR(ctx); err != nil {
		return errors.Wrap(ctx, err, "refuse to open pull request")
	}
	return nil
}

// evaluateReleaseGate detects the current branch and decides whether to release.
// Returns the current branch name and shouldRelease = (autoRelease && (forceRelease || branch == "master")).
func (c *promptCompleteCommand) evaluateReleaseGate(gitCtx context.Context) (string, bool, error) {
	branch, err := c.brancher.CurrentBranch(gitCtx)
	if err != nil {
		return "", false, err
	}
	shouldRelease := c.autoRelease && (c.forceRelease || branch == "master")
	return branch, shouldRelease, nil
}

// completeDirectWorkflow handles commit/release for the direct workflow.
// The caller (Run) guarantees the release gate is open before this is invoked.
func (c *promptCompleteCommand) completeDirectWorkflow(
	gitCtx, ctx context.Context,
	title string,
) error {
	if !c.releaser.HasChangelog(gitCtx) {
		if err := c.releaser.CommitOnly(gitCtx, title); err != nil {
			return errors.Wrap(ctx, err, "commit")
		}
		slog.Info("committed changes")
		return nil
	}

	bump := git.DetermineBumpFromChangelog(ctx, ".")
	if err := c.releaser.CommitAndRelease(gitCtx, bump); err != nil {
		return errors.Wrap(ctx, err, "commit and release")
	}
	slog.Info("committed and released")
	return nil
}

// completePRWorkflow handles commit/push/PR for PR or worktree workflow.
// It refuses before committing or pushing when the prompt carries no task
// identifier: a PR opened without one reads unowned until a human edits its body.
func (c *promptCompleteCommand) completePRWorkflow(
	gitCtx context.Context,
	ctx context.Context,
	pf *prompt.PromptFile,
	title string,
	completedPath string,
) error {
	if err := pf.ValidateTaskForPR(ctx); err != nil {
		return errors.Wrap(ctx, err, "refuse to open pull request")
	}

	branch := pf.Branch()
	if branch == "" {
		branch = "dark-factory/" + strings.TrimSuffix(filepath.Base(completedPath), ".md")
	}

	if err := c.releaser.CommitOnly(gitCtx, title); err != nil {
		return errors.Wrap(ctx, err, "commit changes")
	}

	if err := c.brancher.Push(gitCtx, branch); err != nil {
		return errors.Wrap(ctx, err, "push branch")
	}

	prURL, err := c.prCreator.Create(gitCtx, title, pf.PRBody(), branch)
	if err != nil {
		return errors.Wrap(ctx, err, "create pull request")
	}
	slog.Info("created PR", "url", prURL)
	return nil
}
