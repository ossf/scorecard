# Tasks: Add a shared foundation for repository forges

## 0. Before code

- [ ] 0.1 Land [#5489](https://github.com/ossf/scorecard/pull/5489)
  (GitLab local path, fixes #5056), with a release note for the GitLab
  Vulnerabilities score change. #5056 is the score-change discussion.
- [ ] 0.2 Validate this change with `openspec validate
  add-forge-foundation --strict`.

## 1. Registry

- [x] 1.1 Add the registry: ordered entries with host matcher, parser,
  constructor, repository type, and experimental flag.
- [x] 1.2 Move GitHub, Azure DevOps, and GitLab into it with no change
  to the URIs each accepts, except hosts reached only through GitLab's
  probe; keep existing parser tests green.
- [x] 1.3 Implement host-based resolution, host-conflict errors, and
  the no-match error naming `GH_HOST` and `GL_HOST`.
- [x] 1.4 Route `cmd/root.go` `makeRepo`, `checker.GetClients`,
  `pkg/scorecard` client creation, and `cmd/internal/scdiff` through
  the registry.
- [x] 1.5 Move the Packaging collector choice into registry entries.
- [x] 1.6 Tests: one per resolution scenario in the `repo-clients`
  delta, including no network request on a host match.
- [x] 1.7 Remove the project-list probe from GitLab's `IsValid`;
  document `GL_HOST` for self-managed instances in the GitLab docs and
  the release notes.

## 2. GitLab snapshot

- [ ] 2.1 `LocalPath` returns the extraction directory after first
  access (#5489), and an error unless extraction finished.
- [ ] 2.2 `Close` removes the extraction directory.
- [ ] 2.3 Run the Vulnerabilities e2e on a GitLab project with a known
  vulnerable lockfile and record the before and after scores in
  #5489 or #5056.

## 3. Download failures

- [ ] 3.1 GitHub, building on
  [#5559](https://github.com/ossf/scorecard/pull/5559) (#5558), and
  GitLab ([#5574](https://github.com/ossf/scorecard/issues/5574))
  return setup errors for non-200 status, transport and copy errors,
  and corrupted archives.
- [ ] 3.2 On HTTP 400 or 404, return an empty file set only when the
  repository has no commits. A body copy that fails mid-download
  (`clients/githubrepo/tarball.go:154-157`) is an error. #5559 leaves
  both paths as they are.
- [ ] 3.3 Tests for each failure case and for an empty `.github`
  repository.

## 4. Commit pinning

- [x] 4.1 Resolve `HEAD` to a SHA once per client initialization in
  GitHub, GitLab, and Azure DevOps.
- [x] 4.2 Fetch the archive (or git-mode clone) at the resolved SHA.
- [x] 4.3 Confirm HEAD-only operations still succeed after pinning.

## 5. Client contract suite

- [x] 5.1 Add a fake forge server and one table-driven suite over every
  registered remote client.
- [ ] 5.2 Cover local path, cleanup, failure cases, pinning (including
  that the first listed commit is the pinned one), path traversal, and
  symlink and hard-link archive entries. Also cover
  rejecting Azure DevOps URLs with userinfo, and dropping credentials
  on a redirect to another origin. Local path and cleanup for GitLab
  pass with section 2, and GitHub and GitLab pass the download-failure
  cases with section 3.
- [x] 5.3 Fix any existing client the suite fails, in the same PR,
  including routing the Azure DevOps archive download through
  `redirectguard`. A client whose fix lands in a separate PR may
  instead opt out of the failing cases, naming the issue that tracks
  the fix; the PR that fixes it removes the opt-out.

## 6. Capabilities and check status

- [x] 6.1 Define data and concept capabilities and the five status
  values with typed check names.
- [x] 6.2 Declare the capabilities each check needs.
- [x] 6.3 Declare capabilities and per-check status for GitHub, GitLab,
  Azure DevOps, and local, copying today's `repos:` lines exactly.
- [x] 6.4 Replace the `repos:` lookup in `policy.GetEnabledWithSkipped`
  with the declarations; a missing status skips the check and reports
  it as an unsupported check.
- [x] 6.5 Generate the per-type status in `checks.yaml`; extend
  `make validate-docs` for drift and missing capabilities.
- [ ] 6.6 Generate or delete the probe `ecosystem.clients` field.
- [x] 6.7 Test that the checks run and the checks reported as skipped
  per repository type are the same as before this change.

## 7. Close out

- [ ] 7.1 Release notes: `checker.GetClients` order, host-match errors,
  download failures, GitLab Vulnerabilities.
- [ ] 7.2 `make all`; `openspec validate --strict` on this change.
- [ ] 7.3 Archive this change in the last PR of the series.
