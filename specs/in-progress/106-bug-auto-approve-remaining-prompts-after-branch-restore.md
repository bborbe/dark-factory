---
status: approved
approved: "2026-12-22T18:03:23Z"
branch: dark-factory/bug-auto-approve-remaining-prompts-after-branch-restore
---

## Summary

- On a `workflow: branch` + `pr: true` repo with `autoApprovePrompts: true`, the daemon audits and auto-approves a freshly generated prompt set one prompt at a time, while the processor executes the first approved prompt on the feature branch.
- When that first prompt completes, the branch workflow restores the default branch (`master`) in the worktree — mid-way through the auto-approve loop.
- The remaining generated prompts only exist on the feature branch, so the next approve step fails with a `rename … no such file or directory` ENOENT, and the prompts approved before the restore sit in `prompts/in-progress/` on the feature branch where the restored default branch never sees them.
- Result: a multi-prompt spec on a `workflow: branch` repo gets its third and later prompts stranded — never approved, never executed — and the daemon idles on the default branch.

## Problem

`autoApproveGeneratedPrompts` (pkg/generator/generator.go:380, line numbers at v0.201.7) runs in the generator goroutine, concurrently with the processor. It audits each generated prompt and then approves it by renaming `prompts/<file>` to `prompts/in-progress/<file>` and marking it approved (`approvePromptFromInbox`, pkg/generator/generator.go:454).

In the `workflow: branch` workflow the processor switches the shared worktree to the feature branch for the first approved prompt (`branchWorkflowExecutor.Setup`), and when that prompt completes it calls `restoreDefaultBranch` (pkg/processor/workflow_executor_branch.go:323), which runs `Brancher.Switch(ctx, e.inPlaceDefaultBranch)` (line 327) and logs `restored default branch` (line 334).

Because the audit of each prompt takes ~3–7 minutes while the first prompt's execution takes ~6–7 minutes, the third approval lands after the restore. At that point the worktree is back on `master`, where the generated prompt files do not exist — the rename fails with ENOENT. And the prompt that was approved while the worktree was on the feature branch (prompt 2 in run 1f) lives in `prompts/in-progress/` only on the feature branch: after the restore the queue the processor scans on `master` is empty, so the daemon idles and the remaining prompts are never executed.

The consequence is silent: the spec stays `prompted` with prompts stranded in the inbox and in `prompts/in-progress/` on the feature branch, and nothing retries.

## Goal

On a `workflow: branch` + `pr: true` repo, a freshly generated multi-prompt set is fully approved and fully executed even when the first prompt's execution switches the worktree to the feature branch and `restoreDefaultBranch` returns it to the default branch between two approvals: every prompt of the set is approved (moved to `prompts/in-progress/` and marked approved on the branch that owns it), and every approved prompt runs to completion after the restore — the daemon does not idle on the default branch with prompts queued on the feature branch.

## Non-goals

- Changing the prompt ordering rule — already shipped in v0.199.6 (`diffFiles` sorts by creator prefix).
- Changing the `workflow: branch` semantics of restoring the default branch after the first prompt completes — the restore still happens; the remaining approvals and executions must cope with it.
- Re-running or fixing the content of any specific spec's prompts (e.g. spec-040).
- Backfilling prompt sets already stranded on historical branches.

## Assumptions

- The generator goroutine and the processor share one worktree, so the processor's branch switch and restore change the files the generator sees.
- The restore fires once per prompt completion, and the generated prompt files exist only on the branch they were written to (the feature branch once the worktree has switched to it).
- No prompt of the set is approved or edited by a human while the auto-approve loop runs (the manual-approval case is covered as a skip row in Failure Modes).
- The agent image carrying the fix is released as the next tag after `v0.14.0` (expected `v0.14.1`); if the agent release cuts a different tag, update the Post-Deploy AC's `deploy_target` literal before verification.

## Acceptance Criteria

- [ ] **AC1**: When the default branch is restored between the first and third prompt approval, every remaining generated prompt of the set is still approved — each file is moved out of `prompts/` into `prompts/in-progress/` on the branch that owns it and carries the approved status — with no `approve step failed after audit pass` error. Evidence: `go test ./pkg/generator -run <TestName> -v` exits 0, where `<TestName>` is the test from AC2; the test performs the branch restore (the worktree returns to the default branch where the remaining prompt files are absent) between the first and third prompt approval, and asserts `ls prompts/in-progress/<file>` lists every prompt of the set on the owning branch, each loaded prompt has the approved status, no `prompt no longer in inbox` skip is logged for the remaining prompts, and the third approval returns no error.
- [ ] **AC2**: The same interleaving fails on the current code: the regression test from AC1 exercises only entry points that exist at `9d092649` (so it compiles there) and fails at that commit with the `approve step failed after audit pass` / `rename … no such file or directory` error — not a compile error — and passes with the fix. Evidence: `go test ./pkg/generator -run <TestName>` (name decided at impl time) exits non-zero at `9d092649` with the rename error in its output, and `make test` exits 0 with the fix.
- [ ] **AC3**: Prompts approved before the restore are not stranded in `prompts/in-progress/` on the feature branch — after the restore the remaining approved prompts of the set are executed to completion. Evidence: a test (companion to AC1) that drives the real branch-workflow restore path (the worktree actually switches to the feature branch and back to the default branch — not a mock that skips the switch) so the processor's next-prompt scan runs on the restored default branch and returns the remaining prompt(s) of the set; `go test ./pkg/processor -run <TestName> -v` (package and `<TestName>` decided at impl time) exits 0, the test runs a full restore → next-prompt-pick → execute cycle in filename order (`1-…`, `2-…`, `3-…`), and its captured log contains an `executing prompt` line for each remaining prompt in that order.
- [ ] **AC4**: With no branch restore during the approval loop, behavior is unchanged: prompts are audited and approved in order, and `make precommit` in `bborbe/dark-factory` exits 0. Evidence: existing generator/auto-approve tests stay green and `make precommit` exit code 0.
- [ ] **Post-Deploy (Rung-2):** On a `workflow: branch` + `pr: true` repo, a fresh generation run with the fixed agent image shows, in its pod log, no `approve step failed after audit pass` rename ENOENT, one `auto-approve: approved generated prompt` line per prompt in the set, and the remaining prompts executed after the restore. Evidence: `kubectlnukeprod -n development-sandbox logs <pod> | grep -E 'auto-approve: approved generated prompt|approve step failed after audit pass|restored default branch|executing prompt'` from a fresh run on `bborbe/vault-ui` shows one `approved generated prompt` line per prompt, zero `approve step failed after audit pass` lines, and an `executing prompt` line for each remaining prompt after the `restored default branch` line.
  - `deploy_check:` `kubectlnukeprod -n agent get configs.agent github-dark-factory-agent -o jsonpath='{.spec.image}' | awk -F: '{print $NF}'`
  - `deploy_target:` `v0.14.1`
- [ ] **AC6**: `docs/workflows.md` `### branch` section documents that the prompt generator's auto-approve loop and the branch workflow's restore share one worktree. Evidence: `grep -n 'auto-approve' docs/workflows.md` returns ≥1 line inside the `### branch` section, and `git diff docs/workflows.md` is non-empty.

## Verification

### Container-executable (runs inside the YOLO container at prompt time)

```bash
make test          # includes the new regression test (AC1–AC4)
make precommit     # AC4: exits 0
```

### Operator-executable (runs on the host after PR merge, spec verification ladder)

```bash
# after the fixed agent image is pinned in nuke and applied, and a fresh spec-040 run has completed:
kubectlnukeprod -n development-sandbox logs <pod> | grep -E 'auto-approve: approved generated prompt|approve step failed after audit pass|restored default branch|executing prompt'
# expected: one 'approved generated prompt' line per prompt, zero 'approve step failed after audit pass' lines,
#           an 'executing prompt' line for each remaining prompt after 'restored default branch'
```

## Desired Behavior

1. Auto-approve of a generated prompt set is not broken by the worktree switching to the feature branch or being restored to the default branch while the loop is running.
2. A prompt that is still in the inbox on the branch that owns it (the feature branch when a restore happened) is approved there — moved to `prompts/in-progress/` and marked approved — and the prompt file is present in `prompts/in-progress/` on the branch that owns it after the restore completes.
3. A prompt approved on the feature branch before the restore remains queued for the processor after the restore: the daemon does not idle on the default branch while prompts of the set sit queued on the feature branch.
4. The remaining prompts of the set run to completion after the restore, in order.
5. When no branch switch or restore happens during the loop, the existing audit → approve order and behavior are unchanged.
6. The invariant that auto-approve and the branch-workflow restore share one worktree is documented in `docs/workflows.md` (`### branch`) so the knowledge outlives this spec.

## Constraints

- The `workflow: branch` restore semantics stay as they are: the worktree still returns to the default branch when the first prompt completes.
- The approval still moves the prompt file from the inbox to `prompts/in-progress/` and marks it approved, with the same filename normalization.
- The fix must not require a new configuration field or change the `autoApprovePrompts` default.
- Existing behavior for the other workflows (direct, clone, worktree) must not change.
- `make precommit` and `make test` stay green; no lint bypasses.

## Failure Modes

| Trigger | Expected behavior | Detection | Concurrency | Recovery |
|---|---|---|---|---|
| Restore happens between prompt 2 and prompt 3 approval | Prompt 3 is approved on the branch that owns it; no rename ENOENT; the approval survives the restore | Absence of `approve step failed after audit pass` in pod log; one `auto-approve: approved generated prompt` per prompt | Generator and processor share the worktree — approval succeeds for a prompt on the branch that owns it regardless of which branch the worktree currently has checked out | None — this is the fix |
| Branch switches between the inbox check and the rename (TOCTOU) | Approve succeeds for the prompt on the branch that owns it; no partial state | `approve step failed after audit pass` absent | Same shared-worktree race | None — this is the fix |
| Restore happens before the first approval (processor faster than generator) | Remaining prompts approved on the branch that owns them | One `approved generated prompt` line per prompt | Same shared-worktree race | None — same path |
| Prompt approved on the feature branch before restore | The prompt is executed after the restore, not left queued in `prompts/in-progress/` on the feature branch | Log shows the prompt executed, not left queued; `prompts/in-progress/` on the feature branch drains | Processor scans the restored default branch while the prompt lives on the feature branch | None — this is the fix |
| Prompt already removed from the inbox (manually approved) | Skipped as today (`prompt no longer in inbox, skipping`) | Log line present | None | `dark-factory prompt status <file>` shows the prompt in `prompts/in-progress/`; the operator re-approves it manually if it was moved in error |
| No restore during the loop | Existing order preserved — audit then approve per prompt | Existing generator tests green | None | None — unchanged behavior |
| Audit of a prompt fails | Remaining prompts of the spec are not auto-approved, as today | Audit error logged | None | Prompt file remains under `prompts/`, spec stays `prompted`; operator re-runs the daemon or runs `dark-factory prompt approve <file>` and confirms `prompts/in-progress/<file>` exists |
| Audit container / slash command unavailable or times out | Prompt stays in `prompts/`; remaining prompts of the spec are not auto-approved, as today | Log shows the audit start with no completion line within the audit timeout | Generator and processor share the worktree; no partial state written | Prompt file remains under `prompts/`, spec stays `prompted`; operator re-runs the daemon or runs `dark-factory prompt approve <file>` and confirms `prompts/in-progress/<file>` exists |
| Audit or approve killed mid-action (`signal: killed` / container stop) | Prompt stays in `prompts/` (killed during audit) or is partially approved on the owning branch (killed during rename) | Log shows the audit/approve start with no completion line | Generator and processor share the worktree; a killed approve leaves the file on one branch only | On restart the daemon re-audits the remaining `prompts/` files; operator confirms `ls prompts/in-progress/` shows no duplicate of the set and `prompts/` still lists the unapproved ones |

## Reproduction

**dark-factory version**: `v0.201.1` (observed 2026-12-22; the same code path is present at v0.201.7). Agent image `bborbe/github-dark-factory-agent` v0.13.1 / v0.14.0.

**Config** (`bborbe/vault-ui` `.dark-factory.yaml`):

```yaml
workflow: branch
pr: true
```

Run 1f effective-config log line: `workflow=branch workflowSource=project pr=true prSource=project autoApprovePrompts=true autoApprovePromptsSource=arg autoGeneratePrompts=true autoGeneratePromptsSource=arg`.

**Command sequence** (run 1f, executed by the cluster agent `github-dark-factory-agent`):

1. A draft PR on `bborbe/vault-ui` (PR #447) carries an approved-not-completed spec (`specs/in-progress/040-page-view.md`); the watcher emits a `dark-factory-implement` task.
2. The agent starts the daemon in the PR worktree — log: `execution: started dark-factory daemon pid=126 in /home/node/.cache/github-dark-factory-agent/work/a7cb4906-850a-52da-afc5-17b98ff67375`, `preflight: baseline check disabled for this invocation (--skip-preflight flag)` — with `autoApprovePrompts=true` and `autoGeneratePrompts=true` passed as arguments.
3. The daemon generates the three-prompt set for spec-040, auto-approves the prompts one at a time (audit ~3–7 min each), and the processor executes the first approved prompt on the feature branch (~6–7 min).

**Observed evidence** — run 1f, pod `a7cb4906-20261222145804-9ftdk`, log `/tmp/spec040-run1f.log`:

```
# prompt 1 approved, processor starts prompt 186 on the feature branch
time=2026-12-22T16:23:20.965+01:00 level=INFO msg="auto-approve: approved generated prompt" prompt=1-spec-040-page-service.md
time=2026-12-22T16:23:24.519+01:00 level=INFO msg="switched to branch for in-place execution" ... branch=test/spec-040-order-v2run1f

# prompt 2 approved while the worktree is on the feature branch
time=2026-12-22T16:30:26.487+01:00 level=INFO msg="auto-approve: approved generated prompt" prompt=2-spec-040-page-route-and-open-redirect.md
time=2026-12-22T16:30:26.487+01:00 level=INFO msg="auto-approve: auditing generated prompt" prompt=3-spec-040-page-view-hardening.md

# prompt 186 completes; the worktree is restored to master mid-audit
time=2026-12-22T16:30:28.951+01:00 level=INFO msg="restored default branch" prompt_id=186-spec-040-page-service ... branch=master

# prompt 3's audit finishes; the approve rename fails because master has no such file
time=2026-12-22T16:37:26.461+01:00 level=ERROR msg="auto-approve: approve step failed after audit pass" spec=040-page-view prompt=3-spec-040-page-view-hardening.md error="rename prompts/3-spec-040-page-view-hardening.md prompts/in-progress/spec-040-page-view-hardening.md: no such file or directory ..."
```

Run 1d (pod `8cf4a587…`, log `/tmp/spec040-run1d.log`): approved 1 at 12:44:25, 2 at 12:48:08; prompt 186 completed 12:51:22, default branch restored 12:51:22.454; audit 3 killed 12:51:24 (`signal: killed`).

Run 1g (pod `b22141ce-20261222155734-fk49c`, log `/tmp/spec040-run1g.log`): approved 1 at 17:13:14, 2 at 17:16:38; 186 committed 17:19:36, restored default branch 17:19:36.990; prompt 3's audit finished 17:22:00 then `approve step failed after audit pass` (rename ENOENT).

## Expected vs Actual

- **Expected** (per the auto-approve behavior shipped in `specs/completed/078-auto-approve-generated-prompts.md` and the branch workflow in `docs/workflows.md:32-38`): a generated prompt set is audited and approved prompt by prompt, and the approved prompts of the spec run to completion on the feature branch.
- **Actual**: the third and later prompts of the set fail to approve with a rename ENOENT once the default branch is restored, and the prompts approved before the restore remain queued in `prompts/in-progress/` on the feature branch while the daemon idles on `master`.

## Security / Abuse

N/A — no untrusted input; prompt paths are daemon-generated inside the repository worktree.

## Why this is a bug

With `autoApprovePrompts: true` on a `workflow: branch` repo, a multi-prompt spec can never complete: its prompt set is generated once, the remaining prompts are never approved, and the daemon returns to an idle default branch. The failure is silent and timing-dependent (it passed on 2026-11-24 when the audits were faster than the first prompt's execution), so it surfaces as a stuck spec rather than an error.

## Suggested Decomposition

| # | Prompt focus | Covers DBs | Covers ACs | Depends on |
|---|---|---|---|---|
| 1 | Regression test reproducing the branch-restore interleaving (approval on owning branch + processor pickup after restore) | 1–4 | 1–3 | — |
| 2 | Fix auto-approve loop to approve on the branch that owns the prompt and survive the restore; document the shared-worktree invariant in `docs/workflows.md` | 1, 2, 4, 5, 6 | 1, 3, 4, 6 | prompt 1 |
| 3 | Make approved prompts on the feature branch visible to the processor after the restore (no idle on default branch) | 3, 4 | 3 | prompt 2 |

The Post-Deploy AC is verified by `spec-verifier` after the fix ships, not by a prompt row.

## Do-Nothing Option

Not fixing leaves every `workflow: branch` + `pr: true` repo with `autoApprovePrompts: true` unable to complete a multi-prompt spec whenever the audits outlast the first prompt's execution — the common case (audits 3–7 min vs execution 6–7 min).
