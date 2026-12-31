# public-go-api: Spec Delta

## MODIFIED Requirements

### Requirement: Repository-Specific Client Creation

When no repository client is supplied with `WithRepoClient`, `Run` SHALL
create the client that the forge registry defines for the repository's
type: a local-directory client for `*localdir.Repo`, a GitHub client for
`*githubrepo.Repo`, a GitLab client for the repository host for
`*gitlabrepo.Repo`, and an Azure DevOps client for
`*azuredevopsrepo.Repo`. A repository type with no registry entry MUST
make `Run` return an error.

#### Scenario: Default GitLab client

- **WHEN** `Run` is invoked with a `*gitlabrepo.Repo` and no
  `WithRepoClient`
- **THEN** `Run` creates a GitLab client for that repository's host

#### Scenario: Local directory client

- **WHEN** `Run` is invoked with a `*localdir.Repo` and no
  `WithRepoClient`
- **THEN** `Run` creates a local-directory client

#### Scenario: Unregistered repository type

- **WHEN** `Run` is invoked with a repository type that has no registry
  entry and no `WithRepoClient`
- **THEN** `Run` returns an error naming the repository type
