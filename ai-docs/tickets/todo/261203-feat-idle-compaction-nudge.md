---
title: "유휴 세션 자동 압축 권고(IdleCompactionNudge: 100k + 25분 idle 1회성 넛지)"
related:
  261203-feat-rail-child-sleep-and-lead-parking-timeout-15m: 15-minute lead auto-parking timeout interacts with a 25-minute idle compaction nudge (must decide whether nudge fires pre-parking, wakes parked lead, or applies only while awake/unparked)
  261203-fix-compaction-native-fallback-threshold-120pct: sibling compaction threshold refinement in internal/wsagent/compaction.go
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
- **Interaction with 15-minute lead auto-parking (`261203-feat-rail-child-sleep-and-lead-parking-timeout-15m`) — Open design point to settle at `ready/` promotion:**
  - If default lead auto-parking is `15 minutes` while `IdleCompactionNudge` defaults to `25 minutes`, the lead process will already be parked when minute 25 arrives. At `ready/` promotion, explicitly decide between:
    1. Firing `IdleCompactionNudge` *only while the lead process is still running* (e.g. when auto-parking is disabled or `idle_timeout_seconds > idle_nudge_minutes`), or
    2. Running `IdleCompactionNudge` *before* auto-parking (e.g., nudge at minute 10–14 before parking at 15, or parking after nudge), or
    3. Allowing the 25-minute timer to wake a parked lead once to compact cleanly and then park again.
- **Compatibility Tier:** **T0 (transparent)** — daemon-internal timer/nudge behavior + additive optional config keys; older binaries ignore unknown config keys.

## Constraints

- Follow `ai-docs/manuals/config-settings-ui.md` (if exposed in Settings UI), `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- Never fire `IdleCompactionNudge` while a lead turn, child subagent (`keepsAwakeLocked()`), or hosted exec job is active, and never allow the nudge turn itself to reset the latch into an infinite 25-minute nudge loop!
- Keep all edited non-exempt files under 40,960 bytes (check `agents-plugin-tool/internal/wsagent/compaction.go` size limit and extract a focused helper file if needed).

## Phases

### Phase 1: Configurable `IdleCompactionNudge` Timer, Latch, and Tests

1. **Configuration (`internal/wsconfig/compaction.go` + Settings UI parity if exposed):**
   - Add config fields for idle compaction nudge token threshold (default `100000`, `0` disables) and idle duration (default `25m` / `1500s`), wired cleanly through `wsconfig`, `config_registry.go`, manifests, and i18n tables (`en.json` / `ko.json`).
2. **Timer & per-idle-stretch latch (`internal/wsagent/`):**
   - Arm the idle-compaction timer when a hosted lead finishes a real turn with usage `>= threshold` and `idleNow()` holds (respecting the settled interaction with auto-parking).
   - On timer expiry, recheck `idleNow()`, usage `>= threshold`, and that the nudge has not already fired since the last non-nudge turn.
   - Deliver a single gentle advisory prompt naming the observed token usage (`N`k) and idle duration (`m` min), inviting optional `ws/compact` without forcing native `/compact`.
   - Set a latch so if the agent declines/ignores and finishes its turn without compacting, the timer does **not** re-arm until a subsequent non-nudge turn (user input, peer/child mail, cron, etc.) completes and returns to idle.
3. **Verification:**
   - Unit tests in `agents-plugin-tool/internal/wsagent/` covering:
     - Fires once after `m` minutes of true idle above `N`k tokens.
     - Does NOT fire below `N`k tokens, while a child subagent or live exec is running (`keepsAwakeLocked()`), or on a second idle stretch after the agent ignored the nudge (no infinite loop).
     - Re-arms cleanly after a real user/mail turn finishes and becomes idle again.
   - Run `go test -race ./internal/wsagent ./internal/wsconfig` and `cd agents-plugin-tool && GOOS=windows go vet ./...`.
