---
title: "압축 <fold-window> 감사 로그 모델 가시 범위 필터링 (P0 핫픽스)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0e787cbfb663aea2
sage-review-completeness-reviewed: 0e787cbfb663aea2
completed: 2026-12-17
---

# Filter Non-Model-Seen Audit Records from Compaction `<fold-window>` (P0 Hotfix)

## Background

The `v0.55.10` tag points to `0d7d6e01fb79`. Commit `d63224527748` prepared the release. Locally, `git tag --contains b6cc14c8f6f6` and `git tag --contains b92a882958b5` each return only `v0.55.10`, confirming it is the first available release tag containing both folded-compaction commits. The reported live inspection of `/api/ephemeral/calls` showed `gpt-5.6-luna` compaction folds spiraling into 4–7 passes and 1.38–2.51 MB `delta_bytes` per rotation (with `timed_out` failures even on short sessions such as a 4.5-minute explore hitting 4 passes / 1.38 MB, and 300 audit events arriving within 2.45 seconds).

Codebase investigation traced the bloat to three non-model-seen audit streams entering `<fold-window>` unfiltered:

1. **Unfiltered read and flatten:** `compactionRotationAudit` (`agents-plugin-tool/internal/wsagent/compaction_evidence.go:55-57`, also used by Werk at `internal/wsagent/werk_compaction_summary.go:130`) queries `CurrentWindow` with `Kinds: nil`. `FlattenSpan` (`agents-plugin-tool/internal/wscompact/flatten.go:98-102`) passes every audit envelope into `flattenAuditEnvelope`, whose `default:` branch serializes scrubbed `In`, `Out`, `Raw`, and `Meta` without per-record clipping (`agents-plugin-tool/internal/wscompact/flatten.go#L483-L521`).
2. **MCP `ws/do` inner sub-call duplication (`2N` hidden events per script):** `agents-plugin-tool/internal/mcp/do_tool.go:558,570-586` appends `KindToolCall` and `KindToolResult` envelopes tagged with `Meta["parent_tool"] == "do"` (and `ID` prefix `"do/"`) directly to the session audit store (bypassing `ShouldCapture`). The model only sees the outer `ws/do` script call and its outer return value, never the inner 512-byte preview records.
3. **Hidden harness and protocol frames:** Codex maps each received `hook/started` or `hook/completed` notification to a `KindHook` envelope containing compacted params (`agents-plugin-tool/internal/wsagent/audit_codex.go#L123-L137`). The sample showed four notifications per outer tool call (~35% of sampled `<fold-window>` bytes). Adapters and daemon helpers emit raw wire/control `KindSystem` frames (`audit_codex.go:85-101,143-146,227-230`, `audit_agy.go:64-66,154`, `audit_claude.go:212-245,549-554`, `audit_pirpc.go:99-107`, `audit_werk.go:128-133`, `audit_capture.go:996`, `compaction_cap_fence.go:239`, `compaction_floor.go:64`, `compaction_steer.go:309`, ~30% of sampled bytes), alongside `KindSubagent`, `KindThinking`, and `KindOther` payloads the model never receives as context.

## Decisions

- **(5408)=b — Preserve model-visible audit content without artificial tool-result truncation.** Apply the visibility rules below to the audit input of pooled `<fold-window>` prompts, preserving outer/harness-native `KindToolCall` and `KindToolResult` bodies unclipped (`TestFlattenSpanNoLegacyCapsOrPerRecordClipping`). Do not introduce an artificial per-tool-result byte cap. Eliminate non-model-seen audit records at compaction read/flatten time only while keeping the raw audit store untouched for forensics, dashboard audit views, and `transcript.read`.
- **(5416) Preserve both fallbacks.** Phase 1 filters only the pooled audit input. When `AuditOK` is false, the existing ring fallback retains `RingTools` previews, including any inner `ws/do` previews (`internal/wscompact/flatten.go:104-108,636-685`, `TestFlattenSpanAuditOffFallbackAndAuditOnDedup`). The deterministic fallback keeps its bounded tool evidence, including inner `ws/do` records (`internal/wsagent/compaction_evidence.go:47-51,242-253`, `TestCompactionEvidenceCurrentWindowAndMetadata`).
- **Authoritative flatten-time model-visibility filter (`internal/wscompact/flatten.go`):** Add `auditModelVisible(ev wsaudit.Envelope) bool` and skip envelopes where `!auditModelVisible(ev)` in `FlattenSpan`'s audit loop (`flatten.go:98-102`) before `flattenAuditEnvelope`:
  - **Drop MCP `ws/do` inner events:** Return `false` whenever `pt, _ := ev.Meta["parent_tool"].(string); pt == "do"` or `strings.HasPrefix(ev.ID, "do/")`.
  - **Kind allowlist:**
    - `wsaudit.KindUser`, `wsaudit.KindAssistantText`: allow (normally policy-excluded and supplied by the ring; retained for fixtures/legacy compatibility).
    - `wsaudit.KindSystemReminder`: allow (model-injected context reminders).
    - `wsaudit.KindToolCall`, `wsaudit.KindToolResult`: allow (after the `ws/do` inner drop; full unclipped bodies preserved).
    - `wsaudit.KindCompaction`: allow (post-cut compaction summaries/checkpoints).
    - **(5413)** `wsaudit.KindSystem`: retain exactly `"compact_summary"`, `"synthetic_user"`, and `"local_command"` as specified by the Phase 1 allowlist in `b76098c077`. These labels classify user-line content (`internal/wsagent/audit_claude.go:444-455`). They cannot independently establish delivery to the model. Apply the listed criteria without an additional `ModelSeen` check. That field defaults to true and tracks the latest cut (`internal/wsaudit/envelope.go:225-236`, `internal/wsaudit/cut.go:48-63`). Deny all other `KindSystem` subkinds (wire JSON-RPC/ACP requests/responses/updates, `audit_loss`, daemon compaction telemetry/control frames, raw lines).
    - **Deny all other kinds:** `wsaudit.KindHook`, `wsaudit.KindSubagent`, `wsaudit.KindThinking`, `wsaudit.KindOther`, and any unrecognized kind.
- **Read-side kind narrowing (`internal/wsagent/compaction_evidence.go`):** Narrow `compactionRotationAudit` (`compaction_evidence.go:55-57`, shared by both external rotation and Werk `werkSummarySpan`) from `Kinds: nil` to:
  ```go
  Kinds: []wsaudit.Kind{
      wsaudit.KindUser,
      wsaudit.KindAssistantText,
      wsaudit.KindSystemReminder,
      wsaudit.KindToolCall,
      wsaudit.KindToolResult,
      wsaudit.KindCompaction,
      wsaudit.KindSystem,
  }
  ```
  Both cut-selection paths evaluate compaction boundaries before kind matching: `agents-plugin-tool/internal/wsauditstore/window_read.go#L59-L75` handles accepted records and `agents-plugin-tool/internal/wsauditstore/window_read.go#L210-L246` selects the loaded-ring cut before filtering post-cut metadata. Thus `PriorCut` selection is preserved, while `KindHook`, `KindSubagent`, `KindThinking`, and `KindOther` are skipped before JSON decode and do not burn the 64 MiB `compactionAuditReadBudget`. Keeping `KindSystem` in the read list ensures the subkind allowlist stays centralized in `wscompact/flatten.go`.
- **(5417) Preserve the 64 MiB read ceiling and partial-evidence behavior.** Wire `KindSystem` frames and inner `ws/do` tool records still match the read kinds. They count toward the ceiling before flattening removes them and can displace older visible events (`internal/wsauditstore/window_read.go:232-244`). Keep the existing `EvidencePartial` marker on truncation (`internal/wsagent/compaction_evidence.go:59-74`).
- **Compatibility Tier — strictly T0 transparent (patch-safe for `v0.55.11`):** Per `ai-docs/manuals/release-compatibility.md`, this change modifies only compaction read/flatten selection. It does not alter `wsaudit.Envelope` (`internal/wsaudit/envelope.go:12-20,201-222`), on-disk audit store format, capture writers, `do_tool.go`, checkpoint metadata (`agents-plugin-tool/internal/wsagent/compaction_evidence.go#L305-L325`), MCP tool schemas, `/mcp` hello, or config manifests. Old (`v0.55.10`) and new (`v0.55.11`) binaries read and write identical persisted data.
- **(5409)=a, (5411)=a, (5412)=a — P0 hotfix shipping path:** Override Drain-First; implement and independently review on `develop`, then cherry-pick the minimal fix commit(s) onto a `release/0.55.11` hotfix branch anchored at `origin/main` (`0d7d6e01fb79`), verify via `ws-mcp-ci.yml` (`long_tests=false`), ship `v0.55.11` after Final Gate approval, merge back into `develop`, and run live multi-compaction `codex.medium` canary verification on `v0.55.11`.
- **(5414) Regression evidence.** Use the reported live measurements as diagnostic context. Verify retained and excluded content directly in tests.
- **(5415) Release verification.** After implementation, verify the actual cherry-pick onto `release/0.55.11` based on `origin/main` at `0d7d6e01fb79`, per (5411) and (5412).
- **Rejected:**
  - *Quantitative acceptance thresholds derived from the reported session samples (5414).* The underlying capture is unavailable for reproduction.
  - *Per-`tool_result` artificial preview cap (e.g., 4–8 KiB head+tail in `FlattenSpan`, `(5408)=a`):* rejected by Owner (`(5408)=b`) as risky because clipping model-seen tool outputs can lose critical details during compaction.
  - *Suppressing `do_tool.go` inner audit writes at capture time:* rejected because the raw audit store must remain complete for forensics, dashboard audit views, and `transcript.read`.
  - *Bundling AGY `audit_agy.go:189` (`RawOutput` vs `Content` preference) or `do_tool.go:566` (`truncated` meta on 512B inner preview) into this P0 hotfix:* deferred to keep `v0.55.11` strictly read/flatten-only, T0 zero-blast-radius, and cleanly cherry-pickable onto `0d7d6e01fb79`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Required manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Raw audit store invariance:** Do not change `internal/wsaudit/`, `internal/wsauditstore/`, `internal/mcp/do_tool.go`, harness capture adapters (`audit_*.go`), dashboard audit routes, or `transcript.read`.
- **Cherry-pick cleanliness:** Keep production edits strictly scoped to `agents-plugin-tool/internal/wscompact/` and `agents-plugin-tool/internal/wsagent/` (the six Phase 1 files have zero diff between `0d7d6e01fb79` and this checkout at `b76098c077`; the broader `wsagent/` directory has nine changed files, as shown by `git diff 0d7d6e01fb79 b76098c077 --stat -- agents-plugin-tool/internal/wsagent/`); verify the actual fix cherry-pick onto `release/0.55.11`.
- **Test compliance:** All new or modified Go tests must follow `ai-docs/manuals/testing.md` unified wait criteria and OS/CI-parity guards (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
- **Out of scope (deferred):** AGY capture `RawOutput` vs `Content` precedence (`audit_agy.go:189`), `do_tool.go:566` inner preview `truncated` metadata, `wsaudit.SeenBounds` adapter emission/consumption, and EphemeralPool UI toolbar `Total` session-scoping.

## Prior Decisions

- c1e2245c6c4c (2026-12-13, commit): "Newest-event-whole rule: the single newest event in a non-empty FlatSpan is always retained unclipped" — bearing: constrains
- 966a92df2e46 (2026-12-13, commit): "Per-attempt response-start + inference budgets are unchanged" — bearing: constrains
- 261208-feat-audit-compaction-window-retention-and-compaction-tool-outputs (2026-12-09, commit): "Queue the live capture barrier without changing nonblocking data admission." — bearing: constrains
- 261119-epic-ws-conversation-audit (2026-11-19, Cross-Child Decisions): "The audit ring sits beside the display ring. The display ring keeps a capped, lossy view. The audit ring holds the captured audit envelopes." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Six existing Phase 1 files in agents-plugin-tool/internal/wscompact/ and agents-plugin-tool/internal/wsagent/. |
| scope.surface | cross-module | wsagent reads CurrentWindow from wsauditstore and calls exported wscompact.FlattenSpan. |
| scope.new_public_symbol | no | auditModelVisible is package private; existing exported FlattenSpan remains the entry point. |
| scope.new_type_contract | no | Existing FlattenInput and Envelope shapes remain; only record selection changes. |
| scope.test_surface | existing | flatten_test.go, compaction_evidence_test.go, rotation_offactor_evidence_test.go, werk_span_read_budget_test.go. |
| complexity.reuse_points | confirmed | werkSummarySpan and external rotation share compactionRotationAudit and wscompact.FlattenSpan. |
| complexity.side_effect_risk | moderate | Selection changes summary inputs for external rotation and Werk. |
| risk.correctness | high | Incorrect visibility classification can remove context needed for subsequent work. |
| risk.fit | moderate | Central filter fits shared flattening, but adapter kind labels do not establish every model visibility claim. |
| risk.test | moderate | Existing tests assert hidden records and nil Kinds; fixture migration must retain whole-body and cut coverage. |
| risk.security_or_contract | moderate | Raw capture remains unchanged; filtering changes the compaction evidence contract and must preserve scrubbing. |

## Phases

### Phase 1: Filter non-model-seen audit records in compaction read and flatten

- **Files:**
  - `agents-plugin-tool/internal/wscompact/flatten.go`
  - `agents-plugin-tool/internal/wsagent/compaction_evidence.go`
  - `agents-plugin-tool/internal/wscompact/flatten_test.go`
  - `agents-plugin-tool/internal/wsagent/compaction_evidence_test.go`
  - `agents-plugin-tool/internal/wsagent/rotation_offactor_evidence_test.go`
  - `agents-plugin-tool/internal/wsagent/werk_span_read_budget_test.go`
- **Implementation:**
  1. In `agents-plugin-tool/internal/wscompact/flatten.go`:
     - Implement `auditModelVisible(ev wsaudit.Envelope) bool` enforcing the exact allowlist and `ws/do` inner-event drop (`Meta["parent_tool"] == "do"` or `strings.HasPrefix(ev.ID, "do/")`) and `KindSystem` subkind allowlist (`"compact_summary"`, `"synthetic_user"`, `"local_command"`).
     - Apply `if !auditModelVisible(ev) { continue }` in `FlattenSpan`'s audit loop (`flatten.go:98-102`) before `flattenAuditEnvelope`.
     - Update `FlattenInput.Audit` and `FlattenSpan` doc comments to accurately describe the model-seen filter contract while preserving full unclipped tool bodies.
  2. In `agents-plugin-tool/internal/wsagent/compaction_evidence.go`:
     - Update `compactionRotationAudit` (`compaction_evidence.go:55-57`) to pass the explicit `Kinds` slice (`KindUser`, `KindAssistantText`, `KindSystemReminder`, `KindToolCall`, `KindToolResult`, `KindCompaction`, `KindSystem`) with `MaxBytes: compactionAuditReadBudget`.
     - Update doc comments (`compaction_evidence.go:53-54`, `:234-235`) to match.
     - Verify Werk's `werkSummarySpan` (`internal/wsagent/werk_compaction_summary.go:121-146`) automatically inherits both the narrowed read (`compactionRotationAudit`) and flatten filter (`wscompact.FlattenSpan`) with no extra call-site divergence.
  3. Update existing unit tests that previously asserted hidden kinds (`hook`, `thinking`, `subagent`, wire `system`) appeared in flattened compaction prompts, and add dedicated regression tests:
     - `internal/wscompact/flatten_test.go`:
       - Add `TestFlattenSpanModelSeenAuditFilter` covering every `wsaudit.Kind`, MCP `ws/do` inner `tool_call`/`tool_result` (both `Meta["parent_tool"] == "do"` and `ID` `"do/..."` forms), wire `KindSystem` subkinds (`request:session/request`, `available_commands_update`, `audit_loss`, `status`) vs allowed `KindSystem` subkinds (`compact_summary`, `synthetic_user`, `local_command`), and a large (>64 KiB) outer `KindToolResult` asserting full unclipped preservation.
       - Update `TestFlattenSpanChronologicalMergeAndTieBreakStability` (`agents-plugin-tool/internal/wscompact/flatten_test.go#L19-L113`) expected order to reflect only model-visible kinds.
       - Update `TestFlattenSpanScrubAndFramingEscape` (`agents-plugin-tool/internal/wscompact/flatten_test.go#L378-L421`) to verify scrubbing/escaping on kept model-visible kinds while asserting `KindHook` is excluded.
       - Extend `TestFlattenSpanNoLegacyCapsOrPerRecordClipping` (`agents-plugin-tool/internal/wscompact/flatten_test.go#L331-L376`) with hidden kinds + `ws/do` inner pairs to verify filtering happens without clipping model-seen tool bodies.
     - `internal/wsagent/compaction_evidence_test.go`:
       - Update `compactionRotationAudit` `Kinds` expectation (`:276`) and `TestCompactionEvidenceFlattenedPassPrompt` (`:288-343`) to assert `"thinking body"`, `"hook body"`, wire `KindSystem`, and `ws/do` inner records are absent from the fold prompt while `bigTool`, `bigDialog`, assistant, ring, prior cut, and allowed `KindSystem` (`compact_summary`) remain intact and unclipped.
     - `internal/wsagent/rotation_offactor_evidence_test.go` & `internal/wsagent/werk_span_read_budget_test.go`:
       - Replace the large `KindHook` fixture with a large `KindToolResult` fixture (and assert `KindHook` is excluded from the read/flattened span), updating the `Kinds` assertion to the explicit allowlist. The existing `offActorAuditWindow.CurrentWindow` treats every nonnil `Kinds` slice as the bounded tool probe and immediately returns no events (`agents-plugin-tool/internal/wsagent/rotation_offactor_evidence_test.go#L32-L39`); adjust that fixture discriminator to distinguish the bounded probe from the narrowed full-window read so the off-actor barrier remains exercised.
- **Verification:** Run from `agents-plugin-tool/`. Assert content directly per (5414). The release step in (5415) follows implementation and independent review on `develop`.
  - `go test -race ./internal/wscompact/... ./internal/wsagent/... ./internal/wsauditstore/...` (verify all compaction, flatten, Werk span, and off-actor evidence tests pass).
  - `go test ./internal/mcp/... -run 'TestDo.*Audit|TestDo.*Parent'` (verify raw `ws/do` inner audit capture forensics remain intact).
  - `GOOS=windows go vet ./...` and static wait/Windows test guards (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).

### Result (988759dfad) - 2026-12-17

External rotation and Werk now narrow the shared window read and filter audit records before rendering. Outer calls and results stay whole. The prior cut, partial-evidence markers, ring fallback and deterministic tool evidence are unchanged. Wire system and inner tool records still count toward the 64 MiB ceiling before filtering.

Caller mapping found that `wsdashboard/transcript_host.go` also used `FlattenSpan` for individual audit records. The lead approved a narrow scope extension to that caller and its regression test. `wscompact.RenderAuditText` exposes the existing single-record renderer to preserve scrubbed JSON and cursor offsets even for excluded records. The byte-for-byte transcript fixture passed before and after the caller change. This remains T0 in both directions. Capture, the envelope schema and stored data are unchanged.

- Focused flatten, external rotation, Werk and evidence tests passed, including whole 80 KiB results. Dashboard `-race -run '^TestTranscript'` passed.
- Full `-race` passed for wscompact and wsauditstore. The first wsagent run hit the 10-minute package deadline and a fake CLI timeout. All three affected tests passed twice in isolation under `-race`, and `go test -race -parallel 8 -timeout 30m -count=1 ./internal/wsagent/...` passed in 467.751s. The failed run logged two expected capped-checkpoint fixture warnings.
- Windows vet, both static guards, all seven matching MCP audit and parent tests, gofmt and diff checks passed. One verbose Go warning reported no matching tests in mcp/toolgen.
- Full independent review of `cde1fd3502..988759dfad` found no Critical or Important issues. Two minor notes remain. The off-actor fixture ends on a hidden hook, leaving an inclusive visible boundary untested there. Comments in `pooled_compaction.go` and `pooled_compaction_test.go` still describe every audit kind.
- The eight-file patch passed `git apply --check --cached` against an isolated index at `origin/main` (`0d7d6e01fb79`). The release lead owns the actual cherry-pick, release verification and live canary.
