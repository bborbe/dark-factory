// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package processor

import (
	"context"
	"strings"

	"github.com/bborbe/errors"

	log "github.com/bborbe/dark-factory/pkg/log"
	"github.com/bborbe/dark-factory/pkg/prompt"
)

// branchWorkflowExecutor handles WorkflowBranch — in-place branch switching.
type branchWorkflowExecutor struct {
	deps WorkflowDeps
	// state set during Setup
	inPlaceBranch        string
	inPlaceDefaultBranch string
}

// NewBranchWorkflowExecutor creates a WorkflowExecutor for the branch workflow.
func NewBranchWorkflowExecutor(deps WorkflowDeps) WorkflowExecutor {
	return &branchWorkflowExecutor{deps: deps}
}

// Setup syncs with remote, then switches to the feature branch.
// When the prompt frontmatter has no branch field, a branch name is derived
// from baseName using the same convention as the clone and worktree executors.
func (e *branchWorkflowExecutor) Setup(
	ctx context.Context,
	baseName prompt.BaseName,
	pf *prompt.PromptFile,
) error {
	if err := syncWithRemoteViaDeps(ctx, e.deps); err != nil {
		return errors.Wrap(ctx, err, "sync with remote")
	}
	branch := pf.Branch()
	if branch == "" {
		branch = "dark-factory/" + string(baseName)
		// Persist the generated branch into the in-memory PromptFile so the
		// caller's subsequent pf.Save() writes it to disk for resume support.
		pf.SetBranchIfEmpty(branch)
	}
	return e.setupInPlaceBranch(ctx, branch)
}

// setupInPlaceBranch switches to the given branch in-place.
func (e *branchWorkflowExecutor) setupInPlaceBranch(ctx context.Context, branch string) error {
	// The generator's own spec-status write (approved → prompted) and the
	// sweeper's (prompted → verifying) dirty the tree before this gate runs.
	// They are dark-factory bookkeeping, not user work: commit them so the
	// write lands in the branch history, rather than filtering specs/ out of
	// the cleanliness check.
	//
	// When HEAD already is the target branch, commit the write so it lands in
	// that branch's history. When switching onto a different branch, stash the
	// write instead: committing it onto the current branch would strand it there
	// and the subsequent switch would restore the branch's committed copy,
	// silently reverting the transition. The stash is popped and committed on the
	// target branch after the switch.
	current, err := e.deps.Brancher.CurrentBranch(ctx)
	if err != nil {
		return errors.Wrap(ctx, err, "get current branch")
	}

	// Fetch once, up front: both the same-branch fast-forward below and the branch
	// switch later need the current remote tip.
	branchExistsAtOrigin := e.deps.Brancher.FetchAndVerifyBranch(ctx, branch) == nil
	onTargetBranch := current == branch

	// Already on the target branch: bring it up to date BEFORE committing our own
	// bookkeeping. That commit would otherwise land on a stale base, diverge the
	// branch from origin, and make the final push non-fast-forward. The
	// bookkeeping is stashed across the fast-forward so the merge never runs on a
	// dirty tree.
	if onTargetBranch {
		if err := e.syncCurrentBranchBeforeCommit(ctx, branch, branchExistsAtOrigin); err != nil {
			return err
		}
	}

	stashedSpecBookkeeping, err := e.persistSpecBookkeepingBeforeSwitch(ctx, current, branch)
	if err != nil {
		return err
	}
	reachedPop := false
	defer func() {
		// If we bail out between the stash and the pop (a dirty tree, a failed
		// switch), restore the stashed write so it is not silently lost: the tree
		// goes back to dirty and the next run re-attempts, exactly as it did before
		// this fix. Without this the stash would be stranded and the transition lost.
		if stashedSpecBookkeeping && !reachedPop {
			_ = e.deps.Brancher.StashPop(ctx)
		}
	}()

	dirtyPaths, err := e.deps.Brancher.IsCleanIgnoring(ctx, e.deps.IgnorePathPrefixes)
	if err != nil {
		return errors.Wrap(ctx, err, "check working tree")
	}
	if len(dirtyPaths) > 0 {
		return errors.Errorf(
			ctx,
			"working tree is not clean; cannot switch to branch %q; uncommitted changes: %s",
			branch,
			strings.Join(dirtyPaths, ", "),
		)
	}

	// Discard any uncommitted changes in dark-factory's own bookkeeping
	// directories before switching branches. These paths are "clean enough"
	// per IsCleanIgnoring (spec 066), but git checkout still refuses to switch
	// if the target branch has divergent content for those exact files.
	// The in-memory PromptFile already holds the runtime state; pf.Save after
	// Setup writes it onto the feature branch where it belongs.
	if err := e.deps.Brancher.DiscardUncommittedInPaths(ctx, e.deps.IgnorePathPrefixes); err != nil {
		return errors.Wrap(ctx, err, "discard bookkeeping dirt before branch switch")
	}

	defaultBranch, err := e.deps.Brancher.DefaultBranch(ctx)
	if err != nil {
		return errors.Wrap(ctx, err, "get default branch")
	}
	e.inPlaceDefaultBranch = defaultBranch
	e.inPlaceBranch = branch

	if err := e.checkoutTargetBranch(ctx, branch, branchExistsAtOrigin, onTargetBranch); err != nil {
		return err
	}
	if stashedSpecBookkeeping {
		reachedPop = true
		if err := e.restoreAndCommitSpecBookkeeping(ctx); err != nil {
			return err
		}
	}
	log.From(ctx).Info("switched to branch for in-place execution", "branch", branch)
	return nil
}

// syncCurrentBranchBeforeCommit brings the checked-out branch up to
// origin/<branch> when it exists at origin, stashing the spec bookkeeping across
// the fast-forward so the merge never runs on a dirty tree. It runs before the
// bookkeeping commit so that commit cannot land on a stale base and diverge the
// branch from the remote tip.
func (e *branchWorkflowExecutor) syncCurrentBranchBeforeCommit(
	ctx context.Context,
	branch string,
	branchExistsAtOrigin bool,
) error {
	if !branchExistsAtOrigin {
		return nil
	}
	stashed, err := e.deps.Brancher.StashInPaths(ctx, e.deps.SpecBookkeepingPrefixes)
	if err != nil {
		return errors.Wrap(ctx, err, "stash spec bookkeeping before fast-forward")
	}
	if err := e.deps.Brancher.FastForwardToOrigin(ctx, branch); err != nil {
		if stashed {
			if popErr := e.deps.Brancher.StashPop(ctx); popErr != nil {
				log.From(ctx).Warn(
					"restore spec bookkeeping after failed fast-forward failed",
					"error", popErr,
				)
			}
		}
		return errors.Wrap(ctx, err, "fast-forward current branch to origin")
	}
	if stashed {
		if err := e.deps.Brancher.StashPop(ctx); err != nil {
			return errors.Wrap(ctx, err, "restore spec bookkeeping after fast-forward")
		}
	}
	return nil
}

// checkoutTargetBranch creates the branch when origin does not have it, otherwise
// switches to it and — when the switch moved off another branch — brings the
// local branch up to the remote tip so a stale branch cannot diverge the push.
// The fast-forward error path restores the default branch, so a failed run does
// not leave HEAD on the feature branch and turn the next run into the same
// failure.
func (e *branchWorkflowExecutor) checkoutTargetBranch(
	ctx context.Context,
	branch string,
	branchExistsAtOrigin bool,
	onTargetBranch bool,
) error {
	if !branchExistsAtOrigin {
		if err := e.deps.Brancher.CreateAndSwitch(ctx, branch); err != nil {
			return errors.Wrap(ctx, err, "create and switch to branch")
		}
		return nil
	}
	if err := e.deps.Brancher.Switch(ctx, branch); err != nil {
		return errors.Wrap(ctx, err, "switch to existing branch")
	}
	if onTargetBranch {
		// Already on it, and fast-forwarded before the bookkeeping commit.
		return nil
	}
	if err := e.deps.Brancher.FastForwardToOrigin(ctx, branch); err != nil {
		e.restoreDefaultBranch(ctx)
		return errors.Wrap(ctx, err, "fast-forward local branch to origin")
	}
	return nil
}

// persistSpecBookkeepingBeforeSwitch commits the spec-status write when HEAD is
// already the target branch, or stashes it for the cross-branch case so the
// cleanliness check passes. It returns whether a stash was created.
func (e *branchWorkflowExecutor) persistSpecBookkeepingBeforeSwitch(
	ctx context.Context,
	current, branch string,
) (bool, error) {
	if current == branch {
		if err := e.deps.Brancher.CommitUncommittedInPaths(
			ctx,
			e.deps.SpecBookkeepingPrefixes,
			"chore: persist spec status transition",
		); err != nil {
			return false, errors.Wrap(ctx, err, "commit spec bookkeeping before branch switch")
		}
		return false, nil
	}
	stashed, err := e.deps.Brancher.StashInPaths(ctx, e.deps.SpecBookkeepingPrefixes)
	if err != nil {
		return false, errors.Wrap(ctx, err, "stash spec bookkeeping before branch switch")
	}
	return stashed, nil
}

// restoreAndCommitSpecBookkeeping pops the stash created before the switch onto
// the target branch and commits it there, so the write lands in the target
// branch's history rather than being stranded on the default branch.
func (e *branchWorkflowExecutor) restoreAndCommitSpecBookkeeping(ctx context.Context) error {
	if err := e.deps.Brancher.StashPop(ctx); err != nil {
		return errors.Wrap(ctx, err, "restore spec bookkeeping after branch switch")
	}
	if err := e.deps.Brancher.CommitUncommittedInPaths(
		ctx,
		e.deps.SpecBookkeepingPrefixes,
		"chore: persist spec status transition",
	); err != nil {
		return errors.Wrap(ctx, err, "commit spec bookkeeping on target branch")
	}
	return nil
}

// CleanupOnError is a no-op for the branch workflow — no isolated directory to remove.
func (e *branchWorkflowExecutor) CleanupOnError(_ context.Context) {}

// Complete moves prompt to completed, creates a combined commit on the feature branch,
// restores the default branch, and handles PR/merge.
func (e *branchWorkflowExecutor) Complete(
	gitCtx, ctx context.Context,
	pf *prompt.PromptFile,
	title, promptPath, completedPath string,
) error {
	featureBranch := e.inPlaceBranch

	// Move prompt to completed/ before the work commit (sets status: completed, physically moves the file).
	if err := e.deps.PromptManager.MoveToCompleted(ctx, promptPath); err != nil {
		e.restoreDefaultBranch(ctx)
		return errors.Wrap(ctx, err, "move to completed")
	}
	log.From(ctx).Info("moved to completed")

	// Create a combined commit (work changes + prompt move) on the feature branch.
	// Roll back the move BEFORE restoring the default branch if the commit fails.
	if err := handleDirectWorkflow(gitCtx, ctx, e.deps, title, featureBranch); err != nil {
		if rollbackErr := e.deps.PromptManager.RollbackMoveToCompleted(ctx, completedPath, e.deps.FileMover); rollbackErr != nil {
			log.From(ctx).Error("rollback after commit failure failed", "error", rollbackErr)
		}
		e.restoreDefaultBranch(ctx)
		return errors.Wrap(ctx, err, "handle direct workflow on feature branch (rolled back move)")
	}

	// Auto-complete specs (best-effort, non-blocking).
	// Must run AFTER the successful commit so allLinkedPromptsCompleted can see this
	// prompt in the completed dir.
	for _, specID := range pf.Specs() {
		if _, err := e.deps.AutoCompleter.CheckAndComplete(ctx, specID); err != nil {
			log.From(ctx).Warn("spec auto-complete failed", "spec", specID, "error", err)
		}
	}

	// Check for remaining queued prompts on the feature branch while the worktree
	// is still on it: after restoreDefaultBranch the worktree is on the default
	// branch, where prompts approved on the feature branch are invisible.
	hasQueuedOnBranch := false
	if featureBranch != "" {
		hasMore, err := e.deps.PromptManager.HasQueuedPromptsOnBranch(
			ctx, featureBranch, completedPath,
		)
		if err != nil {
			log.From(ctx).Warn(
				"failed to check queued prompts on branch",
				"branch", featureBranch,
				"error", err,
			)
		} else {
			hasQueuedOnBranch = hasMore
		}
	}

	e.restoreDefaultBranch(ctx)

	if featureBranch == "" {
		return nil
	}

	// The restore leaves the worktree on the default branch; when the feature
	// branch still has queued prompts, switch back so the processor's queue scan
	// sees them and the next prompt executes instead of the daemon idling.
	if hasQueuedOnBranch {
		if err := e.deps.Brancher.Switch(ctx, featureBranch); err != nil {
			log.From(ctx).Warn(
				"failed to switch back to branch with queued prompts",
				"branch", featureBranch,
				"error", err,
			)
		} else {
			log.From(ctx).Info(
				"switched back to branch with queued prompts",
				"branch", featureBranch,
			)
		}
	}

	if e.deps.PR {
		return e.handleBranchPRCompletion(gitCtx, ctx, pf, featureBranch, title, completedPath)
	}
	return e.handleBranchCompletion(gitCtx, ctx, promptPath, title, featureBranch)
}

// ReconstructState always returns true for the branch workflow (no isolated directory).
func (e *branchWorkflowExecutor) ReconstructState(
	ctx context.Context,
	_ prompt.BaseName,
	pf *prompt.PromptFile,
) (bool, error) {
	// Restore in-place branch state from frontmatter if branch was set.
	branch := pf.Branch()
	if branch != "" {
		e.inPlaceBranch = branch
		defaultBranch, err := e.deps.Brancher.DefaultBranch(ctx)
		if err != nil {
			return false, errors.Wrap(ctx, err, "get default branch for resume")
		}
		e.inPlaceDefaultBranch = defaultBranch
	}
	return true, nil
}

// restoreDefaultBranch switches back to the default branch after in-place execution.
func (e *branchWorkflowExecutor) restoreDefaultBranch(ctx context.Context) {
	if e.inPlaceDefaultBranch == "" {
		return
	}
	if err := e.deps.Brancher.Switch(ctx, e.inPlaceDefaultBranch); err != nil {
		log.From(ctx).Warn(
			"failed to restore default branch",
			"branch", e.inPlaceDefaultBranch,
			"error", err,
		)
	} else {
		log.From(ctx).Info("restored default branch", "branch", e.inPlaceDefaultBranch)
	}
}

// handleBranchCompletion checks if this was the last prompt on a feature branch.
// If so, merges the branch to default and triggers a release.
func (e *branchWorkflowExecutor) handleBranchCompletion(
	gitCtx context.Context,
	ctx context.Context,
	promptPath string,
	title string,
	featureBranch string,
) error {
	hasMore, err := e.deps.PromptManager.HasQueuedPromptsOnBranch(ctx, featureBranch, promptPath)
	if err != nil {
		log.From(ctx).Warn(
			"failed to check remaining prompts on branch",
			"branch", featureBranch,
			"error", err,
		)
		return nil // non-fatal: skip merge, let next run re-check
	}
	if hasMore {
		log.From(ctx).
			Info("more prompts queued on branch — skipping merge", "branch", featureBranch)
		return nil
	}
	log.From(ctx).
		Info("last prompt on branch — merging to default and releasing", "branch", featureBranch)
	if err := e.deps.Brancher.MergeToDefault(gitCtx, featureBranch); err != nil {
		return errors.Wrap(ctx, err, "merge feature branch to default")
	}
	if err := handleDirectWorkflow(gitCtx, ctx, e.deps, title, ""); err != nil {
		return errors.Wrap(ctx, err, "release after branch merge")
	}
	return nil
}

// handleBranchPRCompletion pushes the feature branch and creates a PR after an in-place commit.
func (e *branchWorkflowExecutor) handleBranchPRCompletion(
	gitCtx context.Context,
	ctx context.Context,
	pf *prompt.PromptFile,
	featureBranch string,
	title string,
	completedPath string,
) error {
	if err := e.deps.Brancher.Push(gitCtx, featureBranch); err != nil {
		return errors.Wrap(ctx, err, "push feature branch")
	}
	prURL, err := findOrCreatePR(gitCtx, ctx, e.deps, featureBranch, title, pf)
	if err != nil {
		return errors.Wrap(ctx, err, "find or create PR")
	}
	if e.deps.AutoMerge {
		hasMore, err := e.deps.PromptManager.HasQueuedPromptsOnBranch(
			ctx,
			featureBranch,
			completedPath,
		)
		if err != nil {
			log.From(ctx).Warn(
				"failed to check remaining prompts on branch",
				"branch", featureBranch,
				"error", err,
			)
		}
		if hasMore {
			log.From(ctx).Info(
				"more prompts queued on branch — deferring auto-merge",
				"branch", featureBranch,
			)
			savePRURLToFrontmatter(gitCtx, e.deps, completedPath, prURL)
			return nil
		}
		if err := e.deps.PRMerger.WaitAndMerge(gitCtx, prURL); err != nil {
			return errors.Wrap(ctx, err, "wait and merge PR")
		}
		return PostMergeActions(gitCtx, ctx, e.deps, title)
	}
	savePRURLToFrontmatter(gitCtx, e.deps, completedPath, prURL)
	return nil
}
