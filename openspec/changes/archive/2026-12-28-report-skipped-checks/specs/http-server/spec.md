# http-server: Spec Delta

## MODIFIED Requirements

### Requirement: Request Defaults

The system SHALL default an empty `commit` to `HEAD` and an empty
`file_mode` to `archive`. An empty or absent check list SHALL select
every check that applies to the commit. At a non-`HEAD` commit, a
requested check without commit-based support SHALL fail the request
with status 500 and a body beginning `GetEnabled:`. Checks unsupported
on the repository's type SHALL be reported as defined in
`check-registry`. The GitHub integration override, defined in `cli`,
SHALL replace the requested `checks`.

#### Scenario: No checks requested

- **WHEN** a client posts `{"repo": "owner/repo"}`
- **THEN** the server runs every check supported for a GitHub repository
  at `HEAD`

#### Scenario: Check not supported on the host

- **GIVEN** a requested check does not support GitLab repositories
- **WHEN** a client requests that check for a GitLab repository
- **THEN** the check appears in the result with score -1 and a reason
  naming GitLab

#### Scenario: Default set at a non-HEAD commit

- **WHEN** a client posts `{"repo": "owner/repo", "commit": "<sha>"}`
- **THEN** the server runs only the checks that support commit-based
  analysis

#### Scenario: Explicit check without commit support at a non-HEAD commit

- **GIVEN** a check that does not support commit-based analysis
- **WHEN** a client requests that check with a `commit` other than
  `HEAD`
- **THEN** the server responds with status 500 and a body beginning
  `GetEnabled:` that contains `Unsupported RequestType`

#### Scenario: GitHub integration override replaces requested checks

- **GIVEN** the internal GitHub integration check override is active
- **WHEN** a client posts `{"repo": "owner/repo", "checks": ["License"]}`
- **THEN** the server selects checks from the override list instead of
  `License`
