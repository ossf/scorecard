# policy: Spec Delta

## MODIFIED Requirements

### Requirement: Check Selection From a Policy

When a policy is supplied and `--checks` is not, the system SHALL run
every check named in the policy, regardless of its mode. It SHALL skip
any check that does not support the required request types (for
example `--local` or a non-HEAD `--commit`). A named check that does
not support the repository's type SHALL be reported as defined in
`check-registry`. When `--checks` is supplied, it MUST take precedence
over the policy for selecting checks.

#### Scenario: Policy selects checks

- **GIVEN** a policy naming Token-Permissions, Branch-Protection, and
  Vulnerabilities
- **WHEN** a user runs without `--checks`
- **THEN** exactly those three checks run, including the disabled one

#### Scenario: Unsupported check skipped

- **GIVEN** `ENABLE_SARIF` is set and a policy lists License and
  Maintained
- **WHEN** a user scans a local directory with `--local`
- **THEN** License runs
- **AND** Maintained is skipped because it does not support file-based
  requests

#### Scenario: Check unsupported on the repository type

- **GIVEN** a policy naming License and Signed-Releases
- **WHEN** a user scans a GitLab repository without `--checks`
- **THEN** License runs
- **AND** Signed-Releases appears with score -1 and a reason naming
  GitLab
