# check-registry: Spec Delta

## ADDED Requirements

### Requirement: Generated Support Columns

The README check table SHALL have one status column per registered
repository type, generated from the per-type check status. Each cell
SHALL hold one of the five statuses. A cell whose status is runs with
documented gaps SHALL link the check's gap text. `make validate-docs`
SHALL fail when the table differs from the declarations.

#### Scenario: Every registered type has a column

- **WHEN** the README check table is generated
- **THEN** it has GitHub, GitLab, Azure DevOps, and local columns

#### Scenario: Former Validating cells

- **WHEN** the GitLab column is generated
- **THEN** no cell reads "Validating"
- **AND** checks not yet validated on GitLab read "runs with documented
  gaps", with gap text linking issue #3067

#### Scenario: Hand-edited table

- **WHEN** a README support cell is edited by hand
- **THEN** `make validate-docs` fails naming the check and repository
  type
