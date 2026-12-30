# check-registry Specification

## Purpose

The check registry defines which Scorecard checks exist, how each is
documented, which repositories and request modes each supports, and how the
set of checks to run is selected from requested check names and executed. It
covers experimental-check gating, check-name matching, concurrent execution,
and validation of the check documentation. Flag definitions are in `cli`, and
policy-driven selection is in `policy`.

## Requirements

### Requirement: Registered Checks

The system SHALL register exactly these checks by name: Binary-Artifacts,
Branch-Protection, CI-Tests, CII-Best-Practices, Code-Review, Contributors,
Dangerous-Workflow, Dependency-Update-Tool, Fuzzing, License, Maintained,
Packaging, Pinned-Dependencies, SAST, SBOM, Security-Policy, Signed-Releases,
Token-Permissions, Vulnerabilities, and Webhooks. Each check result SHALL carry
its check's registered name.

#### Scenario: Full check list

- **GIVEN** the `SCORECARD_EXPERIMENTAL` environment variable is set
- **WHEN** the full list of checks is requested
- **THEN** it contains the 20 checks named above

#### Scenario: Result naming

- **WHEN** the Token-Permissions check runs
- **THEN** its result is named "Token-Permissions"

### Requirement: Check Risk Levels

The system SHALL assign each check one of the risk levels Critical, High,
Medium, or Low, as follows:

- Critical: Dangerous-Workflow, Webhooks.
- High: Binary-Artifacts, Branch-Protection, Code-Review,
  Dependency-Update-Tool, Maintained, Signed-Releases, Token-Permissions,
  Vulnerabilities.
- Medium: Fuzzing, Packaging, Pinned-Dependencies, SAST, SBOM,
  Security-Policy.
- Low: CI-Tests, CII-Best-Practices, Contributors, License.

#### Scenario: Risk lookup

- **WHEN** the documentation for Dangerous-Workflow is read
- **THEN** its risk is Critical

#### Scenario: Low-risk check

- **WHEN** the documentation for License is read
- **THEN** its risk is Low

### Requirement: Experimental Checks

The system SHALL treat SBOM and Webhooks as experimental. They SHALL be
excluded from the default set of checks unless the `SCORECARD_EXPERIMENTAL`
environment variable is set (to any value), and SHALL remain selectable by
name without it. When either is run without that variable set, the check
SHALL collect no raw data and SHALL return a runtime error result stating that
`SCORECARD_EXPERIMENTAL` is not set.

#### Scenario: Default run without the variable

- **GIVEN** `SCORECARD_EXPERIMENTAL` is not set
- **WHEN** Scorecard runs with no explicit check selection
- **THEN** SBOM and Webhooks are not run

#### Scenario: Default run with the variable

- **GIVEN** `SCORECARD_EXPERIMENTAL` is set
- **WHEN** Scorecard runs with no explicit check selection
- **THEN** SBOM and Webhooks are run along with the other supported checks

#### Scenario: Explicitly selected without the variable

- **GIVEN** `SCORECARD_EXPERIMENTAL` is not set
- **WHEN** the user runs `--checks=SBOM`
- **THEN** the SBOM result is a runtime error result with score -1
- **AND** a Warn detail says the variable is not set
- **AND** no SBOM raw data is collected

### Requirement: Request Type Support

The system SHALL declare, for each check, which request modes it supports:
file-based (analysis of file contents only, required for local directories)
and commit-based (analysis at a commit other than HEAD). A run SHALL require
file-based support when it scans a local directory, and commit-based support
when the requested commit is not `HEAD` (compared case-insensitively). Checks
SHALL support the modes as follows:

- Both modes: Binary-Artifacts, Dangerous-Workflow, License,
  Pinned-Dependencies, Security-Policy, Token-Permissions, Vulnerabilities.
- File-based only: Dependency-Update-Tool, Fuzzing, Packaging, SAST.
- Commit-based only: CI-Tests, Code-Review.
- Neither: Branch-Protection, CII-Best-Practices, Contributors, Maintained,
  SBOM, Signed-Releases, Webhooks.

When the checks are not chosen explicitly, the system SHALL silently skip
checks that do not support every required mode. When a named check does not
support every required mode, the run MUST fail with
`Unsupported RequestType <modes> by check: <name>`, where file-based is `0`
and commit-based is `1`.

#### Scenario: Local directory

- **WHEN** Scorecard runs against a local directory with default checks
- **THEN** only Binary-Artifacts, Dangerous-Workflow, Dependency-Update-Tool,
  Fuzzing, License, Packaging, Pinned-Dependencies, SAST, Security-Policy,
  Token-Permissions, and Vulnerabilities are run

#### Scenario: Non-HEAD commit

- **WHEN** Scorecard runs with `--commit` set to a SHA other than HEAD
- **THEN** checks lacking commit-based support, such as Branch-Protection and
  SAST, are not run

#### Scenario: Explicit selection of an unsupported check

- **WHEN** the user runs `--local=.` with `--checks=Code-Review`
- **THEN** Scorecard fails with
  `Unsupported RequestType [0] by check: Code-Review`

#### Scenario: Runner sanity check

- **WHEN** a check is executed with a request requiring a mode the check does
  not support
- **THEN** the check result is a runtime error result marked as an unsupported
  check

### Requirement: Repository Type Support

Each repository type SHALL declare a status for every registered
check: runs, runs with documented gaps, experimental, not applicable,
or not supported. A check SHALL run on a type when its status is runs
or runs with documented gaps. A selected check that is not applicable,
not supported, or has no status on the scanned type SHALL NOT run; it
SHALL appear in the results as inconclusive with score -1, with a
reason naming the check and the repository type.

#### Scenario: GitHub repository

- **WHEN** Scorecard runs against a GitHub repository with default
  checks
- **THEN** every default check is run

#### Scenario: GitLab repository

- **WHEN** Scorecard runs against a GitLab repository with default
  checks
- **THEN** Contributors, Dangerous-Workflow, Packaging, SAST,
  Signed-Releases, and Token-Permissions are not run
- **AND** each appears in the results with score -1 and a reason
  naming GitLab
- **AND** the other default checks are run

#### Scenario: Azure DevOps repository

- **GIVEN** `SCORECARD_EXPERIMENTAL` is set
- **WHEN** Scorecard runs against an Azure DevOps repository
- **THEN** Dangerous-Workflow, Maintained, Packaging, Signed-Releases,
  Token-Permissions, SBOM, and Webhooks are not run
- **AND** each appears in the results with score -1 and a reason
  naming Azure DevOps
- **AND** the other default checks are run

#### Scenario: Local directory

- **WHEN** Scorecard runs against a local directory
- **THEN** Branch-Protection, CI-Tests, CII-Best-Practices,
  Code-Review, Contributors, Maintained, SBOM, Signed-Releases, and
  Webhooks are not run

#### Scenario: Explicit selection of an unsupported repository type

- **WHEN** the user selects `--checks=Signed-Releases` for a GitLab
  repository
- **THEN** the run succeeds
- **AND** Signed-Releases appears with score -1 and a reason saying it
  is not supported on GitLab

#### Scenario: Documented support

- **WHEN** the per-type status generated into `checks.yaml` is read
- **THEN** each check lists the repository types where its status is
  runs or runs with documented gaps
- **AND** Signed-Releases and Webhooks list GitHub only
- **AND** Maintained and SBOM list GitHub and GitLab
- **AND** Contributors lists GitHub and Azure DevOps
- **AND** Dangerous-Workflow, Packaging, and Token-Permissions list
  GitHub and local
- **AND** SAST lists GitHub, Azure DevOps, and local
- **AND** Branch-Protection, CI-Tests, CII-Best-Practices, and
  Code-Review list GitHub, GitLab, and Azure DevOps
- **AND** Binary-Artifacts, Dependency-Update-Tool, Fuzzing, License,
  Pinned-Dependencies, Security-Policy, and Vulnerabilities list all
  four

#### Scenario: Aggregate score unchanged

- **GIVEN** a GitLab repository
- **WHEN** Scorecard computes the aggregate score
- **THEN** the inconclusive results for unsupported checks are excluded
  as defined in `aggregate-scoring`

#### Scenario: Request-mode skips unchanged

- **WHEN** Scorecard runs against a local directory with default checks
- **THEN** checks lacking file-based support are not run and do not
  appear in the results

### Requirement: Check Selection

The system SHALL run every default check that supports the run's request modes
and repository type when no check names are requested, and SHALL run only the
named checks when check names are requested (for example, the comma-separated
`--checks` list). A requested name SHALL match a registered check
case-insensitively, except that the request-mode lookup uses the exact name:
when a request mode is required (a local directory or a non-HEAD commit), a
name whose case differs from the registered name, or an unknown name, MUST
fail with `Unsupported RequestType` instead of matching. Otherwise an unknown
check name MUST fail the run with `invalid check: <name>`. Policy-driven
selection is defined in `policy`.

#### Scenario: Selecting checks

- **WHEN** the user runs `--checks=License,code-review` against a remote
  repository at HEAD
- **THEN** only License and Code-Review are run

#### Scenario: Unknown check

- **WHEN** the user runs `--checks=Not-A-Check` against a remote repository at
  HEAD
- **THEN** the run fails with an error containing "invalid check: Not-A-Check"

#### Scenario: Wrong case in local mode

- **WHEN** the user runs `--local=.` with `--checks=license`
- **THEN** the run fails with `Unsupported RequestType [0] by check: license`

#### Scenario: Wrong case at a non-HEAD commit

- **WHEN** the user runs `--commit=<sha>` with `--checks=license` against a
  remote repository, where `<sha>` is not HEAD
- **THEN** the run fails with `Unsupported RequestType [1] by check: license`

#### Scenario: Flag help

- **WHEN** the user views the `--checks` flag help
- **THEN** it lists the names of the default checks

### Requirement: Concurrent Check Execution

The system SHALL run every selected check concurrently against the same
repository snapshot and collect one result per selected check before
returning. Result ordering is defined by the callers (`cli` and
`http-server`).

#### Scenario: Results collected

- **WHEN** five checks are selected
- **THEN** the result contains five check results

### Requirement: Check Documentation

The system SHALL maintain, for every check, documentation with a risk
level, a short description, a long description, a list of remediation
steps, a comma-separated list of tags, and the status of the check on
each repository type. The per-type status SHALL be generated from the
declarations in `Repository Type Support`. Gap text for a status of runs
with documented gaps SHALL be written by hand.

#### Scenario: Documentation URL

- **WHEN** the documentation URL for Code-Review is requested with an
  unknown Scorecard commit
- **THEN** the URL is
  `https://github.com/ossf/scorecard/blob/main/docs/checks.md#code-review`

#### Scenario: Short description in JSON output

- **WHEN** results are rendered as JSON
- **THEN** each check includes its documentation URL and short
  description

#### Scenario: Generated reference

- **WHEN** `make generate-docs` runs
- **THEN** `docs/checks.md` is regenerated with one section per check,
  sorted by name, containing its long description and remediation steps
- **AND** the per-type status in `checks.yaml` is regenerated from the
  declarations

### Requirement: Check Documentation Validation

The system SHALL provide a documentation validator, run by
`make validate-docs`. It SHALL fail when a registered check lacks a
documentation entry with a matching name, a non-empty short
description, long description, remediation, and tags, or a risk of
Critical, High, Medium, or Low. It SHALL fail when the documentation
contains an unregistered check, and SHALL fail on the declaration
errors defined in `Check Capability Requirements`.

#### Scenario: Missing remediation

- **WHEN** a registered check's documentation has empty remediation
- **THEN** validation fails naming that check

#### Scenario: Invalid risk

- **WHEN** a check's documented risk is "Severe"
- **THEN** validation fails reporting the invalid risk

#### Scenario: Documented check not registered

- **WHEN** the documentation contains a check that is not registered
- **THEN** validation fails naming that check

#### Scenario: Generated status out of date

- **WHEN** the per-type status in `checks.yaml` differs from the
  declarations
- **THEN** validation fails naming the check and repository type

### Requirement: Check Capability Requirements

Each check SHALL declare the client capabilities it needs, and each
repository type SHALL declare the capabilities its client provides.
Capabilities cover data the client can return and platform concepts the
forge has, such as GitHub Actions workflows. Validation MUST fail when
a check whose status lets it run on a type needs a capability that
type does not declare, or when a type has no status for a check.

#### Scenario: Enabled check without a capability

- **GIVEN** a repository type whose client does not declare release
  data
- **WHEN** Signed-Releases is given the status runs on that type
- **THEN** validation fails naming Signed-Releases, the type, and the
  missing capability

#### Scenario: Concept missing on the forge

- **GIVEN** GitLab does not declare GitHub Actions workflows
- **WHEN** Dangerous-Workflow is given the status runs on GitLab
- **THEN** validation fails

#### Scenario: New repository type

- **WHEN** a repository type is added with no status for a check
- **THEN** validation fails naming the check
- **AND** the check does not run on that type

### Requirement: Experimental Check Status on a Repository Type

A check whose status on a repository type is experimental SHALL be
excluded from the default checks on that type unless
`SCORECARD_EXPERIMENTAL` is set. When it is selected by name without
that variable, the check SHALL return a runtime error result stating
that `SCORECARD_EXPERIMENTAL` is not set.

#### Scenario: Experimental on one forge only

- **GIVEN** a check whose status is runs on GitHub and experimental on
  another forge
- **AND** `SCORECARD_EXPERIMENTAL` is not set
- **WHEN** Scorecard runs default checks on that forge
- **THEN** the check is not run on that forge
- **AND** the check still runs by default on GitHub
