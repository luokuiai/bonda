---
name: version-release
description: Prepare, publish, resume or inspect a standard Bonda release, check release artifacts or handle a requested application version change. Route production patches to hotfix.
---

# Version Release

Use [hotfix](../hotfix/SKILL.md) for production fixes. Select the requested stage before acting. Prefix shell commands with `rtk` in this workspace.

| Request | Scope |
| --- | --- |
| Prepare | Select the version, prepare the candidate and verify it. Stop before merging to `main`, tagging or publishing. |
| Version only | Check application metadata. Do not start a release, switch branches or create a tag. |
| Publish | Verify the candidate, publish the approved version and merge back where applicable. |
| Continue | Inspect completed steps and resume only the authorized remainder. |
| Inspect | Read refs, checks and artifacts without changing them or rerunning jobs. |

## Version and branch selection

- Bonda currently records the application version in an annotated `vx.y.z` Git tag. A version-only request with no application version file needs no file edits. Report the proposed tag. Keep the Go version in `go.mod`, dependency versions, HTTP protocol version and OpenAPI version independent. Skip empty version-bump commits.
- Use the requested semantic version. Otherwise increment the patch of the highest stable `vx.y.z` release tag reachable from the remote `main` by numeric version order. If there is no release tag, obtain the first version from the user before creating versioned refs.
- Inspect `HEAD`, worktree, remotes, branches and tags. Preserve unrelated files and use a clean worktree for releases. If the repository has no initial commit or remote base, report what is missing. Use the actual remote in place of `origin`.
- Before preparing or publishing, run `rtk git fetch origin --tags` and check local and remote refs. Never move or replace a published tag. When resuming, verify any existing branch, tag and merge against the intended commit before reusing them.

## Prepare a standard release

Use the latest `origin/develop` when the repository has a development branch, otherwise use `origin/main`. Follow any explicit release base supplied by the user. Inspect the changes since the last release, including any commits unique to `main`.

For a two-branch release, create `release-x.y.z` from the selected source when preparing a new release branch. For a main-only release, record the selected `main` commit as the candidate. No release branch is needed when there are no preparation changes. Deliver any requested preparation changes through the [PR workflow](../pr/SKILL.md) as appropriate.

## Verify the candidate

Check the release diff with `rtk git diff --check` against the previous tag or applicable base. Run the project checks and build the Linux targets from [Bonda's design](../../../docs/design.md). Use a fresh temporary directory for binaries.

```bash
rtk go test ./...
rtk go vet ./...
build_dir=$(rtk mktemp -d)
rtk env GOOS=linux GOARCH=amd64 go build -o "$build_dir/bonda-amd64" ./cmd/bonda
rtk env GOOS=linux GOARCH=arm64 go build -o "$build_dir/bonda-arm64" ./cmd/bonda
```

Check applicable CI and release acceptance requirements. Record the exact tested commit. Recheck after changes or conflict resolutions. A cross-build only verifies compilation.

## Publish and merge back

These steps also apply to a tested `hotfix-x.y.z` candidate from the hotfix workflow.

1. Refresh refs and verify that the intended candidate and remote base still match the reviewed changes. Use a clean `main` synchronized with `origin/main`. Exclude unrelated local commits. Respect branch protection and required reviews.
2. For a release or hotfix branch, merge the reviewed candidate into `main` with `--no-ff` and message `Merge <branch> into main` when direct merges are allowed. Follow the repository's PR process if required. If the candidate is already on `main`, verify the intended target instead of creating an empty merge. For main-only publication, use the approved `main` commit. Check the final tree before tagging.
3. Confirm the target tag is still unused locally and remotely. Create the annotated tag with `rtk git tag -a vx.y.z <verified-main-sha> -m "vx.y.z"` after replacing placeholders. Verify the peeled target with `rtk git rev-parse 'vx.y.z^{commit}'`.
4. For an unpublished local merge, push `main` and the tag together with `rtk git push --atomic origin main refs/tags/vx.y.z` when supported. If `main` is already published, push only the tag. Verify the remote branch and peeled tag target. On partial publication, inspect remote progress before retrying.
5. If `develop` exists, merge the released branch back into updated `develop` with `--no-ff` when it contains changes missing there. Preserve subsequent development, validate the result and publish through the permitted branch workflow. Skip merge-back on a main-only repository.

## Inspect and report

Check local and remote refs, tag target, merge-back and applicable workflow runs for that exact commit. Discover workflows and expected artifacts from the repository. Report absent automation separately from pending, failed or successful runs. Never infer deployment from a tag or build.

Report the stage completed, version, candidate and main commits, tag target, remote state, merge-back, verification results and remaining steps. Inspection alone does not authorize edits, publication, uploads or retries.
