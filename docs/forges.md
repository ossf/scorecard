# Code forges

Scorecard scans repositories on several code forges. This document
says how a forge is added, how it becomes supported, and how support
ends. Each step has written criteria and is recorded in one tracking
issue, so anyone can see why a forge has the status it does.

## Forges and tiers

<!-- begin: forge table, generated from internal/forge by make generate-docs -->

| Forge | Tier | Hosts matched without a request |
| --- | --- | --- |
| GitHub | supported | `github.com`, `GH_HOST` |
| Azure DevOps | experimental | `dev.azure.com`, `*.visualstudio.com` |
| GitLab | supported | `gitlab.com`, `GL_HOST`, hosts containing `gitlab.` |
| Gitea | experimental | `codeberg.org`, `GITEA_HOST`, `FORGEJO_HOST` |

<!-- end: forge table -->

- **Proposed:** an issue asks for the forge. No code is merged.
- **Experimental:** the client is merged and runs only when
  `SCORECARD_EXPERIMENTAL` is set.
- **Supported:** the client runs by default.
- **Deprecated:** the client runs only when `SCORECARD_EXPERIMENTAL` is
  set, prints a warning whenever a repository resolves to the forge,
  and is removed in a later release.

Work to move a forge between tiers falls on that forge's contributors.
The one recurring maintainer task is closing forge proposals that won't
move forward, as described below.

GitHub and GitLab were supported before these rules existed. The
criteria about how a forge entered (gating, the method matrix, the
recorded decision) don't apply to them. Every other criterion does, and
a gap becomes a tracked work item for that forge, not a demotion.

## Proposing a forge

Open a [proposal](https://github.com/ossf/scorecard/issues/new/choose)
with the kind "New forge". It states:

1. The hosts it covers: a SaaS host, self-hosted instances, or both,
   and how Scorecard tells them apart from other forges.
2. The API: documentation, authentication, token scopes, rate limits,
   and for self-hosted forges the supported versions.
3. How the client fetches repository files, and that it can fetch them
   at a given commit.
4. Public repositories tests can use, with a known-good and a
   known-bad example for at least one check.
5. Projects that would use it, linked.
6. For every method of `clients.RepoClient`, whether the forge API can
   supply it.
7. The checks the first pull request enables, and the ones it leaves
   out.

The proposal moves forward when a maintainer agrees, on the issue or on
the first client pull request, to review the client. Maintainers close
a proposal that won't move forward, with the reason.

## Entering as experimental

The client pull request meets all of these:

1. **Gated.** The forge's registry entry is experimental, so it
   resolves only with `SCORECARD_EXPERIMENTAL`.
2. **Enters through the registry.** Host matching, parsing, and client
   construction are one registry entry. Existing GitHub, GitLab, and
   Azure DevOps URIs resolve as before; the pull request says which
   forge wins if hosts can collide.
3. **Credentials stay on their instance.** A token configured for one
   instance is never sent to another. The pull request lists any hosts
   the client reaches besides the forge's own.
4. **Honest gaps.** A method the forge can't serve returns
   `clients.ErrUnsupportedFeature`, not an empty result or a constant a
   check would read as evidence. `LocalPath` is the exception: every
   remote client must provide a real local snapshot.
5. **Checks enabled on purpose.** The forge declares a status for every
   check. For each check, the pull request lists the methods it calls
   and why it's enabled or not.
6. **One end-to-end test through `scorecard.Run` or the built CLI.** At
   least one check runs on a real public repository of the forge,
   appears in the results, and scores other than -1.
7. **Method matrix.** Each `RepoClient` method is implemented, partial
   (with the fields it can't fill), or unsupported (with the reason:
   the forge lacks it, the token lacks permission, not implemented yet,
   or approximated).
8. **Passes the shared client suite.** The scanned files match the
   reported commit, a failed download is an error, and closing the
   client removes its files.

Until a shared extractor exists, a new client also limits archive size
and entry count.

## Graduating to supported

The forge's contributors open a graduation issue with each item linked
to evidence:

1. **e2e against `main`.** e2e specs cover every enabled check and run
   against `main` at least weekly. A failure reaches the maintainers
   through an auto-filed issue or a team notification.
2. **Per-check validation.** Each enabled check has a known-good and a
   known-bad repository, and the scores match practice. Forge-specific
   scoring bugs are triaged. Differences from GitHub behavior are
   documented and tracked.
3. **Support status is generated.** The README check table and
   `docs/checks.md` show the forge's column, generated from its
   declarations.
4. **Skipped checks are documented.** Checks that don't run on the
   forge are listed with the reason.
5. **Publishing documented.** The docs say whether the weekly scan and
   `api.scorecard.dev` cover the forge, and which checks they disable.
6. **A decision is recorded.** Maintainers approve on the graduation
   issue, and the pull request that removes the gate links to it.

A forge can stay experimental indefinitely. Nothing is reviewed until
its contributors ask.

## Deprecation

Deprecation starts only on an event, never on a schedule. Any of these
can open a deprecation issue:

- The forge's e2e keeps failing on `main`, for a reason other than an
  expired CI credential, with no open fix.
- A bug blocks every scan on the forge, and no one takes the fix.
- A forge API change breaks the client, and no one takes the fix.
- The forge shuts down.

Maintainers decide the timing on the deprecation issue. A release
announces the deprecation and puts the forge behind
`SCORECARD_EXPERIMENTAL` (or keeps it there). A later release removes
the client unless someone meets the criteria again.

## Per-check status

Each check has one status on each forge:

| Status | Runs | Meaning |
| --- | --- | --- |
| runs | yes | Validated on the forge. |
| runs with documented gaps | yes | Runs; the check's documentation says what differs. |
| experimental | only with `SCORECARD_EXPERIMENTAL` | Being validated. |
| not applicable | no | The concept doesn't exist on the forge, such as GitHub Actions workflows. |
| not supported | no | The client can't serve the check yet. |

A check that doesn't run on a forge is reported as inconclusive (-1)
with the reason, so readers can see what was left out.
