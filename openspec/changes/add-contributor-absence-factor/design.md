# Design

Use an optional client interface so future hosts can supply ranked historical
aggregates without changing existing clients or the Contributors check. GitHub
combines the default-branch revision and commit count in GraphQL and obtains one
REST contributors page because GraphQL lacks that ranked aggregate.

The probe validates ranked counts and computes the smallest number of people
reaching ceil(total/2). Multiplicities bound storage even for large repositories.
Unidentified counts are concentrated into one assumed person or dispersed into
single-commit people. A truncated tail is packed at the last observed count for
the lower factor and dispersed for the upper factor. This relies on the host's
ranked records representing distinct contributors; aliases beyond the retrieved
page cannot be resolved. Complete responses below half are insufficient evidence.

The evaluator validates the single finding and its outcome against its bounds.
It scores only when both bounds occupy the same score band. Reasons report the
number of displayed contributors and their actual share. Contributor details
use name(count) entries and the displayed sum out of the total. Details use Warn,
except that a score of 10 uses Info. Inconclusive explanations remain separate
Warn details, while exact and bounded factors remain in structured findings.

All scans use the standard runner without changes to pkg/scorecard/scorecard.go.
Startup still obtains revision metadata from commit history and sets up repository
files. Check-mode annotations use the usual file reader. The collector itself
uses only aggregate requests and caches evidence and errors within the scan.
After startup succeeds, aggregate failures become check runtime-error results;
direct probe runs propagate the collector error. Startup errors and empty
repositories retain their existing behavior, and cleanup follows the standard
scan lifecycle.

The requirement that isolated scans avoid commit history and checkout downloads
was explicitly relaxed. No check-specific startup or remote annotation path is
needed, and the runner does not identify this check or its probe by name.
