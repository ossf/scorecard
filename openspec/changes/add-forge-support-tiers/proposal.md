# Proposal: Add support tiers for repository forges

## Why

Current behavior at `c86e306a`: Scorecard has no written rule for when
a forge is experimental or supported. GitLab left the experimental gate
in [#3340](https://github.com/ossf/scorecard/pull/3340) with no stated
bar. Azure DevOps has been gated since
[#4377](https://github.com/ossf/scorecard/pull/4377), and
[#4177](https://github.com/ossf/scorecard/issues/4177), which asks what
graduating it would take, has no answer. Three forge requests
([#4209](https://github.com/ossf/scorecard/issues/4209),
[#4501](https://github.com/ossf/scorecard/issues/4501),
[#5279](https://github.com/ossf/scorecard/issues/5279)) are open
without a decision; two are marked Stale.

Support status is also hard to read. The README check table has a
GitLab column only, with an undefined "Validating" label on 10 checks
(added in [#3052](https://github.com/ossf/scorecard/pull/3052) while
the per-check GitLab validation in
[#3067](https://github.com/ossf/scorecard/issues/3067) was under way). It
has no Azure DevOps column, and parts of it contradict `checks.yaml`.

## What Changes

Target state:

- **Tiers.** Each registered forge is experimental, supported, or
  deprecated. Experimental and deprecated forges resolve only with
  `SCORECARD_EXPERIMENTAL`. A deprecated forge prints a warning
  whenever a repository resolves to it, as every Scorecard command
  does for each scan. GitHub and GitLab are supported; Azure DevOps is
  experimental.
- **Process in `docs/forges.md`.** A new forge-onboarding document
  gives the proposal, entry, graduation, and deprecation criteria. It
  is a document, not spec text, because the criteria govern
  contributors and maintainers rather than Scorecard's behavior.
  GitHub and GitLab are grandfathered: criteria about how a forge
  entered don't apply to them, and current gaps become tracked work,
  not demotion.
- **Generated support tables.** The README check table gets one status
  column per registered repository type, generated from the Go
  declarations in `add-forge-foundation`. `docs/forges.md` gets a
  generated table of forges, tiers, and hosts. A drift test fails the
  build when either is out of date.
- **One status vocabulary.** Cells use the five per-check statuses.
  "Validating" goes; those GitLab cells become "runs with documented
  gaps", with gap text linking #3067.
- **Proposal template.** `.github/ISSUE_TEMPLATE/2-proposal.yml` gains
  a "New forge" kind and an optional "Forge details" field.

Not changed: which checks run on any forge; scores.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `openspec/specs/repo-clients`: forge tiers, the deprecation warning,
  and the generated forge table.
- `openspec/specs/check-registry`: generated per-type support columns
  and their drift validation.

## Impact

- Depends on `add-forge-foundation` (registry and Go declarations).
- `docs/forges.md` (new), `README.md` check table,
  `docs/checks/internal/generate`, `docs/checks/internal/validate`,
  `.github/ISSUE_TEMPLATE/2-proposal.yml`.
- A graduation tracking issue for Azure DevOps, using the #4177 work
  list.
