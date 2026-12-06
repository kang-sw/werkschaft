# Code-mode filesystem integration and batch measurement

Phase 2 verification for `261206-feat-code-mode-shared-fs-and-raw-blobs`,
against implementation base `db530851f`, on December 6, 2026.

## Integration fixtures

| Harness | Worker fixture | Hosted lead fixture |
|---|---|---|
| Claude | `cmd/ws-mcp` real wsagent launch binding + HTTP proxy | Same proxy, live `PerCallAuthority`; next inner write refused after lowering |
| Codex | Same launch-binding proxy | Same live-lead proxy, including lowering |
| AGY | Same launch-binding proxy; successful combined batch | Same live-lead proxy; no common write level, inner write refused |
| Pi (`pi-rpc`) | Same launch-binding proxy | Same live-lead proxy, including lowering |
| Werk | Not needed for this lead approval contract | `mcp.ServerOptions` stdio-to-HTTP bridge + real Werk agent `RecordFileCall` / `ApproveFileCall` |

External fixtures replace the harness process with `externalHTTPBackend`,
retaining each built-in registration's lifecycle, tool aliases and real
wsagent token binding. They do not launch proprietary harness binaries. The
combined script globs JSON, reads and parses its JSON content, edits the
discovered file with its returned hash, then writes `ws.blob("B")`. Both
resulting files are compared byte for byte. The blob contains backticks,
`${...}`, newlines and backslashes. Scripts use the connection's advertised
names: dotted for Claude/Codex/Werk, sanitized for AGY/Pi.

The Werk bridge has an allowing approver and the real active model-call
boundary; one approval covers the edit and write, recorded as
`blob-batch#3` and `blob-batch#4`. This complements the existing refusal,
direct-call, forged-call and interrupted-recovery coverage.

`TestExternalWorkerDoFSLiveGrantsAndLaunchAuthority` uses one persistent proxy
connection per worker. A child worktree and a sibling path within the parent's
root let the parent grant legitimate reach outside the child's worktree.
The next inner write succeeds after a write-path grant, and revoke refuses
the next write without changing the previously written bytes. A read-only
worker granted both that path and `workdir-write` reports
`pending-idle-restart` and continues refusing inner writes.

Existing tests deliberately reused instead of duplicated:

- `internal/mcp/fs_projection_test.go`, `TestFSProjectionDirectAndInner`:
  read-only inner read/grep/list/glob execution; static and runtime write/edit
  refusal; `ws/doc` read/write visibility; code-mode-off direct writes,
  non-cutover hidden reads, and cutover direct reads; Pi read-only reads with
  exec cutover both on and off.
- `TestFSProjectionLeadLoweringKeepsDirectReads`: projection after lowering.
  The new proxy test additionally checks this against the real resolver and
  refuses the next inner write.
- `cmd/ws-mcp/external_lead_fs_test.go`: initial discovery and direct lowering.
- `internal/wsagent/mcp_session_test.go`: binding shape, admission ordering,
  immutable worker launch authority.
- `internal/mcp/do_fs_write_test.go`, `internal/werk/do_file_calls_test.go`,
  `internal/werk/mcpclient_code_mode_test.go`: approval lifetime, identities,
  audit, direct calls and recovery.

## Reproduction and latency

From `agents-plugin-tool`:

```sh
env -u WS_MCP_NAMESPACE DEVENV_FS_BATCH_MEASURE=1 go test -tags timing \
  -count=1 -v -timeout 4m -run '^TestDoFSBatchMeasurement$' ./cmd/ws-mcp
```

Both the `timing` build constraint and the environment flag are required.
The flag avoids the `WS_` prefix because this package's `TestMain` scrubs
inherited WS session authority. Default suites do not include this test.

Host: macOS (`darwin/arm64`), Go 1.26.2, unprivileged local process. This is
supporting evidence; no Windows machine with heavy security software was
available. `fs_usage` / `dtruss` require unavailable privileges.

Action: glob a flat 20-file fixture tree with normal ignore handling, read
10 files as JSON, and edit five existing files. The Codex worker uses the real
wsagent launch binding, HTTP proxy, and exec-cutover read surface so exactly
the same FS operations can be called directly and inside `do`. Both routes
validate discovery and reads and verify all 20 files after the action.
Fixture construction, resetting the five edited files, and final inspection
are outside the measured interval. One warm action per route precedes 11
alternating samples per route; connection, catalog, authority and protection
caches are warm. Timing spans the first HTTP request through the final reply
after synchronous publication on disk. It includes transport and parsing,
and excludes model/provider round trips and operator think time.

| Action route | Outer MCP calls | FS calls | p50 latency |
|---|---:|---:|---:|
| Individual direct calls | 16 | 16 | 14.350875 ms |
| One `ws/do` batch | 1 | 16 | 27.509708 ms |

Sorted direct samples (ms): 13.978958, 14.067, 14.128750, 14.208708,
14.311375, 14.350875, 14.769375, 14.997208, 15.189542, 15.978750,
18.437708.

Sorted batch samples (ms): 26.115250, 26.253541, 26.450833, 26.600125,
26.823167, 27.509708, 27.836500, 29.617333, 38.369916, 38.710459,
41.561500.

The local batch takes about 1.92 times the direct latency while reducing
outer calls from 16 to one. This does not establish a latency improvement or
an antivirus benefit: the batch still performs every filesystem action and
adds code validation, VM execution and inner auditing. Real model turns and
remote transport are outside this fixture.

## Source-derived file-operation trace

There is no injectable operation counter at the wsfs/MCP payload access seam.
`wsstate.FileIOCounters` covers its explicit wrapper sites, while this payload
path uses `os.Open`, `io.ReadAll` and `unix.Openat` directly. Using that counter
alone would incorrectly miss payload I/O. The permitted fallback here is a
documented trace of calls in the exercised source path, not runtime syscall
measurement. Counts below are **selected file-operation lower bounds per
complete action**, identical for direct and batch routes; they are not total
OS file syscalls or counts measured on Windows.

The measured canonical fixture parent needs ten opens per pinned directory
walk (`D=10`, logged by the test). There is one visited fixture directory,
20 matching regular JSON files, the git-init `info/exclude` file, no local
`.gitignore`, and five changed existing targets. Each file fits one content
buffer. A full stream scan is counted once, not once per kernel read or EOF.

| Path | Opens / openat | Full content scans | Writes | Renames | ReadDir calls | Mkdirat | Directory unlinkat |
|---|---:|---:|---:|---:|---:|---:|---:|
| Glob 20 files | 22 | 1 | 0 | 0 | 2 | 0 | 0 |
| Ten JSON reads | 10 | 10 | 0 | 0 | 0 | 0 | 0 |
| Five scoped edits | 175 | 5 | 5 | 5 | 0 | 5 | 5 |
| **Per action, either route** | **207** | **16** | **5** | **5** | **2** | **5** | **5** |

Selected operation sum: **245 for individual direct calls; 245 for one
batch**, with no payload-I/O reduction. For a different fixture path depth,
the sum is `95 + 15*D`.

Trace derivation (paths relative to `agents-plugin-tool`):

1. `internal/mcp/server_fs.go`, `fsGlob` / `fsWalk`: one directory open,
   two bounded `ReadDir` calls (entries then EOF), 20 matching-file opens
   for handle protection. `internal/mcp/fs_gitignore.go`,
   `initialIgnore` / `readIgnoreInput`: one open and full scan of
   `.git/info/exclude`. Missing `.gitignore` inputs stop at their stat.
2. `server_fs.go`, `fsReadJSON`: one open and one streaming full-file
   hash/content scan per read, ten of each.
3. `internal/wsfs/files.go`, `Edit` -> `pinForWrite` -> `inspect(true)`
   -> `commitFile` -> `commitReplacement`: per edit, three parent walks
   (`pinForWrite`, the precommit `checkParent`, and the postwrite
   `checkParent`), thus `3*D` opens; one target inspection open and full
   read; two destination verification opens; one staging-directory open;
   one temporary-file open; one `tmp.Write`; one publication rename.
   That is `3*D+5 = 35` opens per edit, or 175 for five edits.
4. `internal/wsfs/mutation_staging_darwin.go` creates one private directory
   per existing-file replacement and removes it after publication.
   `file_intent_unix.go`, `publishMutationTemp`, uses `unix.Renameat` for
   these existing targets. The new-file link/unlink publication branch is
   not exercised by this measurement.

Excluded from this selected-operation trace: closes, stat/lstat and
`EvalSymlinks` probes, descriptor metadata/ACL reads and writes, flock,
protection identity probes, session/config/SQLite/audit store operations,
background daemon work, failed/missing-path metadata probes and any
additional kernel calls inside a stream scan or `ReadDir`. In particular,
batch inner audit rows can add store work; 245 must not be presented as a
whole-process total or proof of equal total I/O. No production instrumentation
or persistence behavior was changed for this measurement.

## Verification

All commands ran from `agents-plugin-tool`; their full output was read.

- `go build ./...`: passed, no output.
- `go vet ./cmd/ws-mcp ./internal/werk`: passed, no output.
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...`: passed, no output.
- Focused new tests (`TestExternalWorkerDoFS*`,
  `TestExternalLeadDoFSBatchAndLowering`, `TestMCPClientWerkDoFSBlobBatch`):
  passed in both touched packages.
- Focused regression run of `TestFSProjection*`, `TestDoFileWrite*`,
  `TestFileWriteDirectApprovalRemainsPerCall`, the new integration tests,
  and `TestTestwaitRatchet`: passed across `cmd/ws-mcp`, `internal/werk`,
  `internal/mcp`, and `internal/wstestutil`.
- The opt-in `timing` measurement command above: passed and produced all
  22 recorded samples. No elapsed-time threshold is asserted.
- One asynchronous run of
  `env -u WS_MCP_NAMESPACE go test -short -count=1 -timeout 25m ./cmd/ws-mcp ./internal/werk ./internal/mcp`,
  retaining unfiltered output before the requested grep filter:
  `cmd/ws-mcp` passed (16.005 s), `internal/werk` passed (7.170 s), and
  `internal/mcp` completed (760.268 s) with only the two previously declared
  baseline failures: `TestConfigRegisteredAgentProfile` and
  `TestConfigRegisteredAgentProfileRefusesAbsentBackend`, both rejecting
  builtin `agent.profile.lead-werk`'s `permission_mode: "full-access"`.
  Overall command exited 1 because of those baseline failures.
  The run survived the planned daemon restart; `exec.tail` confirmed it was
  still running, so no duplicate run was launched. The complete 54,812-byte
  unfiltered log was read after completion.

No production defect was exposed, so this leaf changes tests and evidence
only. Existing projection assertions were cited and run rather than copied.
The AGY hosted-lead limitation and the missing Windows/security-scanner
baseline remain as declared in the assignment. Native harness binary probes,
Phase 3 cutover work, and whole-process syscall instrumentation are outside
this leaf.
