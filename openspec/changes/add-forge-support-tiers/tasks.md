# Tasks: Add support tiers for repository forges

## 1. Tiers

- [ ] 1.1 Add a tier to each registry entry; GitHub and GitLab
  supported, Azure DevOps experimental.
- [ ] 1.2 Gate experimental and deprecated forges on
  `SCORECARD_EXPERIMENTAL` through the registry.
- [ ] 1.3 Print the deprecation warning on stderr for deprecated
  forges.
- [ ] 1.4 Tests for each tier scenario.

## 2. Documentation

- [ ] 2.1 Write `docs/forges.md`: tiers, proposal, entry, graduation,
  and deprecation criteria, grandfathering, per-check statuses.
- [ ] 2.2 Generate the forge table in `docs/forges.md` from the
  registry.
- [x] 2.3 Generate the README check table's per-type status columns;
  replace the hand-written GitLab column.
- [x] 2.4 Map the 10 "Validating" GitLab cells: enabled checks to runs
  with documented gaps (gap text links #3067); checks that don't run
  on GitLab (Contributors, Packaging, Signed-Releases) to their
  declared status.
- [ ] 2.5 Extend `make validate-docs` with drift checks for both
  tables. README table here; forge table with 2.2.

## 3. Proposal template

- [ ] 3.1 Add "New forge" to the Kind dropdown in
  `.github/ISSUE_TEMPLATE/2-proposal.yml`.
- [ ] 3.2 Add an optional "Forge details" textarea prompting for:
  public instances and self-hosted configuration; URL forms accepted
  and rejected; supported forge versions; API docs, credentials and
  token scopes, rate limits; how files are fetched and by commit; test
  repositories with known-good and known-bad examples; projects that
  would use it; a per-method `RepoClient` plan; checks the first PR
  enables and excludes.

## 4. Follow-up issues

- [ ] 4.1 Open the Azure DevOps graduation tracking issue from the
  #4177 work list.
- [ ] 4.2 Open GitLab work items for its current gaps (e2e coverage,
  per-check validation, docs).

## 5. Close out

- [ ] 5.1 `make all`; `openspec validate add-forge-support-tiers
  --strict`; archive the change in the last PR.
