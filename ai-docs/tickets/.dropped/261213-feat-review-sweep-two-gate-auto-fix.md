---
title: 즉시 범위 리뷰 스윕 2단계 검증 자동 수정·병합 모드
dropped: 2026-12-13
---

# Two-Gate Autonomous Fix and Merge Mode for Immediate Range-Review Sweeps

## Background

Today, the shipped lead workflow manual (`agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`, `### User alerts and alarms`) classifies every immediate range-review sweep result other than `status: done` with `outcome: clear` — including routine fixable findings (`outcome: fix`) and missing `Block ticket` prompts (`status: ask-user`) — as a mandatory stop requiring user escalation (`whiteboard.update` + `session.call_user`) and waiting for a user reply before resuming. In parallel-worktree workflows where multiple branches land on `review-track`, waiting on per-sweep user confirmation for bounded, clearly fixable review findings stalls sweep closure, lets unreviewed merges accumulate, and lengthens review delay.

On the handler side (`agents-plugin-wsflow/rsrc/review-handler/review-handler.md`), an immediate sweep with `outcome: fix` and `Block ticket: none` currently halts with `status: ask-user` to request a single-token block-ticket stem before stamping or prefix bisection, even when the caller intends to immediately repair verified findings and re-review the extended range to `pass`.

Meanwhile, existing review-watermark configuration (`review.watermark_mode`, `review.watermark_merges`, `review.watermark_lines` in `agents-plugin-tool/internal/mcp/review_watermark_config.go` and `internal/wsconfig/scope.go`) governs sweep triggering and merge refusal, not repair autonomy, and `merge_confirm: skip` applies to `/lead-run` branch landing (`agents-plugin-wsflow/rsrc/run-section.md`) rather than bypassing immediate-sweep stops or authorizing sweep repairs.

This ticket introduces a downstream-first, opt-in two-gate autonomous sweep-repair flow so leads can triage, verify, fix, merge, and re-review bounded immediate-sweep findings without stalling on per-sweep user approval, while preserving strict safety boundaries against false positives, premature patching, or unapproved policy/architectural changes.

## Decisions

- **(3794)=a (2026-12-13):** Support an autonomous immediate-sweep fix-and-merge workflow in the shipped workflow/playbook surface gated by two mandatory checks before any repair lands:
  1. **Gate 1 — Lead suitability check:** Before dispatching autonomous repairs, the lead evaluates whether each reported Critical/Important finding is bounded, appropriate to fix right now, and free of policy, architectural, or compatibility-boundary judgment (escalating to the user when a finding is unsuitable for autonomous repair).
  2. **Gate 2 — Implementer truth-verification check:** Before editing code, the fix implementer independently verifies against the current `review-track` HEAD whether each reported finding is genuinely real and still present (pushing back with evidence and skipping spurious edits for false positives or findings already resolved by newer commits).
  When both gates pass, the lead runs autonomous fix -> verification -> clean merge onto `review-track` -> extended-range re-review (`Retry:`) to advance the review ledger frontier to `pass`, without blocking on per-sweep user approval.

## Constraints

- **Downstream-first shipped surface:** Follow `ai-docs/manuals/shipped-surface-boundary.md` and `ai-docs/manuals/skill-authoring.md`. Shipped playbook text, runtime strings, and config declarations must remain strictly project-neutral and must not reference repository-only files, notes, or operational postures.
- **Mirroring & settings parity:** Follow `ai-docs/manuals/wsflow-mirroring.md` and `ai-docs/manuals/config-settings-ui.md` for any additions to `agents-plugin-wsflow/` playbooks, `config-manifest.json` / `agy-config-manifest.json` / `dashboard-config-manifest.json`, `config_registry*.go`, and dashboard settings translations.
- **Release compatibility:** Follow `ai-docs/manuals/release-compatibility.md`. Target **T0 (transparent)** compatibility: conservative existing defaults must remain unchanged, old binaries must ignore any additive config keys or playbook fields without data loss, and directional read/write/reopen evidence must be cited in `## Decisions` before `ready/` promotion.
- **Testing & MCP runbook:** Follow `ai-docs/manuals/ws-mcp.md` and `ai-docs/manuals/testing.md` for all Go config/render/playbook-contract tests.
- **True stops remain stops:** Infrastructure/launch failures (`worktree.acquire` errors, pool exhaustion, handler crash/loss, stall timeout, `review.stamp`/`git.commit` refusal, `review_watermark_diverged`, non-`merged` merge failures) and genuine `judgment` / policy / architectural / T3-boundary findings must continue to escalate via mandatory stop escalation.

## Open Decision Queue

Last ID: (3799)

- (3795) [open] [policy] Choose the opt-in configuration surface and default posture for downstream projects.
  Context: `review.watermark_mode` (`off|nudge|require`) controls sweep triggering, not repair autonomy, and standalone defaults stay conservative.
  Options:
  a) Add a dedicated opt-in config key (e.g., `review.sweep_fix_mode: "ask" | "auto"`, default `"ask"`) registered in config registry/manifests and injected into the rendered workflow manual.
  b) Extend `review.watermark_mode` with new enum values coupling sweep triggers and auto-fix behavior.
  c) Make 2-gate auto-fix the unconditional default for all projects with no opt-in switch.
  Recommendation: a — preserves conservative defaults and T0 backward compatibility while keeping sweep triggering decoupled from repair autonomy.

- (3796) [open] [policy] Define how `review-handler` behaves on `outcome: fix` when `Block ticket: none` under auto-fix mode.
  Context: `agents-plugin-wsflow/rsrc/review-handler/review-handler.md` currently halts with `status: ask-user` whenever `outcome: fix` needs a `block` stamp and `Block ticket: none` was passed.
  Options:
  a) Add an explicit task-block option (e.g., `Block stamp: defer` or `Auto-fix: yes`) under which `review-handler` returns `status: done`, `outcome: fix`, `findings`, and any cleared-prefix `pass` stamps without halting on `ask-user` for a block ticket, letting the lead run Gate 1 + Gate 2 repairs and extended-range re-review directly.
  b) Require the lead to create a tracking block ticket and commit a `block` stamp on `review-track` even when immediately auto-fixing and re-reviewing.
  Recommendation: a — avoids throwaway block tickets and unnecessary ledger churn during immediate autonomous repair while keeping full-range `block` stamping available whenever repairs are deferred or escalate.

- (3797) [open] [policy] Set the exact Gate 1 escalation boundary and autonomous repair-round cap.
  Context: Gate 1 filters findings unsuitable for immediate autonomous repair; an unbounded fix loop risks burning budget on recurring or systemic failures.
  Options:
  a) Escalate immediately on `judgment`, policy/architectural/T3-boundary questions, Delegate-gate-failing scope (new public structure/contracts or multi-phase work), launch/handler/merge/stamp failures, or contested false-positive disputes; cap autonomous sweep repair at **1 repair + extended-range re-review round** (second `fix` or repeated root cause escalates to the user, matching Release Gate's 1-round cap).
  b) Allow up to 2 autonomous repair + re-review rounds before escalating.
  Recommendation: a — aligns with Release Gate's existing 1-round safety cap and fails fast when a first repair pass does not clear the range.

- (3798) [open] [policy] Define how Gate 2 verified false positives and already-fixed findings flow into extended-range re-review.
  Context: In parallel workflows, a snapshot sweep can fail on an issue already fixed by a later `review-track` commit (e.g., a pre-existing broken test fixed after the snapshot SHA), or a reviewer may report a false positive that the implementer disproves against HEAD.
  Options:
  a) Pass the implementer's cited verification evidence into the re-review (`Retry:`) task block (via `Accepted dispositions:` or a structured verified-resolution field) so re-review independently confirms resolution against the extended HEAD and escalates to the user only if the reviewer disagrees.
  b) Require user confirmation before skipping any Critical/Important finding claimed as a false positive, even when disproven against HEAD.
  Recommendation: a — prevents silent dismissal by requiring reviewer re-verification at the new HEAD while avoiding unnecessary code churn or user interruptions for already-resolved findings.

- (3799) [open] [policy] Define the merge gate for autonomous sweep-fix branches landing onto `review-track`.
  Context: After Gate 1 + Gate 2 pass and the fix delegate's targeted verification succeeds, the fix branch must land on `review-track` before extended-range re-review runs over `<original base>..<repaired track HEAD>`.
  Options:
  a) Allow clean sweep-fix branches (zero unresolved conflicts/overlaps, targeted tests passing, Pure T0 / non-policy repair) to auto-merge onto `review-track` under auto-fix mode without a separate pre-merge `code-review-lite`, relying on the immediately following full extended-range re-review (`Retry:` + full suite) as the verification gate.
  b) Require an independent `code-review-lite` on every sweep-fix branch prior to merging, in addition to the extended-range re-review.
  Recommendation: a — avoids redundant double review latency while still subjecting every merged repair commit to full extended-range re-review and the full test suite before the ledger frontier advances.

## Phases

### Phase 1: Config, Playbook Contract, and Render Integration for Two-Gate Autonomous Sweep Repair

Define the settled configuration knob (from `(3795)`), update the canonical shipped playbooks (`agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`, `agents-plugin-wsflow/rsrc/review-section.md`, `agents-plugin-wsflow/rsrc/review-handler/review-handler.md`, and mirrored/generated assets per `wsflow-mirroring.md`) to encode Gate 1 (lead suitability check), Gate 2 (implementer independent truth-verification check), deferred block-stamping / retry handoff (per `(3796)` and `(3798)`), round-cap escalation rules (per `(3797)`), and sweep-fix merge gating (per `(3799)`), and wire config rendering + settings UI metadata (per `config-settings-ui.md`).

Verification expectations:
- Go config registry, manifest parity, workflow-manual rendering, and playbook-contract tests verify default conservative behavior (`ask`) remains unchanged and opted-in autonomous mode renders the exact two-gate instructions and boundaries.
- Shipped-surface boundary tests and asset-generation parity checks pass cleanly.
- Release-compatibility verification cites exact reader/writer/reopen lines confirming the settled compatibility tier (target T0).


## Resolution (2026-12-13)

Owner (3808)=a / (3811)=a authorized simplifying the immediate review-sweep prompt and watermark bureaucracy directly instead of adding two-gate autonomous sweep-repair machinery.

Compatibility (T0 transparent): this simplification adds no new config keys, MCP tool arguments, or on-disk/tracker schema fields; existing binaries and ledgers continue reading and writing unchanged.
