# check-registry: Spec Delta

## MODIFIED Requirements

### Requirement: Repository Type Support

The system SHALL document, for each check, the repository types it
supports among GitHub, GitLab, Azure DevOps, and local, compared
case-insensitively; a check with no entry supports every type. A
selected check whose documented types exclude the scanned repository's
type SHALL NOT run. It SHALL instead appear in the results as an
inconclusive result with score -1, whose reason names the check and
the repository type.

#### Scenario: GitLab repository

- **WHEN** Scorecard runs against a GitLab repository with default
  checks
- **THEN** Signed-Releases, Token-Permissions, and Dangerous-Workflow
  are not run
- **AND** each appears in the results with score -1 and a reason
  naming GitLab

#### Scenario: Explicit selection of an unsupported repository type

- **WHEN** the user selects `--checks=Signed-Releases` for a GitLab
  repository
- **THEN** the run succeeds
- **AND** Signed-Releases appears with score -1 and a reason saying it
  is not supported on GitLab

#### Scenario: Documented support

- **WHEN** the documented repository types are read
- **THEN** Signed-Releases and Webhooks list GitHub only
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
