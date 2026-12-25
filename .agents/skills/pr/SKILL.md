---
name: pr
description: Manage Bonda pull requests, commits, amendments, pushes, PR metadata, checks, reviews, merges and requested post-merge branch updates.
---

# PR

Select the operation requested by the user before executing a workflow. For combined requests, perform only the requested stages in order. Creating or updating a PR does not authorize merging it.

Resolve an ambiguous "update the PR" from the task context and actual changes. If the intended operation remains materially unclear, ask before mutating anything.

## Project Rules

Use the rules below for commits, branch names, and PR content. Read `.github/pull_request_template.md` if present. Prefix shell commands with `rtk` as configured for this workspace.

## Choose the Operation

| Request | Workflow |
| --- | --- |
| Commit, amend, push, open a PR, or deliver changes to a PR | Code Delivery, stopping at the requested stage |
| Edit only a PR title or description | Edit PR Metadata |
| Check PR status, reviews, CI, or mergeability | Inspect PR |
| Merge a PR | Merge PR |
| Switch back and pull after merging | Post-Merge Follow-Up |

## Commit Rules

- For normal work, use a working branch and merge through a PR into `develop` when available, otherwise `main`. See [version-release](../version-release/SKILL.md) and [hotfix](../hotfix/SKILL.md) for release operations.
- If `HEAD` is unborn, an explicitly requested initial commit can establish the base. A PR needs a published base branch. Report missing prerequisites without inventing a remote or publishing an initial commit on your own.
- Write commit subjects and bodies in English using Conventional Commits, e.g. `feat: validate gateway sessions` or `fix: reject ambiguous routes`.
- Prefer one commit per logical change. Combine related follow-ups only on the authorized working branch, preserving unrelated commits and staged changes. Inspect history again before merging.

## Branch Naming

- Working branch names MUST use lowercase letters, digits, slash (`/`), and
  hyphen (`-`) only.
- Working branches MUST follow: `<type>/<short-description>` (example:
  `feature/add-session-revocation`).
- `short-description` MUST be concise kebab-case and SHOULD be 3-8 words.
- Required supported branch `type` values:
  - `feature`: new features or behavior changes.
  - `update`: non-breaking updates, dependency/config/structure adjustments.
- Additional allowed branch `type` values:
  - `bugfix`: defect fixes, including fixes based on a versioned hotfix branch.
  - `refactor`: code restructuring without behavior change.
  - `chore`: maintenance tasks not directly affecting business behavior.
  - `docs`: documentation-only changes.
  - `release`: release preparation branches.
- Version integration branches are exceptions to the working-branch format:
  - `release-x.y.z`: a normal release branch created from `develop` or the single development branch `main`.
  - `hotfix-x.y.z`: a production-hotfix integration branch created from the
    current production tag. Individual fixes MUST branch from it as
    `bugfix/<short-description>` and merge back into it.
- Disallowed examples: `Feature/Test`, `fix_xxx`, `mybranch`, `feature/`.

## PR Format

- PR titles and descriptions MUST be written in English.
- Focus the summary on what changed, why it changed, and which behavior is affected.
- Keep the writing concise and specific. Prefer change facts and impact over implementation process or generic statements.
- Follow the current template. In its absence use only `## Summary` and `## Changes`, with one short summary paragraph and preferably 3-7 concrete change bullets. Do not expose credentials, private test accounts, or raw sensitive logs.

## Validation

- Check the final diff for whitespace errors. For documentation or skills, verify affected references and examples. For HTTP contract changes, compare [protocol](../../../docs/protocol.md), [OpenAPI](../../../docs/openapi.yaml) and the implementation, distinguishing planned endpoints from implemented ones.
- For Go changes, check formatting with `rtk gofmt -l` on changed Go files and run focused tests first. Expand to `rtk go test ./...`, `rtk go vet ./...` and `rtk go build ./cmd/bonda` for shared behavior, entry point or dependency changes.
- Reuse applicable verification results when the relevant source is unchanged. Run broader suites only when the change or failures justify them, or when explicitly requested. Required CI checks still apply before merging.

## Code Delivery

1. Inspect the current branch, worktree, staging area, upstream, and existing PR. Include only files belonging to the task; preserve unrelated changes and untracked files.
2. Determine the base branch from the user request, existing PR, or release task context before applying the normal default. Do not start a hotfix or release process on your own.
3. Before publishing, verify the remote and run `rtk git fetch origin` (substitute the actual remote throughout). Inspect the remote working branch and record its current commit before rewriting history. Incorporate remote changes missing locally.
4. Stage explicit task paths and commit or amend according to project rules. Preserve unrelated local changes, using an isolated worktree when necessary. Before publishing a new PR or changed PR head, rebase the working branch onto the latest target branch.

   ```bash
   rtk git rebase origin/<base>
   rtk git merge-base --is-ancestor origin/<base> HEAD
   ```

   Resolve conflicts while preserving intended changes, continue the rebase, and inspect the result. Ask when resolving a conflict requires an unclear product decision.

5. Before opening a PR or publishing code updates, inspect the final diff and commits relative to the updated base.

   ```bash
   rtk git rev-list --count origin/<base>..HEAD
   rtk git log --oneline origin/<base>..HEAD
   rtk git diff --stat origin/<base>...HEAD
   rtk git diff --check origin/<base>...HEAD
   ```

6. Run validation appropriate to the changes against the final result, including conflict resolutions. Reuse existing results only when the relevant combined source is unchanged.
7. Push when requested or necessary to open or update the PR. For rewritten published history, use `--force-with-lease` with the explicit remote commit recorded before rewriting. If the remote no longer matches, inspect the new commits instead of using an unconditional force push.
8. Create or update the PR when requested. Reuse an existing PR. Write the title and description around the final diff using the PR format above. For multiline bodies submitted through `gh`, use a temporary file and `--body-file`.

## Edit PR Metadata

Read the identified PR, its current title and description, and its remote diff as needed. Edit only the requested fields using the project format. This route does not run Code Delivery, rewrite commits, push code, or start builds and tests.

## Inspect PR

Read the identified PR's base branch, latest head commit, mergeability, reviews, required checks, and relevant failure logs. Match checks to the current head and report the result and blockers. Keep inspection read-only; fixing code, rerunning CI, editing the PR, or merging belongs to separately authorized operations.

## Merge PR

Inspect the PR first. Merge only when the user has requested it and repository review and check requirements are satisfied. Pin the merge to the head commit whose reviews and checks were inspected. Recheck after any new push.

If blocked, diagnose and report the reason. Enter Code Delivery only when the task also authorizes code fixes. Respect branch protection. Confirm that the remote PR is merged.

## Post-Merge Follow-Up

Switch to the requested branch and run `pull --ff-only` only when that follow-up is requested. Protect local files. Delete branches only with authorization.

## Completion Report

Report the PR link, base branch, commit, operation actually completed, validation or inspection results, and remaining work. A successful push, an open PR, and a merged PR are distinct completion states.
