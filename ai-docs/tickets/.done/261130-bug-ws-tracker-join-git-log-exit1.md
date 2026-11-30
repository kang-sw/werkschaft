---
title: "트래커 Join의 git log exit 1 수정, 3분 타임아웃 및 경량화, O(N) Git 읽기 배치 최적화"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 046cdfdde7207c24
sage-review-completeness-reviewed: 046cdfdde7207c24
completed: 2026-12-01
---

# Fix tracker Join diagnostics and batch ledger history reads

## Background

### Problem and scope

Tracker Join has been reported to fail with a Git `log` exit status of 1. The
owner handoff `handoff-20261130-v0541-and-warm-swap` records the symptom
and the implementation decisions. The originating Git stderr, repository
state, and cancellation state are unavailable in that record. Exit status 1
alone cannot distinguish a Git failure from a failure near cancellation. The
code below establishes how the failure can reach the caller and where to
capture the missing evidence. Source line references are from `d7f531743`;
abbreviated source paths below are relative to
`agents-plugin-tool/internal/`.

1. **Dashboard Join is remote registration.** The dashboard forwards register
   requests to the tracker host and returns the error string with HTTP 422
   (`wsdashboard/tracker_routes.go:227`, `:251–262`). Its write context
   deliberately detaches from the HTTP request cancellation. The host calls
   `wstracker.Register` for a remote and `wstracker.Create` for a local store
   (`wstrackerhost/host_register.go:139–165`). The `tk:register` command also
   reaches that host, with a three-minute caller deadline already present
   (`mcp/tracker_tools.go:27–29`, `mcp/tracker_update.go:123–154`). The
   Go API `wstracker.Join` instead wraps the local `wsledger.Join` path
   (`agents-plugin-tool/internal/wstracker/veto.go#L69-L73`,
   `agents-plugin-tool/internal/wsledger/store.go#L299-L321`). Fix the
   production registration path and exercise the direct Join constructor
   where they share ledger behavior.
2. **The register flow runs Git history and signature reads.** With the store
   locked, `wsledger.Register` initializes the clone, fetches, refreshes the
   ledger, loads its known own ref, and calls `joinLocked`. It then attempts
   the applicable ledger and wiki pushes, refetches, refreshes, checks whether
   the ID was taken, and runs `afterOpen`
   (`agents-plugin-tool/internal/wsledger/remote.go#L728-L810`). A new join
   writes the signed commit, claims the ID with compare-and-set, updates
   the member stream, journals the event, and refreshes
   (`wsledger/store.go:685–731`). Both the stream/claim
   patch reader and the signature reader execute `git log` and propagate
   runner failures (`wsledger/gitio.go:459–483`, `:702–725`). A log failure
   can abort registration before publication or after the remote holds
   the registration. Once `Register` records a confirmed member-stream push,
   failures have a distinct recovery path through `PushedError` and
   `RemoteHeldError`
   (`agents-plugin-tool/internal/wsledger/remote.go#L775-L808`,
   `agents-plugin-tool/internal/wstrackerhost/host_register.go#L149-L181`,
   `agents-plugin-tool/internal/mcp/tracker_update.go#L141-L153`).
   `pushAll` can also return a confirmed member-stream push alongside a local
   bookkeeping error, but `Register` currently checks the error before
   recording the landing. A claim can land before the member stream
   (`agents-plugin-tool/internal/wsledger/remote.go#L568-L608`).
3. **The runner has partial diagnostics today.** `gitRepo.run` delegates to
   the configured `wsgit.Runner` (`wsledger/gitio.go:23–31`). The host
   normally injects its own `batchRunner` (`wstrackerhost/host.go:155–161`,
   `:180–187`). It uses `CombinedOutput` and already calls `gitbatch.Bound`
   (`wstrackerhost/runner.go:35–67`). Direct ledger callers default to
   `wsgit.ExecRunner` with `GitEnv` (`wsledger/store.go:201–206`), which
   also uses `CombinedOutput` but has no process-tree bound in
   `wsgit/git.go:31–55`. Both runners already include any combined text on
   command failure. Neither identifies stderr independently or preserves
   `ctx.Err()` as a cause when Git returns a process error. A successful Git
   diagnostic can also be mixed into parser input. On Windows,
   `gitbatch.Bound` covers the Git redirector and descendants with
   `execjob.KillTree` (`gitbatch/gitbatch.go:17–26`,
   `gitbatch/proc_windows.go:11–23`). Reuse that behavior on the missing
   path. The current host runner binding cannot by itself explain the
   reported failure.
4. **Veto discovery reopens and reloads the ledger.** The tracker veto needs
   genesis roles to decide whether a member removal is valid
   (`wstracker/veto.go:30–51`). `withVeto` initializes without the veto,
   copies genesis, closes the first ledger, composes the tracker veto and
   caller veto, and calls `wsledger.Open` (`:55–121`). This starts a
   fresh ledger, refresh, and open-time deadline handling
   (`wsledger/store.go:327–360`). The tracker wrapper explicitly rewraps
   reopen failures that came after successful remote registration
   (`wstracker/veto.go:75–94`). Registration then builds the tracker and
   writes the needed profile delta. For a remote entry, the host runs a further
   best-effort full `Sync` after adding the entry, even when the profile
   already matches. The host also
   records the sync attempt's outcome in `host-sync.json`
   (`agents-plugin-tool/internal/wstrackerhost/host_register.go#L158-L193`,
   `agents-plugin-tool/internal/wstrackerhost/host_register.go#L205-L232`,
   `agents-plugin-tool/internal/wstrackerhost/host_sync.go#L98-L116`).
   `Sync` refreshes, closes the journal batch, pushes, fetches, refreshes
   again, and may reissue writes (`wsledger/store.go:1269–1339`). The
   profile delta is already durable and schedules a delayed push through
   append (`:1162–1183`, `wsledger/remote.go:652–716`). This is the
   specific foreground `Sync` whose responsibility must be accounted for.
5. **Cold member/claim reads scale in Git child processes.** `refresh`
   enumerates a sorted ref snapshot. Each new or changed member stream
   takes one `logCommits` through `loadRef`; each new or changed claim
   runs a separate `logCommits` with `max=1`
   (`wsledger/store.go:778–854`, `:909–924`). A successful cold refresh issues
   C + S claim and stream history commands for C valid claim ref names and
   S valid member ref names, even when they share a commit
   (`agents-plugin-tool/internal/wsledger/store.go#L808-L854`,
   `agents-plugin-tool/internal/wsledger/store.go#L909-L924`). Changed streams
   with an existing cached tip may also each execute `merge-base --is-ancestor` (`wsledger/gitio.go:429–432`).
   Unchanged refs skip those reads and an unchanged ref/journal stamp can
   skip refresh entirely. Signature checks already deduplicate uncached
   OIDs and batch Git invocations at 256 OIDs
   (`wsledger/store.go:939–970`, `wsledger/gitio.go:702–749`).
   This scope targets claim/stream history and its ancestry planning, distinct
   from signature verification, attachments, or per-commit signing helpers.

Recent history corroborates the boundaries. `8224ae0e3` split ledger wiki
files by responsibility. Commits `9c2828921` and `2d6464811` changed tracker
org-create replay (`agents-plugin-tool/internal/wstracker/replay.go` in both
commits). Commit `b3a888311` split out host registration, `a28014cf9` split
out the MCP tracker command handler, and `425b68b15` already added Windows
process-tree kill to `gitbatch`. Use the current symbols when locating edits.

## Decisions

- **Owner confirmation.** The handoff records `(1867)=a` and
  `(1872, 1873)=a`. Phase 1 delivers ledger stderr and context error
  diagnostics, `gitbatch.Bound`, removal of the veto reopen and redundant
  foreground `Sync`, and a synchronous, lightweight Join with a
  three-minute deadline. Phase 2 batches the per-claim and per-stream Git
  reads. Phase 2 depends on Phase 1 landing so batch failures inherit the
  diagnostics and cancellation behavior.
- **Synchronous Join completion.** A successful call still means the remote
  registration work has completed and the local store and profile are ready
  to read. Use the existing push-delay path for publishing a newly journaled
  profile delta. Keep the initial remote join/create push and reconciliation
  in the registration call, including same-key retry and ID-taken handling.
  No acceptance-only response or background registration operation is needed.
- **Supersedes `c6c5fe5c`.** That commit made the tracker veto a
  constructor over genesis and opened the store twice, rejecting a
  `VetoFunc` change because wsledger behavior was out of scope. Owner
  decision (1867)=a brings the wsledger genesis/veto binding into scope.
  Update the `Veto` and `Open` doc comments in `wstracker/veto.go` when the
  reopen is removed.
- **(1980) Publish an unpublished claim and its own ref in one atomic
  push.** Today `pushAll` pushes the claim ref alone, records it as known,
  and only then pushes the own ref. A failure or timeout between the two
  leaves the remote with a claim whose stream is absent. Registration then
  cleans up its directory, and a same-key retry writes a fresh join commit
  in a new clone stream that the claim cannot match
  (`agents-plugin-tool/internal/wsledger/verify.go#L763-L784`). When a
  claim is pending, push it in the same `--atomic` `pushRefs` call as the
  own ref (and attachment ref when present), keeping the claim's
  create-only refspec and the own ref's lease. A rejected atomic push is
  classified by the fetch that follows, as today: a lost claim race
  replaces the never-published local claim with the remote's and reports
  ID taken (`1f804457`). Either both refs land or neither does, so a
  same-key retry after an uncertain outcome takes the existing paths:
  the remote holds this key for the member (no new join) or holds nothing
  (an ordinary join). Rejected: adopting the orphaned claim's clone stream
  on retry - it reuses another directory's clone identity, which the
  Constraints preserve, and races a second PC holding the copied key.
  An orphaned claim already left on a remote by an earlier version keeps
  its current reporting; repairing it is outside this ticket. A join now
  needs the remote's `atomic` push capability, as attachment pushes already
  do (`pushRefs` adds `--atomic` for several specs and fails naming the
  capability). Keep that failure and surface it as a clear registration
  error; do not fall back to sequential pushes, which would bring the
  orphaned-claim case back.
- **(1981) Registration records its own network pass in `host-sync.json`.**
  Removing the foreground `Sync` also removes the `h.attempt` call that
  writes the store's sync state. On a successful remote registration,
  record the registration's fetch and push as a reached-remote attempt
  (`AttemptedAt` and `SyncedAt` at return, `Error` cleared), without
  another network call. Leave `WikiWarnings` empty: host registration
  always starts from a fresh store directory, so it has no local wiki to
  publish, and `wsledger.Register` returns no report. The ledger
  re-reports a wiki fetch failure on the next check, which the drawer runs
  immediately when it opens. Rejected: leaving the state unwritten until the
  next check - the tracker view (dashboard and MCP query) reads this file
  for its sync status (`wstrackerhost/view.go`) and the background poll
  counts from `AttemptedAt` (`wstrackerhost/poll.go`), so a fresh
  registration would show as never synced and be polled at once.
- **Compatibility tier T0 (transparent, patch allowed), both phases.**
  Compare the current checkout as the old implementation with the proposed
  implementation as the new one. The existing writer builds a
  `JoinPayload` and writes a signed event commit, claim, own ref and
  journal record (`wsledger/store.go:706–758`). Its event header and line
  encoders use the existing fields (`wsledger/format.go:17–45`).
  The new writer keeps those bytes and ref conventions for the same
  operations and keeps the current profile event encoding
  (`wstrackerhost/host_register.go:205–232`). An old reader opens and
  refreshes the same ref namespace, loads genesis, claims and streams,
  verifies signatures and rebuilds the view
  (`wsledger/store.go:327–360`, `:778–879`, `:939–970`, `:981–1017`).
  A new reader reopens old data through that same reconstruction, with
  equivalent batched read results in Phase 2. An intervening old writer
  appends the same journal/event records and publishes through the same ref
  path (`wsledger/store.go:1162–1187`, `wsledger/remote.go:486–546`).
  Reopening with the new version reconstructs both versions' writes directly
  from the same refs, objects, and journal. Existing delayed publication
  already has restart recovery through `afterOpen` and `onDeadline`
  (`wsledger/store.go:347–360`, `wsledger/remote.go:652–716`).
  The dashboard register request/response and the MCP command arguments and
  result contract stay compatible (`wsdashboard/tracker_routes.go:251–262`,
  `mcp/tracker_update.go:123–162`). Improved diagnostic text and a bounded
  wait at the host do not introduce an old-version connection, read, or
  write refusal. The atomic claim push (1980) sends the same refs and
  objects, and old readers already handle a claim and its stream arriving
  together. Its one prerequisite is the remote's `atomic` push capability,
  which attachment pushes already require. It does not depend on the
  version of either side.

## Constraints

- Follow [release compatibility](../../manuals/release-compatibility.md) for
  the internal packages and verify both directions against existing stores.
  Keep ledger ref names, event and journal format, signature policy, and
  transport contracts compatible. This work requires no migration or new
  persisted state.
- Follow [performance](../../manuals/performance.md). Reuse in-memory ref,
  signature and tracker state and the existing Git-backed store. Count Git
  child launches and file operations per register/refresh action before and
  after each phase. Record latency and the Windows security software baseline
  when measuring scanner impact. Keep fixture process counts as a separate,
  repeatable result.
- Follow the [shipped surface boundary](../../manuals/shipped-surface-boundary.md)
  for diagnostics exposed downstream. Keep command output and context causes
  that help debugging while retaining credential handling and existing caller
  environment, noninteractive Git/SSH behavior, and explicit attachment-only
  lazy object fetch policy (`wstrackerhost/runner.go:35–67`,
  `wsledger/attach.go:46–49`).
- Read [the MCP runbook](../../manuals/ws-mcp.md) before changing any
  `internal/mcp/` code. The existing MCP three-minute deadline is evidence
  and a regression surface. Apply the operative cap in the shared registration
  path so dashboard callers are covered and shorter upstream deadlines win.
  Keep dashboard routes and tool arguments stable. If dashboard assets need
  edits, read its [style manual](../../manuals/dashboard-style.md) first.
- Preserve the remote first-writer claim rule, clone identity, lost-claim
  reporting, and tracker veto ordering. Keep the host registry claim,
  by-nonce apply gate, cleanup on failure, and post-push reporting
  (`wstrackerhost/host_register.go:105–181`, `wstrackerhost/host.go:190–210`).
  Wiki, attachment, signature-batch sizing and unrelated sync orchestration
  are outside the optimisation scope.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)

## Prior Decisions

- 3ebe32538 (2026-11-17, commit): "The memo sits in wsledger.refresh, not only in Reload." — bearing: constrains
- b3a888311 (2026-11-21, commit): "host_register.go holds registration" — bearing: supports
- 384bf914c (2026-11-09, commit): "The new test fails the second "git version": every ledger open runs that check once, so the probe open succeeds and the veto reopen fails." — bearing: supports
- fd2b02e9b (2026-11-08, commit): "ErrIDTaken stays bare: its "member taken, register under another id" answer is the deliberate one for a lost claim." — bearing: constrains
- 261108-feat-ws-tracker-data-structure (2026-11-08, commit): "wsledger.VetoFunc receives no genesis and genesis leads are not derivable from past events" — bearing: constrains
- 261108-feat-ws-tracker-caller (2026-11-08, commit): "then dispatch member.profile carrying only the fields that differ; the creator path is the same." — bearing: supports
- b9bf6f14b (2026-11-08, commit): "accepted only as one pure append whose hunk starts exactly at the tracked line count" — bearing: constrains
- 261107-feat-ws-tracker-ledger-protocol (2026-11-08, Result): "The join exception applies when `member.join` is the first event of its commit. `Join` refuses a clone that already has commits, because a claim commit must be the root of its stream." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsledger/store.go, wsledger/gitio.go, wsledger/remote.go, wstracker/veto.go, wstrackerhost/host_register.go, wstrackerhost/runner.go, wsgit/git.go |
| scope.surface | cross-module | ledger verification and Git execution, tracker constructors, host registration and its dashboard and MCP callers |
| scope.new_public_symbol | unknown | the phases leave the constructor binding and batch runner symbols unspecified |
| scope.new_type_contract | unknown | the phases leave the genesis binding and any optional stdin runner contract unspecified |
| scope.test_surface | existing | wsledger/patch_test.go, wsledger/scenario_test.go, wsledger/remote_test.go, wstracker/ledger_test.go, wstrackerhost/host_register_test.go and mcp/tracker_update_test.go exist |
| complexity.reuse_points | confirmed | wsgit.Runner, gitbatch.Bound, tracker veto composition, the push-delay timer, and the ledger's ref and signature caches are present |
| complexity.side_effect_risk | high | registration changes when remote publication, registry bookkeeping, and idle push can occur around failures |
| risk.correctness | high | per-stream first-parent exclusions, replay order, verified genesis, and retry after partial publication must survive the refactor |
| risk.fit | moderate | a shared Git runner has callers outside the ledger, and the existing host apply gate governs delayed publication |
| risk.test | high | parity needs real Git ref histories, failure injection before and after a push, and Windows process teardown coverage |
| risk.security_or_contract | high | Git output may include sensitive data, and signature, claim, and caller error contracts span both phases |

## Phases

### Phase 1: Diagnose and bound synchronous Join, remove repeated work

1. **Capture the failing stage and use a bounded Git runner.** Work from
   `wsledger/gitio.go`, `wsledger/store.go` (the default runner),
   `wsgit/git.go` and `wstrackerhost/runner.go`. Keep `wsgit.Runner`
   injection available. Use stdout as the successful ledger parser input.
   On failed Git execution, name the command or relevant stage and include
   actionable stderr. Preserve the existing process error so an
   `exec.ExitError` can still be recovered. When cancellation caused or
   accompanied the failure, preserve the context cause for `errors.Is` on
   `context.Canceled` and `context.DeadlineExceeded`. Apply
   `gitbatch.Bound` to the ledger Git command construction that lacks it
   and retain the host's existing bound. Audit consumers of the shared
   runner before changing its default behavior, particularly commands
   that interpret exit status or output. Annotate stream, claim or signature
   reads and registration stages where needed to locate a failing `git log`
   without printing patch contents, credentials or private key material.
2. **Install the tracker veto from loaded genesis on the same handle.**
   Change `wstracker/veto.go` and the constructor/genesis/rebuild path in
   `wsledger/store.go` and `wsledger/remote.go`. Resolve the tracker veto
   when the authoritative genesis is available, before a rebuild that feeds
   join, push eligibility or the returned view. Use the same verified
   genesis and already-loaded ledger state. Keep the tracker veto first and
   the optional caller veto second. If the genesis changes during the
   registration's fetch/reconciliation, use the current genesis. Carry over
   needed `afterOpen` recovery and close failed handles. Remove the
   close/reopen round trip in the affected tracker constructors that share
   this path, and retain the typed reporting for a failure after a
   confirmed remote push.
3. **Give remote registration one three-minute budget.** Apply it when
   `wstrackerhost.Host.Register` handles a remote request. Pass the bounded
   context through registration and its Git commands, including pre- and
   post-push refresh, and propagate earlier supplied deadlines and
   cancellation. Dashboard write detachment still lets a disconnected
   browser's request finish within the host budget. The standalone ledger
   constructor continues to use its caller's context. Preserve cleanup
   and typed errors when time expires. If a push subprocess exits while
   the remote outcome is uncertain, report that uncertainty accurately and
   preserve safe same-key retry. A confirmed landing retains its retry
   guidance even when the later step times out. Push a pending claim and
   the own ref atomically (decision (1980)) so no outcome leaves a claim
   without its stream.
4. **Remove the registration-only foreground `l.Sync`.** Keep the initial
   `wsledger.Register` push, claim check and remote reconciliation. Keep
   the actual profile delta durable, visible locally on success and eligible
   for existing idle publication. Preserve successful registration with
   a profile requiring no delta without a second network pass. Check the
   interaction with the host's net mutex, publication apply gate, registry
   insertion and the timer. Record the registration's own network pass in
   `host-sync.json` (decision (1981)). A subsequent explicit Sync still uses the
   existing full sync path. Use the real registration entry points for
   verification, including the dashboard and MCP route.

#### Verification

- Inject a Git log that exits 1 with stderr, and one that exits 1 without
  stderr, on the registration history-read path. Verify the error identifies
  the read/stage and exit cause. Inject successful stdout with stderr noise
  and compare parsed ledger results to clean stdout. Test context cancellation
  and an earlier deadline with a deterministic blocking runner or helper
  process. Assert the configured three-minute ceiling without waiting three
  minutes. Exercise real Git process teardown with a child holding inherited
  pipes on Windows, recording completion and process exit.
- Exercise a populated remote, an empty remote, same-key rejoin, and a
  contender for an existing member ID. Test an injected read failure before
  the push and again after a confirmed push. Assert local cleanup and a
  successful same-key retry without an extra join commit. For the atomic
  claim push, cover both uncertain outcomes: fail or time out the push
  before the remote applies it and assert the remote holds neither the
  claim nor the stream, then that a same-key retry writes one join; and let
  the remote apply the push while the client loses the acknowledgement
  (timeout or killed subprocess after the remote update), then assert the
  error reports the uncertain outcome and a same-key retry finishes with
  no new join commit and no ID-taken result. Run the lost-claim race and
  assert ID taken. Assert `host-sync.json` after a successful remote
  registration records a reached-remote attempt with empty `WikiWarnings`.
  Against a remote without the `atomic` push capability, assert that
  registration fails with an error naming it and leaves no claim on the
  remote. Demonstrate that
  veto outcomes and caller veto precedence match the replay behavior, and
  that no veto reopen or extra foreground Sync occurs. Verify the profile
  locally at return and remotely after the existing delayed push and after
  a restart with a pending profile.
- Use `TestRegisterInstallsVeto` and
  `TestRegisterReopenFailureIsPushed` (`wstracker/ledger_test.go`).
  Move the latter's fault injection to a real post-push failure if its
  reopen hook is removed. Re-run `TestRemoteRegisterEmptyThenJoin`,
  `TestRemoteTwoJoinsOneID` and the post-push failure cases in
  `wsledger/remote_test.go` and `wstrackerhost/host_register_test.go`.
  Re-run `TestTrackerUpdateRegistersAndJoinsWithSavedProfile` and
  `TestTrackerRegisterFailureAfterPushNamesWhatTheRemoteHolds` in
  `mcp/tracker_update_test.go`. Run focused Go tests from
  `agents-plugin-tool/` for `./internal/wsledger ./internal/wstracker
  ./internal/wstrackerhost ./internal/gitbatch ./internal/wsgit
  ./internal/wsdashboard ./internal/mcp`. Record the relevant Git process
  and file operation counts against the pre-Phase 1 baseline.

### Result (c3c40e17e) - 2026-12-01

- On the Windows test host (SSH), Go 1.26.2 `windows/amd64`, the focused
  Phase 1 runtime checks passed. `TestBoundStopsGitDescendantHoldingPipes`
  passed in 0.68 s (package wall time 2.194 s), exercising inherited-pipe
  teardown and child-process exit without any process-wide kill.
- The clean registration/create/join fixture passed in 13.78 s (package wall
  time 13.952 s). Three clean cold samples of the same fixture were 13.746 s,
  13.854 s, and 13.691 s.
- The initial broad transfer used the macOS `tar` stream and exposed
  platform-transfer noise (`._*` AppleDouble fixture files), plus an
  unrelated Windows-host test dependency on `cp`. The clean `git archive`
  broad rerun completed with exit 1 after 10m12s: `gitbatch` passed in 1.902 s,
  `wsgit` passed in 78.976 s, and `wstracker` passed in 90.372 s. `wsledger`
  timed out at 10m in `TestRegisterFailureAfterAPushIsPushedErrorOnlyWhenOneLanded`
  while a Windows Git subprocess remained in `Wait`; its attachment cases
  also observed filtered-fetch/blob behavior (`TestAttachPartialCloneFetchesBlobOnRead`,
  `TestAttachRestoreWithoutBlobsRestoresEventRefAlone`,
  `TestAttachRestoreWithoutBlobsAttachmentOnly`, and
  `TestAttachFetchFailureIsNotNotFound`). `wstrackerhost` timed out at 10m in
  `TestStoreStampIgnoresReadSideFiles` while waiting for Git, and separately
  reported the Windows fixture/environment cases
  `TestReadAttachmentBoundsTheFetch`,
  `TestRemoteAttachmentReadAnswersBusyWhileNetworkHeld`,
  `TestTrackerReadStateCacheExternalRegistryChangesAtWatchNotification`, and
  `TestUnregisterNamesAStuckStore` (`cp` is unavailable). These broad-suite
  failures are outside the required focused checks; the inherited-pipe,
  cold-Join, history-count, and file-operation checks above all passed.

### Phase 2: Batch claim and member stream history reads

1. **Plan from one ref snapshot.** Refactor `wsledger/store.go`
   (`refresh`, `loadRef`) and `wsledger/gitio.go`
   (`logCommits`, `isAncestor`, `parsePatch`). Use already-cached
   tips to select changed streams and claims. Share reads across
   identical OIDs where the requested history overlaps. For each claim
   retain its selected single commit. For each stream retain independent
   first-parent traversal, the existing exclusion of its own cached
   ancestor on fast-forward, and replay from the new tip on rewind or
   divergence. Keep oldest-to-newest absorption per stream. A union of
   exclusions across streams can omit records needed by a different stream.
   Plan ancestry from batched Git output or existing verified in-memory
   data, so warm updates do not shift the per-stream process cost from
   `log` to `merge-base`.
2. **Issue batched Git reads with bounded invocation size.** Use the existing
   runner and bounded command behavior, with input via stdin or bounded
   argument batches as appropriate to the verified Git plumbing.
   Keep Git 2.34 support (`wsledger/gitio.go:33–55`) and Windows command
   length constraints. Avoid selective per-OID retries on normal successful
   batches. Preserve raw commit parents, messages and patch semantics, the
   single append-only event-file check, and the existing validation of
   malformed claims and streams. Keep signatures, allowed signers,
   causality and domain veto processing on the same inputs. Avoid enabling
   implicit lazy fetching or opening extra transient files per ref.
3. **Publish a consistent refresh result.** Maintain ref removal, per-stream
   tip ownership, signature and ref cache reuse, and journal replay.
   A cancelled or failed batch must leave the next refresh able to retry
   from the last consistent state. Advance a cached tip or successful refresh
   stamp only with its corresponding parsed result. Context cancellation or
   Git failure follows Phase 1 diagnostics. Report enough bounded batch
   context to locate failure without dumping all arguments or raw history.

#### Verification

- Compare the pre-batch and batched results on the same Git histories.
  Cover many claims and streams, a claim sharing an OID with a stream or
  another claim, shared ancestry, multiple clones, fast-forward, divergent
  rewrite, rewind, deletion, and differently timed stream ranges. Include
  malformed patch/claim data, bad signatures, missing objects, and ref
  movement between refreshes. Compare raw and parsed sequence/order,
  warnings, pending and ID-taken status, signatures, identity, and folded
  tracker state. Inject cancellation and a failed batch, then retry on the
  same handle and compare to a fresh open.
- Count selected history and ancestry invocations via a recording runner on
  a cold refresh, unchanged refresh, one changed ref and many changed refs.
  Use two or more fixture sizes and a batch boundary case. Record the
  pre-change C + S cold history commands and any warm per-stream ancestry
  calls. Assert that the new counts follow batch boundaries instead of
  charging one launch per claim or stream. Check unchanged and one-ref
  updates for extra Git or file work. Report total child launches as well
  as history/ancestry counts so existing signature and attachment costs
  remain visible. Capture Windows launch counts, file operations and
  user-visible cold Join latency under the performance manual's baseline.
- Re-run the Phase 1 package tests and use the existing patch,
  scenario, remote, and tracker replay suites
  (`wsledger/patch_test.go`, `wsledger/scenario_test.go`,
  `wsledger/remote_test.go`, `wstracker/ledger_test.go`).
  Validate both compatibility directions with a pre-change store and a
  newly written store. Include an intervening old-version append and
  verify a new reopen reconstructs the combined event and profile state.

### Result (c3c40e17e) - 2026-12-01

- `TestBatchHistoryInvocationCounts` passed for the 8-entry and 65-entry
  boundary fixtures in 2.04 s and 3.79 s. Its exact assertions passed at 2
  total history/patch launches for 8 entries and 4 for 65 entries, with the
  warm one-ref update adding exactly 2 launches.
- `TestTrackerReadStateCacheAvoidsUnchangedRecoveryReads` passed with the
  measured baseline of `read_file=10`, followed by three unchanged/warm
  checks each reporting `read_file=0`, `stat=0`, `total=0`.
- `BenchmarkTrackerColdMillion` passed all four Windows rows: 10k events
  before checkpoint 48,699,388,100 ns/op, after checkpoint 49,637,609,300
  ns/op; 30k events before checkpoint 22,526,788,700 ns/op, after checkpoint
  25,588,362,900 ns/op. Each row folded 1,000,000 events/op; the reported
  allocation totals were respectively 18,895,198,616; 19,971,539,496;
  11,194,284,664; and 12,942,854,840 B/op.
- The focused Phase 1 and Phase 2 checks passed from isolated temporary
  scratch directories on the Windows test host (SSH); each scratch directory
  was removed by its exit cleanup.

## macOS verification checkpoint (2026-12-01)

- Phase 1 implementation starts at `cf9b444a1`. The host uses a shared
  three-minute registration budget through Git and registry finalization.
  Tracker replay binds the veto to verified genesis on the same handle.
  Claim publication is atomic with the member stream. The registration
  returns the local profile and the idle timer publishes the journaled delta,
  including after reopening the store.
- Phase 2 implementation starts at `722e4ea5e`. The fixture compares
  independent first-parent ranges with the original Git walk and exercises
  failure of a later patch batch. Reopening the signed test store agrees with
  retry on the same handle for events, warnings, signatures, pending and
  identity. Review fixes through `b9fb122a3` cover pruned cached tips, registry
  lock contention and lost push acknowledgements with a live caller context.
- Cold history selections on the eight-pair and 65-pair fixtures used 2 and 4
  Git commands, versus 16 and 130 individual reads in the original
  implementation. An unchanged history ran zero commands and a one-stream
  fast-forward ran two, matching the original log plus ancestry call.
- In one populated local-remote Join fixture on Darwin ARM64 with Apple Git
  2.50.1, Git Trace2 counted 164 direct and 196 total Git process starts at
  `aaf717f78`, 86 direct and 102 total at the Phase 1 checkpoint `99198c533`,
  and 86 direct and 102 total after batching at `c7e72d302`. Direct push
  invocations fell from three to one and Git version checks from two to one.
  Direct log invocations fell from 15 to 7 to 5. The three single-run
  registration latencies were 4.44 s, 3.07 s and 2.93 s.
- In a cross-version fixture, the new build joined the store created and
  published by `aaf717f78`. The old build read the new profile, appended its
  own profile change, and published it. Reopening with the new build recovered
  both profiles.
- Focused macOS race tests passed for the registration paths, subprocess
  teardown, atomic outcomes, history batching, later-batch retry, and the
  MCP registration path. A separate real dashboard HTTP fixture created and
  joined a bare remote under the race detector. Native vet, Windows-target
  vet, and the focused dashboard adapter race tests passed.
- The first broad macOS run reached the default 10-minute timeout in
  `wsledger` and MCP. The MCP run also lacked generated package manifests.
  The dashboard class collision test reported the same five classes on this
  branch and the unchanged base `aaf717f78`.
  A dashboard rerun that skipped the collision test failed the daemon
  teardown timing threshold under concurrent suites. The teardown test
  passed in isolation.
- The 30-minute-budget macOS rerun passed the full short suites in
  `wsledger`, `wstracker`, `wstrackerhost`, `gitbatch`, and `wsgit`.
  The full MCP lite shard passed after regenerating embedded package assets.
- Required Windows runtime evidence is pending. The macOS Git Trace2
  measurements do not measure file operations or the Windows antivirus
  baseline, and Windows-target vet does not execute the inherited-pipe test.
  This checkpoint records implementation and local evidence while the
  required Windows runs remain open.


## Resolution (2026-12-01)

Completed the redacted Windows runtime verification on the Windows test host (SSH). The required inherited-pipe teardown, cold Join latency, history-count, file-operation, and cold-fold benchmark checks passed. The clean broad package rerun recorded its remaining Windows fixture/environment failures and Git subprocess timeouts in the Phase 1 Result; temporary scratch directories were removed by exit cleanup.
