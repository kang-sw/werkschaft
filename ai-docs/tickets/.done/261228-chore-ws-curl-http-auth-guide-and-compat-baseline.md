---
title: "ws/curl · http_auth 다운스트림 가이드 보강 및 도구 설명·호환 기준선(v0.57.1) 정리"
related:
  261228-feat-http-auth-generic-interactive-oauth2: follow-up (generic interactive OAuth2 in Settings HTTP Auth)
  261228-feat-ws-curl-raw-and-byte-range-upload: follow-up (ws/curl raw binary and byte-range chunked upload)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 752d9617af13469b
sage-review-design-reviewed: 29f764f93d971ee4
promoted: 2026-12-28
completed: 2026-12-28
---

# Augment `wsflow-guide` for `ws/curl` & `http_auth`, Clarify Tool Descriptions, and Reconcile `v0.57.1` Compatibility Baseline

## Background

A codebase audit following a downstream workflow dogfood report (`youtube-batch-upload`) uncovered three documentation and tool-contract clarity gaps:
1. **Zero `ws/curl` or `ws/http_auth` coverage in `wsflow-guide`:** `agents-plugin-wsflow/rsrc/wsflow-guide/wsflow-guide.md:44-52` and its three topic files (`wsflow-guide-{capabilities-and-flows,config-tuning,worktrees}.md`) contain no guidance on `ws/curl` (including async/result/list/stop, file attachment modes, grant checks, and approval behavior) or `ws/http_auth` (general policy-valid non-interactive `request_secret` proposals vs current Forge-specific Dashboard Settings interactive sign-in). Downstream agents consulting `wsflow-guide` therefore cannot discover capabilities, permission boundaries, or interactive sign-in constraints accurately.
2. **Stale toggle-era wording & unclear proposal/interactive sign-in boundary in MCP tool descriptions:**
   - `agents-plugin-tool/internal/mcp/toolsot/24_http_auth.d.ts` (`ws/http_auth.request_secret`) still contains `"Curl access is not required."` — a leftover from the removed `ws/curl` enablement toggle (Compat Row 131, `release-compatibility.md:282`) — and needs clear scope guidance: `request_secret` accepts general policy-valid non-interactive proposals (`internal/wsdashboard/http_auth_proposals.go#L165-L209`, `internal/wshttpauth/policy.go#L526-L560`), while current GitHub Device / GitLab PKCE interactive sign-in starts only in Dashboard Settings (`internal/wsdashboard/http_auth_routes.go#L132-L133`).
   - The original `agents-plugin-tool/internal/mcp/toolsot/22_curl.d.ts` detail leaves two questions open. Missing `ws/curl` discovery can reflect live session restrictions or a daemon that predates the tool. The live gate both rejects calls and filters discovery (`internal/mcp/curl.go#L49-L78`, `internal/mcp/curl.go#L112`). The `slot` sentence also leaves the role eligible for approval-free access implicit.
3. **Compatibility baseline label drift (`v0.56.2` / `v0.57.0` vs actual latest tag `v0.57.1`):**
   - Latest release tag on `main` is `v0.57.1` (`60208b08d9`), yet `ai-docs/manuals/release-compatibility.md:157-159,185,191` still states `v0.56.2`, numerous rows with shipment status still to be checked (including rows `131`, `136`, `139`–`144`) say `Unreleased as of v0.56.2` or `v0.57.0`, `AGENTS.md:75` still cites `v0.57.0`, and `README.md:102,160,168` still cites `v0.56.2` / `0.57.0-dev`.

## Decisions

- **(10197)=a (settled autonomously under active rubber-stamp ON on `ws-curl-oauth2-raw-upload-261228`) — Full T0 documentation, guide, tool-description, and compatibility baseline reconciliation:**
  - Add downstream `ws/curl` and `ws/http_auth` guidance to `wsflow-guide`.
  - Update `ws/http_auth.request_secret` and `ws/curl` MCP tool descriptions (source of truth `internal/mcp/toolsot/*.d.ts` + regenerated `tools_generated.go`, `testdata/tools_golden.json` and `testdata/return-shapes/baseline.json`) to state general policy-valid non-interactive proposal scope and the current Forge-specific Settings interactive boundary explicitly, remove obsolete toggle-era wording, and keep permission-gating vs daemon-version semantics accurate.
  - Reconcile compatibility baseline prose and ancestry-verified ledger rows to `v0.57.1` across `ai-docs/manuals/release-compatibility.md`, `AGENTS.md`, and `README.md`.
  - **Lead correction, 2026-12-28:** (10197) corrected to match existing runtime: non-interactive proposals are general; only current Settings interactive GitHub Device / GitLab PKCE flows are Forge-specific. This supersedes the draft Forge-only request_secret premise; T0 scope and runtime behavior remain unchanged. Evidence: `agents-plugin-tool/internal/wshttpauth/policy.go#L526-L560`, `agents-plugin-tool/internal/wsdashboard/http_auth_proposals.go#L165-L209`.
  - *Rejected:* Option `b` (fixing only tool descriptions and baseline drift while deferring `wsflow-guide`); Option `c` (backlog).

- **(10250)=ok (announced; settled autonomously under active rubber-stamp ON on `ws-curl-oauth2-raw-upload-261228`) — Ticket stem, placement, and `T0` compatibility tier:**
  - Stem `261228-chore-ws-curl-http-auth-guide-and-compat-baseline`, standalone actionable `chore` ticket targeting `v0.57.2`.
  - Compatibility tier **T0** vs `v0.57.1`: pure documentation, guide resource text, and MCP tool description clarifications with zero behavioral, wire-protocol, schema, or store changes. No new Compat Ledger row is introduced (existing rows are updated only after `git merge-base --is-ancestor` verification against `v0.57.0`/`v0.57.1`).

- **(10251)=ok (technical; settled autonomously under active rubber-stamp ON on `ws-curl-oauth2-raw-upload-261228`) — Guide placement in existing `capabilities-and-flows` topic, `toolsot` regeneration, ancestry-verified baseline reconciliation, and single phase:**
  - Place the new `ws/curl` and `ws/http_auth` guidance inside the existing `agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md` topic (alongside `:45 Permissions`, `:180 Whiteboard`, and `:213 Runtime Capability Diagnosis`, updating its `guide_summary` frontmatter `:2` so `{{.GuideIndex}}` surfaces HTTP/auth lookup clearly) rather than adding a 4th topic file — retains the existing topic placement; `internal/mcp/guide_render_test.go:64-68` asserts presence of the three current stems, not an exact topic count. The existing-topic placement avoids unnecessary topic fragmentation.
  - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` via `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` (`wsflow-mirroring.md:54-78`) and regenerate `internal/mcp/tools_generated.go` via `go generate ./internal/mcp` (`server_schemas.go:8`) plus `internal/mcp/testdata/tools_golden.json` using `WS_REGEN_TOOLS_GOLDEN=1 go test -count=1 ./internal/mcp -run '^TestToolsGoldenParity$'` from `agents-plugin-tool/` (`internal/mcp/tool_golden_test.go#L11-L33`). Refresh the separate tool detail hashes per (10303).
  - For `ai-docs/manuals/release-compatibility.md`, run `git merge-base --is-ancestor <commit> v0.57.0` / `v0.57.1` (`release-compatibility.md:182-187`) on every row currently marked `Unreleased as of ...` before removing the Unreleased mark from proved-shipped rows; record each first shipped tag and ancestry check in `### Result`. Keep truly post-`v0.57.1` rows marked `Unreleased as of v0.57.1`, including composite marks; do not archive or renumber rows.
  - Keep all changes in one cohesive `Phase 1`.
  - *Rejected:* Adding a separate 4th `wsflow-guide` topic file; hand-editing `tools_generated.go` without `go generate`.

- **(10252)=a (policy; settled autonomously under active rubber-stamp ON on `ws-curl-oauth2-raw-upload-261228`) — Promote to `ready/` immediately for `v0.57.2` execution via Home Main:**
  - Promote `261228-chore-ws-curl-http-auth-guide-and-compat-baseline` to `ready/` immediately for `v0.57.2`.
  - *Rejected:* Option `b` — parking in `todo/` backlog.


- **(10253) [announced, auto-confirmed from autonomous review finding] — Shipped-row marking:** Follow `ai-docs/manuals/release-compatibility.md#L182-L187`: remove the Unreleased mark from rows proved shipped, record first shipped tag and ancestry evidence in `### Result`, and re-mark still-unshipped rows `Unreleased as of v0.57.1`, including composite marks. Update marking-rule prose; do not archive or renumber rows in this ticket.
- **(10254) [technical, auto-confirmed from autonomous review finding] — README example value:** Use `v0.57.1` for the current stable release and `0.57.1-dev` in both build examples, derived from `agents-plugin-wsflow/.claude-plugin/plugin.json#L3`. Rejected: leaving the dev example value ambiguous between current package and future target release.
- **(10255) [technical, auto-confirmed from autonomous review finding] — Curl version diagnosis:** Explain in the guide and `22_curl.d.ts` that a permission denial signals a live refusal. An ineligible session and an older daemon can both hide the tool from discovery. Check live session authority, then use `ws/runtime.read` to check the daemon version (`internal/mcp/curl.go#L112`, `internal/mcp/server_inventory.go#L441-L443`, `internal/mcp/toolsot/01_core.d.ts#L113-L126`). Give stable-release thresholds in the guide. `v0.57.0` first exposed `ws/curl` to opted-in writable top-level leads. `v0.57.1` added writable subagent access and job tools. Rejected: leaving Phase 1 satisfied by an unchanged description despite the stated diagnostic gap. Preserve the existing wire shape and schema-size budget.
- **(10256) [announced, auto-confirmed from autonomous design finding] — Interactive availability caveat:** Explain that a daemon build without a built-in GitHub client ID disables github.com Device sign-in. PATs, owner-configured GitHub Enterprise and GitLab remain available. Keep the variable name `githubOAuthAppClientID` in ticket evidence only (`agents-plugin-tool/internal/wsdashboard/http_auth_oauth_flow.go#L27-L34`).
- **(10257) [announced, originally auto-confirmed from an autonomous design finding, corrected by the lead on 2026-12-28] — Stored-slot approval boundary.** This correction supersedes the earlier reading of `22_curl.d.ts#L5` that extended the lead's grant exemption to subagents. Apply the runtime rule to both the guide and the `slot` detail.
  - Only a top-level interactive lead with live writable hosted access can use a `DefaultShared` slot or a slot explicitly granted to its own session (`curl_slot_grants`) without per-request approval. `managed()` requires `rec.Lead && rec.Parent == nil && rec.CompanionRole == ""`. The grant API rejects every other session.
  - Every child (`Parent != nil`) needs one-shot approval for every stored-slot request, including shared slots. A valid initial call returns `pending` with `approval_id` before sending anything. The nearest eligible top-level lead above the child is asked first. Eligibility requires delegation and live access via `DefaultShared` or the lead’s own `CurlSlotGrants`. The user is asked if no lead qualifies, delivery fails, or the lead loses access or times out before deciding. A lead denial is final. Repeat the identical call once within 90 seconds of approval.
  - A writable session with `Parent == nil` that fails `managed()` has no `RequestApproval` callback. Stored-slot access fails closed.
- **(10303) [announced, auto-confirmed from autonomous design finding] — Tool detail hashes.** Regenerate and check `internal/mcp/testdata/return-shapes/baseline.json` after intentional detail edits. The test pins JSON and text independently of the wire golden (`agents-plugin-tool/internal/mcp/doc_return_shape_test.go#L15-L27`, lines 99–131, and commit `62fe7c6c32`).
- **(10304) [announced, auto-confirmed from autonomous design finding] — Overlapping generated files.** The guide and raw-upload tickets both edit `22_curl.d.ts`. Whichever lands second must reconcile that source and regenerate affected shared artifacts from the merged descriptions (raw-upload ticket at `b1468abdde`, Constraints). Both follow-ups remain soft links.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Binding manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`) — shipped `wsflow-guide` and `toolsot` descriptions MUST contain zero `devenv`-only paths, ticket stems, or repo-internal jargon (`:19-32`).
  - `ai-docs/manuals/skill-authoring.md` (`agents-plugin-wsflow/rsrc/`) — concise, fresh-reader-audited guidance (`:88-89,119,136`).
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`) — regenerate `rsrc/manifest.json` hashes (`:54-78`) and run package verification (`:97-102`).
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`) — verify every unmarked ledger row via `git merge-base --is-ancestor` (`:182-187`).
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`).
- **Keep T0 scope (10250).** Preserve the live permission gate in `agents-plugin-tool/internal/mcp/curl.go#L49-L78` and all runtime logic, including `wsagent/curl_access.go`, `wsagent/curl_grants.go`, both `curl_approval.go` files and `wsdashboard/http_auth.go` under `agents-plugin-tool/internal/`. No new Compat Ledger row.
- **No unverified claims in shipped docs:** Do not describe generic interactive OAuth2 or `ws/curl` raw/byte-range upload as already shipped. Track both separately and reconcile shared generated files per (10304).

## Prior Art

- `agents-plugin-wsflow/rsrc/wsflow-guide/wsflow-guide.md:44-52`, `agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md:1-240`, `agents-plugin-wsflow/rsrc/lead-workflow-manual/wsflow-lookups-and-artifacts.md:8`, `agents-plugin-wsflow/rsrc/manifest.json:97-100`.
- `agents-plugin-tool/internal/wsrsrc/guide_index.go:17-43`, `guide_index_test.go:11`, `internal/mcp/guide_render_test.go:15-73`.
- `agents-plugin-tool/internal/mcp/toolsot/22_curl.d.ts:3-55`, `toolsot/24_http_auth.d.ts`, `server_schemas.go:8`, `tools_generated.go:754,772,1353-1359`, `testdata/tools_golden.json`, `testdata/return-shapes/baseline.json`, `doc_return_shape_test.go:15-27,52-131`, `curl.go:49-78,112`, `http_auth_request.go:17-59,90-163`.
- `agents-plugin-tool/internal/wshttpauth/policy.go:422-466`, `internal/wsdashboard/http_auth_oauth_flow.go:77-80,400-423`.
- `ai-docs/manuals/release-compatibility.md:157-199,282-298`, `AGENTS.md:75`, `README.md:102,160,168`.

## Prior Decisions

- 6fd4c86f1533 (2026-12-28, commit): "Review of f26a50dba3 caught a factual typo attributing unreleased develop +r4 to Row 138; Row 138 corresponds to tagged v0.57.1 +r3." — bearing: constrains
- 261228-bug-code-symbols-v2-truncated-anchor-and-recovery-macros (2026-12-28, commit): "Owner directed strict T0 and amending existing Row 142 (not appending) while code.symbols v2 remains unreleased vs v0.57.1." — bearing: constrains
- 261228-feat-ws-curl-openrouter-first-class-linked-slot (2026-12-28, commit): "tools_golden.json is unchanged: the edited description and the wireOmit domain hint are not on the wire. curl_test.go is unchanged: its openrouter cases use a fake host and never resolve a slot." — bearing: supports
- 017bd44eb480 (2026-12-26, commit): "Regenerated tools_generated.go and tools_golden.json; no runtime implementation or unrelated schema changed." — bearing: supports
- 19f95d226071 (2026-12-25, commit): "Dogfooding guardrail: durable user-data stores must forbid T4 on develop; regenerable caches (code-index.sqlite, grammar caches) may bump schema and auto-rebuild instead of *-v2.sqlite." — bearing: constrains

## Grounding Notes

- Current non-interactive proposal validation is general: agents-plugin-tool/internal/wsdashboard/http_auth_proposals.go#L165-L209 calls wshttpauth.ValidateProposal; agents-plugin-tool/internal/wshttpauth/policy.go#L526-L560 rejects interactive Device/PKCE methods and owner-only metadata, without imposing a Forge host allowlist. The lead corrected (10197) on 2026-12-28; Background, Decisions, and Phase 1 now use this existing-runtime boundary.
- Settings interactive flows currently bind GitHub Device and GitLab PKCE: agents-plugin-tool/internal/wsdashboard/http_auth_routes.go#L132-L133. The built-in github.com Device Flow is disabled while githubOAuthAppClientID is empty; PATs, owner-configured GitHub Enterprise, and GitLab remain available (http_auth_oauth_flow.go#L27-L34). No guide claim may imply the disabled flow is usable without configuration.
- The `ws/curl` detail at `agents-plugin-tool/internal/mcp/toolsot/22_curl.d.ts#L3-L7` describes live permission checks. Its original `slot` sentence omitted the caller role. Under `agents-plugin-tool/internal/`, `wsagent/record.go#L549-L552` and `wsagent/curl_access.go#L34-L36` define the top-level interactive lead. Both direct access and session grants require that role (`wsagent/curl_access.go#L141-L155`, `wsagent/curl_grants.go#L171-L204`). Only children get the approval callback. Without either path, stored-slot access fails closed (`wsdashboard/http_auth.go#L187-L213`). For children, even shared slots require a consumed approval (`wsdashboard/curl_approval.go#L55-L78` and `wsdashboard/curl_approval.go#L94-L104`). See `wsagent/curl_job.go#L191-L206` for `pending` and `approval_id`, `wsagent/curl_approval.go#L20-L67` for lead eligibility, and `wsagent/request_approval.go` for lead-first routing (lines 193–212, 298–303), fallback to the user (395–420, 545–549, 629–630), final denial and the single identical retry within 90 seconds of approval (40–42, 480–481, 563–570).
- A live refusal also hides `ws/curl` from discovery. See `agents-plugin-tool/internal/mcp/server_inventory.go#L549-L551`, `code_mode_catalog.go#L268-L270`, `doc_tool.go#L125` and `TestCurlDiscoveryAndExecutionLiveHotCache` in `curl_test.go#L141-L189`.
- Tag comparison under `agents-plugin-tool/internal/mcp/` for (10255). At `v0.56.2` the only `function curl(` in `toolsot/` is `daemon.curl` (`17_daemon.d.ts#L2-L11`). `v0.57.0:curl.go#L35-L55` requires an opted-in writable top-level lead. `v0.57.1:curl.go#L59-L77` admits writable hosted subagents and `v0.57.1:toolsot/22_curl.d.ts#L66-L98` declares the job tools.
- Existing guide test checks topic membership, not exact cardinality (agents-plugin-tool/internal/mcp/guide_render_test.go#L49-L68). The ready ticket 261228-feat-companion-werkschaft-self-knowledge-and-product-guide independently plans two product topics and shares manifest regeneration; its additions are not a prerequisite for this existing-topic edit.
- Neither related stem resolves in this checkout (exact-stem `tickets.query`, 2026-12-28). `git show` confirms `261228-feat-http-auth-generic-interactive-oauth2` in `todo/` at `d588acae85` and `261228-feat-ws-curl-raw-and-byte-range-upload` in `ready/` on `develop` at `b1468abdde`. The latter shares `toolsot/22_curl.d.ts`, `tools_generated.go` and `testdata/tools_golden.json` (lines 64–66).
- Local main and v0.57.1 resolve to 60208b08d968863574000ebf7119045f79cc5710. Per-row introducing-commit ancestry remains implementation verification; historical archived-v0.56.2 statements at ai-docs/manuals/release-compatibility.md#L197-L198 describe the archive cutoff rather than the current baseline.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names the existing guide topic, resource manifest, toolsot source and generated artifacts, release-compatibility.md, AGENTS.md, and README.md. |
| scope.surface | public-interface | Shipped guide prose and MCP tool descriptions; toolsot/22_curl.d.ts#L3-L7 and toolsot/24_http_auth.d.ts#L4-L8 under agents-plugin-tool/internal/mcp. |
| scope.new_public_symbol | no | Decisions (10250) limits the delta to text; existing curl and http_auth.request_secret declarations remain. |
| scope.new_type_contract | no | Decisions (10250) excludes wire-protocol, schema, and store changes. |
| scope.test_surface | existing | Existing guide_render_test.go, playbook_guide_test.go, tool_golden_test.go, doc_return_shape_test.go, tool_catalog_test.go, tool_schema_size_test.go, curl_test.go, http_auth_request_test.go, and wsrsrc/guide_index_test.go. |
| complexity.reuse_points | confirmed | Existing guide_summary index in agents-plugin-tool/internal/wsrsrc/guide_index.go#L17-L43; codegen in internal/mcp/server_schemas.go#L8; tools golden regeneration in internal/mcp/tool_golden_test.go#L11-L33. |
| complexity.side_effect_risk | low | Decisions (10250) and Constraints exclude runtime security, transport, credential storage, and wire-shape changes; edits are documentation and regenerated descriptions. |
| risk.correctness | moderate | General proposals versus forge-specific interactive sign-in must match wshttpauth/policy.go#L526-L560; ledger shipment claims require per-row ancestry verification. |
| risk.fit | low | Decisions (10251) uses the existing capabilities-and-flows topic; guide_render_test.go#L49-L68 verifies current topic membership without fixing cardinality. |
| risk.test | moderate | tool_golden_test.go#L21 and doc_return_shape_test.go#L15-L27 use separate regeneration flags. tool_schema_size_test.go#L21 caps listed schemas at 1450 bytes. |
| risk.security_or_contract | moderate | The guide and slot detail must reflect live permission checks and per-request approval even for shared slots. See agents-plugin-tool/internal/mcp/curl.go#L49-L78, agents-plugin-tool/internal/wsagent/curl_access.go#L141-L155 and agents-plugin-tool/internal/wsdashboard/http_auth.go#L187-L213. |

## Phases

### Phase 1: Update `wsflow-guide`, Regenerate MCP Tool Descriptions, and Reconcile `v0.57.1` Baseline Drift

**Goals:**
1. **Augment `agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md`:**
   - Add a concise, downstream-first section covering:
     - Explain `ws/curl` availability for open, writable hosted sessions outside companion and web research modes. Explain (10255). A permission denial indicates a live refusal. If `ws/doc` cannot find the tool, check live authority and `ws/runtime.read` because an ineligible session or an older daemon can cause that result. Include a short version note. `ws/curl` first shipped for opted-in writable top-level leads in `v0.57.0`. Writable subagent access and job tools require `v0.57.1` or later. Cover synchronous and asynchronous calls, `curl.result`, `curl.list`, `curl.stop`, current attachment modes (`multipart`, `data_url`, `base64`), the 100 MiB raw and 140 MiB encoded caps, and workspace/read-grant checks.
     - Explain (10257) in caller terms. Only top-level interactive leads can directly use default-shared slots and slots explicitly granted to their own session. Children cannot receive slot grants. Every valid initial child request needing a stored slot, including a shared one, returns `pending` with `approval_id`. If the slot permits delegation, the nearest eligible top-level lead above the child with live slot access is asked first. The request goes to the user if no lead qualifies, delivery fails, or the lead loses access or times out before deciding. A lead denial ends the request. Repeat the identical call once within 90 seconds of approval. Writable sessions without a parent that are ineligible for direct access cannot request approval or use stored slots.
     - `ws/http_auth` (`ws/http_auth.request_secret` top-level-lead-only general policy-valid non-interactive proposals vs current Forge-specific Dashboard Settings interactive GitHub Device / GitLab PKCE sign-in, and slot delegation/grant boundaries). State that github.com Device sign-in is disabled when the daemon build has no built-in GitHub client ID. PATs, owner-configured GitHub Enterprise and GitLab remain available (10256).
   - Update `guide_summary` frontmatter (`:2`) so `{{.GuideIndex}}` clearly directs callers asking about HTTP requests, `ws/curl`, or `http_auth` to `wsflow-guide-capabilities-and-flows`.
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`).
2. **Clarify `ws/http_auth.request_secret` and `ws/curl` tool descriptions (`toolsot`):**
   - Edit `agents-plugin-tool/internal/mcp/toolsot/24_http_auth.d.ts`: explicitly state that `request_secret` supports general policy-valid non-interactive proposals while current Settings interactive sign-in uses GitHub Device / GitLab PKCE flows, remove obsolete `"Curl access is not required."` wording, and keep the Settings interactive-sign-in boundary clear.
   - In `agents-plugin-tool/internal/mcp/toolsot/22_curl.d.ts`, retain the writable hosted session checks. Explain (10255) in the detail text. A permission denial reflects a live check. A missing tool can indicate session restrictions or an older daemon, so check live authority and `ws/runtime.read`. Avoid obsolete toggle language.
   - Clarify the `slot` detail in the same file. Replace the ambiguous “only default-shared or session-granted slots are usable without an approval” clause with an explicit subject. Only top-level interactive leads may use default-shared slots or slots explicitly granted to their own session without per-request approval. Children need approval for every stored-slot request, including shared slots. Preserve the wire shape and the 1450-byte listed-schema cap (`internal/mcp/tool_schema_size_test.go#L16-L21`).
   - Sweep shipped `toolsot` descriptions for any other stale `"Curl access"` toggle-era wording and clean if found.
   - Run `go generate ./internal/mcp` to update `tools_generated.go` and regenerate/check `internal/mcp/testdata/tools_golden.json` with `WS_REGEN_TOOLS_GOLDEN=1 go test -count=1 ./internal/mcp -run '^TestToolsGoldenParity$'` from `agents-plugin-tool/` (plus any affected catalog/description tests). Golden bytes may remain unchanged when only non-wire detail prose changes.
   - Review the generated description diff. For intentional detail changes, refresh `internal/mcp/testdata/return-shapes/baseline.json` from `agents-plugin-tool/` with `WS_REGEN_RETURN_SHAPE_BASELINE=1 go test ./internal/mcp -run '^TestDocReturnShapePreservesExistingSurfaces$'`. Verify that only the intended tool detail hashes change. If the raw-upload ticket lands first, reconcile `22_curl.d.ts` before regenerating shared artifacts (10304).
3. **Reconcile `v0.57.1` compatibility baseline drift:**
   - Update `ai-docs/manuals/release-compatibility.md:157-159,185,191` to `v0.57.1`.
   - Verify git ancestry (`git merge-base --is-ancestor <commit> v0.57.0` and `v0.57.1`) for every ledger row currently marked `Unreleased as of v0.56.2` or `v0.57.0`, removing the Unreleased mark from proved-shipped rows per `release-compatibility.md#L182-L187` and recording their exact first shipped tag (`v0.57.0` or `v0.57.1`) plus ancestry evidence in `### Result`. Keep truly post-`v0.57.1` rows marked `Unreleased as of v0.57.1`, normalizing composite marks such as Row 143. Do not introduce a shipped-tag label, archive rows, or renumber them.
   - Update stale baseline mentions in `AGENTS.md:75` (`v0.57.0` -> `v0.57.1`) and `README.md:102,160,168` (`v0.56.2` -> `v0.57.1` at line 102; `0.57.0-dev` -> `0.57.1-dev` in both build examples at lines 160 and 168).

**Verification:**
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` (or `--regen-manifest` with clean diff) and `python3 -m unittest discover agents-plugin-wsflow/tests` pass.
- Targeted Go tests pass: `go test -count=1 ./internal/wsrsrc` and `go test -count=1 ./internal/mcp -run '^Test(GuideRender|GuideTuning|GuideSurfaces|ShippedGuide|ToolsGolden|ToolCatalog|DocReturnShape|ListedToolSchemas|AllToolSchemas|CurlDiscoveryAndExecutionLiveHotCache|CurlStructuredInput|HTTPAuthRequest)'`.
- Fresh-reader & shipped-surface-boundary audit confirms zero `devenv`-only strings, zero ticket stems, and zero unshipped-feature claims in `agents-plugin-wsflow/rsrc/` and `internal/mcp/toolsot/`.
- Compare the guide and `ws/curl` detail against (10257). Check direct lead access, a child requesting a shared slot or a slot granted to its lead, and refusal for a parentless session without managed access. Check that the guide describes lead-first routing and user fallback, and ties the single identical retry to the 90 seconds after approval. See `agents-plugin-tool/internal/wsdashboard/curl_approval_test.go#L216-L288` and `agents-plugin-tool/internal/wsagent/curl_access.go#L141-L155`.
- Every updated `release-compatibility.md` row has its `v0.57.0`/`v0.57.1` ancestry check confirmed and recorded in `### Result`.

### Result (3a12c586bd) - 2026-12-28

- Updated the release baseline in `f1a6956528` and applied the corrected approval rules from `bdca9dad39` in `3a12c586bd`. No runtime gate, wire schema or ledger row was added or changed by the guide update.
- The guide distinguishes a live refusal from discovery and version limits, explains jobs and file permissions, and separates policy-valid non-interactive proposals from Settings sign-in. Compared the guide and tool details with `wsagent/curl_access.go`, `wsagent/curl_approval.go`, `wsagent/request_approval.go` and `wsdashboard/curl_approval_test.go`. Children need one approval per stored-slot request, including shared slots and slots granted to the lead. Only eligible leads use slots directly. An ineligible parentless session has no approval route. The 90-second retry window starts on approval.
- A fresh reader flagged unclear slot selection, decision delivery and expiry. The guide now describes the selector, lead decision and fallback, system notice and one identical retry. Audited shipped additions for repository-only identifiers, ticket stems and unsupported features. No stale `Curl access` wording remains in toolsot.

#### Verification

- `python3 scripts/generate-package-assets.py --regen-manifest` and `--check`, `go generate ./internal/mcp`, and both regeneration tests passed. Only the guide checksum, two `DocDescription` fields and their four JSON/text detail hashes changed in generated artifacts. `tools_golden.json` stayed byte-identical.
- `python3 -m unittest discover agents-plugin-wsflow/tests` passed (280 passed, five platform or opt-in skips). `go test -count=1` passed for `wsrsrc` and `wsdoc` (475 top-level passes, two opt-in manifest writers and one unavailable Git fallback skipped). The focused MCP guide, catalog, schema-size, discovery, HTTP auth, playbook, description, manifest and doc checks passed (233 top-level passes plus both initially skipped TypeScript syntax tests rerun successfully with the frontend's `tsc` 7.0.2 on PATH). Both dashboard approval fixtures passed. `go vet ./internal/mcp` passed for Darwin, Linux and Windows. Zero warnings.
- Ten focused auth, grant, OAuth and proposal tests passed across `wshttpauth`, `wsdashboard` and `wsagent`. `git diff --check` passed.

#### Ancestry audit

For each of the 62 rows marked at `709a45003c`, I ran `git merge-base --is-ancestor <commit> <tag>` separately against `v0.56.2`, `v0.57.0` (`a485216eb4`) and `v0.57.1` (`60208b08d9`, also `main`). Exit codes follow that order. Zero means the tag contains the commit. Row numbers refer to this branch.

| First stable release | Exit codes | Row and introducing or integration commit |
|---|---|---|
| `v0.57.0` | 1 / 0 / 0 | 78 `4f97759405` · 79 `396a2dda23` · 83 `b34c1a7228` · 84 `9dbeeef8d5` · 85 `35a05f121c` |
| `v0.57.0` | 1 / 0 / 0 | 86 `8f00d8b6f8` · 87 `83c4c62be9` · 88 `55076afdab` · 90 `47e5bc15dc` · 91 `c5b587b31c` |
| `v0.57.0` | 1 / 0 / 0 | 92 `fd3f6f1d2e` · 93 `cf68f76cd1` · 94 `beca8f6f44` · 95 `5069b38c33` · 96 `effeaff5ee` |
| `v0.57.0` | 1 / 0 / 0 | 97 `33335152c0` · 98 `2caed42b85` · 99 `0e5ff0bd27` · 100 `f4736fc204` · 101 `9900085dc1` |
| `v0.57.0` | 1 / 0 / 0 | 102 `ec84e0e22c` · 103 `4b9a6e11d5` · 104 `4b9a6e11d5` · 105 `3a4dc37eb5` · 106 `bd8fd2dc3e` |
| `v0.57.0` | 1 / 0 / 0 | 107 `fd64373af9` · 108 `185fc0a0d7` · 109 `83aad103bf` · 110 `d449254716` · 111 `e2ba257c88` |
| `v0.57.0` | 1 / 0 / 0 | 112 `6509e5ef96` · 113 `640eb68441` · 114 `d4169fc8cf` · 115 `04ae986217` · 116 `9d8bfef6bb` |
| `v0.57.0` | 1 / 0 / 0 | 117 `62d4a8c8e6` · 118 `e7ff68fdfb` · 119 `f5ade41063` · 120 `c52cfad9ed` · 121 `a00828d2eb` |
| `v0.57.0` | 1 / 0 / 0 | 122 `2ce918fba4` · 123 `d8d0d544cc` · 125 `7b245edb6e` · 126 `78d3b5e328` · 129 `3301b447c9` |
| `v0.57.1` | 1 / 1 / 0 | 127 `82b378187b` · 128 `58844b7380` · 130 `bcb5e5b27a` · 131 `8e37909779` · 132 `8087396f1f` |
| `v0.57.1` | 1 / 1 / 0 | 133 `d842abdb2a` · 134 `43f19cea41` · 135 `44dcd09633` · 136 `a538df1c17` · 137 `39b5762558` |
| `v0.57.1` | 1 / 1 / 0 | 138 `460a7bc3ff` · 139 `8a72dbbf32`, `89a54d5309`, `dd2c053a21` |
| Unreleased | 1 / 1 / 1 | 140 `85ceffd113` · 141 `cd7fbdac12` · 142 `216b9a0890`, `6bc6d8a66c` · 143 `1d1d0b5be4`, `c43dbe0619`, `d90de96cce` · 144 `f4b7049b17` |

- Removed 45 marks for `v0.57.0` and 12 for `v0.57.1`. Only Rows 140–144 retain the mark. All 93 row IDs remain in order and the archive cutoff stays at `v0.56.2`.
- Matched release commits to their counterparts on `develop` by comparing `git diff <commit>^ <commit> -- agents-plugin-tool | git patch-id --stable`. For Rows 126 and 129, `8f3a97e42d` and `3cabc0e14f` returned 1 / 1 / 0 but the matching patches above shipped in `v0.57.0`. That tag's Row 127 describes today's Row 129. Today's Row 127 covers remote computer use. Rows 79 and 99 already existed in `v0.57.0` and gained supersession notes in `v0.57.1`.
- For Row 139, `d86fe92d44`, `277a8fde19` and `19e0739ea5` on `develop` each returned 1 / 1 / 1. The matching release patches above shipped linked slots in `v0.57.1`. The subsequent list card (`c9bbb0d5d0`, 1 / 1 / 1) remains on `develop`.
