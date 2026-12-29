# repo-clients: Spec Delta

## ADDED Requirements

### Requirement: Forge Support Tiers

Each registered forge SHALL declare one support tier: experimental,
supported, or deprecated. A forge in the experimental or deprecated
tier SHALL resolve only when `SCORECARD_EXPERIMENTAL` is set. GitHub
and GitLab SHALL be supported, and Azure DevOps SHALL be experimental.

#### Scenario: Supported forge

- **GIVEN** `SCORECARD_EXPERIMENTAL` is unset
- **WHEN** the repository argument is `gitlab.com/gitlab-org/gitlab`
- **THEN** the repository resolves as a GitLab repository

#### Scenario: Experimental forge

- **GIVEN** `SCORECARD_EXPERIMENTAL` is unset
- **WHEN** the repository argument is a `dev.azure.com` URI
- **THEN** resolution fails with an error naming Azure DevOps and
  `SCORECARD_EXPERIMENTAL`

#### Scenario: Deprecated forge

- **GIVEN** a forge in the deprecated tier
- **AND** `SCORECARD_EXPERIMENTAL` is unset
- **WHEN** a repository on that forge is scanned
- **THEN** resolution fails with an error naming the forge and
  `SCORECARD_EXPERIMENTAL`

### Requirement: Deprecated Forge Warning

When a repository argument resolves to a forge in the deprecated
tier, Scorecard SHALL print a warning on stderr, alongside the tier
check that resolution applies. The warning SHALL name the forge and
say that support is deprecated and will be removed in a later
release.

#### Scenario: Scan of a deprecated forge

- **GIVEN** a forge in the deprecated tier
- **AND** `SCORECARD_EXPERIMENTAL` is set
- **WHEN** a repository argument on that forge is scanned
- **THEN** the scan runs
- **AND** stderr carries a warning naming the forge as deprecated

### Requirement: Forge Table

`docs/forges.md` SHALL contain a table, generated from the forge
registry, listing every registered forge with its tier and the hosts it
matches. `make validate-docs` SHALL fail when the table
differs from the registry.

#### Scenario: Registry changes

- **WHEN** a forge's tier changes in the registry and the docs are not
  regenerated
- **THEN** `make validate-docs` fails naming the forge
