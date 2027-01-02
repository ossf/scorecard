# Tasks: Report checks skipped for the repository type

## 1. Selection

- [x] 1.1 Add `policy.GetEnabledWithSkipped`, returning checks skipped
  for the repository type alongside the checks to run; keep
  `GetEnabled`'s signature.
- [x] 1.2 Keep request-mode filtering first and unchanged.

## 2. Results

- [x] 2.1 `scorecard.Run` adds an inconclusive result for each skipped
  check, with a reason naming the check and repository type.
- [x] 2.2 `scorecard serve` passes an empty repository type to
  `GetEnabled`, so `Run` reports skipped checks as the CLI does.
- [x] 2.3 Confirm SARIF output for the added -1 results follows the
  existing `result-formats` rules.

## 3. Tests and validation

- [x] 3.1 Unit tests for default, `--checks`, and policy selection on
  GitLab and Azure DevOps repository types.
- [x] 3.2 Test that GitHub and local-directory results are unchanged.
- [x] 3.3 Test that the aggregate score is unchanged on a GitLab
  repository.
- [x] 3.4 Add a GitLab e2e that runs a default `scorecard.Run` and
  asserts the 6 inconclusive entries.
- [x] 3.5 `make all`; `openspec validate report-skipped-checks
  --strict`; archive the change in the implementing PR.
