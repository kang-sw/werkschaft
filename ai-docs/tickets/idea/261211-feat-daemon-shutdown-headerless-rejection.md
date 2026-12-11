---
title: "헤더 없는 POST /shutdown 요청 거부 (track/0.56, T3)"
related:
  261211-feat-daemon-shutdown-caller-version-guard: prerequisite (Phase 1 header emission and T0 warn-and-allow guard)
---

# Reject Headerless POST /shutdown Requests on track/0.56

## Background

`261211-feat-daemon-shutdown-caller-version-guard` Phase 1 (`0.55.x`, T0) makes every current Go and Electron caller send `X-WS-Caller-Version` / `X-WS-Shutdown-Intent` on `POST /shutdown`, enforces `caller_version >= running_version` for header-emitting callers, and only logs a warning for headerless legacy callers. Headerless callers (for example a stale `0.51.0-dev` binary in a plugin runtime cache holding the endpoint bearer token) can therefore still evict a newer daemon until headerless requests are rejected outright.

That rejection breaks every pre-Phase-1 caller (`0.51.x`, `0.55.0`–`0.55.6`), which is a T3 old-version boundary under `ai-docs/manuals/release-compatibility.md` and must ship with the `track/0.56` minor bump (decision `(3017)` in the prerequisite ticket; ownership confirmed as `(3047)`).

## Constraints

- Lands only on `track/0.56` (minor bump), never in a `0.55.x` patch.
- Requires the prerequisite ticket's Phase 1 to be released first so `0.55.x` clients already emit the headers.
- Keep `/shutdown/all` (Desktop Full Quit) and launcher socket shutdowns out of scope, matching the prerequisite's `(3020)` surface boundary.

## Phases

### Phase 1: Reject headerless POST /shutdown with a structured error

- `handleShutdown` rejects requests without `X-WS-Caller-Version` instead of warning-and-allowing, using the prerequisite's structured `409 Conflict` JSON shape (or a distinct status/code decided at promotion).
- Record the directional T0–T3 verdict (old headerless client → new server rejected) in the release notes per `ai-docs/manuals/release-compatibility.md`.
- Retire the Phase 1 headerless warning path and any remaining metadata-free shutdown call path.
- Open at promotion: whether the Phase 1 headerless-warning logs from the `0.55.x` observation window gate the rollout, and the exact rejection status/code.
