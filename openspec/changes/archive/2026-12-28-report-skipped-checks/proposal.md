# Proposal: Report checks skipped for the repository type

## Why

Current behavior at `c8e32a17`: a check that doesn't support the
scanned repository type is dropped from the results with no error,
warning, or score (`policy/policy.go:173-175, 187-189, 202-204`). This
happens even when the user names the check with `--checks` or in a
policy file. A GitLab scan returns 12 default checks where a GitHub
scan returns 18, and nothing in the output says which 6 were left out
or why. The CLI's `Starting [check]` lines are computed before the
repository type is known, so they announce checks that are then
dropped (`cmd/root.go:176, 255-258`; code-read).

Maintainers accept either not running incompatible checks or an
inconclusive score
([#4795](https://github.com/ossf/scorecard/issues/4795#issuecomment-3819218909));
this change picks the visible option. An opt-in version,
[#4921](https://github.com/ossf/scorecard/pull/4921), was closed as
stale.

## What Changes

Target state: a check that is selected (by default, by `--checks`, or
by a policy) but doesn't support the repository type appears in the
results as inconclusive (score -1). Its reason names the check and the
repository type. Default runs and named checks behave the same way.

- Aggregate scores don't change: inconclusive checks are already
  excluded (`aggregate-scoring`, `Exclusion Of Inconclusive Checks`).
- Checks skipped for a request mode (`--local`, a non-HEAD `--commit`)
  keep their current behavior. They are filtered first, so local
  directory output doesn't change.
- GitHub output doesn't change, because every default check supports
  GitHub.
- GitLab results gain 6 inconclusive entries: Contributors,
  Dangerous-Workflow, Packaging, SAST, Signed-Releases, and
  Token-Permissions. Azure DevOps results gain 5: Dangerous-Workflow,
  Maintained, Packaging, Signed-Releases, and Token-Permissions. With
  `SCORECARD_EXPERIMENTAL`, Webhooks is added on GitLab, and SBOM and
  Webhooks on Azure DevOps.

Not chosen: an opt-in flag (#4921). The point is that readers who
don't know about the gap see it.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `openspec/specs/check-registry`: unsupported repository types produce
  an inconclusive result instead of a silent skip.
- `openspec/specs/policy`: a policy naming such a check gets the same
  result.
- `openspec/specs/http-server`: `scorecard serve` reports such checks
  instead of omitting them.

## Impact

- `policy`: a new exported `GetEnabledWithSkipped` returns the skipped
  checks; `GetEnabled` keeps its signature. `pkg/scorecard` adds an
  inconclusive result for each skipped check.
- `cmd/serve.go` stops filtering by repository type itself and leaves
  it to `scorecard.Run`, as the CLI already does (`cmd/root.go:176`).
- Default, JSON, and SARIF output for GitLab and Azure DevOps gain the
  added entries. Probe mode runs no checks and is unaffected. SARIF
  rendering of -1 results follows the existing `result-formats` rules.
- Independent of `add-forge-foundation`. Whichever change archives
  second rebases its `Repository Type Support` text onto the other.
