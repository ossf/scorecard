# Proposal: Add a shared foundation for repository forges

## Why

Scorecard supports GitHub, GitLab, and Azure DevOps (experimental), and
a fourth forge has been proposed
([#5279](https://github.com/ossf/scorecard/issues/5279),
[#5543](https://github.com/ossf/scorecard/pull/5543)). Copying a fourth
client from the existing three would copy their defects too. All claims
below describe current behavior at `c86e306a`.

- Forge selection is duplicated in two different orders. The CLI,
  `serve`, and `conformance` try GitHub, then Azure DevOps (experimental
  only), then GitLab (`cmd/root.go:276-306`). The exported
  `checker.GetClients` tries Azure DevOps, then GitLab, then GitHub
  (`checker/client.go:61-94`), so a GitHub Enterprise URI first triggers
  an unauthenticated GitLab probe of that host. Client creation and
  Packaging collection switch on concrete client types
  (`pkg/scorecard/scorecard.go:401-425`,
  `internal/checkdef/definitions.go:154-201`).
- Whether a check runs on a repository type comes from a free-text
  `repos:` line in `docs/checks/internal/checks.yaml`. A misspelled type
  shuts the check out of that type, and a check with no entry, or a docs
  read failure, counts as supported everywhere (`policy/policy.go:225-241,
  261-280`).
- GitLab reports an empty local path, and closing the client leaves the
  downloaded files on disk (`clients/gitlabrepo/client.go:171-173,
  282-284`). With no local path, OSV-Scanner scans from `/` on the
  scanning host, so Vulnerabilities on GitLab fails or reports the
  host's files
  ([#5056](https://github.com/ossf/scorecard/issues/5056)).
  [#5489](https://github.com/ossf/scorecard/pull/5489) adds the local
  path.
- GitHub and GitLab treat an archive that returns HTTP 400 or 404, or
  arrives corrupted, as a repository with no files
  (`clients/githubrepo/tarball.go:97-115`,
  `clients/gitlabrepo/tarball.go:105-116, 218`). File-based checks then
  score an empty tree
  ([#5558](https://github.com/ossf/scorecard/issues/5558),
  [#5574](https://github.com/ossf/scorecard/issues/5574)).
  [#5559](https://github.com/ossf/scorecard/pull/5559) makes GitHub fail
  on other non-200 statuses and leaves 400 and 404 as they are.
- The reported commit is the first commit the client lists
  (`pkg/scorecard/scorecard.go:121-128`). When scanning `HEAD`, the
  archive is fetched by branch (`clients/githubrepo/tarball.go:123-127`;
  GitLab sends `sha=HEAD`, `clients/gitlabrepo/tarball.go:124`), so a
  push between the two calls makes the files differ from the reported
  commit.

## What Changes

Target state:

- **One forge registry.** Every entry point resolves a repository
  argument the same way. A host that matches a built-in or configured
  host (`GH_HOST`, `GL_HOST`) selects its forge with no network request.
  A host that matches nothing fails with an error naming `GH_HOST` and
  `GL_HOST`; no host is probed. GitLab's project-list probe
  ([#2655](https://github.com/ossf/scorecard/pull/2655), 2023) predates
  `GL_HOST` ([#3819](https://github.com/ossf/scorecard/pull/3819),
  2024), which now names a self-managed instance directly.
- **Checks gated by Go declarations.** Each repository type declares
  the capabilities its client provides and a status for each check.
  A check runs when its status says it runs; a test fails when an
  enabled check needs a capability the client doesn't declare. The
  support data in `checks.yaml` is generated from the declarations.
- **A real snapshot on every remote client.** GitLab reports the local
  path of its downloaded files (#5489) and removes them on close.
- **A failed download is an error**, on GitHub (building on #5559) and
  GitLab (#5574). A repository with no commits still has no files and
  no error.
- **Files match the reported commit.** When scanning `HEAD`, the client
  resolves `HEAD` once and fetches files at that commit.
- **A shared client contract suite** asserts the snapshot rules on every
  remote client.

Behavior that changes for users:

- `checker.GetClients` resolves forges as the CLI does and stops
  probing GitHub Enterprise hosts as GitLab instances.
- Scorecard no longer probes unknown hosts as GitLab instances. A
  self-managed GitLab host that doesn't contain `gitlab.` now needs
  `GL_HOST`, and the error says so. A `GL_HOST` host is matched with no
  request.
- A URI whose host belongs to a known forge reports that forge's parse
  error instead of trying the next forge. An Azure DevOps URI without
  `SCORECARD_EXPERIMENTAL` fails with an error naming the variable
  instead of a GitLab probe of `dev.azure.com`.
- A scan whose archive download fails now ends with an error instead of
  scoring an empty file tree.
- `scorecard.Run` with a repository type it doesn't know and no
  `WithRepoClient` returns an error. Today the switch has no default
  case (`pkg/scorecard/scorecard.go:395-426`), so the client stays nil
  and the scan panics at `InitRepo` (code-read).
- **Score change on GitLab**, from #5489: Vulnerabilities receives a
  local path, so OSV-Scanner scans the repository's files. Today it
  receives only the commit (`clients/osv.go:89-95`) and scans from `/`
  (#5056). GitLab projects with vulnerable dependencies in their
  lockfiles will score lower. #5056 is the score-change discussion
  CONTRIBUTING.md asks for.

Not changed: which checks run on GitHub, GitLab, Azure DevOps, and local
directories; score rules; output formats.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `openspec/specs/repo-clients`: forge detection and resolution order,
  local snapshot contract, commit pinning, failed-download behavior,
  GitLab local path and cleanup.
- `openspec/specs/check-registry`: repository-type support declared in
  Go, generated documentation, validation of the declarations.
- `openspec/specs/public-go-api`: default client creation comes from
  the registry.

## Impact

- `clients/`: a registry package; GitHub, GitLab, and Azure DevOps move
  their host matching, parsing, and construction into it. Accepted URIs
  don't change, except that GitLab hosts reached only through the probe
  need `GL_HOST`.
- `cmd/root.go`, `checker/client.go`, `pkg/scorecard/scorecard.go`,
  `internal/checkdef/definitions.go`, `cmd/internal/scdiff`: resolve
  through the registry.
- `clients/githubrepo`, `clients/gitlabrepo`: download errors, commit
  pinning; GitLab local path and cleanup.
- `checker`, `checks/all_checks.go`, `policy/policy.go`: capability
  and status declarations replace the `repos:` lookup.
- `docs/checks/internal/checks.yaml`, `docs/checks/internal/validate`,
  `docs/checks/internal/generate`: support data generated and validated.
- Out-of-tree callers of `checker.GetClients` see the resolution change
  above. No exported identifier is removed.
- Builds on #5489 (GitLab local path) and #5559 (GitHub non-200
  statuses); the GitLab snapshot and download-failure tasks start after
  they merge.
- Lands before any fourth forge. The tier rules
  (`add-forge-support-tiers`) build on it. Its `Repository Type
  Support` text builds on `report-skipped-checks`
  ([#5595](https://github.com/ossf/scorecard/pull/5595)): checks a type
  doesn't run are still reported with score -1.
