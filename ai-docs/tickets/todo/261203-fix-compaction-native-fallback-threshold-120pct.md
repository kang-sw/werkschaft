---
title: "컴팩션 자동 네이티브 /compact 폴백 120% 임계값 분리 및 활성 ws/compact 보호"
---

# Separate Automatic Native `/compact` Fallback to 120% of Hard Point and Protect In-Flight `ws/compact`

## Background

During hosted long-running sessions, continuous turns can cross the default soft nudge (`60% | 180k`) and reach the hard point (`80% | 230k`) without acting on a soft nudge, because:
1. Normal soft advisory staging only runs in `compactIdle` (`agents-plugin-tool/internal/wsagent/compaction.go:963-998`), while lead mid-turn steering begins only at or above hard (`compaction.go:1859-1878`).
2. Default thresholds are `60% | 180k` (soft) and `80% | 230k` (hard) in `agents-plugin-tool/internal/wsconfig/compaction.go:25-33,70-88`.
3. When usage crosses `100%` of the hard point (`230k`), an automatic hard-cap request immediately enters the native-first `/compact` path when `req.auto` is true and the summary is empty (`compaction.go:1114-1121`, `:1177-1185`), sending `wsinbox.Command{Name: "compact"}`.
4. Meanwhile, the existing `120%` escalation ceiling (`276k`, `compaction.go:1419-1447`) only governs hard-turn interruption — not native `/compact` fallback.
5. As a result, when a lead responds promptly to the `230k` hard nudge by calling `ws/compact` with structured `summary` and `agenda_updates`, the automatic native `/compact` fires at the same `100%` hard threshold, cancels/clears the queued `ws/compact` (`compaction.go:2266-2268`), and drops the structured `agenda_updates` and in-flight turn state.

## Decisions

- **`(2074)` (Owner confirmed 2026-12-03):** Separate the automatic native `/compact` fallback threshold from the `ws/compact` hard nudge threshold (`100%` / `230k`) — raising automatic native fallback to **`120%`** of the hard point (configurable, aligned with the existing `120%` escalation margin) — and suppress automatic native-first `/compact` whenever a structured `ws/compact` request (`compactPending`, `compacting`, or `compactCommand`) is already queued or in-flight.
- **Compatibility Tier:** **T0 (transparent)** — daemon-internal compaction threshold logic and optional additive config knob (if exposed); older binaries ignore unknown config fields and keep existing behavior.

## Constraints

- Follow `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/shipped-surface-boundary.md`, and `ai-docs/manuals/config-settings-ui.md` (if a config key is exposed to Settings UI).
- Preserve hard-turn interruption safety (`compaction.go:1419-1447`) and Claude worker auto-compact backstop behavior (`claude_autocompact.go:37-40,67-85`) so runaway sessions that ignore `ws/compact` nudges still fall back to native `/compact` safely once they reach `120%`.
- Keep all edited non-exempt files under 40,960 bytes (check `compaction.go` size cap before adding lines; extract a small helper file if needed).

## Phases

### Phase 1: Separate Native `/compact` Fallback Threshold (120%) and Guard Queued `ws/compact`

1. **Threshold separation (`internal/wsagent/compaction.go` & `internal/wsconfig/compaction.go`):**
   - Keep `aboveCompactHard()` (`100%` of hard point, default `230k`) as the trigger for the `ws/compact` hard nudge so the agent has a clean turn window to call `ws/compact` with `summary` and `agenda_updates`.
   - Introduce `aboveNativeFallback()` (defaulting to `120%` of the resolved hard point, matching the existing `120%` escalation margin in `compaction.go:1419-1447`) to gate automatic native-first `/compact` (`wsinbox.Command{Name: "compact"}`) selection (`compaction.go:1114-1121,1177-1185`).
   - Audit whether continuous-turn leads should also surface a non-disruptive soft nudge or preserve existing `compactIdle` behavior without regressing mid-turn noise.
2. **Protect queued/in-flight `ws/compact`:**
   - Suppress automatic native-first `/compact` selection while `compactPending`, `compacting`, or an explicit structured `ws/compact` request is already queued/active (`compaction.go:348-350,1114-1121`), so structured `agenda_updates` and `summary` are not canceled and discarded by a colliding automatic `/compact`.
   - Ensure explicit user-typed `/compact` still works immediately as before.
3. **Tests & verification:**
   - Add unit tests in `agents-plugin-tool/internal/wsagent/` verifying:
     1. At `100%..119%` of hard point, hard nudge fires without triggering automatic native `/compact`, allowing `ws/compact` + `agenda_updates` to complete cleanly.
     2. When `ws/compact` is already queued/pending at hard point, automatic native `/compact` does not preempt or clear it.
     3. At `>= 120%` of hard point without a queued `ws/compact` (e.g., an agent ignoring nudges), automatic native `/compact` fallback triggers reliably as the safety backstop.
   - Run `go test -race ./internal/wsagent ./internal/wsconfig` and `cd agents-plugin-tool && GOOS=windows go vet ./...`.
