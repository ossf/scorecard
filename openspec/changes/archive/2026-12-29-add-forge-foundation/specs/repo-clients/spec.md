# repo-clients: Spec Delta

## REMOVED Requirements

### Requirement: Repository URI Resolution Order

**Reason**: Replaced by host-based detection. Trying forges in turn
and falling through to GitLab no longer describes resolution, and the
exported Go entry point used a different order.
**Migration**: See `Forge Resolution` and `Forge Host Conflicts`. GitHub
and GitLab URIs resolve as before. Azure DevOps URIs without
`SCORECARD_EXPERIMENTAL`, and malformed URIs on a known host, now fail
with that forge's error. A self-managed GitLab host that doesn't
contain `gitlab.` needs `GL_HOST`.

## MODIFIED Requirements

### Requirement: Azure DevOps Repository URI Parsing

The Azure DevOps client SHALL accept, with or without an `https`
scheme, `dev.azure.com/<org>/<project>/_git/<repo>`,
`<org>.visualstudio.com/<project>/_git/<repo>`, and
`<org>.visualstudio.com/DefaultCollection/<project>/_git/<repo>`, and
SHALL normalize all forms to host `dev.azure.com`. A non-`https`
scheme, an explicit port, a wrong segment count, or a missing `_git`
segment MUST be rejected.

#### Scenario: visualstudio.com form

- **GIVEN** `SCORECARD_EXPERIMENTAL` is set
- **WHEN** the input is `contoso.visualstudio.com/proj/_git/repo`
- **THEN** the repository URI is `dev.azure.com/contoso/proj/_git/repo`

#### Scenario: Malformed Azure DevOps URI

- **GIVEN** `SCORECARD_EXPERIMENTAL` is set
- **WHEN** the input is `dev.azure.com/contoso/proj/repo`
- **THEN** the CLI fails with "unable to parse Azure DevOps repository
  URI"

### Requirement: Repository File Retrieval

Remote clients SHALL fetch repository contents once, on first file
access, as an archive extracted to a temporary directory. GitHub and
GitLab use a gzipped tarball and Azure DevOps a zip. The GitHub client
SHALL instead clone with depth 1 when git file mode is selected
(`--file-mode=git`, `WithFileModeGit`); other clients ignore the file
mode. Validation of the `--file-mode` value is defined in `cli`.

#### Scenario: Default archive mode

- **WHEN** a GitHub repository is scanned without `--file-mode`
- **THEN** the repository tarball for the requested commit is downloaded

#### Scenario: Git file mode

- **WHEN** a GitHub repository is scanned with `--file-mode=git`
- **THEN** files are read from a depth-1 clone of the repository

### Requirement: Archive Extraction Safety

When extracting a tarball, the client SHALL strip the archive's
top-level directory and skip symlinks and zero-length files. It MUST
abort when an entry would resolve outside the destination. An Azure
DevOps zip extraction MUST also abort on any entry over 100 MB. When
the download or extraction fails, file listing, file reading, and
local path lookup MUST return an error, unless the repository has no
commits.

#### Scenario: Path traversal entry

- **WHEN** a tarball entry resolves outside the extraction directory
- **THEN** extraction fails with a ZipSlip path error

#### Scenario: Tarball not found

- **GIVEN** a repository with commits
- **WHEN** the tarball download returns HTTP 404
- **THEN** file listing returns an error naming the download failure
- **AND** the scan ends before any check is scored on an empty tree

#### Scenario: Missing tarball for an org .github repository

- **GIVEN** an organization `.github` repository with no commits
- **WHEN** Security-Policy reads files through the organization
  repository client
- **THEN** the client lists no files without an error
- **AND** no message is logged

#### Scenario: Oversized zip entry

- **WHEN** an Azure DevOps zip entry exceeds 100 MB
- **THEN** extraction fails with a "file too large, possible zip bomb"
  error

#### Scenario: Corrupted or truncated archive

- **WHEN** the archive is corrupted, or the connection drops while it
  downloads
- **THEN** file listing returns an error

### Requirement: GitLab Platform Behavior

The GitLab client SHALL download the archive from
`https://<host>/api/v4/projects/<id>/repository/archive.tar.gz` and
SHALL add a synthetic file `gitlabscorecard_flattened_ci.yaml` holding
the merged CI configuration from the CI lint API. Contributors, branch
lookups, releases, code search, and commit search MUST return an
unsupported feature error when the commit is not `HEAD`. Creating an
OSS-Fuzz client MUST also return one.

#### Scenario: Merged CI file

- **WHEN** files are listed for a GitLab project
- **THEN** the list includes `gitlabscorecard_flattened_ci.yaml`

#### Scenario: Pipeline status mapping

- **WHEN** check runs are listed for a ref
- **THEN** GitLab pipeline statuses are mapped to check run statuses,
  for example `running` to `in_progress` and `failed` to `completed`
  with conclusion `failure`

#### Scenario: Merge requests at a pinned commit

- **WHEN** commits are listed for a commit other than `HEAD`
- **THEN** a warning on stderr says merge requests may be missing

## ADDED Requirements

### Requirement: Forge Resolution

Every entry point that resolves a repository argument (the CLI,
`serve`, `conformance`, and `checker.GetClients`) SHALL resolve it the
same way. The system SHALL match the URI's host against each forge's
built-in and configured hosts, with no network request. When no host
matches, the system MUST return an error naming `GH_HOST` and
`GL_HOST`, and MUST NOT send a request to the host.

#### Scenario: GitHub host is matched without a request

- **WHEN** the user runs Scorecard with `--repo=github.com/ossf/scorecard`
- **THEN** the repository is treated as a GitHub repository
- **AND** no request is sent to resolve the forge

#### Scenario: GitLab host is matched without a probe

- **WHEN** the repository argument is `gitlab.com/gitlab-org/gitlab`
- **THEN** the repository is treated as a GitLab repository
- **AND** no project list probe is sent

#### Scenario: Configured GitLab host

- **GIVEN** `GL_HOST=https://git.example.com`
- **WHEN** the repository argument is `git.example.com/group/project`
- **THEN** the repository is treated as a GitLab repository
- **AND** no project list probe is sent

#### Scenario: Unknown host

- **GIVEN** `GH_HOST` and `GL_HOST` are unset
- **WHEN** the repository argument is `code.example.org/group/project`
- **THEN** the CLI fails with an error stating no forge matches the
  host, naming `GH_HOST` and `GL_HOST`
- **AND** no request is sent to `code.example.org`

#### Scenario: Same order in the Go API

- **GIVEN** `GH_HOST=ghe.example.com`
- **WHEN** `checker.GetClients` is called for
  `ghe.example.com/owner/repo`
- **THEN** a GitHub client is returned
- **AND** no request is sent to resolve the forge

### Requirement: Forge Host Conflicts

A configured host (`GH_HOST`, `GL_HOST`) SHALL take precedence over a
forge's own hosts, which SHALL take precedence over a host pattern such
as one containing `gitlab.`. The forge with the strongest match SHALL
handle the URI, and its parse error MUST be final. Two forges matching
equally MUST fail with an error naming both. An experimental forge's
host without `SCORECARD_EXPERIMENTAL` MUST fail naming the variable.

#### Scenario: Malformed URI on a known host

- **WHEN** the repository argument is `https://gitlab.com/onlyowner`
- **THEN** resolution fails with the GitLab parse error
- **AND** no other forge is tried

#### Scenario: Host configured twice

- **GIVEN** `GH_HOST=git.example.com` and
  `GL_HOST=https://git.example.com`
- **WHEN** the repository argument is `git.example.com/owner/repo`
- **THEN** resolution fails naming GitHub and GitLab

#### Scenario: Azure DevOps organization named like GitLab

- **GIVEN** `SCORECARD_EXPERIMENTAL` is set
- **WHEN** the repository argument is
  `https://teamgitlab.visualstudio.com/project/_git/repo`
- **THEN** the repository is treated as an Azure DevOps repository

#### Scenario: Azure DevOps URI without the experimental flag

- **GIVEN** `SCORECARD_EXPERIMENTAL` is unset
- **WHEN** the repository argument is a `dev.azure.com` URI
- **THEN** resolution fails with an error naming Azure DevOps and
  `SCORECARD_EXPERIMENTAL`
- **AND** no request is sent to `dev.azure.com`

### Requirement: Local Snapshot Contract

After the first file access, every remote client SHALL report as its
local path an absolute path to an existing directory holding exactly
the files it lists. Closing the client SHALL remove that directory.
This applies to GitHub, GitLab, Azure DevOps, and any forge added
later. The local directory client reports the scanned directory and
removes nothing.

#### Scenario: GitLab local path

- **WHEN** a GitLab project is scanned
- **THEN** the local path is an absolute path to the extracted files
- **AND** Vulnerabilities passes that path to OSV-Scanner

#### Scenario: Cleanup on close

- **WHEN** a GitLab, GitHub, or Azure DevOps client is closed after
  reading files
- **THEN** its temporary directory no longer exists

### Requirement: Scanned Files Match the Reported Commit

When a remote client is initialized for `HEAD`, it SHALL resolve `HEAD`
to one commit SHA, SHALL list that commit first, and SHALL fetch file
contents at that commit. Operations that are supported only at `HEAD`
SHALL stay available. When initialized for a specific SHA, the client
SHALL fetch files at that SHA, as today.

#### Scenario: Push during a scan

- **GIVEN** a GitHub, GitLab, or Azure DevOps repository scanned at
  `HEAD`
- **WHEN** a new commit is pushed after commit listing and before the
  archive download
- **THEN** the files come from the commit reported in
  `Result.Repo.CommitSHA`

#### Scenario: HEAD-only operations after pinning

- **WHEN** a GitHub repository is scanned at `HEAD`
- **THEN** releases, issues, and branch lookups still succeed
