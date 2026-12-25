---
name: hotfix
description: Prepare, publish, resume or inspect Bonda production hotfixes based on a verified production tag, including fix PRs, integration tests, patch tags and merge-back.
---

# Hotfix

Use [version-release](../version-release/SKILL.md) for standard releases and its shared version, validation, publication and reporting rules. Use [pr](../pr/SKILL.md) for the individual fix PRs.

## Choose the operation

- For preparation, stop before merging into `main`, tagging or publishing the release.
- For a version-only request, check the proposed patch version and application metadata. Bonda uses Git tags, so no version-bump commit is needed.
- For publication, verify the integrated candidate and complete the authorized release and merge-back steps.
- For continuation, inspect existing branches, fixes, checks and tags before resuming the requested stage. Keep status and artifact inspections read-only.

## Prepare the hotfix branch

1. Identify the actual production tag `va.b.c` from deployment evidence or the user's explicit production version. The highest tag or current branch alone cannot establish what is deployed. Without a production release, use the standard release workflow for a first release.
2. Use the explicitly approved version `x.y.z`, or increment the production patch when unspecified. Verify that the target tag is unused locally and remotely. Preserve unrelated work and inspect existing branches before creating any refs.
3. Fetch the remote branches and tags. Compare the production commit with `origin/main`. If `main` contains unreleased changes, identify them and resolve the intended publication target before merging or tagging. Keep them out of the patch.
4. Create the integration branch from the verified production tag with `rtk git switch -c hotfix-x.y.z va.b.c`, substituting actual versions. Publish the branch with `rtk git push -u origin hotfix-x.y.z` when requested or needed for the fix PRs.

## Integrate and test

Create one `bugfix/<short-description>` branch per logical fix from the updated `hotfix-x.y.z`. Target that integration branch for each PR. Keep unrelated features out of the patch. Run focused regression tests and verify that all planned fixes have been reviewed and merged.

Freeze the scope and run the **Verify the candidate** checks from [version-release](../version-release/SKILL.md) on the integrated branch. Compare against the production tag. If a check fails, deliver corrections through a fix PR and verify the new candidate before publication.

## Publish and verify

Recheck production and `main` before publishing. Apply **Publish and merge back** from [version-release](../version-release/SKILL.md) using the verified `hotfix-x.y.z` candidate. Ensure the final tree contains only intended changes relative to production. Preserve the annotated `vx.y.z` tag on the verified `main` commit and merge the fixes back to `develop` when it exists.

Report the production base, included PRs, tested hotfix commit, release tag target, remote branches, merge-back status, applicable checks and remaining work. Report deployment only when independently verified.
