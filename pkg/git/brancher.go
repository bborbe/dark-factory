// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package git

import (
	"context"
	"log/slog"
	"strconv"
	"strings"

	"github.com/bborbe/errors"

	"github.com/bborbe/dark-factory/pkg/subproc"
)

//counterfeiter:generate -o ../../mocks/brancher.go --fake-name Brancher . Brancher

// Brancher handles git branch operations.
type Brancher interface {
	CreateAndSwitch(ctx context.Context, name string) error
	Push(ctx context.Context, name string) error
	Switch(ctx context.Context, name string) error
	CurrentBranch(ctx context.Context) (string, error)
	Fetch(ctx context.Context) error
	FetchAndVerifyBranch(ctx context.Context, branch string) error
	DefaultBranch(ctx context.Context) (string, error)
	Pull(ctx context.Context) error
	MergeOriginDefault(ctx context.Context) error
	IsClean(ctx context.Context) (bool, error)
	// IsCleanIgnoring returns the dirty paths that are NOT covered by any of
	// the given ignorePrefixes. An empty slice means the tree is effectively
	// clean for the caller's purposes. The prefix comparison is
	// strings.HasPrefix(path, prefix) on the path as reported by
	// git status --porcelain (relative, no leading slash).
	// A non-nil error means the git command itself failed.
	IsCleanIgnoring(ctx context.Context, ignorePrefixes []string) ([]string, error)
	// DiscardUncommittedInPaths restores each path prefix to its HEAD state using
	// git checkout HEAD -- <prefix>. Prefixes not covered by any uncommitted change
	// are silently skipped. An empty prefixes slice is a no-op.
	DiscardUncommittedInPaths(ctx context.Context, prefixes []string) error
	// CommitUncommittedInPaths commits any uncommitted changes confined to the
	// given path prefixes, leaving the working tree clean for those prefixes.
	// Prefixes with no uncommitted change are silently skipped. An empty
	// prefixes slice is a no-op.
	CommitUncommittedInPaths(ctx context.Context, prefixes []string, message string) error
	// StashInPaths stashes any uncommitted changes confined to the given path
	// prefixes so the working tree is clean for those prefixes, returning whether
	// a stash was created. Prefixes with no uncommitted change are skipped; if
	// none has a change, no stash is created and false is returned. The stash is
	// applied later by StashPop, typically after a branch switch.
	StashInPaths(ctx context.Context, prefixes []string) (bool, error)
	// StashPop applies the stash created by StashInPaths to the working tree. It
	// is a no-op when that stash does not exist, so it never consumes an
	// unrelated stash. A pop that conflicts with the checked-out branch is
	// resolved in favour of the branch and the stash is dropped — bookkeeping
	// must never fail the caller — while a pop failure leaving no unmerged paths
	// still returns an error.
	StashPop(ctx context.Context) error
	MergeToDefault(ctx context.Context, branch string) error
	CommitsAhead(ctx context.Context, branch string) (int, error)
	// FetchBranch fetches the named branch from origin as a local branch
	// (git fetch origin <branch>:<branch>).
	FetchBranch(ctx context.Context, branch string) error
	// FastForwardToOrigin advances the checked-out branch to origin/<branch>
	// when it is strictly behind. A branch that is ahead is a no-op; one that has
	// diverged (both sides advanced) returns an error rather than rewriting
	// history, so the caller cannot commit on top of a history the remote rejects.
	FastForwardToOrigin(ctx context.Context, branch string) error
}

// BrancherOption is a functional option for configuring a brancher.
type BrancherOption func(*brancher)

// WithDefaultBranch sets a configured default branch on the brancher.
func WithDefaultBranch(branch string) BrancherOption {
	return func(b *brancher) {
		if branch != "" {
			b.configuredDefaultBranch = branch
		}
	}
}

// withBrancherRunner is an unexported option for injecting a runner (tests).
func withBrancherRunner(r subproc.Runner) BrancherOption {
	return func(b *brancher) {
		b.runner = r
	}
}

// brancher implements Brancher.
type brancher struct {
	configuredDefaultBranch string
	runner                  subproc.Runner
}

// NewBrancher creates a new Brancher.
func NewBrancher(opts ...BrancherOption) Brancher {
	b := &brancher{runner: subproc.NewRunner()}
	for _, opt := range opts {
		opt(b)
	}
	return b
}

// CreateAndSwitch creates a new branch and switches to it.
func (b *brancher) CreateAndSwitch(ctx context.Context, name string) error {
	if err := ValidateBranchName(ctx, name); err != nil {
		return errors.Wrap(ctx, err, "validate branch name")
	}
	slog.Debug("creating and switching to branch", "branch", name)
	out, err := b.runner.RunWithWarnAndTimeout(
		ctx,
		"git checkout -b",
		"git",
		"checkout",
		"-b",
		name,
	)
	if err != nil {
		return errors.Wrapf(
			ctx,
			err,
			"create and switch to branch: %s",
			stderrFromErr(err),
		)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		slog.Debug("git output", "op", "create-and-switch", "output", s)
	}
	return nil
}

// Push pushes a branch to the remote repository.
func (b *brancher) Push(ctx context.Context, name string) error {
	if err := ValidateBranchName(ctx, name); err != nil {
		return errors.Wrap(ctx, err, "validate branch name")
	}
	slog.Debug("pushing branch to remote", "branch", name)
	out, err := b.runner.RunWithWarnAndTimeout(
		ctx,
		"git push -u origin",
		"git",
		"push",
		"-u",
		"origin",
		name,
	)
	if err != nil {
		return errors.Wrapf(
			ctx,
			err,
			"push branch to remote: %s",
			stderrFromErr(err),
		)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		slog.Debug("git output", "op", "push-branch", "output", s)
	}
	return nil
}

// Switch switches to an existing branch.
func (b *brancher) Switch(ctx context.Context, name string) error {
	if err := ValidateBranchName(ctx, name); err != nil {
		return errors.Wrap(ctx, err, "validate branch name")
	}
	slog.Debug("switching to branch", "branch", name)
	out, err := b.runner.RunWithWarnAndTimeout(ctx, "git checkout", "git", "checkout", name)
	if err != nil {
		return errors.Wrapf(ctx, err, "switch to branch: %s", stderrFromErr(err))
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		slog.Debug("git output", "op", "switch-branch", "output", s)
	}
	return nil
}

// CurrentBranch returns the name of the current branch.
func (b *brancher) CurrentBranch(ctx context.Context) (string, error) {
	output, err := b.runner.RunWithWarnAndTimeout(
		ctx,
		"git rev-parse --abbrev-ref HEAD",
		"git",
		"rev-parse",
		"--abbrev-ref",
		"HEAD",
	)
	if err != nil {
		return "", errors.Wrapf(
			ctx,
			err,
			"get current branch: %s",
			stderrFromErr(err),
		)
	}
	branch := strings.TrimSpace(string(output))
	slog.Debug("current branch", "branch", branch)
	return branch, nil
}

// Fetch fetches updates from the remote repository.
func (b *brancher) Fetch(ctx context.Context) error {
	slog.Debug("fetching from origin")
	out, err := b.runner.RunWithWarnAndTimeout(ctx, "git fetch origin", "git", "fetch", "origin")
	if err != nil {
		return errors.Wrapf(ctx, err, "fetch from origin: %s", stderrFromErr(err))
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		slog.Debug("git output", "op", "fetch", "output", s)
	}
	return nil
}

// FetchAndVerifyBranch fetches from origin and verifies the branch exists remotely.
func (b *brancher) FetchAndVerifyBranch(ctx context.Context, branch string) error {
	if err := ValidateBranchName(ctx, branch); err != nil {
		return errors.Wrap(ctx, err, "validate branch name")
	}
	slog.Debug("fetching from origin and verifying branch", "branch", branch)
	out, err := b.runner.RunWithWarnAndTimeout(ctx, "git fetch origin", "git", "fetch", "origin")
	if err != nil {
		return errors.Wrapf(ctx, err, "fetch from origin: %s", stderrFromErr(err))
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		slog.Debug("git output", "op", "fetch-and-verify-branch", "output", s)
	}

	_, err = b.runner.RunWithWarnAndTimeout(
		ctx,
		"git rev-parse --verify",
		"git",
		"rev-parse",
		"--verify",
		"origin/"+branch,
	)
	if err != nil {
		return errors.Errorf(ctx, "branch not found at origin: %s", branch)
	}
	return nil
}

// FastForwardToOrigin advances the checked-out branch to origin/<branch> when it
// is strictly behind. `git fetch` updates the remote-tracking ref but not the
// local branch, so without this a run on a stale local branch commits on top of
// an ancestor of the remote tip and its push is rejected as non-fast-forward.
// A diverged branch is an error: history is never rewritten here.
func (b *brancher) FastForwardToOrigin(ctx context.Context, branch string) error {
	if err := ValidateBranchName(ctx, branch); err != nil {
		return errors.Wrap(ctx, err, "validate branch name")
	}
	slog.Debug("fast-forwarding branch to origin", "branch", branch)
	out, err := b.runner.RunWithWarnAndTimeout(
		ctx,
		"git merge --ff-only origin/"+branch,
		"git", "merge", "--ff-only", "origin/"+branch,
	)
	if err != nil {
		return errors.Wrapf(
			ctx, err, "fast-forward to origin/%s: %s", branch, stderrFromErr(err),
		)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		slog.Debug("git output", "op", "fast-forward-branch", "output", s)
	}
	return nil
}

// DefaultBranch returns the repository's default branch name.
func (b *brancher) DefaultBranch(ctx context.Context) (string, error) {
	if b.configuredDefaultBranch != "" {
		slog.Debug("default branch from config", "branch", b.configuredDefaultBranch)
		return b.configuredDefaultBranch, nil
	}
	output, err := b.runner.RunWithWarnAndTimeout(
		ctx,
		"gh repo view --json defaultBranchRef",
		"gh",
		"repo",
		"view",
		"--json",
		"defaultBranchRef",
		"--jq",
		".defaultBranchRef.name",
	)
	if err != nil {
		if branch := b.defaultBranchFromSymbolicRef(ctx); branch != "" {
			return branch, nil
		}
		return "", errors.Wrap(ctx, err, "get default branch")
	}
	branch := strings.TrimSpace(string(output))
	if branch == "" {
		return "", errors.Errorf(ctx, "default branch is empty")
	}
	slog.Debug("default branch", "branch", branch)
	return branch, nil
}

// defaultBranchFromSymbolicRef tries to determine the default branch using
// git symbolic-ref refs/remotes/origin/HEAD.
func (b *brancher) defaultBranchFromSymbolicRef(ctx context.Context) string {
	output, err := b.runner.RunWithWarnAndTimeout(
		ctx,
		"git symbolic-ref",
		"git",
		"symbolic-ref",
		"refs/remotes/origin/HEAD",
	)
	if err != nil {
		return ""
	}
	const prefix = "refs/remotes/origin/"
	ref := strings.TrimSpace(string(output))
	if !strings.HasPrefix(ref, prefix) {
		return ""
	}
	branch := strings.TrimPrefix(ref, prefix)
	if branch == "" {
		return ""
	}
	slog.Debug("default branch from git symbolic-ref", "branch", branch)
	return branch
}

// Pull runs git pull on the current branch.
func (b *brancher) Pull(ctx context.Context) error {
	slog.Debug("pulling current branch")
	out, err := b.runner.RunWithWarnAndTimeout(ctx, "git pull", "git", "pull")
	if err != nil {
		return errors.Wrapf(ctx, err, "pull current branch: %s", stderrFromErr(err))
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		slog.Debug("git output", "op", "pull", "output", s)
	}
	return nil
}

// IsClean returns true if the working tree has no uncommitted changes.
func (b *brancher) IsClean(ctx context.Context) (bool, error) {
	output, err := b.runner.RunWithWarnAndTimeout(
		ctx,
		"git status --porcelain",
		"git",
		"status",
		"--porcelain",
	)
	if err != nil {
		return false, errors.Wrapf(
			ctx,
			err,
			"check working tree status: %s",
			stderrFromErr(err),
		)
	}
	return strings.TrimSpace(string(output)) == "", nil
}

// IsCleanIgnoring returns dirty paths not covered by any ignorePrefixes.
func (b *brancher) IsCleanIgnoring(ctx context.Context, ignorePrefixes []string) ([]string, error) {
	output, err := b.runner.RunWithWarnAndTimeout(
		ctx,
		"git status --porcelain -z",
		"git",
		"status",
		"--porcelain",
		"-z",
	)
	if err != nil {
		return nil, errors.Wrapf(
			ctx,
			err,
			"check working tree status: %s",
			stderrFromErr(err),
		)
	}
	var dirty []string
	// -z output: each entry is "XY <path>\0". Renamed entries (status R or C)
	// append a second NUL-separated record holding the old path; we ignore the
	// old-path follow-up records by only examining entries with a status prefix.
	skipNext := false
	for _, entry := range strings.Split(strings.TrimRight(string(output), "\x00"), "\x00") {
		if skipNext {
			skipNext = false
			continue
		}
		if len(entry) < 4 {
			continue
		}
		statusXY := entry[:2]
		path := entry[3:]
		if statusXY[0] == 'R' || statusXY[0] == 'C' {
			skipNext = true
		}
		ignored := false
		for _, prefix := range ignorePrefixes {
			if prefix != "" && strings.HasPrefix(path, prefix) {
				ignored = true
				break
			}
		}
		if !ignored {
			dirty = append(dirty, path)
		}
	}
	return dirty, nil
}

// DiscardUncommittedInPaths restores each path prefix to HEAD state.
func (b *brancher) DiscardUncommittedInPaths(ctx context.Context, prefixes []string) error {
	for _, prefix := range prefixes {
		if prefix == "" {
			continue
		}
		// Force English locale so the "did not match any file" probe below is locale-stable.
		_, err := b.runner.RunWithWarnAndTimeoutEnv(
			ctx,
			"git checkout HEAD --",
			"",
			[]string{"LC_ALL=C", "LANG=C"},
			"git", "checkout", "HEAD", "--", prefix,
		)
		if err != nil {
			msg := stderrFromErr(err)
			if strings.Contains(msg, "did not match any file") {
				slog.Debug("DiscardUncommittedInPaths: prefix matched no tracked files, skipping",
					"prefix", prefix)
				continue
			}
			return errors.Wrapf(ctx, err, "discard uncommitted changes in %q: %s", prefix, msg)
		}
		slog.Debug("DiscardUncommittedInPaths: discarded bookkeeping dirt", "prefix", prefix)
	}
	return nil
}

// CommitUncommittedInPaths stages and commits any uncommitted change confined
// to the given path prefixes, so dark-factory's own bookkeeping writes land in
// the branch history instead of tripping the working-tree cleanliness gate.
// Prefixes with no uncommitted change are silently skipped. An empty prefixes
// slice is a no-op.
func (b *brancher) CommitUncommittedInPaths(
	ctx context.Context,
	prefixes []string,
	message string,
) error {
	// Force English locale so the "did not match any file" probe below is locale-stable.
	env := []string{"LC_ALL=C", "LANG=C"}
	for _, prefix := range prefixes {
		if prefix == "" {
			continue
		}
		status, err := b.runner.RunWithWarnAndTimeoutEnv(
			ctx,
			"git status --porcelain --",
			"",
			env,
			"git", "status", "--porcelain", "--", prefix,
		)
		if err != nil {
			return errors.Wrapf(
				ctx, err, "inspect bookkeeping changes in %q: %s", prefix, stderrFromErr(err),
			)
		}
		if strings.TrimSpace(string(status)) == "" {
			continue
		}
		// -u stages modifications and deletions of TRACKED files only. An
		// untracked file under the prefix is someone else's new work, not
		// dark-factory's bookkeeping write, and must not be swept in.
		if _, err := b.runner.RunWithWarnAndTimeoutEnv(
			ctx,
			"git add -u --",
			"",
			env,
			"git", "add", "-u", "--", prefix,
		); err != nil {
			return errors.Wrapf(
				ctx, err, "stage bookkeeping changes in %q: %s", prefix, stderrFromErr(err),
			)
		}
		if _, err := b.runner.RunWithWarnAndTimeoutEnv(
			ctx,
			"git commit --",
			"",
			env,
			"git", "commit", "-m", message, "--", prefix,
		); err != nil {
			return errors.Wrapf(
				ctx, err, "commit bookkeeping changes in %q: %s", prefix, stderrFromErr(err),
			)
		}
		slog.Debug("CommitUncommittedInPaths: committed bookkeeping", "prefix", prefix)
	}
	return nil
}

// specBookkeepingStashMessage marks the stash created by StashInPaths so
// StashPop pops only that stash and never a pre-existing one.
const specBookkeepingStashMessage = "dark-factory: spec bookkeeping for cross-branch switch"

// StashInPaths stashes uncommitted changes confined to the given path prefixes.
// It returns true when a stash was created, so the caller knows whether to call
// StashPop after the switch.
func (b *brancher) StashInPaths(ctx context.Context, prefixes []string) (bool, error) {
	// Force English locale so git's output is locale-stable.
	env := []string{"LC_ALL=C", "LANG=C"}
	var dirty []string
	for _, prefix := range prefixes {
		if prefix == "" {
			continue
		}
		status, err := b.runner.RunWithWarnAndTimeoutEnv(
			ctx,
			"git status --porcelain --",
			"",
			env,
			"git", "status", "--porcelain", "--", prefix,
		)
		if err != nil {
			return false, errors.Wrapf(
				ctx, err, "inspect bookkeeping changes in %q: %s", prefix, stderrFromErr(err),
			)
		}
		// No output at all means the prefix carries no change — including a
		// directory the repo never created. Splitting the empty output yields
		// [""], which is neither "??" nor "!!", so without this guard the
		// prefix would join the stash pathspec and `git stash push` would fail
		// with `pathspec ... did not match any file(s) known to git`.
		if strings.TrimSpace(string(status)) == "" {
			continue
		}
		// Only tracked changes are stashable without -u; an untracked-only prefix
		// (?? / !!) stashes nothing, so treating it as dirty would make the bool lie.
		tracked := false
		for _, line := range strings.Split(strings.TrimSpace(string(status)), "\n") {
			if strings.HasPrefix(line, "??") || strings.HasPrefix(line, "!!") {
				continue
			}
			tracked = true
			break
		}
		if tracked {
			dirty = append(dirty, prefix)
		}
	}
	if len(dirty) == 0 {
		return false, nil
	}
	args := append(
		[]string{"stash", "push", "-m", specBookkeepingStashMessage, "--"},
		dirty...,
	)
	if _, err := b.runner.RunWithWarnAndTimeoutEnv(
		ctx,
		"git stash push --",
		"",
		env,
		"git", args...,
	); err != nil {
		return false, errors.Wrapf(ctx, err, "stash bookkeeping changes: %s", stderrFromErr(err))
	}
	slog.Debug("StashInPaths: stashed bookkeeping dirt", "prefixes", dirty)
	return true, nil
}

// StashPop applies the stash created by StashInPaths. It is a no-op when the
// most recent stash is not that stash, so an unrelated stash is never consumed.
// A conflicted pop is resolved in favour of the checked-out branch (see
// discardConflictedStash); any other pop failure is returned unchanged.
func (b *brancher) StashPop(ctx context.Context) error {
	env := []string{"LC_ALL=C", "LANG=C"}
	list, err := b.runner.RunWithWarnAndTimeoutEnv(
		ctx,
		"git stash list --",
		"",
		env,
		"git", "stash", "list", "--format=%s",
	)
	if err != nil {
		return errors.Wrapf(ctx, err, "list stashes: %s", stderrFromErr(err))
	}
	// `git stash list --format=%s` renders "On <branch>: <message>", so match the
	// message by substring rather than equality.
	subjects := strings.Split(strings.TrimSpace(string(list)), "\n")
	if !strings.Contains(subjects[0], specBookkeepingStashMessage) {
		return nil
	}
	if _, err := b.runner.RunWithWarnAndTimeoutEnv(
		ctx,
		"git stash pop --",
		"",
		env,
		"git", "stash", "pop",
	); err != nil {
		// The stash's diff was taken against the branch we switched *away* from, so
		// popping it onto a branch carrying a different committed version of the
		// same file has no common base and the three-way merge conflicts. That is
		// the cross-branch case: a spec declaring `branch: <X>` whose `specs/`
		// differ from the stashed bookkeeping. Bookkeeping is metadata, and a
		// conflict here must never fail the workflow setup, so keep the checked-out
		// branch's state and drop the stash. Only paths inside the stash can be
		// unmerged, so this cannot touch work outside the bookkeeping prefixes.
		discarded, resolveErr := b.discardConflictedStash(ctx, env)
		if resolveErr != nil {
			return errors.Wrapf(
				ctx,
				resolveErr,
				"restore stashed bookkeeping: %s (conflict resolution failed: %s)",
				stderrFromErr(err),
				stderrFromErr(resolveErr),
			)
		}
		slog.Warn(
			"StashPop: bookkeeping stash conflicted with the checked-out branch; kept the branch state and dropped the stash",
			"paths",
			discarded,
			"error",
			err,
		)
		return nil
	}
	slog.Debug("StashPop: restored stashed bookkeeping")
	return nil
}

// discardConflictedStash resolves a failed `git stash pop` by keeping the
// checked-out branch's state for every unmerged path and dropping the stash. It
// is only reached after a failed pop, and only paths carried by the stash can be
// unmerged. It returns the resolved paths so the caller can log what was
// discarded.
func (b *brancher) discardConflictedStash(
	ctx context.Context,
	env []string,
) ([]string, error) {
	// `git ls-files -u` lists the unmerged index entries directly — mode,
	// object, stage and path, one record per stage — so no porcelain parsing is
	// needed and a staged rename elsewhere in the tree cannot confuse the
	// listing. `git diff --name-status` collapses every unmerged entry to `U`
	// and `git status --porcelain` carries an extra path field for renames.
	out, err := b.runner.RunWithWarnAndTimeoutEnv(
		ctx,
		"git ls-files -u -z",
		"",
		env,
		"git", "ls-files", "-u", "-z",
	)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "list unmerged paths: %s", stderrFromErr(err))
	}
	order, hasOurs, err := parseUnmergedLsFiles(ctx, out)
	if err != nil {
		return nil, errors.Wrap(ctx, err, "parse unmerged paths")
	}
	if len(order) == 0 {
		return nil, errors.New(ctx, "stash pop failed with no unmerged paths to resolve")
	}
	discarded := make([]string, 0, len(order))
	for _, path := range order {
		if err := b.keepBranchState(ctx, env, path, hasOurs[path]); err != nil {
			return nil, err
		}
		discarded = append(discarded, path)
	}
	if _, err := b.runner.RunWithWarnAndTimeoutEnv(
		ctx,
		"git stash drop --",
		"",
		env,
		"git", "stash", "drop",
	); err != nil {
		return nil, errors.Wrapf(ctx, err, "drop conflicted stash: %s", stderrFromErr(err))
	}
	return discarded, nil
}

// parseUnmergedLsFiles parses `git ls-files -u -z` output into the distinct
// unmerged paths in first-seen order, plus whether each has a stage-2 entry
// (the checked-out branch's version).
func parseUnmergedLsFiles(
	ctx context.Context,
	out []byte,
) ([]string, map[string]bool, error) {
	records := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	order := make([]string, 0, len(records))
	hasOurs := make(map[string]bool, len(records))
	for _, record := range records {
		if record == "" {
			continue
		}
		tab := strings.IndexByte(record, '\t')
		if tab < 0 {
			return nil, nil, errors.Errorf(ctx, "unexpected git ls-files record %q", record)
		}
		meta := strings.Fields(record[:tab])
		if len(meta) != 3 {
			return nil, nil, errors.Errorf(ctx, "unexpected git ls-files metadata %q", record[:tab])
		}
		path := record[tab+1:]
		if _, seen := hasOurs[path]; !seen {
			order = append(order, path)
		}
		// Stage 2 is the checked-out branch's version; its absence means the
		// branch deleted the file while the stash modified it.
		hasOurs[path] = hasOurs[path] || meta[2] == "2"
	}
	return order, hasOurs, nil
}

// keepBranchState resolves one unmerged path in favour of the checked-out
// branch: remove it when the branch deleted it, otherwise check its version out
// and stage it.
func (b *brancher) keepBranchState(
	ctx context.Context,
	env []string,
	path string,
	hasOurs bool,
) error {
	if !hasOurs {
		if _, err := b.runner.RunWithWarnAndTimeoutEnv(
			ctx,
			"git rm --",
			"",
			env,
			"git", "rm", "--", path,
		); err != nil {
			return errors.Wrapf(
				ctx, err, "keep branch deletion of %q: %s", path, stderrFromErr(err),
			)
		}
		return nil
	}
	if _, err := b.runner.RunWithWarnAndTimeoutEnv(
		ctx,
		"git checkout --ours --",
		"",
		env,
		"git", "checkout", "--ours", "--", path,
	); err != nil {
		return errors.Wrapf(
			ctx, err, "keep branch version of %q: %s", path, stderrFromErr(err),
		)
	}
	if _, err := b.runner.RunWithWarnAndTimeoutEnv(
		ctx,
		"git add --",
		"",
		env,
		"git", "add", "--", path,
	); err != nil {
		return errors.Wrapf(
			ctx, err, "stage branch version of %q: %s", path, stderrFromErr(err),
		)
	}
	return nil
}

// MergeOriginDefault merges the remote default branch into the current branch.
func (b *brancher) MergeOriginDefault(ctx context.Context) error {
	defaultBranch, err := b.DefaultBranch(ctx)
	if err != nil {
		slog.Warn("skipping merge origin default: could not determine default branch", "error", err)
		return nil
	}
	slog.Debug("merging origin default branch", "branch", defaultBranch)
	out, err := b.runner.RunWithWarnAndTimeout(
		ctx,
		"git merge origin/"+defaultBranch,
		"git",
		"merge",
		"origin/"+defaultBranch,
	)
	if err != nil {
		return errors.Wrapf(
			ctx,
			err,
			"merge origin/%s: %s",
			defaultBranch,
			stderrFromErr(err),
		)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		slog.Debug("git output", "op", "merge-origin-default", "output", s)
	}
	return nil
}

// MergeToDefault merges the given feature branch into the default branch.
func (b *brancher) MergeToDefault(ctx context.Context, branch string) error {
	if err := ValidateBranchName(ctx, branch); err != nil {
		return errors.Wrap(ctx, err, "validate branch name")
	}
	defaultBranch, err := b.DefaultBranch(ctx)
	if err != nil {
		return errors.Wrap(ctx, err, "get default branch")
	}
	_, err = b.runner.RunWithWarnAndTimeout(
		ctx,
		"git checkout "+defaultBranch,
		"git",
		"checkout",
		defaultBranch,
	)
	if err != nil {
		return errors.Wrapf(
			ctx,
			err,
			"switch to default branch before merge: %s",
			stderrFromErr(err),
		)
	}
	_, err = b.runner.RunWithWarnAndTimeout(
		ctx,
		"git merge --no-ff "+branch,
		"git",
		"merge",
		"--no-ff",
		branch,
	)
	if err != nil {
		return errors.Wrapf(
			ctx,
			err,
			"merge branch %q to default: %s",
			branch,
			stderrFromErr(err),
		)
	}
	slog.Info("merged feature branch to default", "branch", branch, "default", defaultBranch)
	return nil
}

// FetchBranch fetches the named branch from origin into a local branch of the same name.
func (b *brancher) FetchBranch(ctx context.Context, branch string) error {
	if err := ValidateBranchName(ctx, branch); err != nil {
		return errors.Wrap(ctx, err, "validate branch name")
	}
	slog.Debug("fetching branch from origin as local ref", "branch", branch)
	_, err := b.runner.RunWithWarnAndTimeout(
		ctx,
		"git fetch origin "+branch,
		"git",
		"fetch",
		"origin",
		branch+":"+branch,
	)
	if err != nil {
		msg := stderrFromErr(err)
		if strings.Contains(msg, "couldn't find remote ref") {
			slog.Debug("FetchBranch: branch not on origin yet, skipping", "branch", branch)
			return nil
		}
		return errors.Wrapf(
			ctx,
			err,
			"fetch branch %q from origin: %s",
			branch,
			msg,
		)
	}
	slog.Debug("FetchBranch: fetched branch as local ref", "branch", branch)
	return nil
}

// CommitsAhead returns the number of commits on branch ahead of the default branch.
func (b *brancher) CommitsAhead(ctx context.Context, branch string) (int, error) {
	if err := ValidateBranchName(ctx, branch); err != nil {
		return 0, errors.Wrap(ctx, err, "validate branch name")
	}
	defaultBranch, err := b.DefaultBranch(ctx)
	if err != nil {
		return 0, errors.Wrap(ctx, err, "get default branch for commit count")
	}
	output, err := b.runner.RunWithWarnAndTimeout(
		ctx,
		"git rev-list --count",
		"git",
		"rev-list",
		"--count",
		"origin/"+defaultBranch+".."+branch,
	)
	if err != nil {
		return 0, errors.Wrapf(
			ctx,
			err,
			"count commits ahead: %s",
			stderrFromErr(err),
		)
	}
	count, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err != nil {
		return 0, errors.Wrap(ctx, err, "parse commit count")
	}
	return count, nil
}
