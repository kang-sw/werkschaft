---
title: "Code Mode(ws/do) SQLite 영속 local·global 바인딩 도입"
related:
  261203-feat-mcp-ws-do-dsl-and-code-mode: builds on ws/do Goja runner
---

# Code Mode(ws/do) SQLite Persistent `local` / `global` State Bindings

## Background

`ws/do` currently creates a fresh, stateless hardened Goja VM on every invocation (`agents-plugin-tool/internal/wsdo/run.go:66-75`, `agents-plugin-tool/internal/wsdo/types.go:1-3`). Agents using Code Mode across multi-turn orchestration cannot carry structured scratch state (cursors, IDs, cached summaries, pending queues) between `ws/do` calls without either repeating payloads in prompts or overloading `ws/agenda.set` / `ws/note.write`.

Because the local daemon restarts frequently during development and hot-swaps, any cross-call `ws/do` state MUST be persisted immediately (write-through to SQLite) rather than held only in daemon RAM.

## Decisions

1. **Immediate SQLite Write-Through Durability (`(2300)=c`):** Every mutation (`set`, `del`, `update`/`cas`) commits synchronously to SQLite WAL before returning to the Goja script so state survives fresh VMs, compaction, daemon hot-swaps, and unexpected daemon crashes.
2. **Explicit Function API (`(2305)=a`):** Expose explicit, frozen helper namespaces inside `ws/do` rather than implicit JS object-property assignment:
   - `ws.local.get(key)`, `ws.local.set(key, value)`, `ws.local.del(key)`, `ws.local.keys(prefix?)`, `ws.local.clear()`
   - `ws.global.get(key)` (or `{ value, rev }` / `getWithRev(key)`), `ws.global.set(key, value, opts?)`, `ws.global.del(key, opts?)`, `ws.global.update(key, fn)` (or CAS retry via `expectedRev`), `ws.global.keys(prefix?)`
   - *Rejected alternative:* Proxy/DynamicObject property syntax (`local.x = 1`) — JS nested mutations (`local.list.push(1)`) silently lose persistence unless recursively frozen, and implicit writes obscure error handling and concurrent CAS boundaries.
3. **JSON-Only Value Contract:** Persist only JSON-serializable values (`null`, booleans, finite numbers, strings, arrays, plain objects) with a bounded per-value size ceiling (e.g., 256 KiB) and per-scope entry cap. Reject functions, closures, symbols, `undefined` (use `del`), `NaN`/`Infinity`, circular references, and host objects with a clear synchronous error.
4. **Scope Semantics & Retention:**
   - `ws.local`: Scoped to the caller's resolved `session_key` (`agents-plugin-tool/internal/mcp/hosted_key.go:13-51`). Survives daemon restarts and compaction for the same session. Pruned alongside session retention (30-day inactivity / session deletion, matching `agents-plugin-tool/internal/mcp/session_auth.go:107-152` and `session_prune.go:73-99`).
   - `ws.global`: Scoped to the project/clone identity by default (`agents-plugin-tool/internal/wsstate/paths.go:114-156`, `clone_dir.go:14-46`), shared across sessions in the same clone/project. Machine-wide scope is intentionally excluded to prevent cross-project state leakage.
5. **Authority & Concurrency Guards:**
   - Read-only workers (`authority: "read-only"`) may read `ws.local` and `ws.global` and write their own `ws.local` (or read-only on `ws.global` strictly — workers MUST NOT mutate `ws.global` unless they hold write/lead authority; enforce existing session authority rules cleanly).
   - Concurrent `ws.global` mutations use per-key rows with monotonic `rev` (integer revision) and atomic conditional SQL `UPDATE ... WHERE scope = ? AND scope_id = ? AND key = ? AND rev = ?` so parallel leads/workers cannot silently overwrite each other via whole-map read-modify-write.
6. **Dedicated SQLite Database — Compatibility Tier T0:**
   - *Compatibility Tier:* **T0 (transparent)**.
   - *Source-backed rationale:* `wsmeta` strictly rejects databases with a schema version newer than the binary (`agents-plugin-tool/internal/wsmeta/store.go:207-213`), so adding a table to `wsmeta.db` would create a T3 old-version boundary. Storing `ws/do` state in a **dedicated new SQLite file** (e.g., `do-state.db` under the existing clone/project state directory) leaves `wsmeta.db` and `wsstore` untouched: old binaries ignore the new file completely and continue working normally, while new binaries open/migrate `do-state.db` lazily on first `ws.local`/`ws.global` use (zero file I/O for scripts that do not touch persistent state).

## Constraints

- `ai-docs/manuals/shipped-surface-boundary.md`: All `ws/do` catalog hints and error messages must remain project-neutral.
- `ai-docs/manuals/ws-mcp.md`: Preserve existing MCP tool contracts and session-key ownership boundaries.
- `ai-docs/manuals/release-compatibility.md`: Maintain T0 transparency (dedicated DB file; no schema bump to `wsmeta.db` or `wsstore`).
- `ai-docs/manuals/performance.md`: Hold a single long-lived SQLite handle per clone/project store (WAL, `synchronous=NORMAL`, `busy_timeout`, bounded retry, `writeMu`); open lazily so `ws/do` calls not accessing `ws.local`/`ws.global` incur zero file operations; bound per-key payload and total row counts.
- `ai-docs/manuals/testing.md`: Deterministic unit/concurrency/reopen tests with no wall-clock sleeps; verify `-race`.

## Prior Art

- Goja `ws/do` runner & validator: `agents-plugin-tool/internal/wsdo/run.go:66-75,329-370`, `types.go:1-3,128-136`, `validate.go:276-277`, `agents-plugin-tool/internal/mcp/do_tool.go:217-257`.
- SQLite store conventions (WAL, single conn, `writeMu`, bounded retry): `agents-plugin-tool/internal/wsmeta/store.go:109-179`, `agents-plugin-tool/internal/wsstore/store.go:132-200,875-880`, `retry.go:14-73`.
- Clone/project identity & session retention: `agents-plugin-tool/internal/wsstate/paths.go:114-156`, `clone_dir.go:14-46`, `agents-plugin-tool/internal/mcp/session_auth.go:107-190`, `session_prune.go:73-99`.
- Original Code Mode design: `ai-docs/tickets/.done/261203-feat-mcp-ws-do-dsl-and-code-mode.md`.

## Phases

### Phase 1: Dedicated SQLite State Store, Goja `ws.local` / `ws.global` Bindings, and Verification

1. **Dedicated SQLite State Store (`internal/wsdo` or sibling package `internal/wsdostate`):**
   - Schema: `kv_state(scope TEXT NOT NULL, scope_id TEXT NOT NULL, key TEXT NOT NULL, value_json TEXT NOT NULL, rev INTEGER NOT NULL, updated_at INTEGER NOT NULL, PRIMARY KEY(scope, scope_id, key))` plus index on `(scope, scope_id, updated_at)` for retention pruning.
   - Open lazily per project/clone state directory with WAL, `synchronous=NORMAL`, `busy_timeout`, single held connection + `writeMu` + bounded SQLite retry, and graceful `Close()` on daemon shutdown.
   - Atomic operations: `Get` (returns value + rev + found), `Set` (unconditional or CAS with `expectedRev`), `Delete` (unconditional or CAS), `Keys(prefix)`, `Clear` (for `local` scope), and `PruneStaleSessions(olderThan)`.
   - Bounds: validate key format/length, JSON payload size limit, and max keys per scope.
2. **Goja Bridge & `ws/do` Wiring (`internal/wsdo`, `internal/mcp/do_tool.go`):**
   - Extend `wsdo.RunOptions` with an optional `StateBridge` (nil when unavailable/unneeded).
   - Inject frozen `ws.local` (`get`, `set`, `del`, `keys`, `clear`) and `ws.global` (`get`, `getWithRev`, `set`, `del`, `update`, `keys`) into the Goja VM alongside existing tool wrappers, strictly enforcing JSON-only value serialization before write.
   - Bind `local` to the resolved `session_key` and `global` to the resolved clone/project key; enforce caller authority so read-only workers cannot mutate `ws.global`.
   - Record state operations cleanly in the `ws/do` execution trace (operation name, key, status, duration — omitting large values from trace spam).
   - Document `ws.local` and `ws.global` concisely in the Code Mode `<tool-catalog>` preamble so agents know they exist without extra discovery turns.
   - Hook `local` session pruning into existing session-prune lifecycle (`session_prune.go`) so expired sessions do not leak rows.
3. **Verification:**
   - Unit tests for JSON serialization validation (rejects functions, symbols, circular refs, `NaN`/`Infinity`, oversized payloads).
   - Durability test: write via `ws/do`, close and reopen the SQLite store (simulating daemon restart/crash), and verify `ws.local` and `ws.global` return identical values and revisions.
   - Concurrency & CAS test (`go test -race`): parallel writers contending on the same `ws.global` key via `update`/CAS lose zero updates.
   - Authority test: read-only worker can read `ws.global` and use `ws.local` (or is blocked from mutating `ws.global`), while write-authorized lead/worker can mutate `ws.global`.
   - Zero-I/O test: running `ws/do` without touching `ws.local`/`ws.global` does not create or open `do-state.db`.
   - Compatibility check: existing `wsmeta.db` and `wsstore` files and schema versions remain completely untouched.
