# Design: Add a shared foundation for repository forges

## Context

Code references are to `ossf/scorecard` `c86e306a`. The three forge
clients were added at different times with no shared contract: the
GitHub client first, GitLab in
[#2265](https://github.com/ossf/scorecard/pull/2265) (out of
experimental in [#3340](https://github.com/ossf/scorecard/pull/3340)),
and Azure DevOps in
[#4377](https://github.com/ossf/scorecard/pull/4377). This change adds
the minimum shared structure a fourth forge needs, and fixes the
existing forges where they break it.

## Goals

- A fourth forge is one registry entry plus a client package, with no
  new cases in `cmd/`, `checker/`, `pkg/scorecard/`, or
  `internal/checkdef/`.
- Which checks run on a forge is declared in typed Go and checked by a
  test, not read from free text.
- Every remote client gives checks a snapshot that exists, matches the
  reported commit, and is never silently empty.
- No change to which checks run on existing forges.

## Non-goals

These stay deferred until a forge needs them:

- stricter URL parsing for existing forges, which would reject inputs
  that work today, except that Azure DevOps URLs with userinfo are
  rejected, since userinfo can carry a credential the parser drops;
- a shared credential-binding and redirect layer beyond
  `internal/redirectguard`;
- a shared bounded archive extractor;
- typed results beyond unsupported, denied, and error;
- splitting `RepoClient` into smaller interfaces, which would break
  out-of-tree clients;
- discovering capabilities at scan time from forge version or token
  permissions.

## Decisions

### 1. Registry

The registry is an ordered list of forge entries. Each entry provides:

- a name and repository type string (the value `Repo.Type()` returns);
- a host matcher that runs with no network access: built-in hosts plus
  hosts from the forge's configuration variable (`GH_HOST`, `GL_HOST`);
- a parser that turns a URI into a `clients.Repo`;
- a constructor for the default `RepoClient`, taking the options the
  forge supports (GitHub's git file mode);
- whether the forge needs `SCORECARD_EXPERIMENTAL`.

Resolution matches hosts only.

1. **Host match.** Every entry's matcher runs on the URI's host and
   returns a strength: configured host (`GH_HOST`, `GL_HOST`), the
   forge's own host (`github.com`, `gitlab.com`, Azure DevOps hosts),
   or a pattern (a host containing `gitlab.`). The strongest match
   selects the forge, and its parse error is final. Two matches at the
   same strength fail with an error naming both. A match on an
   experimental forge without the variable fails with an error naming
   the variable. Strengths are needed because the `gitlab.` pattern
   also matches Azure DevOps organizations such as
   `teamgitlab.visualstudio.com` (an existing test in `cmd/root_test.go`
   uses one). An `owner/repo` shorthand is a GitHub repository, as
   today.
2. **No match.** A host that matches no entry fails with an error
   naming `GH_HOST` and `GL_HOST`, and no request is sent. Today every
   parser is tried in turn, and GitLab's accepts an unmatched host
   after an unauthenticated project-list request
   (`clients/gitlabrepo/repo.go:140-163`). GitHub and Azure DevOps
   already reject other hosts offline. The probe
   ([#2655](https://github.com/ossf/scorecard/pull/2655)) predates
   `GL_HOST` ([#3819](https://github.com/ossf/scorecard/pull/3819)),
   so a configured host replaces it, and resolution never depends on
   the network. No entry has a probe. A later forge that needs one
   proposes it in its own change.

A prototype on a local branch (`forge-registry`, not pushed) implements
this in `internal/forge` and routes `makeRepo`, `checker.GetClients`,
`scorecard.Run`, and `cmd/internal/scdiff` through it; unit tests pass.

The registry order is GitHub, Azure DevOps, GitLab, the order the CLI
uses today and the `repo-clients` spec already states. Local
directories are a registered repository type with a constructor, but no
host matcher, because the `--local` flag selects them.

`cmd/root.go` `makeRepo`, `checker.GetClients`, the client-type switch
in `pkg/scorecard/scorecard.go`, and `cmd/internal/scdiff` all call the
registry. The Packaging collector switch
(`internal/checkdef/definitions.go:154-201`) becomes a per-forge
choice: each registry entry claims its default client type and names
its collector, and `internal/checkdef` maps the name to the function,
since `checker` imports the registry and the registry can't import
`checker`. With section 2's statuses, a forge without a collector gets
the not-supported status rather than empty data.

### 2. Capabilities and check status

Two declarations, both in Go:

- **Capabilities** a client provides. Data capabilities group
  `RepoClient` methods (files, commits, commit search, issues,
  releases, release assets, immutable releases, contributors, branch
  protection, check runs, statuses, workflow runs, webhooks, code
  search, languages, licenses, organization repository, repository
  metadata). Concept capabilities name platform features a check
  assumes, such as GitHub Actions workflows, GitLab CI pipelines, or a
  repository URL that outside services key on. Each check lists the
  capabilities it can't run without, next to its existing request
  types (`checker/check_request.go:39-47`, `checks/all_checks.go:59`).
  Methods a collector uses only when the client serves them are left
  out.
- **Status** of each check on each repository type, using typed check
  names: runs, runs with documented gaps, experimental, not applicable,
  not supported.

A check runs when its status allows it. Validation fails when an
allowed check needs a capability the type doesn't declare, or when a
type lacks a status for a check. The initial statuses copy today's
`repos:` lines exactly, so no check changes on any existing forge.

Alternatives considered:

- **Capabilities alone decide.** Rejected. The clients already serve
  the methods for several checks that are off today: on GitLab,
  Contributors, Signed-Releases, and SAST; on Azure DevOps, Maintained
  and Signed-Releases. Those checks would start scoring without
  validation, which is a score change. Some results would mislead:
  Azure DevOps releases are tags with no assets
  (`clients/azuredevopsrepo/releases.go:49-82`), and the probe skips
  releases without assets (`probes/releasesAreSigned/impl.go:60-62`).
  Every Azure DevOps repository with tags would report "no releases
  found".
- **Capabilities with an opt-out list.** Same behavior today, but a new
  check or capability would switch on for every forge that serves its
  methods. An allowlist defaults to off, so a new forge runs nothing
  until its client PR enables each check.

The known cost: the status list is still kept by hand. Typed names and
the validation test make a mistake fail the build instead of dropping
a check silently.

The probe `ecosystem.clients` field duplicated this data. Code read it
only to validate its values when a probe definition loaded; nothing
gated on it, and no probe listed Azure DevOps. It is deleted rather
than generated: the declarations are per check, so generating it would
need a new rule for probes that serve several checks.

### 3. Snapshot rules

- **GitLab local path and cleanup.** `LocalPath` returns the extraction
  directory after first access
  ([#5489](https://github.com/ossf/scorecard/pull/5489)), and `Close`
  removes it. Cleanup today runs only at the start of `setup`
  (`clients/gitlabrepo/tarball.go:96-101, 327-335`).
- **Download failure.** Building on
  [#5559](https://github.com/ossf/scorecard/pull/5559), which covers
  GitHub statuses other than 400 and 404
  ([#5558](https://github.com/ossf/scorecard/issues/5558)), and
  covering GitLab ([#5574](https://github.com/ossf/scorecard/issues/5574)):
  a non-200 status, a transport or copy error, or a corrupted archive
  becomes the setup error that `ListFiles`,
  `GetFileReader`, and `LocalPath` return. `Run` already aborts on a
  `LocalPath` error (`pkg/scorecard/scorecard.go:141-144`), so the scan
  ends before any check runs. A scanned repository with no commits
  never reaches the download, because `Run` returns early on an empty
  commit list (`pkg/scorecard/scorecard.go:121-126`). The organization
  `.github` client is created outside `Run`
  (`clients/githubrepo/client.go:284-300`); a missing `.github`
  repository already fails its `InitRepo`. On HTTP 404 the client
  checks whether the repository has commits, and with none returns an
  empty file set without logging. That keeps the quiet handling for an
  empty `.github` repository
  ([#3076](https://github.com/ossf/scorecard/issues/3076)).
- **Commit pinning.** When initialized for `HEAD`, each remote client
  resolves `HEAD` to a SHA once, uses it as the first listed commit,
  and fetches the archive by that SHA. All three already fetch by SHA
  when given one (`clients/githubrepo/tarball.go:126`,
  `clients/gitlabrepo/tarball.go:124`,
  `clients/azuredevopsrepo/zip.go:117-118`). The client keeps its `HEAD`
  state, so HEAD-only operations (`repo-clients`, `GitHub HEAD-Only
  Operations`) stay available. In GitHub git file mode, the clone
  fetches the resolved SHA at depth 1.

### 4. Client contract suite

One table-driven test runs every registered remote client against a
fake forge server. It checks:

- `LocalPath` is absolute and holds exactly the listed files;
- `Close` removes the directory;
- HTTP 400, 404, 500, a truncated body, and a corrupted archive each
  produce an error, while a repository with no commits lists no files
  without an error or a log message;
- a push between commit listing and download doesn't change the files;
- path-traversal entries abort extraction;
- symlink and hard-link entries are never written as links;
- a credential is dropped on a redirect to another origin.

Where an existing client fails, the fix lands with the suite, so it is
green on its first run. A client whose fix lands in a separate PR opts
out of the failing cases instead, naming the issue that tracks the fix;
the PR that fixes it removes the opt-out and shows the cases passing.

## Risks

- **GitLab Vulnerabilities scores drop** for projects with vulnerable
  lockfiles once OSV-Scanner sees the files (#5489). Today the check
  scans from `/` on the scanning host and fails or reports the host's
  files. #5056 is the score-change discussion.
- **More scans fail outright** when downloads fail. Today those scans
  succeed with wrong scores. Weekly-scan error rates may rise. The
  failure message names the download error.
- **`checker.GetClients` behavior changes** for out-of-tree callers.
  The order now matches the documented CLI order, and the change goes
  in the release notes.
- **Self-managed GitLab hosts without `gitlab.` in the name stop
  resolving** until `GL_HOST` is set. The error names `GL_HOST`, and
  the change goes in the release notes.
- **Typed declarations drift from the docs** if generation is skipped.
  The validator fails the build on drift.

## Open questions

- Should a scan that can't download files report each file-based check
  as a runtime error and still score the rest, instead of failing the
  scan? This design fails the scan, matching how `Run` already treats
  a `LocalPath` error.
