---
title: "유휴 세션 자동 압축 권고(IdleCompactionNudge: 100k + 25분 idle 1회성 넛지)"
related:
  261203-feat-rail-child-sleep-and-lead-parking-timeout-15m: 15-minute lead auto-parking timeout interacts with a 25-minute idle compaction nudge (settled via (2080)=a: wake-once at 25m then re-park)
  261203-fix-compaction-native-fallback-threshold-120pct: sibling compaction threshold refinement in internal/wsagent/compaction.go
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7c9e0d268ad106e1
sage-review-completeness-reviewed: 7c9e0d268ad106e1
completed: 2026-12-03
---

# IdleCompactionNudge: Gentle One-Shot Compaction Advisory After Extended Idle Above 100k Tokens

## Background

Hosted leads often accumulate 100k+ tokens of context during a work burst, finish their turn, and then sit idle for a long stretch (25+ minutes) while well below the regular soft compaction threshold (`180k` / `60%`). By the time the next task begins, that stale context adds unnecessary token cost and latency, even though an idle pause is the cleanest, lowest-risk moment for the lead to summarize and compact its own session state via `ws/compact`.

## Decisions

- **Owner proposal (2026-12-03, `todo/` capture for office continuation):**
  - Introduce an `IdleCompactionNudge` mechanism with sensible defaults:
    - **Token threshold:** default `~100k` tokens (configurable via `wsconfig` / Settings UI; `0` disables).
    - **Idle duration:** default `25 minutes` after turn end (configurable; requires true idle — no active lead turn, active children, or owned live execs via `idleNow()` / `keepsAwakeLocked()`).
    - **One-shot gentle nudge per idle stretch:** After the session stays idle for `m` minutes while context usage is above `N`k tokens, send **one** extra advisory turn nudging the agent in a gentle, non-mandatory tone (e.g., *"Context usage is above N k tokens and this session has been idle for m minutes. If nothing active needs the raw history, this may be a good time to compact via `ws/compact`."*).
    - **Latch on ignore:** If the agent chooses not to compact (ignores the suggestion and ends its turn), **do not re-nudge** during the same idle stretch; defer/re-arm only after a subsequent real turn finishes and enters a new idle period.
- **`(2080)=a` (Owner confirmed 2026-12-03, with anti-loop latch-reset guard):**
  - **Wake-once at minute 25, then re-park:** Preserve both defaults (`15m` lead auto-parking in `261203-feat-rail-child-sleep-and-lead-parking-timeout-15m` and `25m` `IdleCompactionNudge`). When the daemon's idle-compaction timer expires after `compaction.idle_nudge_seconds` (default `1500s`) for an open hosted lead — including one that was already auto-parked at minute 15 — whose last known context usage is `>= compaction.idle_nudge_tokens` (unlatched, `idleNow()` holds), wake the lead once (subject to background/ChatGPT consent admission gates matching `ws/cron` in `agents-plugin-tool/internal/wsagent/cron_seams.go#L85-L117`) to deliver the single gentle advisory turn, latch on turn end, and let normal idle auto-parking re-park the lead afterwards.
    - *Rejected:* Lowering the default nudge delay below 15m to run pre-parking (alters the 25m idle semantics); awake-only delivery with 15m/25m defaults (leaves `IdleCompactionNudge` dormant by default).
  - **Anti-loop post-compaction latch-reset guard (owner requirement on `(2080)=a`):** Once `IdleCompactionNudge` latches after firing, **do NOT clear/unlatch the flag merely because a compaction completed** (nor on the nudge turn or any internal continuation turn). Clear/unlatch the post-compaction state **only when observed context usage drops strictly below `compaction.idle_nudge_tokens` (default `< 100k`)**, so if compaction leaves the session still `>= 100k` (e.g., large prompts or immediate re-reads), the latch stays armed and cannot enter a repeated wake -> nudge -> compact loop. A subsequent non-nudge external turn (user input, peer/child mail, cron) completing still governs re-arming for a future idle stretch once the latch is cleared or reset by new user work (and never re-arms if an idle compaction left usage `>= threshold` without new external work).
- **`(2081)` (Auto-confirmed `[technical]`):** Use **`compaction.idle_nudge_tokens`** (string-encoded non-negative integer tokens, default `"100000"`, `"0"` disables) and **`compaction.idle_nudge_seconds`** (string-encoded positive integer seconds, default `"1500"`) stored in `Config.Overrides` (`map[string]string`), matching the existing `compaction.*` namespace (`agents-plugin-tool/internal/wsconfig/compaction.go#L26-L34`) and wired through `config_registry.go`, manifests, Settings UI, and i18n per `ai-docs/manuals/config-settings-ui.md` — over ad-hoc top-level config fields or unexposed daemon flags.
  - *Rejected:* New top-level `Config` struct fields — breaks uniform `wsconfig` override layering and requires extra preservation plumbing.
- **`(2085)` (Auto-confirmed `[technical]`):** Treat an open hosted lead stopped via manual rail sleep the same as an auto-parked open lead for the 25-minute `IdleCompactionNudge` wake (consistent with `ws/cron` and mail wakes, since both stop paths call `stopProcess` without separate stopped-reason state); suppress `IdleCompactionNudge` for the current idle stretch when `compactIdle` (`agents-plugin-tool/internal/wsagent/compaction.go#L963-L998`) already delivered a regular soft advisory in that stretch; capture the last-known usage snapshot at turn end (so process stop clearing fresh-usage state does not drop it); and keep timer/latch state in-memory only (not persisted across daemon restarts).
  - *Rejected:* Separate persisted manual-vs-auto-stop wake flags or duplicate soft advisories at 180k+ (unnecessary state complexity and double-nudge wakes).
- **Compatibility Tier:** **T0 (transparent)** — daemon-internal timer/nudge behavior plus additive string overrides `compaction.idle_nudge_tokens` / `compaction.idle_nudge_seconds` in `Config.Overrides`; older binaries unmarshal and preserve unknown string overrides without error (`agents-plugin-tool/internal/wsconfig/config.go#L40, #L120-L128`, `agents-plugin-tool/internal/wsconfig/preserve.go#L14-L46`) and ignore them on read.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)

- Follow `ai-docs/manuals/config-settings-ui.md` (if exposed in Settings UI), `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- Never fire `IdleCompactionNudge` while a lead turn, child subagent (`keepsAwakeLocked()`), or hosted exec job is active; respect the same background/ChatGPT consent admission gates as `ws/cron` (`agents-plugin-tool/internal/wsagent/cron_seams.go#L85-L117`) when waking a parked open lead.
- Anti-loop latch-reset invariant (owner requirement on `(2080)=a`): never allow the nudge turn itself, compaction completion, or an internal continuation turn to clear the latch while observed context usage remains `>= compaction.idle_nudge_tokens`; clear the post-compaction latch only when observed usage drops strictly below `< compaction.idle_nudge_tokens`.
- Keep all edited non-exempt files under 40,960 bytes (`agents-plugin-tool/internal/wsagent/compaction.go` is already 90,574 bytes, so extract `IdleCompactionNudge` timer/latch logic into a focused helper file such as `compaction_idle_nudge.go`).

## Prior Decisions

- 261203-feat-rail-child-sleep-and-lead-parking-timeout-15m (2026-12-03, commit): "Recorded the explicit design interaction with 261203-feat-rail-child-sleep-and-lead-parking-timeout-15m (15m auto-parking vs 25m idle nudge) to settle cleanly at ready/ promotion." — bearing: constrains
- b89fd2f8 (2026-12-01, commit): "Use a 60-second acquisition-inclusive context, process/turn validation and cancellation without delivery callbacks to avoid stale cuts and duplicate continuations." — bearing: constrains
- 1b62b84d (2026-11-30, commit): "Implements owner-approved decisions (1820)=b and (1821)=a plus compaction timing across claude, codex, agy, and pi-rpc." — bearing: constrains
- 261002-feat-pi-lead-ws-owned-compaction (2026-10-02, commit): "The advisory nudge is a followUp with triggerTurn so an idle lead prepares at the run boundary; Pi continues a run for messages queued by agent_end handlers." — bearing: supports
- 261002-chore-ws-pi-retire-ws-claude-and-soften-compaction-advisory (2026-10-02, Decisions): "Context usage is <P>% of the window (advisory point: <A>%). This is a light nudge, not an instruction to stop." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/, agents-plugin-tool/internal/wsconfig/compaction.go, agents-plugin-tool/internal/mcp/config_registry.go, internal/wsi18n/tables/en.json and ko.json |
| scope.surface | cross-module | daemon idle scheduling plus wsconfig, MCP settings registry and Settings UI |
| scope.new_public_symbol | yes | `compaction.idle_nudge_tokens` and `compaction.idle_nudge_seconds` configuration keys (`wsconfig`) |
| scope.new_type_contract | yes | New threshold and duration config fields: 100000 tokens with 0 disabling, 1500 seconds |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/lead_idle_test.go, compaction_advisory_test.go; agents-plugin-tool/internal/wsconfig/compaction_test.go |
| complexity.reuse_points | confirmed | idleNow in agents-plugin-tool/internal/wsagent/runner_events_process.go#L459-L491; keepsAwakeLocked in agent_admission.go#L187-L207; compactIdle in compaction.go#L963-L998 |
| complexity.side_effect_risk | moderate | Timer injects an extra model turn and may interact with process parking |
| risk.correctness | high | Latch must distinguish nudge completion from real turns and recheck idle on timer expiry |
| risk.fit | moderate | Wake-once at 25m + re-park (2080)=a coordinates with 15m parking, cron consent gates, and post-compaction < threshold latch reset |
| risk.test | high | Requires deterministic timer, parked-lead wake, child/exec activity, ignored-nudge, post-compaction >=/< threshold latch, and real-turn rearm coverage |
| risk.security_or_contract | moderate | Additive T0 config in Config.Overrides (wsconfig/config.go#L40, preserve.go#L14-L46); wake respects background/ChatGPT consent gates |

## Phases

### Phase 1: Configurable `IdleCompactionNudge` Timer, Latch, and Tests

1. **Configuration (`agents-plugin-tool/internal/wsconfig/compaction.go` + Settings UI parity; existing defaults: agents-plugin-tool/internal/wsconfig/compaction.go#L25-L34):**
   - Add `compaction.idle_nudge_tokens` (default `100000`, `0` disables) and `compaction.idle_nudge_seconds` (default `1500` / 25m) per `(2081)`, wired cleanly through `wsconfig`, `agents-plugin-tool/internal/mcp/config_registry.go`, manifests (`config-manifest.json`, `agy-config-manifest.json`, `dashboard-config-manifest.json`), Settings UI routes/metadata, and i18n tables (`agents-plugin-tool/internal/wsi18n/tables/en.json` / `agents-plugin-tool/internal/wsi18n/tables/ko.json`), then regenerate package assets.
2. **Timer, parked-lead wake, & anti-loop latch (`internal/wsagent/compaction_idle_nudge.go`):**
   - Capture the lead's last-known context usage snapshot at turn end (so process stop clearing live fresh-usage state does not drop it) and arm an in-memory daemon-level idle-compaction timer (not persisted across daemon restarts) when a hosted lead finishes a real turn with usage `>= compaction.idle_nudge_tokens`, `idleNow()` holds, and `compactIdle` (`compaction.go#L963-L998`) did not already deliver a regular soft advisory in this idle stretch — persisting across 15-minute auto-parking or manual rail sleep so any stopped open lead still qualifies at minute 25 per `(2080)=a` and `(2085)`.
   - On timer expiry, recheck `idleNow()`, open/not-closed state, captured usage `>= compaction.idle_nudge_tokens`, no prior soft advisory in the same idle stretch, and that the latch is not armed; if the lead is stopped/parked, wake it once (subject to `cron_seams.go#L85-L117` background/ChatGPT consent admission gates) to deliver a single gentle advisory prompt naming the observed token usage (`N`k) and idle duration (`m` min), inviting optional `ws/compact` without forcing native `/compact`, then let normal idle auto-parking re-park it afterwards.
   - **Anti-loop latch-reset guard (`(2080)=a`):** Arm the latch as soon as the nudge fires. Do **not** clear the latch when the nudge turn finishes, when a compaction completes, or when an internal continuation finishes if observed context usage remains `>= compaction.idle_nudge_tokens`. Clear the post-compaction latch **only** when observed context usage drops strictly below `< compaction.idle_nudge_tokens` (and never let an ignored nudge re-arm on the same idle stretch; re-arming requires either post-compaction usage dropping `< threshold` or a subsequent non-nudge external turn).
3. **Verification:**
   - Unit tests in `agents-plugin-tool/internal/wsagent/` and `internal/wsconfig/` covering:
     - Fires once after `m` minutes of true idle above `N`k tokens (both while awake and by waking a parked/manually-slept open lead once and letting it re-park, while honoring consent suppression when denied).
     - Does NOT fire below `N`k tokens, when `compactIdle` already delivered a regular soft advisory in the same idle stretch, while a child subagent or live exec is running (`keepsAwakeLocked()`), or on a second idle stretch after the agent ignored the nudge (no infinite loop).
     - **Post-compaction anti-loop invariant (`(2080)=a`):** After an idle nudge triggers compaction, if observed post-compaction usage is still `>= compaction.idle_nudge_tokens`, the latch stays armed and does NOT fire again; when observed post-compaction usage drops strictly `< compaction.idle_nudge_tokens`, the latch resets cleanly so future growth `>= threshold` can arm again.
     - Re-arms cleanly after a real user/mail turn finishes and becomes idle again.
   - Run `cd agents-plugin-tool && go test -race ./internal/wsagent ./internal/wsconfig ./internal/mcp ./internal/wsdashboard` and `cd agents-plugin-tool && GOOS=windows go vet ./...` (module root: agents-plugin-tool/go.mod#L1-L3), plus `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `python3 -m unittest discover agents-plugin-wsflow/tests`.

### Result (c725441) - 2026-12-03

- **What landed:**
  - **Config, registry, portability, Settings UI catalog, and i18n (`8699bbc`, `c725441`):** Added `compaction.idle_nudge_tokens` (default `"100000"`, `0` disables) and `compaction.idle_nudge_seconds` (default `"1500"`, bounded to `1..MaxCompactionIdleNudgeSeconds` where `MaxCompactionIdleNudgeSeconds = math.MaxInt64 / time.Second = 9223372036`) in `internal/wsconfig/compaction.go` (`CompactionDefaults`, `ParseIdleNudgeTokens`, `ParseIdleNudgeSeconds`), wired through `internal/mcp/compaction.go` (extracted `compactionConfigEntries` and `appendCompactionTuningKnobs`, keeping `config_registry.go` at 42,554 B / `-284 B` and `server_config.go` at 56,137 B / `-3,476 B`), `internal/wsconfigservice/transfer_portability.go` (portable `"compaction"` group plus explicit `"compaction.idle_nudge_tokens"` exemption from the `"token"` secret substring filter), `internal/wsdashboard/assets/dashboard-settings-catalog.json`, and all 11 locale files under `internal/wsi18n/tables/*.json`.
  - **Daemon idle timer, parked/slept wake, consent gating, and anti-loop latch (`13cd90f`, `c725441`):** Added `internal/wsagent/compaction_idle_nudge.go` (conversation-owned in-memory state/timer via `Options.Timer` persisting across 15m auto-parking and manual rail sleep; extracted `compaction_restore.go` so `compaction.go` shrank by 983 B to 90,123 B) with minimal lifecycle hooks in `compaction.go`, `runner_conv.go`, `runner_conv_input.go`, `runner_events.go`, `durable_turn.go`, `runner_finish_close.go`, and `visibility.go`. Rechecks `idleNow()`, open/non-hidden/non-foreign lead state, pending work/queues/mail/reports/execs/children, captured turn-end usage snapshot, soft-advisory suppression, and pre-wake + durable OpenAI/ChatGPT `withPlanBackgroundConsent` before delivering one gentle non-mandatory `ws/compact` suggestion and letting normal idle parking re-park afterwards. Preserves the anti-loop latch across nudge turns, compaction completion, and internal continuations while resetting cleanly on observed usage `< threshold`, `KindReset`, or a subsequent completed real external turn (user, mail, or cron).
  - **Lite review fixes (`c725441`):** Resolved both Important findings from `code-review-lite` (`2039d4df-01-findings.md`): (1) removed the `postCompact` gate that had blocked external turns from resetting `latched` after high-usage compaction while preserving anti-loop suppression on internal continuations; (2) capped `compaction.idle_nudge_seconds` at `MaxCompactionIdleNudgeSeconds` across `wsconfig`, MCP/Settings UI `Maximum` metadata, and `wsagent` timer fallback, adding boundary tests at `Max` and `Max+1`.
- **Verification:**
  - `cd agents-plugin-tool && go test -race -timeout 20m ./internal/wsagent`: PASS (`406.344s`, full package including all `TestIdleCompactionNudge*` deterministic timer tests).
  - `cd agents-plugin-tool && go test -race ./internal/wsconfig ./internal/wsconfigservice ./internal/wstestutil`: PASS (`wsconfig` 21.743s, `wsconfigservice` 2.552s, `wstestutil` including `TestTestwaitRatchet` 32.540s; zero `time.Sleep` violations).
  - `cd agents-plugin-tool && go test -race ./internal/mcp -run 'TestCompaction|TestNativeFallback|TestIdleNudge|TestDashboardSettingsUI|TestConfigTransfer|TestSettingsDescriptionDigest|TestConfigRegistry'`: PASS (`6.530s`).
  - `cd agents-plugin-tool && go test -race ./internal/wsdashboard -run 'TestFrontendSettings|TestConfig|TestSettings'`: PASS (`13.903s`).
  - `cd agents-plugin-tool && GOOS=windows go vet ./...`: PASS (exit 0).
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: PASS (exit 0); `git diff --check`: PASS; all edited non-exempt files `< 40,960 B` and LF-only; oversized `compaction.go` (`-983 B`), `config_registry.go` (`-284 B`), and `server_config.go` (`-3,476 B`) all have negative net byte growth.
  - Pre-existing unrelated baseline failures observed on `develop` (`393f325`): full `internal/wsi18n` (`gear.theme.auto` / `chip.bulk.*`), `internal/mcp` (`TestHarnessWordingGolden`), `internal/wsdashboard` (`TestDashboardAssetSourceAssembly` / node timeout), and 1/206 in `python3 -m unittest discover agents-plugin-wsflow/tests` (`internal/wschat/schema.go:165,174`) — zero failures on any `compaction.idle_nudge_*` or `IdleCompactionNudge` surface.
- **Decisions:**
  - Explicitly exempted `compaction.idle_nudge_tokens` in `wsconfigservice.transferExcludedKey` alongside `claude.display_summary_context_tokens` so portable config transfer does not mistake the `"token"` substring for a secret.
  - Retired completed internal durable idle-nudge inputs in `onIdleCompactionTurnEnd` without publishing a user result because internal turns bypass ordinary `settleTurn`; without explicit retirement, `kick()` would replay the completed background suggestion.
  - Kept compatibility at **T0 (transparent)**: additive `Config.Overrides` keys only, no persistent schema changes, in-memory daemon timer/latch state.
