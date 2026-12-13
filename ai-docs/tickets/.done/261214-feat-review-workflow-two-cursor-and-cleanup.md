---
title: 리뷰 워크플로우 2-커서(claimed+pass) 재설계 및 플레이북·레저 결함 일괄 정돈
related:
  261212-feat-review-watermark-non-blocking-immediate-sweep: prior immediate-sweep baseline whose single-slot direct-child suppression is replaced by 2-cursor claimed/ClaimedHead tracking
  261212-feat-lead-hotfix-mode-and-reconciliation: hotfix exit review coordination references immediate sweeps and must remain compatible with EffectiveFrontier and ClaimedHead
  261118-feat-ship-gate-facts: future Go release-gate facts consumer that will read EffectiveFrontier, open_claims, and pending_fix_heads
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: d65469881bcb692d
completed: 2026-12-14
---

# Review Workflow 2-Cursor Redesign (`claimed` + `pass`) and Co-Located Playbook/Ledger Cleanup

## Background

Production dogfooding on `develop` exposed five structural defects in the range-review watermark and ledger workflow:

1. **Retry head snowball (`review-section.md:42`):** Extending re-review `head` through moving review-track commits caused 20–40 minute repair cycles to absorb 17–20 unrelated merges, generating fresh findings and freezing the review frontier dozens of merges behind `develop`.
2. **Single-cursor coupling (`internal/wsreview/ledger.go`, `stamp_order.go`):** Encoding both "where sweeps have started (trigger/partition cursor)" and "what is safe to release (cleared frontier)" in a single clearing line forced strict serial 1-in-flight sweeps, rejected disjoint parallel sweeps with `gap`/`diverged`/`superseded`, and lost in-flight sweep state across compaction or host handoffs.
3. **Unfixed `fix -> concern` frontier leak (`review-handler.md:99`):** Allowing unfixed Important findings under `fix` to stamp `concern` silently advanced the release frontier past unresolved findings (observed at `ec3b58141e`) without accepted dispositions or `git.followups` records.
4. **Dead `cleared-prefix` bisection (`review-handler.md:101-104`):** In repositories declaring a non-`none` `full-suite:`, `ops-runner` runs in-place only when `HEAD == cut` (`:70-73`), so bisection always ended `not-run` -> `eligible cut: none` after spending four `large` reviewers, and produced invalid reverse ranges (`A'..orig`) on non-linear histories.
5. **Co-located playbook/ledger defects:**
   - `Immediate sweep` (`review-section.md:31` heading, lead owns bounded repairs autonomously) contradicted `Outcome` (`### Outcome` at `:38`, ordinary `fix` bullet at `:41`, ordinary `fix` always asks); removing the A3 stall guard in `7cc6847151` left `calmInFlightReviewSweep` (`git_merge_watermark.go:86-108`) suppressing all subsequent sweep triggers whenever any direct child `review-handler` lingered.
   - `ValidateEntry` (`ledger.go:247-279`) allowed local OS/cache paths (e.g., `C:\Users\...`, `/Users/...`) in `ref`, breaking cross-host readability (`ec3b58141e`).

This ticket delivers the owner-confirmed **2-cursor (`claimed` + `pass`) redesign** and co-located playbook/ledger fixes targeting **`v0.55.8`** (post-`v0.55.7` landing).

## Decisions

- **(2880)=a — 2-cursor ledger model (`claimed` on sweep start + `pass` slice close):**
  - Separate the **trigger/partition cursor (`ClaimedHead`)** from the **release-safety frontier (`EffectiveFrontier`)** using append-only `.review-ledger.md` lines:
    - **Sweep start (on review track):** append `<base>..<orig>: claimed [-> <ref>]`. This immediately advances `ClaimedHead` to `<orig>` (resetting trigger debt for subsequent merges so disjoint parallel sweeps tile `<orig>..<orig2>` cleanly and persist in git across compaction/host handoffs), while leaving `EffectiveFrontier` anchored at `<base>`.
    - **Clean pass:** append `<base>..<orig>: pass [-> <ref>]`.
    - **Fix & close (no `review/<orig>` branch — owner reassessment under `(2877)`):** repair findings on normal `impl/<track>/*` branch(es) (`delegate-implementer` / `ops-runner`), run **targeted repair-diff re-review** over ONLY the repair branch diff (`<repair-base>..<fix-head>`) plus the prior findings artifact (never swallowing unrelated review-track merges), merge the repair branch onto the review track as commit `M`, and close the slice on the review track:
      - If no intervening commits landed between `<orig>` and `M` (i.e., `M`'s first parent is `<orig>`): stamp `<base>..<M>: pass`.
      - If intervening commits landed between `<orig>` and `M`: stamp `<base>..<orig>: pass -> fix:<M>` (where `<M>` is the full 40-char lowercase hex SHA of the merged repair commit on the review track).
  - **Rejected:** (b) keeping the single-cursor post-merge stamp model (retains serial 1-in-flight bottleneck, `diverged` failures, and compaction loss of in-flight slices); optimistic `pass` at sweep start (allows unverified buggy commits to ship to `main` via append-only `pass`).
- **Owner reassessment under `(2877)` — Retire `review/<orig>` special branch:**
  - Do not introduce a dedicated `review/<orig>` branch lifecycle. Normal `impl/<track>/*` repair branches + targeted repair-diff re-review + `pass -> fix:<M>` witness (or `base..M: pass` when contiguous) eliminate snowballing without a second branch convention.
- **(2879)=a — Core T0 `wsreview` 2-cursor + playbook cleanup only:**
  - Implement core ledger math, watermark cursor decoupling, `review.marker`/`review.stamp` updates, `ref` path guard, and playbook cleanup. Reuse existing `ws/worktree.acquire` and `ws/git.merge`.
  - **Rejected:** (b) adding a dedicated one-click MCP helper wrapping snapshot worktree acquisition, branch setup, merge, stamp, and release (defer unless friction persists after 2-cursor ships).
- **(2878)=a — Retire dead `cleared-prefix` bisection completely:**
  - Remove the `cleared-prefix` bisection procedure and its `eligible cut` bisection fallback from `review-handler.md` and `review-section.md`. Safe release cuts come strictly from `EffectiveFrontier` (only when cut-eligible — i.e., zero pending `fix:<M>` witnesses ahead of `EffectiveFrontier`) or the fully verified release-gate `HEAD`.
  - **Rejected:** (b) keeping bisection for `full-suite: none` repositories only; (c) acquiring a temporary pooled `full` worktree at `<cut>` to run `ops-runner`.
- **(2877)=a — Bundle all 3 co-located playbook/ref flaws into this ticket:**
  1. **Ban unfixed `fix -> concern` frontier advance:** `concern` is exclusively for findings explicitly accepted in `Accepted dispositions:` (backed by `git.followups` and `## AI Context` rationale). Unfixed `fix` outcomes never stamp `concern`: stamp `block -> <stem>` when `Block ticket: <stem>` is provided, or emit no clearing stamp when `Block ticket: none` (leaving the claimed slice open until repaired or blocked).
  2. **Reconcile `Immediate sweep` vs `Outcome` & restore stall resilience:** Clarify in `review-section.md` that immediate sweeps own bounded repairs autonomously without asking while ordinary user-invoked reviews ask on `fix`. Replace blanket direct-child suppression in `calmInFlightReviewSweep` (`git_merge_watermark.go:86-108`) with `ClaimedHead`-based watermark triggering so a slow/stalled sweep never suppresses disjoint subsequent sweeps, and surface `open_claims` via `review.marker` alongside explicit stall-escalation guidance in playbooks.
  3. **Reject local paths in `ref` + verify reviewer tier metadata:** Reject OS/cache/relative paths in `wsreview.ValidateEntry` (`ledger.go`) and forbid local cache paths in `review-handler.md`. Confirm reviewer tier metadata stays aligned with `(2060)=c` (see `## Prior Decisions`).
- **(2885) [technical] Seeding `EffectiveFrontier` without `bootstrap`:** chosen: an implicit origin at the `Base` of the first eligible in-epoch `claimed`/`pass`/`concern` entry, with folding only from that origin. Rejected: seeding from the first eligible clearing entry. That entry can be an out-of-order `pass` sitting above an earlier open claim, and seeding from it would skip the unreviewed slice. `CheckStampOrder` keeps file order monotone, so the first entry is always the earliest base.
- **(2886) [technical] Stall signal for open claims:** chosen: an open claim counts as stalled when the lead has no live `review-handler` covering it. The lead re-dispatches over the same slice, then escalates to the user if that fails. Rejected: a wall-clock threshold. It would need new timers or storage, which conflicts with `testing.md` event-driven rules and with the minimal-ceremony direction of `7cc6847151`.
- **(2887) [technical] Blocked-slice closure path:** chosen: close the slice directly with `pass -> fix:<M>`, or with `<base>..<M>: pass` when contiguous, after the block ticket's repair merges and passes targeted re-review. Rejected: re-`claimed` after `block`. The claim rule refuses it as `superseded`, and a re-claim adds no information beyond the block ticket.
- **(2888) [technical] Scope of `claimed` stamping:** chosen: only immediate sweeps (watermark-triggered on the review track) stamp `claimed`. Ordinary user-invoked range reviews and release-gate reviews keep stamping clearing verdicts only, as today, and `lead-ship` waits for or resolves `open_claims` before its gate review. Rejected: claiming on every review. Claims exist to partition concurrent watermark sweeps, and the fold treats a claim-free ledger the same as a legacy one.
- **Target release:** `v0.55.8` (post-`v0.55.7` landing).
- **Compatibility Tier — T0 (MCP/schema/forward) with T1 read-only residual on old binaries during parallel out-of-order sweeps (patch-safe, no T3 boundary):**
  - **MCP wire surface (`review.stamp`, `review.marker`):** **T0**. `review.stamp`'s `verdict` parameter is already free `string` (`toolsot/11_tickets_review_path.d.ts:150`, `tools_golden.json:3852-3855`); `ref` path rejection is input validation raising before any write; `review.marker` JSON adds optional `omitempty` fields (`claimed_head`, `open_claims`, `pending_fix_heads`) while keeping `base`, `head`, `verdict`, `ref`, `found` unchanged (`mcp/server_git.go:300-309`).
  - **Forward (legacy `.review-ledger.md` -> `v0.55.8`):** **T0**. All existing `pass`/`concern`/`block`/`routed`/`bootstrap` lines parse and fold identically.
  - **Backward (`v0.55.8` `.review-ledger.md` -> `v0.55.7` binary):**
    - `claimed` lines: **T0** (`v0.55.7` `entryLineRE` at `wsreview/ledger.go:77` ignores unknown verdict lines without error or rewrite; `wsdashboard/insights_git.go:235-236` and `scripts/resolve-canary-version.py:16-19,240-256` also ignore them). Edge case: a ledger containing *only* `claimed` and no prior clearing line looks empty to `v0.55.7`, which is safe because `EffectiveFrontier` is empty anyway.
    - `pass -> fix:<M>` and out-of-order `pass` lines: **T0** for parsing (`v0.55.7` `entryLineRE` accepts `pass -> fix:<M>` as `Verdict: pass`, `Ref: "fix:<M>"` without error or rewrite); **T1 display-degraded residual** if a `v0.55.7` reader inspects a ledger while an out-of-order later `pass` precedes an earlier open claim, or after an earlier `pass` lands below a later `pass` (old `ParseFrontier` at `wsreview/ledger.go:146-165` reads the last clearing line in file order without DAG folding or `fix:<M>` ancestry check; it writes nothing, and reopening with `v0.55.8` reconstructs exact `EffectiveFrontier` from the append-only file). If a `v0.55.7` binary invokes `review.stamp` on an out-of-order ledger, its `CheckStampOrder` fails closed before writing (no corruption).

## Constraints

- **Required manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`): all shipped playbook text and MCP messages must be downstream-first (zero `devenv`-only paths, branch names, or `AGENTS.md` references; must pass `test_review_watermark_contracts.py` downstream-neutrality check).
  - `ai-docs/manuals/skill-authoring.md` (`agents-plugin-wsflow/rsrc/`): update `agents-plugin-wsflow/rsrc/manifest.json` whenever any file under `rsrc/` changes (`wsrsrc/validate.go:35-73`).
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`): keep canonical `wsflow` resources and contract tests aligned.
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`): preserve or intentionally regenerate `tools_generated.go`, `testdata/tools_golden.json`, `testdata/return-shapes/baseline.json` (`TestToolsGoldenParity`, `TestDocReturnShapePreservesExistingSurfaces`, `TestDocReturnShapeBindings`, `TestReturnShapeStructContracts`), and harness wording goldens (`pi-workflow-manual.golden`, `codex-read-lead-run.golden`, `pi-read-lead-run.golden`) if any embedded wording changes.
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`): add a scenario-sheet row with source-line evidence for the 2-cursor ledger T0/T1 verdict.
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`): keep DAG ancestry checks bounded to entries after the latest `bootstrap` and avoid redundant git subprocesses per commit/entry (deduplicate ancestor lookups per resolve call).
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`): event-driven tests only; pass `TestTestwaitRatchet`; cross-compile `GOOS=windows go vet`.
- **`wsreview.CheckpointStatus` Go comparability (`checkpoint_status_test.go:101,109,115`, `wsdashboard/reviewledger_test.go:56,75`):** Existing tests assert bare Go struct equality `st == CheckpointStatus{...}`. Do **not** add non-comparable fields (slices/maps) to `CheckpointStatus`; keep only comparable scalar fields on `CheckpointStatus` (e.g., `ClaimedHead string`, `OpenClaimCount int`, `PendingFixCount int` — all `omitempty` with zero defaults so `TestCheckpointStatusJSONShape` stays intact when zero). Put full slices (`OpenClaims`, `PendingFixHeads`) on `LedgerState` and `reviewMarkerJSON`.
- **Committed ledger authority for `require` gating (`checkpoint_status.go:85-93`, `git_merge_watermark.go:24-35`):** `require` mode and `wsdashboard/reviewledger.go` continue reading committed `commit:ai-docs/.review-ledger.md` anchored to `EffectiveFrontier`; uncommitted working-tree stamps and `claimed` entries must never bypass `require` or `lead-ship` release gates.
- **`insights_git.go` & `resolve-canary-version.py` compatibility:** `insights_git.go:235-244` skips non-`pass|concern|block` verdicts and resolves `entry.Head` safely; update `agents-plugin-tool/scripts/resolve-canary-version.py` (`LEDGER_LINE_RE`, `parse_review_ledger`, `evaluate_watermark_advisory`) so CI canary advisories fold contiguous clearing slices and respect `fix:<M>` witnesses rather than reading raw file-order last lines.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 14ba0ced88 (2026-12-13, commit): "Owner (3811)=a requires only an advisory change, without new storage I/O under the Git transaction lock. ... Query optional HasActiveChildPlaybook against active resident conversations only" — bearing: constrains
- 7cc6847151 (2026-12-13, commit): "Owner (3808)=a and (3811)=a authorized simplifying immediate sweep prompt rules and removing whiteboard/stall/mandatory-escalation ceremony." — bearing: superseded in part by owner-confirmed `(2877)=a` item 2. That decision explicitly restores stall resilience via `open_claims` and stall-escalation guidance. Per `(2886)`, the guidance stays a playbook rule with no whiteboard, timer, or mandatory ceremony.
- 261212-feat-review-watermark-non-blocking-immediate-sweep (2026-12-13, done): immediate-sweep baseline landed in 5d0172c685 — bearing: supports
- 261211-bug-sweep127-review-findings (2026-12-11, commit 74086cfba3): "Cleared prefix 1f28ad9786f6..290c700c59b9 passed all 4 independent reviewers (0 Critical, 0 Important)." — bearing: supports
- 1bb17db202 (2026-12, (2060)=c, tier_roles_test.go:85-115,178-206): "code-review-fit uses tier-parent critique:* / tier medium; code-review-test uses review:* / medium; review-handler.md:47 invokes both with :large. Preserve; do not change code-review-fit tier-parent or weaken shippedTierRoleInventory." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsreview/ledger.go, stamp_order.go, mcp/git_merge_watermark.go, review_watermark.go, server_git.go, scripts/resolve-canary-version.py, wsflow rsrc playbooks |
| scope.surface | cross-module | reviewMarkerJSON and review.stamp verdicts consumed by mcp, wsdashboard, scripts |
| scope.new_public_symbol | yes | VerdictClaimed, LedgerState, ParseFixWitness, ClaimedHead/OpenClaimCount/PendingFixCount |
| scope.new_type_contract | yes | LedgerState, reviewClaimJSON, new omitempty reviewMarkerJSON fields |
| scope.test_surface | new-files | existing ledger_test.go, stamp_order_test.go, review_stamp_order_test.go, review_watermark_sweep_flow_test.go; new ledger-state and canary-script tests planned |
| complexity.reuse_points | confirmed | ParseFrontier, CheckStampOrder, ancestry.go, CheckpointStatusAt, HasActiveChildPlaybook |
| complexity.side_effect_risk | high | changes release-gate frontier math and sweep-trigger suppression |
| risk.correctness | high | DAG folding with out-of-order pass and fix witnesses; seeding rule settled by (2885) |
| risk.fit | moderate | must stay compatible with hotfix and ship-gate tickets and the resident-only advisory constraint |
| risk.test | high | git-ancestry fixtures, goldens, manifest and canary script parity |
| risk.security_or_contract | high | T0/T1 ledger and MCP wire compatibility; require and lead-ship gates must not be bypassed |

## Phases

### Phase 1: Deliver 2-Cursor Review Ledger (`claimed` + `EffectiveFrontier` + `fix:<sha>`), Watermark Decoupling, `ref` Guard, and Playbook Cleanup

Implement the complete 2-cursor ledger engine, `ref` validation, cursor-split watermark/MCP surfaces, canary script parser parity, and playbook cleanup in one cohesive landing.

#### 1. Ledger Grammar, `ref` Validation, and `fix:<sha>` Witness (`agents-plugin-tool/internal/wsreview/ledger.go`)

- Add `VerdictClaimed = "claimed"` to the recognized verdict set in `entryLineRE` and `ValidateEntry`:
  ```text
  <40-hex-base>..<40-hex-head>: claimed [-> <ref>]
  <40-hex-base>..<40-hex-head>: pass [-> fix:<40-lowercase-hex-sha> | <ref>]
  ```
- Tighten `ValidateEntry(e Entry)` `Ref` validation (keeping `entryLineRE` permissive `\S+` on read for forward tolerance):
  - Keep `refShapeRE` (`^\S+$`) and mandatory non-empty `Ref` for `VerdictBlock`.
  - When `e.Ref != ""`, reject local OS/cache/relative paths:
    1. contains `'/'` or `'\\'` (`strings.ContainsAny(e.Ref, "/\\")`);
    2. contains `".."` (`strings.Contains(e.Ref, "..")`);
    3. starts with `'~'` (`strings.HasPrefix(e.Ref, "~")`);
    4. Windows drive prefix (`len(e.Ref) >= 2 && isASCIIAlpha(e.Ref[0]) && e.Ref[1] == ':'`) — note `fix:<sha>` has 3 letters before `:` so it is not flagged.
  - When `strings.HasPrefix(e.Ref, "fix:")`:
    - Only allowed on clearing verdicts (`pass`, `concern`) — reject `fix:` on `claimed`/`block`/`routed`/`bootstrap`.
    - Require exact 40-char lowercase hex SHA after `"fix:"` (`ParseFixWitness(ref string) (sha string, ok bool)`). Reject malformed `fix:...` values.
  - Return a clear actionable error explaining that `ref` must be a short token, ticket stem, or `fix:<40-hex-sha>`, never a local path.

#### 2. 2-Cursor Folding Math (`EffectiveFrontier`, `ClaimedHead`, `OpenClaims`, `PendingFixHeads`)

Add a deterministic resolver in `internal/wsreview/` (e.g., `ledger_state.go`) evaluated against a `tip` commit via a deduplicated per-call `isAncestor(a, b)` cache over `git merge-base --is-ancestor`:

```go
type LedgerState struct {
    EffectiveFrontier Entry    // folded contiguous cleared frontier (Found==false if none)
    Found             bool     // true when EffectiveFrontier is established
    ClaimedHead       string   // watermark trigger cursor: high-water mark of EffectiveFrontier and valid claims
    OpenClaims        []Entry  // active (unpassed, unblocked) claimed slices beyond EffectiveFrontier
    PendingFixHeads   []string // sorted unique fix:<M> SHAs from folded entries where !isAncestor(M, EffectiveFrontier.Head)
}
```

Exact semantics (scanning entries strictly from the **latest `bootstrap`** onward; if a `bootstrap` exists, initialize `F = bootstrap.Head`, `EffectiveFrontier = bootstrap`, `Found = true`; else `F = ""`):

1. **Active epoch:** Ignore all entries prior to the latest `bootstrap` (preserving `bootstrap -> debt-reset` semantics across history rewrites).
2. **Valid clearing entries at `tip`:** A `pass` or `concern` entry `e` in the active epoch is eligible at `tip` iff:
   - `isAncestor(e.Head, tip)` is true, AND
   - if `m, ok := ParseFixWitness(e.Ref); ok`, then `isAncestor(m, tip)` is true (a `fix:<M>` slice never counts at a commit that lacks the repair merge `M`).
3. **Fixed-point contiguous `EffectiveFrontier` folding:**
   - Repeat until no entry advances `F`:
     - Seeding without `bootstrap` (decision `(2885)`): when no in-epoch `bootstrap` exists, take the implicit origin `O` = `Base` of the first in-epoch `claimed`/`pass`/`concern` entry in file order that is eligible at `tip` (for `claimed`: `isAncestor(c.Head, tip)`). Folding starts from `F = O` with `Found = false`; the first clearing entry that satisfies the advance rule below from `O` sets `Found = true`. A clearing entry whose range starts after an earlier unpassed claim therefore never seeds the frontier. Legacy linear ledgers (no `claimed`) fold to the same head that `ParseFrontier` reports today. If no eligible entry exists, `Found = false` and `F = ""`.
     - For each eligible clearing entry `e`: if `isAncestor(e.Base, F) && isAncestor(F, e.Head) && e.Head != F`, advance `F = e.Head`, set `EffectiveFrontier = e`, `Found = true`, and record `e` in the folded chain.
4. **Cut-eligibility (`PendingFixHeads`):**
   - Collect every `fix:<M>` witness `M` from clearing entries participating in advancing `EffectiveFrontier` (any eligible clearing entry with `isAncestor(e.Head, F)`).
   - Include `M` in `PendingFixHeads` iff `!isAncestor(M, F)` (deduplicated, deterministic order).
   - Invariant: `EffectiveFrontier.Head` is a standalone releasable cut iff `Found && len(PendingFixHeads) == 0`. Once a subsequent `pass` advances `F` to or past `M`, `isAncestor(M, F)` becomes true and `M` drops out of `PendingFixHeads`.
5. **Claimed cursor (`ClaimedHead`) and `OpenClaims`:**
   - Initialize `C = F`.
   - Fold all in-epoch `claimed` entries whose `isAncestor(c.Head, tip)` is true (and eligible out-of-order clearing entries ahead of `F`) in contiguous/monotone order: whenever `C == ""` or (`isAncestor(c.Base, C) && isAncestor(C, c.Head) && c.Head != C`), advance `C = c.Head`. (If `F` already covers `c.Head`, `C` is already `>= c.Head`.)
   - A `claimed` entry `c` is **closed** if ANY of the following holds:
     - `F != "" && isAncestor(c.Head, F)` (already cleared by `EffectiveFrontier`);
     - an eligible clearing entry `e` in the active epoch covers it (`isAncestor(e.Base, c.Base) && isAncestor(c.Head, e.Head)`);
     - a later `block` entry in the active epoch matches the same slice (`b.Base == c.Base && b.Head == c.Head`). Note: a blocked slice is NOT in `OpenClaims` (it is already triaged, not an active in-flight sweep), while its `Head` remains covered by `ClaimedHead` so watermark nudges do not infinitely re-trigger the already-blocked slice (meanwhile `EffectiveFrontier` stays pinned behind it so `require` mode and `lead-ship` stay safely blocked until a `pass` / `pass -> fix:<M>` lands!).
   - All remaining in-epoch `claimed` entries form `OpenClaims` (in ledger order).
   - **Blocked-slice closure path (decision `(2887)`):** a blocked slice is never re-claimed. The `claimed` rule in §3 refuses it as `superseded` because `ClaimedHead` already covers it. When the block ticket's repair lands on the review track as `M`, the lead runs a targeted repair-diff re-review and closes the slice directly with `<base>..<orig>: pass -> fix:<M>`, or with `<base>..<M>: pass` when `M`'s first parent is `<orig>`. That pass advances `EffectiveFrontier` through the normal fold. The watermark sends no nudge for blocked slices: the `block -> <stem>` ledger line and the open block ticket are the visible record. No new marker field is added.

#### 3. 2-Cursor `CheckStampOrder` (`agents-plugin-tool/internal/wsreview/stamp_order.go`)

Preserve existing idempotent exact-duplicate handling (within the active epoch), `bootstrap` epoch reset, and shape-only `block`/`routed` handling (`review_stamp_order_test.go:83-101`), and enforce:

| Verdict | Git ancestry & cursor rules against `tip` (`state := ResolveLedgerState(..., tip)`) |
|---|---|
| `bootstrap` | `isAncestor(head, tip)` (`off-track` otherwise). Resets epoch. |
| `block`, `routed` | Shape-only (`ValidateEntry`, incl. `ref` path guard & required `ref` for `block`); no git ancestry check. |
| `claimed` | `base != head`, `isAncestor(base, head)`, `isAncestor(head, tip)`. Anchor `C = state.ClaimedHead`: if `C != ""`: refuse `superseded` if `isAncestor(head, C)`, `diverged` if `!isAncestor(C, head)`, `gap` if `!isAncestor(base, C)`. |
| `pass`, `concern` | `isAncestor(head, tip)`. If `fix:<M>`: require `isAncestor(M, tip)` (`off-track`) and `isAncestor(head, M)` (`fix-witness-order`). Against `F = state.EffectiveFrontier.Head` and `C = state.ClaimedHead`: refuse `superseded` if `(F != "" && isAncestor(head, F))` or an existing eligible clearing entry in the active epoch already covers `base..head`; refuse `diverged` if `F != "" && !isAncestor(F, head)`; refuse `gap` if `F != "" && !isAncestor(base, F) && !(C != "" && isAncestor(base, C))`. |

Verify explicitly that:
- Legacy sequential sweeps without `claimed` work identically (`isAncestor(base, F)` passes).
- Disjoint parallel claims (`B..O1: claimed`, `O1..O2: claimed`) both succeed and tile contiguously.
- Out-of-order pass (`O1..O2: pass` before `B..O1: pass`) succeeds (`isAncestor(O1, C)` is true), leaves `EffectiveFrontier == B`, and then `B..O1: pass` (or `B..O1: pass -> fix:<M>` after `M` merges) succeeds (NOT rejected as `superseded`!) and immediately advances `EffectiveFrontier` to `O2` (with `PendingFixHeads = [M]` if `!isAncestor(M, O2)`).
- Unclaimed gaps (`D1..D2: pass` with no prior claim covering `F..D1`) are still rejected as `gap`.

#### 4. Watermark Cursor Decoupling & MCP Surface (`internal/wsreview/checkpoint*.go`, `internal/mcp/`)

- **`wsreview.CheckpointStatus` (`checkpoint_status.go`):**
  - Keep `Frontier`, `MergesBehind`, `LinesBehind` anchored strictly to **`EffectiveFrontier`** (preserving `require` pre-merge gate in `mergeWatermarkStatus`, `wsdashboard/reviewledger.go`, `dashboard-gitpage.js`, and `TestCheckpointStatusJSONShape`).
  - Add only comparable scalar `omitempty` fields (keeping `CheckpointStatus` comparable with `==`):
    ```go
    ClaimedHead     string `json:"claimed_head,omitempty"`
    OpenClaimCount  int    `json:"open_claim_count,omitempty"`
    PendingFixCount int    `json:"pending_fix_count,omitempty"`
    ```
  - Populate `ClaimedHead` only when it differs from `Frontier.Head` (so zero-claim legacy ledgers produce byte-identical JSON to `TestCheckpointStatusJSONShape`!).
- **Sweep trigger measurement (`CheckpointStatusAtCommit` at `checkpoint_status.go:88`, `CheckpointStatusAt` at `:107`, `CheckpointNudgeWithPolicy` at `checkpoint.go:62`):**
  - Add cursor-aware trigger evaluation measuring merge count and net line delta from **`ClaimedHead`** (falling back to `EffectiveFrontier.Head` when no claim extends past it) and rendering the suggested sweep range as `<ClaimedHead>..<commit|track>`.
  - Wire `mergeWatermarkHandoff` (`mcp/git_merge_watermark.go:44-76`), `reviewWatermarkNudge` (`mcp/review_watermark.go:9-13`), and `reviewMarkerWatermarkNudge` (`mcp/review_watermark.go:17-31`) to use the `ClaimedHead` trigger cursor.
  - **Retire blanket suppression in `calmInFlightReviewSweep` (`mcp/git_merge_watermark.go:86-108`):**
    - Keep the advisory resident-only (`14ba0ced88`, owner `(3811)=a`): add no new storage I/O under the Git transaction lock. `ClaimedHead` comes from the same committed-ledger read that the watermark already performs.
    - Replace unconditional `HasActiveChildPlaybook("review-handler")` -> `review_watermark_sweep_in_flight` suppression with `ClaimedHead`-aware behavior: if `ClaimedHead..commit` is BELOW threshold (because the active sweep already claimed up to `orig` and new merges haven't crossed threshold yet), no sweep trigger fires naturally (if an open claim exists and `HasActiveChildPlaybook` is active, it may still report an informational in-flight state only when no new slice is due); if `ClaimedHead..commit` CROSSES threshold, emit `review_watermark_sweep` for `<ClaimedHead>..<commit>` even while an earlier `review-handler` is running, enabling disjoint parallel sweeps and preventing stalled handlers from suppressing future triggers!
    - Update `mcp/review_watermark_sweep_flow_test.go:284-340` to verify both: (a) claimed slice suppresses duplicate re-trigger on `base..orig`, and (b) new merges past `orig` crossing threshold trigger a disjoint sweep `orig..orig2` even with an active child `review-handler`.
- **`review.marker` JSON & text (`mcp/server_git.go:300-309`, `mcp/server_dispatch_tickets_playbook.go:230-279`):**
  - Update `reviewMarkerJSON` (all new fields `omitempty`, keeping existing fields identical):
    ```go
    type reviewClaimJSON struct {
        Base string `json:"base"`
        Head string `json:"head"`
        Ref  string `json:"ref,omitempty"`
    }

    type reviewMarkerJSON struct {
        Base            string            `json:"base"`
        Head            string            `json:"head"`
        Verdict         string            `json:"verdict"`
        Ref             string            `json:"ref,omitempty"`
        Found           bool              `json:"found"`
        ClaimedHead     string            `json:"claimed_head,omitempty"`
        OpenClaims      []reviewClaimJSON `json:"open_claims,omitempty"`
        PendingFixHeads []string          `json:"pending_fix_heads,omitempty"`
    }
    ```
  - Resolve `review.marker` through `ResolveLedgerState` against `HEAD` (on review track or current commit) so `Base`/`Head`/`Verdict`/`Ref`/`Found` reflect `EffectiveFrontier`, while `ClaimedHead` (omitted when equal to `Head`), `OpenClaims`, and `PendingFixHeads` surface the 2-cursor state cleanly. In text mode, also summarize open claims / pending fix witnesses concisely when non-empty.
  - Doc text must change. The `review.stamp` description in `toolsot/11_tickets_review_path.d.ts` (`:134`, "Verdict is one of pass, concern, block, routed, bootstrap") must add `claimed` and the `fix:<sha>` ref form. The `review.marker` description (`:109`, "the last clearing ... entry") must describe the folded `EffectiveFrontier` and the new optional JSON fields. Keep each tool's `Brief`, `Params`, and `ReturnType` compatible. Run `go generate ./internal/mcp`, refresh `tools_generated.go`, `return-shapes`, and `tools_golden.json`, and verify `TestToolsGoldenParity`, `TestDocReturnShapePreservesExistingSurfaces`, `TestDocReturnShapeBindings`, and `TestReturnShapeStructContracts`.

#### 5. Downstream Canary Script Parity (`agents-plugin-tool/scripts/resolve-canary-version.py`)

- Update `LEDGER_LINE_RE` to recognize `claimed`, and update `parse_review_ledger` / `evaluate_watermark_advisory` to fold contiguous clearing ranges from the latest `bootstrap` (matching Go's `EffectiveFrontier` + `fix:<M>` ancestry check via `git merge-base --is-ancestor`), so CI canary watermark advisories stay accurate on out-of-order `pass` and `pass -> fix:<M>` ledgers. Add `unittest` cases for the parser and folding logic to the existing `agents-plugin-tool/scripts/test_resolve_canary_version.py`.

#### 6. Playbook Cleanup (`agents-plugin-wsflow/rsrc/` & Contract Tests)

All edits under `agents-plugin-wsflow/rsrc/` must follow `shipped-surface-boundary.md` (downstream-neutral, no `devenv`-specific references) and regenerate `agents-plugin-wsflow/rsrc/manifest.json`:

- **`agents-plugin-wsflow/rsrc/review-section.md`:**
  - State that only immediate sweeps stamp `claimed` (`(2888)`); ordinary and release-gate range reviews stamp clearing verdicts only.
  - `### Immediate sweep`: replace the current "dispatch `review-handler` over the range unless a sweep is already running on this track" gate (it would serialize sweeps again) with dispatch over `<ClaimedHead>..<head>` whenever a sweep is due, including while earlier claimed sweeps are still running. Then document the 2-cursor flow concisely:
    1. On sweep start on the review track, record `review.stamp(<base>..<orig>, verdict: "claimed")` and commit the ledger so `ClaimedHead` advances immediately (allowing disjoint parallel sweeps without overlapping).
    2. Run `review-handler` in a pooled `full` checkout pinned to `<orig>` with `Stamp: return` while review-track merges continue (serial mode runs on current checkout).
    3. On findings, own bounded repairs autonomously on a normal `impl/<track>/*` branch (no special `review/<orig>` branch), run targeted repair-diff re-review (`<repair-base>..<fix-head>` + prior findings artifact), merge `M` onto the review track, and close the slice on the review track (`<base>..<M>: pass` if no intervening commits, else `<base>..<orig>: pass -> fix:<M>`). Escalate design/policy calls, large changes, hard failures, or stalled open claims to the user.
    4. Stalled claims (decision `(2886)`): an `open_claims` entry is stalled when the lead has no live `review-handler` covering it. Typical causes are compaction, a host handoff, or a handler that exited without returning a stamp. A stalled claim is not judged by elapsed time. The lead first re-dispatches `review-handler` over the same `<base>..<orig>`; re-stamping the identical `claimed` line is an idempotent exact duplicate. If re-dispatch is impossible, or the re-dispatched handler fails again, the lead escalates to the user. This guidance lives in the playbook only, with no new MCP field, storage, or timer.
  - `### Outcome`:
    - Explicitly distinguish **ordinary reviews** (ask whether to fix locally or pass to contributor on `fix`) from **immediate sweeps** (bounded repairs handled autonomously per `### Immediate sweep`), resolving the `:31` vs `:41` contradiction.
    - Replace the snowballing `Re-review:` rule ("keeping the original base while extending head through repairs") with **targeted repair-diff re-review**: when repairing on an `impl/<track>/*` branch, re-review ONLY `<repair-base>..<fix-head>` with the prior findings artifact (never swallowing unrelated review-track merges); keep the original base only when re-reviewing a single branch PR itself.
    - Remove any reference to `cleared-prefix` bisection; release-gate `eligible cut SHA` is either the fully cleared `HEAD` or `EffectiveFrontier` only when `pending_fix_heads` is empty (else `none`).
- **`agents-plugin-wsflow/rsrc/review-handler/review-handler.md`:**
  - **Retire `cleared-prefix` bisection (`:101-104`):** delete the bisection step and its `eligible cut` bisection rules completely.
  - **Ban unfixed `fix -> concern` (`:99-100`):** specify unambiguously:
    - `clear` -> `pass` (or `concern` ONLY when `Accepted dispositions:` explicitly lists accepted unfixed findings with disposition rationale).
    - `fix` -> NEVER `concern`! Stamp/return `block -> <stem>` when `Block ticket: <stem>` is provided; when `Block ticket: none`, emit no clearing verdict (slice stays open/claimed until repaired or blocked).
  - **Forbid local paths in `ref` (`:98`):** state explicitly that `ref` must be a ticket stem, `fix:<40-hex-sha>`, or short non-path token — never a local filesystem or cache path.
  - **Targeted repair-diff re-review support:** document that when `Retry:` supplies prior findings + a repair-branch range (`<repair-base>..<fix-head>`), reviewers inspect that repair diff against the prior findings rather than expanding over unrelated review-track merges.
- **`agents-plugin-wsflow/rsrc/code-reviewer.md`:**
  - Update `### Re-review Scope` (`:47`) to support targeted repair-branch re-review cleanly alongside descendant delta re-review (when re-reviewing a repair branch against prior findings, verify every prior finding is fixed and check the repair diff for regressions without pulling unrelated review-track commits).
- **`agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md`:**
  - Update `## Release gate` (`:31-79`) to check `review.marker(format: json)` for `open_claims` (wait for or resolve in-flight claimed sweeps before shipping) and `pending_fix_heads` (never treat `frontier.head` as a standalone eligible cut while `pending_fix_heads` is non-empty — the gate must clear through `M`!).
- **`agents-plugin-wsflow/rsrc/run-section.md` & `lead-workflow-manual/lead-workflow-manual.md`:**
  - Keep `review_watermark_sweep` handoff wording aligned with 2-cursor `claimed` + parallel disjoint sweeps; update any affected golden files (`pi-workflow-manual.golden`, `codex-read-lead-run.golden`, `pi-read-lead-run.golden`) only if rendered wording changes.
- **Contract tests (`agents-plugin-wsflow/tests/test_review_watermark_contracts.py`, `test_skill_dispatch_contracts.py`):**
  - Update contract assertions for the new 2-cursor `review-section.md` / `review-handler.md` / `lead-ship.md` semantics (removing obsolete bisection assertions and `fix -> concern` wording, adding assertions for `claimed`, `fix:<sha>`, no unfixed `fix -> concern`, no local-path `ref`, and downstream neutrality).

#### 7. Compatibility Documentation (`ai-docs/manuals/release-compatibility.md`)

- Append a scenario-sheet row documenting the 2-cursor ledger (`claimed`, out-of-order `pass`, `pass -> fix:<M>`) and `review.marker` / `review.stamp` T0 / T1 residual verdict with exact source-line citations and test names.

#### Verification

Run inside `agents-plugin-tool/` (heavy suites via `ws/exec.locked`, no `lane` arg; unset `WS_MCP_NAMESPACE` and `WS_RSRC_DEV_CHECKOUT`):

1. **Unit & race suites:**
   - `go test -race -count=1 ./internal/wsreview/...` (covering: `claimed`, disjoint parallel claims, out-of-order `pass` folding, `pass -> fix:<M>` witness check at `tip < M` vs `tip >= M`, `PendingFixHeads` cut eligibility before vs after `D2..M: pass`, `block` closing active claim without re-triggering or unblocking `EffectiveFrontier`, `bootstrap -> debt-reset`, `ref` local-path rejection for Unix/Windows/UNC/`..`/`~` + malformed `fix:` rejection, `CheckpointStatus` struct comparability and JSON shape).
   - `go test -race -count=1 ./internal/mcp/...` (including `TestToolsGoldenParity`, `TestDocReturnShapePreservesExistingSurfaces`, `TestDocReturnShapeBindings`, `TestReturnShapeStructContracts`, `review_stamp_order_test.go`, `review_watermark_sweep_flow_test.go`, and harness wording goldens).
   - `go test -race -count=1 ./internal/wsrsrc/...` (manifest parity + `tier_roles_test.go` preserving `(2060)=c`).
   - `go test -race -count=1 ./internal/wsdashboard -run 'TestReviewLedger|TestInsights'` (confirming `CheckpointStatus` equality and `insights_git.go` compatibility with `claimed` and `pass -> fix:<M>`).
2. **Static, cross-platform, and ratchet gates:**
   - `go vet ./internal/wsreview/... ./internal/mcp/... ./internal/wsrsrc/... ./internal/wsdashboard/...`
   - `GOOS=windows go vet ./internal/wsreview/... ./internal/mcp/... ./internal/wsrsrc/...`
   - `go test -count=1 -short ./internal/wstestutil -run 'TestTestwaitRatchet'`
3. **Playbook & canary script suites:**
   - `pytest agents-plugin-wsflow/tests/test_review_watermark_contracts.py agents-plugin-wsflow/tests/test_skill_dispatch_contracts.py`
   - `python3 -m pytest agents-plugin-tool/scripts/test_resolve_canary_version.py` (contiguous folding + `claimed` skip + `fix:<M>` ancestry check).
4. **Independent code review:**
   - `code-review-lite` (and `code-review-performance` for hot-path git ancestry deduplication) CLEAR before push and Ready-to-Merge packet.

### Result (a9b241e145) - 2026-12-14

Landed on `impl/develop/zit-thigh-pasty`, `bf521f31d5..a9b241e145`:

- `ec5f5d2e48` + `b65e7ff69f` (`internal/wsreview`): `claimed` verdict and `fix:<40-hex>` witness grammar; `ValidateEntry` ref guard (rejects Unix/Windows/UNC/`..`/`~`/drive paths, and malformed `fix:` refs or `fix:` refs on verdicts other than pass/concern); `LedgerState` fold (`ResolveLedgerState`/`ReadLedgerState`: epoch from the latest bootstrap, (2885) implicit-origin seeding, fixed-point `EffectiveFrontier`, `ClaimedHead`, `OpenClaims`, sorted `PendingFixHeads`). Claim-free epochs fold through the legacy prefix path with zero Git calls and match `ParseFrontier`. `ancestry_oracle.go` answers ancestry from one bounded `rev-list --topo-order --parents` read with a per-pair cache, falling back per pair only for objects outside the graph. 2-cursor `CheckStampOrder` covers claimed superseded/diverged/gap, fix-witness off-track/order checks, and exact-duplicate idempotency within the active epoch. The checkpoint cursor split keeps `CheckpointStatus` Go-comparable: only scalar `ClaimedHead`/`OpenClaimCount`/`PendingFixCount` fields are added, all `omitempty`. `require` mode decides on frontier counts from the committed ledger only. Nudge/off modes use the claimed cursor.
- `fd2a818530` (`internal/mcp`):
  - `review.marker` JSON adds `claimed_head`, `open_claims` and `pending_fix_heads` (all `omitempty`); text mode summarizes claims and fix witnesses.
  - The `git.merge` watermark handoff is claimed-cursor aware. The `calmInFlightReviewSweep`/`HasActiveChildPlaybook` read is removed, so no storage I/O happens under the Git transaction lock (`14ba0ced88`).
  - Release-gate merge evidence notes pending fix witnesses and open claims.
  - Regenerated `toolsot`, `tools_golden.json`, `tools_generated.go` and the return-shape baseline.
- `0c45aa5c8c` (`scripts/resolve-canary-version.py`): the ledger fold is ported with Go parity, including the claim-free zero-Git path.
- `78f9f0bd65` (`agents-plugin-wsflow/rsrc/`), playbook changes:
  - Immediate sweeps stamp `claimed`, then dispatch over `<claimed_head>..<head>` even while earlier claimed sweeps run, using a pooled checkout pinned to `<orig>` with `Stamp: return`.
  - Autonomous bounded repair runs on `impl/<track>/*` with a targeted re-review over `<repair-base>..<fix-head>`. The slice closes with `<base>..<M>: pass`, or `<base>..<orig>: pass -> fix:<M>`.
  - Stalled `open_claims` get one re-dispatch, then escalate; nothing is time-based.
  - Cleared-prefix bisection is retired.
  - `fix` and `judgment` never stamp `concern`; `concern` requires `Accepted dispositions:`.
  - `ref` may not hold a local path.
  - The `lead-ship` release gate waits on `open_claims` and treats the folded frontier as a cut only when `pending_fix_heads` is empty.
  - Reviewer tier metadata is unchanged ((2060)=c).
- `23cc94898f`: regenerated `manifest.json`, the 6 affected harness-wording goldens, and the 2-cursor contract tests in `test_review_watermark_contracts.py` and `test_skill_dispatch_contracts.py` (retired assertions removed, semantic ones added, `code-reviewer.md` covered by the downstream-neutrality check).
- `01f85e332a`: `release-compatibility.md` row 60 records T0 for the MCP wire, forward, and backward `claimed` parsing, plus a T1 read-only residual for old binaries during out-of-order parallel sweeps. Old-reader evidence is pinned at `bf521f31d5`.
- `a9b241e145` (review repair): every `resolveLedgerFold` error path now returns the conservative in-order prefix seed instead of the whole-epoch last clearing line. `review.marker` fails closed on fold error in both text and JSON modes. The `git.merge` evidence note describes the prefix-limited fallback. The canary script mirrors this and takes the trailing-`block` warning from the last non-`claimed` entry.

Verification (final state `a9b241e145`; `WS_MCP_NAMESPACE`/`WS_RSRC_DEV_CHECKOUT` unset):
- `go build ./...`, `go vet` and `GOOS=windows go vet` for `./internal/{wsreview,mcp,wsdashboard,wsrsrc}/...`: pass, 0 warnings.
- `go test -race -count=1 ./internal/wsreview/...`: ok (41.3s).
- `go test -race -count=1 ./internal/wsrsrc/...`: ok (198.7s).
- `go test -race -count=1 -timeout 40m ./internal/mcp/...`: 3 failures, none attributable to this ticket. `toolgen` ok.
  - `TestToolCatalogTiersAndBudget` is a pre-existing failure: the full lead catalog is 30032 > 30000 bytes. The catalog renders only each tool's `@brief` and argument signature, and every one is byte-identical at `bf521f31d5`; this ticket changed only description and `ReturnShape` text. This is inferred from that input identity; the test was not rerun at the base.
  - `TestGenericMergePromotion` and `TestWatermarkMergeBoundariesAndModes` failed only under `-race`. The forked child (`mcp.test` before exec) exited 66, ThreadSanitizer's exit code, or hit SIGSEGV (`~/Library/Logs/DiagnosticReports/mcp.test-*.ips`). Both pass without `-race`, and standalone `git worktree list` ran 300/300 clean.
- `go test -race -count=1 -timeout 40m ./internal/wsdashboard/...`: `TestCompanionBrainMailViaNotifyAndMultiEntryFirstAppend` (DATA RACE) and `TestArchiveWorkerZeroProgressCycleReachesHourBackoff` failed under concurrent load. Both pass in isolation (`-race -count=2`). This ticket changed only 9 lines in `reviewledger_test.go` and `insights_overview_test.go`. `TestInsights*`/`TestReviewLedger*` pass under `-race`.
- Focused checks: `go test -count=1 ./internal/wsreview/` ok; `go test ./internal/mcp/ -run 'ReviewMarker|ReviewStamp|Watermark|GitMerge|ImplMerge|ToolsGolden|ReturnShape|DocReturnShape|Golden|Harness|Manual|ReadLead|Workflow'` ok; `go test ./internal/wstestutil` (TestTestwaitRatchet) ok.
- `pytest agents-plugin-tool/scripts/test_resolve_canary_version.py agents-plugin-wsflow/tests`: 271 passed, 5 skipped. The canary suite reran after `a9b241e145` with 27 passed. `generate-package-assets.py --check`: exit 0.
- Review: `code-review-performance:medium` CLEAR with 4 Minor findings. `code-review-lite` raised 1 Important (fold-error fail-open), fixed in `a9b241e145`; a targeted re-review of `01f85e332a..a9b241e145` against the prior findings is CLEAR.

Decisions:
- On a Git inspection failure, the fold falls back to the in-order prefix, never past the first claimed or fix-witness entry, and `review.marker` fails closed. Claim-free ledgers never use Git, so the legacy surface stays T0. The non-error rewritten-history path intentionally keeps the legacy last-line view; its head is never an ancestor of the tip, so it cannot satisfy a release gate.
- `judgment` never stamps `concern`. This follows from `concern` being exclusive to `Accepted dispositions:` ((2877)=a); a slice with a judgment outcome stays open until it is rerun with accepted dispositions or blocked.

Remaining Minor findings (not fixed):
- `review.marker` folds twice when claims exist: once on the working tree and once via the committed nudge.
- The watermark nudge measures the frontier range as well when `ClaimedHead` is set.
- The canary fold spends about 3 Git subprocesses per entry when the epoch carries claims.
- `CheckStampOrder` accepts an off-claim `pass` when `Found=false` and claims exist. The fold ignores it, and no test pins this case.
