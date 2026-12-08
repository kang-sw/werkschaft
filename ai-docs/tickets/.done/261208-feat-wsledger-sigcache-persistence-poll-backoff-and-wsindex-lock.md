---
title: "트래커 wsledger 서명 캐시 영속화, 중복 콜드 오픈 차단·백오프 및 wsindex fetch 락 정리"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d5f25a8213568e4f
sage-review-completeness-reviewed: d5f25a8213568e4f
completed: 2026-12-08
---

# Tracker `wsledger` Signature Cache Persistence, Duplicate Cold-Open Elimination, Poll Backoff, and `wsindex` Fetch Lock Cleanup

## Background

Live performance profiling on corporate Windows with AhnLab V3 (`2026-12-08`, Bug B) surfaced four compounding tracker/index I/O and lock-contention bottlenecks:

1. **Ephemeral `wsledger` SSH signature cache (`agents-plugin-tool/internal/wsledger/store.go:126,265`, `refresh.go:98-130`, `gitio.go:740-793`):**
   - `newLedger` initializes `sigCache` as an empty in-memory map (`store.go:265`).
   - Every cold `Open` in a new process (or freshly opened `StoreEntry`) therefore runs `checkSignatures` (`refresh.go:98-130`) -> `verifySigs` (`gitio.go:745-793`), spawning `git log --no-walk=unsorted` in batches of 256 OIDs -> `ssh-keygen` per commit across the entire history. Under Windows + AhnLab V3, this drives ~986 file I/O ops/s and holds `l.lock` (`LockFile`) for `> 60s`.
   - As `gitio.go:740-744` documents, `verifySigs` returns `{state sigState, fp string}` (`gitio.go:735-738`; `sigUnsigned`/`sigGood`/`sigBad` in `verify.go:24-30`) using only the cryptographic check and `%GF` fingerprint ("a pure function of the commit" under current in-memory `sigCache`), while `allowedSigners` (`format.go:224-262`) iterates over Go map `l.claims` (`store.go:125`) in nondeterministic order. We persist verdicts keyed by a **canonical, sorted, deduplicated** signer-set SHA-256 digest so key additions/revocations stay safe without cross-process nondeterminism, and never persist temporary `sigBad` / `"E"` check failures.
2. **Duplicate cross-process cold `Open` in `wstrackerhost` (`agents-plugin-tool/internal/wstrackerhost/poll.go:45-103`, `mcp/tracker_host.go:52-63`):**
   - `startTrackerSessionCheck` (`mcp/tracker_host.go:52-63`, invoked on top-lead login/manual reads at `mcp/server_sessions.go:92` and `mcp/workflow_manual.go:716,803`) calls `h.CheckAll(context.Background())` unconditionally — even when the dashboard daemon (`cmd/ws-mcp/dashboard.go:109,837`) is already polling via `StartPoll` (`poll.lock` held, `h.PollerRunning() == true`), unlike `PreRead` (`poll.go:92-94`).
   - Worse, `checkThrottled` (`poll.go:66-72`) calls `h.with(ctx, id, ...)` -> `h.open` (`host.go:263-275`) -> `wsledger.Open` (acquiring `l.lock` and running full `l.refresh`) **before** checking `due(st.entry)` (`poll.go:52-63`) against `readSyncState(e.Dir)`. Non-due stores and remote-less stores therefore still pay a full cold `Open` and contend on `l.lock`.
3. **Unbounded `PollOnce` retry cadence and 60s lock stalls (`agents-plugin-tool/internal/wstrackerhost/poll.go:109-133`, `host.go:20-34`, `wsledger/store.go:401-427,1082-1135`):**
   - `PollOnce` (`poll.go:109-133`) retries every failing or contended store unconditionally every `DefaultPollInterval` (`3m`, `host.go:22`) with `localTimeout = 60s` (`host.go:31`) and no lock-wait bound (`WithLockWait` is absent in `PollOnce`), repeatedly stalling for 60s and logging `fetch/prepare` / `fetch/absorb: ledger: store lock: context deadline exceeded (elapsed 1m0s, budget 1m0s)` every 3–5 minutes.
4. **Leaked `wsindex` scratch refs and `.lock` files on fetch timeout (`agents-plugin-tool/internal/wsindex/remote.go:67-95`, `wsindex/git.go:46`):**
   - `fetchTip` (`wsindex/remote.go:67-95`) registers `defer update-ref -d temp` at `:82-86` **after** the early error returns at `:71-81`. Whenever `c.remote(rctx, "fetch", ...)` (`:69-70`) hits `DefaultReadTimeout` (`1500ms`, `client.go:21`), both scratch refs (`refs/ticket-index-larkspur-local/v1/fetch/<hex>`) and stale `<hex>.lock` files leak permanently in `<gitCommonDir>/refs/ticket-index-larkspur-local/v1/fetch/`.

## Decisions

1. **Owner `(2898)=a` — Compatibility Tier: `T0 (transparent)`** per `ai-docs/manuals/release-compatibility.md`:
   - **`<storeDir>/sig-cache.v1.jsonl` (`wsledger`):**
     - *Backward (New writer -> Old binary):* Old binaries never open or enumerate `<storeDir>/sig-cache.v1.jsonl` (`wsledger/store.go` accesses only `clone-id`, `journal.<stream>.jsonl`, `lock`, `net.lock`, `push-state.<stream>.json`, `repo.git/`, `tmp/`; `wstrackerhost/watch.go:115-156` `storeStamp` stamps only `journal.*.jsonl`, `packed-refs`, `reftable/tables.list`, and `repo.git/refs/{heads,ledger/known}`, ignoring `sig-cache.v1.jsonl`; `wstrackerhost/unregister.go:171-264` renames and `os.RemoveAll`s the entire `<storeDir>`). Old binaries ignore the file completely and verify signatures via `verifySigs` as before.
     - *Forward (Old writer -> New binary):* If an old binary appends new commits, those commit OIDs are absent from `sig-cache.v1.jsonl`; on reopen, the new binary finds only the missing OIDs, calls `verifySigs` for those OIDs alone, and appends them. If an old binary adds/joins a key so `allowedSigners` (`wsledger/format.go:224-262`) changes, the canonical sorted signer SHA-256 digest changes, so stale-digest entries are ignored and rebuilt cleanly.
   - **No changes to `wstrackerhost` `host-sync.json` schema (`host_sync.go:58-73`), `wsledger` commit/journal formats, or `wsindex` `state.json` (`client.go:91-95`).** `wsledger.WithStoreLockWait` is an additive context helper mirroring `wsledger.WithNetWait` (`store.go:436-438`).

2. **`sigCache` Persistence Design (`<storeDir>/sig-cache.v1.jsonl`, `performance.md` Rules 1, 2, 5):**
   - **Append-only JSONL over whole-file atomic JSON:** Matches `performance.md` Rule 2 (delta appends: one `O_APPEND` write for newly verified OIDs; zero temp-file/rename churn on incremental syncs) and Rule 5 (torn trailing lines from an un-fsynced crash are skipped harmlessly at read time).
   - **Record shape & canonical sorted signer digest:** Compact JSONL lines `{"oid":"<40-hex>","state":<int>,"fp":"<SHA256:...>","signers":"<sha256-hex>"}`, where `signers` is the hex SHA-256 of the **canonical, sorted, deduplicated** `allowedSigners` lines (`wsledger/format.go:224-262` iterates `l.claims` map in random Go map order at `:256-260`, so `canonicalSignersDigest` sorts and deduplicates non-empty signer lines before hashing to guarantee identical digests across processes).
   - **Never persist `sigBad` / temporary `"E"` failures:** `verifySigs` (`gitio.go:775-783`) maps every `%G?` except `N`/`G`/`U` to `sigBad`, including `"E"` (when `git` could not check, e.g., `ssh-keygen` failed or was blocked under AV). Persist **only** `sigGood` and `sigUnsigned` verdicts — never write `sigBad` records to `sig-cache.v1.jsonl`, and reject/ignore any `sigBad` record if encountered on load so `sigBad` / `"E"` commits always re-verify live on next `Open` (protecting `ownSeqThrough` at `refresh.go:80-88`).
   - **Zero writes on cache hit, memory-first reload, & stale-digest compaction:**
     - If `checkSignatures` (`refresh.go:98-130`) finds `len(oids) == 0` (all commits already in `l.sigCache`), it returns `nil` immediately with **0** file reads and **0** writes.
     - Otherwise, compute `allowed := allowedSigners(...)` and `digest := canonicalSignersDigest(allowed)`. Lazily load `<storeDir>/sig-cache.v1.jsonl` at most once per `(Ledger, digest)` under `l.lock` (already held by `Open`, `Create`, `Join`, `Reload`, `Append`, `Fetch`, `Sync`, `Exclusive`). Accept only lines matching `rec.Signers == digest`, `oidRe.MatchString(rec.OID)`, and `rec.State == sigUnsigned || (rec.State == sigGood && strings.HasPrefix(rec.FP, "SHA256:"))` (ignoring `sigBad`, mismatched-digest lines, and any torn/corrupt lines).
     - Populate `l.sigCache[oid]` **only for requested `oids`** found in the loaded disk map so `l.sigCache` keeps the exact same key set as uncached `Ledger` (preserving `history_test.go:302` `reflect.DeepEqual(l.sigCache, fresh.sigCache)`).
     - If all `oids` hit the cache, return `nil` with **0** file writes (`performance.md` Rule 2) — even if stale-digest lines exist, never rewrite on a clean cache hit.
     - Only when `remaining` OIDs are verified via `l.git.verifySigs` and yield persistable (`sigGood`/`sigUnsigned`) entries: if loaded stale/mismatched/rejected lines exceeded active valid lines (`staleLines > len(activeValid)` and `staleLines > 0`), atomically compact `sig-cache.v1.jsonl` via temp file + `wsstate.AtomicReplaceFile` writing only the current-digest valid entries (`activeValid` + new persistable entries); otherwise append only the new persistable entries (`os.OpenFile(..., os.O_CREATE|O_WRONLY|O_APPEND, 0o600)`) in a single `Write` under `l.lock`. Cache read/write errors fall back silently to live `verifySigs` and never fail `Open`/`refresh`.
   - **Explicitly OUT OF SCOPE in `wsledger`:**
     - `WikiSave` (`agents-plugin-tool/internal/wsledger/wiki_save.go:145-149`) deliberately keeps `withNet` -> `gated` -> `withLock` across fetch/merge/push because one wiki save's fetch, merge, and push are an atomic conflict decision; leave untouched.
     - `wikiVerify` (`agents-plugin-tool/internal/wsledger/wiki_history.go:72-76`) is an explicit on-demand UI/tool read outside `Open`/`refresh` and does not populate `l.sigCache`; leave untouched.

3. **Cross-Process vs In-Process `PollerRunning()` & Zero-Open Throttle (`wstrackerhost`):**
   - `cmd/ws-mcp/dashboard.go:109,837` constructs the daemon's `wstrackerhost.Host` and runs `StartPoll`, while each MCP `Server` (both standalone `ws-mcp` processes and daemon-hosted MCP servers) lazily constructs its own `Host` via `s.trackerHost()` (`mcp/tracker_host.go:27-44`).
   - `h.PollerRunning()` (`wstrackerhost/poll.go:28-39`) probes `<root>/poll.lock` via `flock.TryLock()`. Because `flock` operates cross-process (and across distinct `flock.Flock` instances within the same process, pinned by `TestPollSyncsTwoClones` at `host_poll_test.go:46`), `h.PollerRunning()` accurately detects the active daemon poller from both standalone and hosted MCP servers.
   - `CheckAll` (`poll.go:101-103`) therefore skips when `h.PollerRunning()` is true (matching `PreRead` at `poll.go:92-94` and preserving `.done/261108-feat-ws-tracker-caller` Decision 7: when the dashboard daemon runs, it owns the poll timer; with no daemon, a check runs at lead session start). Existing tests `TestCheckAllAtSessionStart` (`host_poll_test.go:199`) and `TestTrackerSessionCheckRunsAtLeadSessionStartWithKnobOff` (`mcp/tracker_host_test.go:133`) run without `StartPoll`, so `PollerRunning()` is false and they continue to exercise session-start checks. Update the `CheckAll` doc comment (`poll.go:98-100`) alongside `wstrackerhost/doc.go:34-39`.
   - In `checkThrottled` (`poll.go:45-83`), replace `h.with(ctx, id, ...)` (`:67-72`) with `e, err := h.Entry(id)` + `if !due(e) { return nil }` before `h.withNet`, eliminating `h.open` -> `wsledger.Open` -> `l.lock` for non-due or remote-less stores. Inside `withNet`, re-check `due(e)` before `attempt`.

4. **`PollOnce` Exponential Backoff, Cross-Process Reset, & Bounded Lock-Wait (Memory-First & False-Offline Guard):**
   - Track per-store backoff state in memory on `Host` (`pollInterval time.Duration` set in `StartPoll` at `poll.go:172` and defaulting to `DefaultPollInterval` when unset, plus `pollBackoff map[string]pollBackoffEntry` guarded by `h.mu`, keyed by store `id` storing registration `nonce`, `failures int`, `lastFailureAt time.Time`, `nextAt time.Time`) per `performance.md` Rule 1 — zero new files on disk.
   - **Cross-process backoff reset (`host-sync.json` `SyncedAt`):** Because separate MCP `Server` processes build their own `Host` (`mcp/tracker_host.go:27-44`), an in-process reset from a CLI/MCP `Sync`/`Check`/`Dispatch` never reaches the dashboard poller process in RAM. In `pollDue(e)` (before calling `h.withNet`), read `s := readSyncState(e.Dir)` (lock-free, the same file `checkThrottled` reads at `poll.go:57`) and treat `s.Error == "" && !s.SyncedAt.IsZero() && s.SyncedAt.After(entry.lastFailureAt)` as an automatic cross-process backoff reset (clearing the backoff entry immediately so the poller resumes without waiting out stale backoff). If still in backoff, `PollOnce` skips `h.withNet` completely (`0` locks, `0` `open`).
   - Backoff schedule on consecutive failures `failures >= 1`: `delay = min(base << min(failures, 4), maxPollBackoff)` where `base` is `h.pollInterval` (default `DefaultPollInterval = 3m`, yielding `6m -> 12m -> 24m -> 30m` with `maxPollBackoff = 30 * time.Minute`, while short test intervals scale naturally with injected `Clock`).
   - Reset backoff immediately in-process on any successful remote `attempt` and explicitly on foreground `Host.Sync`, `Host.Check`, and `Host.Dispatch` (user writes/syncs).
   - Bound lock acquisition in `PollOnce` without starving legitimate slow `git` refreshes:
     - Pass `WithLockWait(ctx, pollLockWait)` (`5s`, bounding `st.net`, `st.mu`, `net.lock`) and `wsledger.WithStoreLockWait(ctx, pollStoreLockWait)` (`5s`, bounding `l.mu` and `l.lock` acquisition inside `wsledger.withLock` while preserving `localTimeout = 60s` once `l.lock` is held).
     - Inside `attempt` (`host_sync.go:99-122`, via an option/poll-mode flag or internal helper), when `PollOnce` receives `wsledger.ErrBusy` (or `h.withNet` returns `ErrStoreBusy` before `attempt`), skip overwriting `host-sync.json`'s `Error`/`SyncedAt` fields (`syncState` at `host_sync.go:58-71`), while still advancing `pollBackoff` and logging diagnostics — so local lock contention never falsely flips `host-sync.json` to an error state in the dashboard UI.

5. **`wsindex` Safe Scratch-Ref & Stale `.lock` Cleanup (`wsindex/remote.go:67-95`, `client.go`):**
   - Register `defer` cleanup of `temp` (`refs/ticket-index-larkspur-local/v1/fetch/<hex>`) **before** `c.remote(rctx, "fetch", ...)` using a short detached context (`context.WithTimeout(context.Background(), 2*time.Second)`) so `git update-ref -d temp` executes even when `rctx` hits `DefaultReadTimeout` (`1.5s`).
   - On `fetchTip` failure/timeout (never on `ReadCached` or TTL-hit `Read`, preserving 0 extra `ReadDir` scans on cached reads per `performance.md`), sweep `filepath.Join(c.commonDir, filepath.FromSlash(fetchTempPrefix))` (ignoring `ErrNotExist`) and delete only pre-existing `*.lock` files (and loose orphaned scratch ref files; packed refs are unaffected) whose `ModTime()` is older than `staleFetchLockAge = 5 * time.Minute` (`c.now().Sub(info.ModTime()) >= staleFetchLockAge`), guaranteeing an active concurrent fetch's fresh `.lock` is never removed.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **T0 transparent compatibility:** Old binaries ignore `<storeDir>/sig-cache.v1.jsonl`, `WithStoreLockWait`, and in-memory poll backoff; no existing `wsledger`, `host-sync.json`, or `wsindex` `state.json` schema changes.
- **Performance rules (`ai-docs/manuals/performance.md`):** Zero file writes on `sigCache` hit; zero file reads/writes in `checkSignatures` when all commit OIDs are already in memory; zero disk writes for poll backoff; zero extra `ReadDir` scans on `wsindex.Client.ReadCached` or TTL-hit `Read`.
- **Test synchronization & `w5090` verification (`ai-docs/manuals/testing.md` & Windows V3 rule):** No raw `time.Sleep` or sub-second `time.After` in tests (use injected `wsledger.Clock`, `wsindex.Options.Now`, and `wstestutil.Wait`/`WaitSignal`). Run all `go test` and `GOOS=windows go vet` suites on `w5090` via `D:/sys_lock.sh remote w5090 parallel-run` — never run `go test` locally on Windows V3.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsledger/` (`sig_cache.go`, `refresh.go`, `store.go`, `sig_cache_test.go`), `internal/wstrackerhost/` (`host.go`, `poll.go`, `host_sync.go`, `doc.go`, `host_poll_test.go`), `internal/wsindex/` (`remote.go`, `client.go`, `remote_test.go`) |
| scope.surface | cross-module | `wsledger.WithStoreLockWait` consumed by `wstrackerhost.PollOnce`, plus internal persistence and `wsindex` cleanup across `wsledger`, `wstrackerhost`, and `wsindex` |
| scope.new_public_symbol | yes | Exports `wsledger.WithStoreLockWait(ctx context.Context, d time.Duration) context.Context` (mirroring `wsledger.WithNetWait`) |
| scope.new_type_contract | no | No new public types or wire/MCP contracts; `<storeDir>/sig-cache.v1.jsonl` is internal T0 cache state |
| scope.test_surface | new-files | Adds `agents-plugin-tool/internal/wsledger/sig_cache_test.go` and extends `wstrackerhost/host_poll_test.go` and `wsindex/remote_test.go` |
| complexity.reuse_points | confirmed | Inspected `wsledger/{store.go,gitio.go,refresh.go,remote.go,wiki_save.go,wiki_history.go,format.go,verify.go,attach.go,stamp.go,fetch_phase.go,history_test.go}`, `wstrackerhost/{host.go,host_lock.go,host_sync.go,poll.go,registry.go,unregister.go,watch.go,doc.go,host_poll_test.go}`, `mcp/{tracker_host.go,server_sessions.go,workflow_manual.go,tracker_host_test.go}`, `cmd/ws-mcp/dashboard.go`, and `wsindex/{remote.go,git.go,client.go,remote_test.go}` |
| complexity.side_effect_risk | moderate | Signature cache invalidation on canonical signer digest change, lock-wait bounds under `PollOnce`, and stale-lock cleanup under `.git/refs/` require careful failure/concurrency boundaries |
| risk.correctness | high | Must never persist `sigBad` / `"E"` or trust stale verdicts across signer changes, must not mark stores offline on `ErrBusy` contention, and must never delete active `wsindex` fetch `.lock` files |
| risk.fit | low | Follows `WithNetWait` (`wsledger/store.go:436`), `PreRead`'s `PollerRunning()` guard (`wstrackerhost/poll.go:92`), and JSONL append patterns (`performance.md`) |
| risk.test | moderate | Requires runner-call-counting tests for 0-verify warm `Open` and non-persistence of `sigBad`, fake-clock exponential backoff + cross-process `host-sync.json` reset tests, and pre-seeded fetch-timeout `.lock`/ref cleanup tests without `time.Sleep` |
| risk.security_or_contract | moderate | Signature cache validates OID/state/fingerprint fields, rejects `sigBad`, and keys by canonical sorted signer SHA-256; T0 transparent across older/newer binaries |

## Phases

### Phase 1: Persist `wsledger` SSH Signature Cache (`sig-cache.v1.jsonl`, T0)

**Goal:** Eliminate repeated cold-open `verifySigs` (`git log --no-walk` + `ssh-keygen`) storms by persisting verified `sigGood`/`sigUnsigned` verdicts keyed by canonical sorted `allowedSigners` SHA-256 digest in an append-only JSONL cache under `<storeDir>`, with zero writes on cache hit, stale-entry compaction on miss writes, and graceful corruption fallback.

**Changes:**
- **`agents-plugin-tool/internal/wsledger/sig_cache.go` (new) & `store.go`:**
  - Define `const sigCacheFile = "sig-cache.v1.jsonl"` and unexported `sigCacheRecord` (`OID`, `State`, `FP`, `Signers`).
  - Add `sigDiskDigest string`, `sigDisk map[string]sigInfo`, and `sigDiskStale int` on `Ledger` (`store.go:126`) to hold the parsed disk cache for the active canonical signer digest without polluting `l.sigCache` with unreferenced OIDs.
  - Implement `canonicalSignersDigest(allowed []byte) string` (sorts and deduplicates non-empty `allowedSigners` lines before hex SHA-256 so `l.claims` map iteration order at `format.go:256-260` never causes cross-process digest mismatches), `loadSigCache(path, digest string) (entries map[string]sigInfo, stale int)` (reads `sig-cache.v1.jsonl` once; tolerates `os.ErrNotExist`, torn last lines, and malformed JSON; accepts **only** `rec.Signers == digest`, `oidRe.MatchString(rec.OID)`, and `rec.State == sigUnsigned || (rec.State == sigGood && strings.HasPrefix(rec.FP, "SHA256:"))`, rejecting/counting `sigBad` and mismatched-digest lines as stale), `appendSigCache(path, digest string, entries map[string]sigInfo) error` (deterministic sorted OID order, skips `sigBad`, single `O_CREATE|O_WRONLY|O_APPEND` `Write` under `l.lock`), and `compactSigCache(path, digest string, entries map[string]sigInfo) error` (temp file + `wsstate.AtomicReplaceFile`, skipping `sigBad`, called only on a cache-miss write when `stale > len(entries)`).
- **`agents-plugin-tool/internal/wsledger/refresh.go` (`checkSignatures` at `:98-130`):**
  - Short-circuit at `len(oids) == 0` (**0** disk I/O).
  - Compute `allowed := allowedSigners(l.genesis.roles, list, l.claims)` and `digest := canonicalSignersDigest(allowed)`.
  - If `l.sigDisk == nil || l.sigDiskDigest != digest`, load `<l.opts.Dir>/sig-cache.v1.jsonl` for `digest` into `l.sigDisk`/`l.sigDiskStale` and set `l.sigDiskDigest = digest`.
  - Satisfy any requested `oids` present in `l.sigDisk` into `l.sigCache` and collect only the remaining misses.
  - If no misses remain, return `nil` (**0** file writes on cache hit).
  - Run `l.git.verifySigs(ctx, misses, allowed)` only for misses, populate `l.sigCache`, filter persistable results (`sigGood`/`sigUnsigned` only — never persist `sigBad` / `"E"`), merge persistable results into `l.sigDisk`, and best-effort persist via `compactSigCache` (when `l.sigDiskStale > len(l.sigDisk)` and `l.sigDiskStale > 0`, resetting `l.sigDiskStale = 0`) or `appendSigCache` (`O_APPEND` of newly verified persistable OIDs only).
  - Leave `WikiSave` (`wiki_save.go:145-149`) and `wikiVerify` (`wiki_history.go:72-76`) unchanged.
- **`agents-plugin-tool/internal/wsledger/sig_cache_test.go` (new):**
  - Verify warm cold-`Open` produces **0** `verifySigs`/`git log --no-walk` calls and **0** writes/mtime changes to `sig-cache.v1.jsonl`, while matching `reflect.DeepEqual(l.sigCache, fresh.sigCache)`.
  - Verify `canonicalSignersDigest` produces identical digests across permuted `l.claims` / `allowedSigners` line ordering.
  - Verify `sigBad` / `"E"` results are **never** written to `sig-cache.v1.jsonl` and are re-verified live on next `Open` (and rejected if manually seeded in `sig-cache.v1.jsonl`).
  - Verify incremental commits verify only the new OID and append only the new entry.
  - Verify `allowedSigners` change (`TypeAddKey`/`TypeMemberJoin`) invalidates stale-digest cache entries, re-verifies cleanly, and triggers compaction once stale lines exceed active valid lines on a miss write (with 0 writes on subsequent cache hits).
  - Verify corrupt/truncated `sig-cache.v1.jsonl` falls back cleanly to `verifySigs` without failing `Open`.

**Phase 1 Verification (`w5090`):**
```bash
D:/sys_lock.sh remote w5090 parallel-run ticket-p1 10 --sync '<wt>' -- \
  'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsledger'
```

### Result (d8913b94) - 2026-12-08

Implemented the T0 best-effort history signature cache in `sig_cache.go` and `checkSignatures`. Canonical sorted/deduplicated signer digests key validated good/unsigned verdicts; bad/E results always re-verify after reopening. Memory hits do no cache I/O, disk hits do no writes, and incremental commits append only new verdicts. Compaction re-reads same-digest rows under the held store lock and stages its temporary file in `tmp/`, preserving other instances' appends without touching the journal watcher pattern. Disk failures fall back to live verification.

Verification on w5090:
- `env -u WS_MCP_NAMESPACE go test -count=1 -v -run TestSigCache ./internal/wsledger`: six tests PASS, **0 FAIL / 0 SKIP**, 0.880s (`exec_navy-deflected-bloomers`).
- `env -u WS_MCP_NAMESPACE go test -count=1 -v ./internal/wsledger`: PASS, **0 FAIL / 0 SKIP**, 47.702s; full 19,042-byte output read (`exec_psychic-undertow-survivor`).
- Final `go test -count=1 -race -json` run: wsledger **179 PASS / 0 FAIL / 0 SKIP**, 50.572s (`exec_bulginess-prototype-unnatural`).

Decision clarification: zero warm-open verification counts apply to history verification in `checkSignatures`. `loadGenesis` in `format.go` retains its independent single-genesis signature trust check on every cold Open; tests explicitly exclude that OID from the history counter. No genesis or wiki trust path changed. The cache remains internal T0 state; existing journal/commit and shared host/index schemas are unchanged. The pre-edit contract audit covered all cache readers and retained the exact requested-OID memory key set required by `history_test.go`.

Independent code-review-lite over `develop...HEAD` through `44e501a5`: **CLEAN**, no Critical or Important findings. Full report read at `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@747bbd2a/review-paths/5db0ac98-01-findings.md`.

Unresolved: none. Omitted: none.

### Phase 2: Eliminate Duplicate `wstrackerhost` Cold Opens, Add `PollOnce` Backoff & Lock-Wait Bound, and Fix `wsindex` Fetch Lock Leak

**Goal:** Stop redundant `CheckAll` and non-due `checkThrottled` cold opens, prevent `PollOnce` 60s lock stalls and 3m failure loops via memory-first exponential backoff (with cross-process `host-sync.json` `SyncedAt` reset) and bounded lock waits, and ensure `wsindex` `fetchTip` never leaks scratch refs or pre-existing stale `.lock` files on timeout.

**Changes:**
- **`agents-plugin-tool/internal/wsledger/store.go` (`withLock` at `:401-427`, `WithNetWait` at `:436-438`):**
  - Add `WithStoreLockWait(ctx context.Context, d time.Duration) context.Context` (mirroring `WithNetWait`). Inside `withLock`, bound `l.mu` acquisition and `l.lock.TryLockContext` by `lockCtx` when `WithStoreLockWait` is present, returning `ErrBusy` when only the lock-wait bound expires (`ctx.Err() == nil`) while running `fn()` on the caller's full `ctx`.
- **`agents-plugin-tool/internal/wstrackerhost/poll.go`, `host.go`, `host_sync.go`, `doc.go`, & `host_poll_test.go`:**
  - In `CheckAll` (`poll.go:101-103`): return immediately if `h.PollerRunning()` is true (matching `PreRead` at `poll.go:92-94`), and update the `CheckAll` doc comment (`poll.go:98-100`).
  - In `checkThrottled` (`poll.go:45-83`): replace `h.with(ctx, id, ...)` (`:67-72`) with `e, err := h.Entry(id)` and `if !due(e) { return nil }` before `h.withNet`, eliminating `h.open` -> `wsledger.Open` for non-due or remote-less stores; retain `due(e)` re-check inside `withNet`.
  - In `PollOnce` (`poll.go:109-133`), `StartPoll` (`poll.go:172`), `Host` (`host.go:60-104`), & `attempt` (`host_sync.go:99-122`):
    - Add `pollInterval time.Duration` (set in `StartPoll`, defaulting to `DefaultPollInterval` when unset) and in-memory per-store backoff state (`pollBackoff map[string]pollBackoffEntry{nonce, failures, lastFailureAt, nextAt}` under `h.mu`, `maxPollBackoff = 30 * time.Minute`, `pollLockWait = 5 * time.Second`, `pollStoreLockWait = 5 * time.Second`).
    - In `pollDue(e)`: consult `readSyncState(e.Dir)` (`host_sync.go:87-91`); if `s.Error == "" && !s.SyncedAt.IsZero() && s.SyncedAt.After(entry.lastFailureAt)`, clear the backoff entry (cross-process reset from external MCP/CLI syncs). Skip stores where `!h.pollDue(e)` before `h.withNet` (0 locks, 0 `open`).
    - Pass `WithLockWait(ctx, pollLockWait)` and `wsledger.WithStoreLockWait(ctx, pollStoreLockWait)` during `PollOnce`; configure `attempt` (`host_sync.go:99-122`) so poll-mode `wsledger.ErrBusy` skips overwriting `host-sync.json`'s `Error`/`SyncedAt` fields (and `withNet` returning `ErrStoreBusy` likewise skips `attempt`), while advancing exponential backoff `min(base << min(failures, 4), maxPollBackoff)` on any failure and resetting immediately in-process on success, `Host.Sync`, `Host.Check`, and `Host.Dispatch`.
  - Update `wstrackerhost/doc.go:34-39` to reflect `CheckAll`'s `PollerRunning()` guard and `PollOnce` backoff.
  - Extend `wstrackerhost/host_poll_test.go` to cover: `CheckAll` skipped when `PollerRunning()` is true, `checkThrottled` zero-`Open`/zero-`l.lock` on non-due stores, fake-clock `PollOnce` exponential backoff + cap + in-process reset on `Sync`/`Check`/`Dispatch` + cross-process reset via external `host-sync.json` `SyncedAt`, and bounded `ErrBusy` skip without overwriting `host-sync.json` `Error`/`SyncedAt`.
- **`agents-plugin-tool/internal/wsindex/remote.go` (`fetchTip` at `:67-95`), `client.go`, & `remote_test.go`:**
  - Move `defer` cleanup of `temp` **above** `c.remote(rctx, "fetch", ...)` (`remote.go:69`), executing `git update-ref -d temp` with a detached `2s` timeout context so timed-out fetches clean up `temp`.
  - Add `sweepStaleFetchLocks()` targeting `<commonDir>/refs/ticket-index-larkspur-local/v1/fetch`, triggered ONLY on `fetchTip` failure/timeout (0 extra `ReadDir` scans on `ReadCached` or TTL-hit `Read`), removing only pre-existing `*.lock` files (and loose orphaned scratch ref files; packed refs are unaffected) with `ModTime()` older than `staleFetchLockAge = 5 * time.Minute` (`c.now().Sub(info.ModTime()) >= staleFetchLockAge`).
  - Extend `wsindex/remote_test.go` to verify scratch-ref cleanup on fetch timeout, removal of pre-seeded `>= 5m`-old `*.lock` files (and loose scratch refs) on fetch failure, preservation of `< 5m` active `.lock` files, and zero sweeps on `ReadCached`/TTL-hit `Read`.

**Phase 2 & Final Verification (`w5090`):**
```bash
D:/sys_lock.sh remote w5090 parallel-run ticket-final 15 --sync '<wt>' -- \
  'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && \
   env -u WS_MCP_NAMESPACE go test -count=1 -race ./internal/wsledger ./internal/wstrackerhost ./internal/wsindex ./internal/mcp && \
   env -u WS_MCP_NAMESPACE GOOS=windows go vet ./internal/wsledger/... ./internal/wstrackerhost/... ./internal/wsindex/... ./internal/mcp/...'
```

### Result (e56f72e3) - 2026-12-08

Implemented registry-first throttle checks and the cross-process poll-lock guard for CheckAll. Poll retry state stays in memory, is scoped by registration nonce, follows the 6/12/24/30-minute default schedule, and resets for successful attempts, explicit Check/Sync/Dispatch, or a later successful sync recorded by another process. PollOnce passes five-second host and ledger acquisition bounds while keeping the full local-work context; contention backs off without overwriting persisted remote standing. Updated the host package's sync-trigger documentation.

Added additive `wsledger.WithStoreLockWait` for instance/file-lock acquisition without changing Exclusive's separate path. Index scratch cleanup is registered before fetch, uses a detached two-second context, and sweeps only stale regular files in the private loose scratch namespace after fetch failure. Fresh refs/locks and cached/successful reads stay outside the sweep.

Verification on w5090, with clean/frozen checkout during every in-slot sync:
- Targeted `go test -count=1 -v -run "TestStoreLockWait|TestCheckAllPollerAndThrottleAvoidOpen|TestPollBackoffScheduleAndResets|TestPollBusyPreservesRemoteStanding|TestFetchTipTimeoutCleansScratchAndStaleLocks|TestFetchCleanupDoesNotSweepCachedReads" ./internal/wsledger ./internal/wstrackerhost ./internal/wsindex`: **0 FAIL / 0 SKIP**; ledger 0.297s, host 17.076s, index 0.271s (`exec_sister-slapping-entryway`). Host network/mutex/ledger-file contention each returned at approximately five seconds and preserved sync-state bytes.
- Full affected-package `go test -count=1 -race -json`: wsledger **179 PASS / 0 FAIL / 0 SKIP** (50.572s), wstrackerhost **119 PASS / 0 FAIL / 0 SKIP** (51.968s), wsindex **71 PASS / 0 FAIL / 0 SKIP** (10.724s), all in `exec_bulginess-prototype-unnatural`.
- MCP initially exhausted Go's default ten-minute total-suite budget with no individual test failure. Re-ran the complete package as `env -u WS_MCP_NAMESPACE go test -count=1 -race -timeout=25m -json ./internal/mcp`: **4,299 PASS / 0 FAIL / 12 existing SKIP**, 655.399s (`exec_aloe-oblong-gambling`). The skips are existing platform/opt-in fixtures: BoardPerfServe, DashboardFolderIdleCPUFixture, DashboardHistoryWaterfallBrowser, HarnessPIDReadsThroughTheWrapperSkip, WindowsExecLongShellAndPythonUTF8, ToolCatalogTypeScriptSyntax, WhiteboardBrowserFixture, WhiteboardReopensOldRecreatedPages, WhiteboardUpdateMeasurement, WhiteboardPanelActionMeasurement, WhiteboardStoreMeasurement, and WhiteboardCheckpointResetMeasurement (each has the `Test` prefix).
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...`: **PASS**, explicit `WINDOWS_VET_PASS` in `exec_aloe-oblong-gambling`.
- Embedded inputs generated remotely with `node frontend/build.mjs --install` and `python3 scripts/generate-package-assets.py`; generated files remain uncommitted. No local Go tests/builds ran.

The first usable targeted run exposed missing required profiles in the new host registration fixtures; correction `44e501a5` supplied the profiles without weakening production validation. An earlier empty-output run was interrupted by the parent's intentional daemon reload and carried no usable test evidence.

Independent code-review-lite over `develop...HEAD`, candidate `44e501a51bd9c91a6d7ce423f325b6a15b396a1a`, merge base `e96142f1ea2e2b5468ea72d58cc6746391514737`: **CLEAN**, Critical none, Important none, omitted none. Full artifact read at `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@747bbd2a/review-paths/5db0ac98-01-findings.md`. No source changed after that review or the final successful gates.

Unresolved: none. Omitted: only the 12 existing MCP platform/opt-in fixtures reported above; no task regression was skipped. Branch retained without pushing or merging into develop.
