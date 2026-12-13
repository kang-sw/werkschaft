# Session archive directional compatibility fixture

From the repository root, extract the stable source without switching branches:

```sh
mkdir -p .tests/t2-old
git archive v0.55.6 agents-plugin-tool | tar -x -C .tests/t2-old
sh agents-plugin-tool/internal/wsdashboard/testdata/t2/roundtrip.sh
```

Run Go commands on the configured verification host. Sync `agents-plugin-tool`
and `.tests` together. The script compiles package-internal tests against both
source versions; it does not emulate old pruning with new code. Override
`OLD_MODULE` only to point at another already-extracted stable module.
The directory is disposable and must never contain real user state.

The script runs four independent seed → old write/prune → new reopen scenarios:
SQLite and file layout modes, each within and beyond the default 180-day
retention. The old harness calls the actual daemon prune core, registry fallback,
missing-index-row persistence, and loaded rail-layout apply/prune. It verifies
three deletions beyond retention, none within, and preservation of hot non-ended
hosted leads, sibling archive bytes, a board sentinel, cold layout anchors and
cold-only scope, explicit new unstar/delete, and old hot stars.

File mode deliberately leaves metadata.sqlite intact but unopened by the old
harness. After cutover, file edits remain in rail-layout.json and do not override
SQLite on new reopen. SQLite mode proves hot edits survive in authoritative
layout. Archival itself requires SQLite; a file-only daemon disables archival.

Fixture inputs use `-args -t2.dir=... -t2.mode=sqlite|file
-t2.age=within|beyond -t2.phase=seed|verify`: package TestMain strips unaudited
WS_* environment variables. Ordinary tests skip the external roundtrip.
Each test invocation owns its opened stores; processes close before the next
version opens the same directory.

Measurements run separately (non-race, supporting Linux evidence):

```sh
cd agents-plugin-tool
go test -tags timing -count=1 -v -run '^TestArchivePhase1' ./internal/wsdashboard
```

No wall-time thresholds are asserted. The 7,515-directory migration excludes
fixture construction. Classification/move batch means are logged separately.
Startup compares the SQLite snapshot loader and a hot directory listing before
and after migration, rather than claiming full daemon readiness timings. This
fixture contains no agent records; zero decoded records is not evidence about
runner record hydration. I/O counts are existing wsstate wrapper counts, not a
syscall trace: raw os.Stat calls, directory-entry Info, flock and SQLite internal
I/O are excluded. Rename attempts use the archive rename seam. Transaction
counts are source-derived: ArchiveBegin and ArchiveCommit each use one durable
transaction per group; intent writes share ArchiveBegin (no extra transaction).
For 7,015 singleton archives that is 14,030 durable archive transactions, plus
118 classification checkpoints and eight final pending-hot cleanup checkpoints
(14,156 migration durable transactions, excluding fixture setup). Relaxed
catalog refresh writes are additional and are not included in this count.
