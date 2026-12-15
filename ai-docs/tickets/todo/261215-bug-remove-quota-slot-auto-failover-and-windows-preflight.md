---
title: "한도 소진 시 자동 계정 슬롯 전환 제거 및 Windows 기본 슬롯·만료 토큰 사전 검증 보강"
---

# Remove Automatic Quota-Exhaustion Account-Slot Failover and Harden Windows Default-Slot & Expired-Token Preflight

## Background

A downstream Windows `v0.55.8` report showed Claude hitting `NoticeUsageLimit` at `23:58:28` and cascading 4 seconds later (`23:58:32`) into 17 consecutive `Failed to authenticate: OAuth session expired and could not be refreshed` errors across the lead and subagents, persisting across daemon restarts until manual intervention.

Root-cause tracing across `agents-plugin-tool/internal/wsagent/` and `agents-plugin-tool/internal/wscred/` identified three interacting defects:

1. **Unconditional automatic 429 account-slot failover across all harnesses:** `handleUsageLimitAlert` (`agents-plugin-tool/internal/wsagent/quota_continuation.go:238-246`) invokes `tryStageQuotaSlotFailover` (`agents-plugin-tool/internal/wsagent/account_slot_failover.go:114-136`) whenever `>= 2` slots exist on the harness, with no config toggle. On turn end (`agents-plugin-tool/internal/wsagent/runner_events.go:719-751,820-822`), `executeQuotaSlotFailover` switches sessions onto another slot automatically, turning an isolated slot quota pause into cross-slot oscillation or landing on an unauthenticated/expired slot.
2. **Windows / non-darwin default-slot auth preflight bypass:** `slotTargetAuthPreflight` (`agents-plugin-tool/internal/wsagent/account_slots.go:216-218`) unconditionally returns `nil` whenever `target == wscred.DefaultAccountSlotID` and `r.lifecycle(backend).DefaultSlotUsesKeychain` is `true` (`agents-plugin-tool/internal/wsagent/claude.go:62`, `agents-plugin-tool/internal/wsagent/agy.go:108`), even though `platformClaudeKeychain()` returns `nil` on `!darwin` (`agents-plugin-tool/internal/wscred/claude_slot_cred_other.go:5-7`). On Windows and Linux (and on macOS when `.credentials.json` exists on disk), `DefaultAccountSlotID` bypasses `.credentials.json` validation completely.
3. **Missing `expiresAt` validation in Claude credential preflight:** `claudeCredDoc` and `parseClaudeCredentialPayload` (`agents-plugin-tool/internal/wscred/claude_slot_cred.go:182-202`) only check whether `accessToken` or `refreshToken` is non-empty, without checking `expiresAt`. Additionally, `isClaude2aTurnRejection` (`agents-plugin-tool/internal/wsagent/claude_slots.go:118-144`) does not recognize `"authentication_failed"`, `"failed to authenticate"`, `"oauth session expired"`, or `"invalid_grant"` for 2a -> 2b fallback.

## Decisions

- `(4309)=b` (confirmed 2026-12-15): **Completely remove automatic quota-exhaustion account-slot failover across ALL harnesses** (Claude, Codex, Agy, Pi RPC, etc.). Preserve manual account-slot switching, `agent.quota_continuation` delayed same-slot retry, and `quota_hop` worker-to-parent reporting.
  - Rejected `(a)`: Claude-only removal (auto-failover causes cross-slot side effects on every harness).
  - Rejected `(c)`: Keeping dead auto-failover behind a default-off config toggle.
- `(4310)=a` (confirmed 2026-12-15): **In the same ticket, fix the Windows / non-darwin default-slot auth preflight bypass and harden Claude credential preflight against expired/unrefreshable tokens** so manual slot switches and cold starts cannot land on an unauthenticated or dead slot.
  - Rejected `(b)`: Deferring preflight hardening to a follow-up ticket.
- `(4312)=ok` (confirmed 2026-12-15): **Expired-token preflight criterion.** Add optional `ExpiresAt` (normalizing epoch seconds `< 1e12` to milliseconds, matching `agents-plugin-tool/internal/wsdashboard/plan_usage.go:745-749`) to `claudeCredDoc` (`agents-plugin-tool/internal/wscred/claude_slot_cred.go:182-188`), rejecting only when both tokens are empty OR (`refreshToken == ""` && `expiresAt > 0 && nowMs >= expiresAt`), while keeping expired `accessToken` + non-empty `refreshToken` and `expiresAt == 0` as `ClaudeSlotAuthReady`.
  - Rejected: Rejecting any expired `accessToken` regardless of `refreshToken` (would false-reject healthy slots whose short-lived access token the CLI refreshes normally).
- `(4313)=ok` (confirmed 2026-12-15): **OS-gated default-slot preflight bypass.** For `BackendClaude`, only allow the `DefaultAccountSlotID` Keychain bypass when `platformClaudeKeychain() != nil` (darwin) AND `<defaultConfigDir>/.credentials.json` is absent (`fs.ErrNotExist`), checking disk `.credentials.json` on Windows/Linux (and on darwin when present), while preserving `BackendAgy`'s `DefaultSlotUsesKeychain: true` (`agents-plugin-tool/internal/wsagent/agy.go:108`).
  - Rejected: Globally setting `DefaultSlotUsesKeychain: false` (would break Agy default slot, since `harnessHomeSpec` in `agents-plugin-tool/internal/wscred/account_slots.go:192-203` does not map `"agy"`).
- `(4314)=ok` (confirmed 2026-12-15): **2a auth-rejection patterns + shared helper/wiring preservation.** Extend `isClaude2aTurnRejection` (`agents-plugin-tool/internal/wsagent/claude_slots.go:118-144`) with `"authentication_failed"`, `"failed to authenticate"`, `"oauth session expired"`, `"invalid_grant"`; relocate `conv.sendRestoredSlotContinuation` (`agents-plugin-tool/internal/wsagent/account_slot_failover.go:311-344`) into `agents-plugin-tool/internal/wsagent/account_slots.go` (still called by `account_slots.go:498`, `native_session_recovery.go:157`, `runner_acp_recovery.go:120`, `compaction_floor_test.go:319`) and keep `Runner.quotaResetAt` / `planUsageStore` wiring (still used by `runner_recovery.go:64`, `quota_continuation.go:351`, `quota_hop.go:98`).
  - Rejected: Deleting shared helpers/wiring or leaving OAuth expiry strings unrecognized by 2a->2b fallback.
- **Compatibility tier: `T0 (transparent)`** (`ai-docs/manuals/release-compatibility.md`, patch allowed).
  - Removing `conv` in-memory failover fields (`agents-plugin-tool/internal/wsagent/runner_conv.go:400-403`: `slotExhaustedUntil`, `quotaFailoverSlot`, `quotaFailoverNotice`, `quotaFailoverManualOnly`) changes no persisted `Record` schema, MCP tool schema, or daemon wire protocol.
  - Account-slot registry persistence (`agents-plugin-tool/internal/wscred/account_slots.go:408-500`: `decodeAccountSlotsDocument` / `encode`) is untouched and retains unknown fields.
  - Extending `claudeCredDoc` (`agents-plugin-tool/internal/wscred/claude_slot_cred.go:182-188`) with an optional `expiresAt` read check is read-only over existing `.credentials.json` / Keychain payloads; callers without `expiresAt` (`0`/omitted) remain `ClaudeSlotAuthReady`, and no on-disk credential format is mutated.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- **Unified test wait criteria (`ai-docs/manuals/testing.md`):** Every new or modified test must comply with the unified wait rules: no raw `time.Sleep`, `time.After`, raw timers/tickers, or non-browser `context.WithTimeout`; no POSIX `Mode().Perm()` assertions without a Windows guard; must pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- **Zero hot-path file I/O (`ai-docs/manuals/performance.md`):** Credential preflight must run only on explicit slot switch, cold-start, or revision transitions — never on steady-state turns or `State()`.
- **Host-neutral verification:** Specify all Go builds, vets, and tests via configured `ws/exec.locked` profiles (or local `ws/exec.locked` when no remote profile is configured); never name machine-specific hostnames.
- **Untouched surfaces:**
  - Keep `agents-plugin-tool/frontend/src/conv-motion/worker-port.ts` (unrelated WebWorker fallback) untouched.
  - Keep `Runner.quotaResetAt` and `planUsageStore` wiring intact (`runner_recovery.go:64`, `quota_continuation.go:351`, `quota_hop.go:98`).
  - Preserve `BackendAgy` `DefaultSlotUsesKeychain: true` (`agy.go:108`) and manual slot-switching / `agent.quota_continuation` / `quota_hop` behaviors.

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/plan_usage.go:745-749` — epoch seconds `< 1e12` -> milliseconds normalization pattern (`usageReset`).
- `agents-plugin-tool/internal/wsagent/account_slots.go:188-229,498` — `slotTargetAuthPreflight` and `recoverSlot2aTurn` -> `sendRestoredSlotContinuation` continuation caller.
- `agents-plugin-tool/internal/wscred/claude_slot_cred.go:182-239` — `claudeCredDoc`, `parseClaudeCredentialPayload`, and `ClaudeSlotResolver.inspectRaw`.

## Phases

### Phase 1: Remove quota auto-failover across all harnesses, harden default-slot & expired-token preflight, and update docs/tests

1. **Remove automatic quota-exhaustion slot failover (`(4309)=b`):**
   - Delete `agents-plugin-tool/internal/wsagent/account_slot_failover.go` after applying the `(4314)`-settled handling for `conv.sendRestoredSlotContinuation` (`:311-344`, cleaning `"failover target process not running"` at `:313` to `"target process not running"`).
   - Update `handleUsageLimitAlert` (`agents-plugin-tool/internal/wsagent/quota_continuation.go:234-246`) to remove the `tryStageQuotaSlotFailover` call and route `NoticeUsageLimit` directly to `scheduleQuotaContinuationAfterAlert`.
   - Remove `slotExhaustedUntil`, `quotaFailoverSlot`, `quotaFailoverNotice`, and `quotaFailoverManualOnly` from `conv` (`agents-plugin-tool/internal/wsagent/runner_conv.go:389-403`), worker/lead end-of-turn failover blocks (`agents-plugin-tool/internal/wsagent/runner_events.go:716-751,820-822`), and `harnessSwitchState` snapshot/reset/rollback (`agents-plugin-tool/internal/wsagent/harness_switch.go:310-313,351-355,386-389,448-451,615-618`).
   - Update stale 429 quota slot failover wording in `ai-docs/manuals/ws-mcp.md:1419-1421`.

2. **Harden Windows/non-darwin default-slot and Claude expired-token preflight (`(4310)=a`, `(4312)`, `(4313)`, `(4314)`):**
   - Apply `(4313)` in `slotTargetAuthPreflight` (`agents-plugin-tool/internal/wsagent/account_slots.go:188-229`) and clean its comment so `DefaultAccountSlotID` Keychain bypass is gated by OS and `.credentials.json` presence per `(4313)` while preserving `BackendAgy` (`agy.go:108`).
   - Apply `(4312)` in `agents-plugin-tool/internal/wscred/claude_slot_cred.go:182-239` (+ platform helpers `claude_slot_cred_darwin.go` / `claude_slot_cred_other.go` as needed) with an injectable clock helper for deterministic expiry testing.
   - Apply `(4314)` in `isClaude2aTurnRejection` (`agents-plugin-tool/internal/wsagent/claude_slots.go:118-144`).

3. **Delete, update, and add tests (`internal/wsagent/`, `internal/wscred/`):**
   - Delete `agents-plugin-tool/internal/wsagent/account_slot_failover_test.go`.
   - Update `agents-plugin-tool/internal/wsagent/account_slot_restart_failover_test.go`: keep manual/pending restart/compaction tests (`:225-790`), shared `failSendProc` helper (`:1186-1196`, still used by `pirpcSlotTestBackend.Start` at `:67`), and Finding 6 (`:2041-2094`); remove `TestUsageLimitAutoFailoverAndPingPongGuard` (`:792-1167`) and Finding 1–4 (`:1214-1919`), replacing with a regression test proving `NoticeUsageLimit` with `>= 2` healthy slots does NOT auto-switch slots and routes directly to `quota_continuation` / `quota_hop`; update Finding 5 (`:1921-2039`) to exercise manual slot switching.
   - Update `agents-plugin-tool/internal/wsagent/account_slot_revision_failover_test.go`: keep `assertRevisionFailoverSlot` (`:13-25`) and manual revision tests (`:128-218`); remove `:70-126`; update `:27-68` to remove failover fields.
   - Update `agents-plugin-tool/internal/wsagent/agy_policy_relax_test.go:31,73`, `agents-plugin-tool/internal/wsagent/compaction_carryover_test.go:549-569`, and `agents-plugin-tool/internal/wsagent/compaction_slot_integration_test.go:447-454`; remove `agents-plugin-tool/internal/wsagent/auth_refresh_test.go:257-311` and `agents-plugin-tool/internal/wsagent/compaction_idle_nudge_test.go:776-920` (or convert `:776-920` to manual `account_slot_2b`).
   - Update `agents-plugin-tool/internal/wsagent/ephemeral_account_slots_test.go:72-101` for `!darwin` default-slot preflight enforcement.
   - Add unit tests in `agents-plugin-tool/internal/wscred/claude_slot_cred_test.go` (expired+no-refresh rejected, expired+refresh ready, future+no-refresh ready, omitted `expiresAt` ready, seconds vs milliseconds normalization, deterministic clock) and `agents-plugin-tool/internal/wsagent/claude_slot_keychain_test.go` (non-darwin/nil-keychain default slot with missing/expired/valid `.credentials.json` + 2a rejection matching OAuth expiry strings).

4. **Verification (host-neutral via configured `ws/exec.locked` profiles):**
   - From `agents-plugin-tool/`:
     - `go test -race ./internal/wscred/... ./internal/wsagent/...`
     - `go test ./internal/wsagent -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'` (and `wscred` static/wait guards)
     - `GOOS=windows go vet ./internal/wscred/... ./internal/wsagent/...` and `GOOS=windows go test -c ./internal/wsagent ./internal/wscred`
