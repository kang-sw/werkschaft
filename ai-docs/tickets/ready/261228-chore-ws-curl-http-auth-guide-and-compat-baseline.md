---
title: "ws/curl · http_auth 다운스트림 가이드 보강 및 도구 설명·호환 기준선(v0.57.1) 정리"
related:
  261228-feat-http-auth-generic-interactive-oauth2: follow-up (generic interactive OAuth2 in Settings HTTP Auth)
  261228-feat-ws-curl-raw-and-byte-range-upload: follow-up (ws/curl raw binary and byte-range chunked upload)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 752d9617af13469b
sage-review-design-reviewed: 752d9617af13469b
promoted: 2026-12-28
---

# Augment `wsflow-guide` for `ws/curl` & `http_auth`, Clarify Tool Descriptions, and Reconcile `v0.57.1` Compatibility Baseline

## Background

A codebase audit following a downstream workflow dogfood report (`youtube-batch-upload`) uncovered three documentation and tool-contract clarity gaps:
1. **Zero `ws/curl` or `ws/http_auth` coverage in `wsflow-guide`:** `agents-plugin-wsflow/rsrc/wsflow-guide/wsflow-guide.md:44-52` and its three topic files (`wsflow-guide-{capabilities-and-flows,config-tuning,worktrees}.md`) contain no guidance on `ws/curl` (including async/result/list/stop, file attachment modes, grant checks, and approval behavior) or `ws/http_auth` (general policy-valid non-interactive `request_secret` proposals vs current Forge-specific Dashboard Settings interactive sign-in). Downstream agents consulting `wsflow-guide` therefore cannot discover capabilities, permission boundaries, or interactive sign-in constraints accurately.
2. **Stale toggle-era wording & unclear proposal/interactive sign-in boundary in MCP tool descriptions:**
   - `agents-plugin-tool/internal/mcp/toolsot/24_http_auth.d.ts` (`ws/http_auth.request_secret`) still contains `"Curl access is not required."` — a leftover from the removed `ws/curl` enablement toggle (Compat Row 131, `release-compatibility.md:282`) — and needs clear scope guidance: `request_secret` accepts general policy-valid non-interactive proposals (`internal/wsdashboard/http_auth_proposals.go#L165-L209`, `internal/wshttpauth/policy.go#L526-L560`), while current GitHub Device / GitLab PKCE interactive sign-in starts only in Dashboard Settings (`internal/wsdashboard/http_auth_routes.go#L132-L133`).
   - `agents-plugin-tool/internal/mcp/toolsot/22_curl.d.ts` (`ws/curl`) does not clearly distinguish live session-permission gating (`internal/mcp/curl.go:49-78` — hosted-only, open-session, non-companion, non-web-research, write authority; live security code, NOT stale toggle residue) from older-daemon tool unavailability.
3. **Compatibility baseline label drift (`v0.56.2` / `v0.57.0` vs actual latest tag `v0.57.1`):**
   - Latest release tag on `main` is `v0.57.1` (`60208b08d9`), yet `ai-docs/manuals/release-compatibility.md:157-159,185,191` still states `v0.56.2`, numerous rows with shipment status still to be checked (including rows `131`, `136`, `139`–`144`) say `Unreleased as of v0.56.2` or `v0.57.0`, `AGENTS.md:75` still cites `v0.57.0`, and `README.md:102,160,168` still cites `v0.56.2` / `0.57.0-dev`.

## Decisions

- **(10197)=a (settled autonomously under active rubber-stamp ON on `ws-curl-oauth2-raw-upload-261228`) — Full T0 documentation, guide, tool-description, and compatibility baseline reconciliation:**
  - Add downstream `ws/curl` and `ws/http_auth` guidance to `wsflow-guide`.
  - Update `ws/http_auth.request_secret` and `ws/curl` MCP tool descriptions (source of truth `internal/mcp/toolsot/*.d.ts` + regenerated `tools_generated.go` and `testdata/tools_golden.json`) to state general policy-valid non-interactive proposal scope and the current Forge-specific Settings interactive boundary explicitly, remove obsolete toggle-era wording, and keep permission-gating vs daemon-version semantics accurate.
  - Reconcile compatibility baseline prose and ancestry-verified ledger rows to `v0.57.1` across `ai-docs/manuals/release-compatibility.md`, `AGENTS.md`, and `README.md`.
  - **Lead correction, 2026-12-28:** (10197) corrected to match existing runtime: non-interactive proposals are general; only current Settings interactive GitHub Device / GitLab PKCE flows are Forge-specific. This supersedes the draft Forge-only request_secret premise; T0 scope and runtime behavior remain unchanged. Evidence: `agents-plugin-tool/internal/wshttpauth/policy.go#L526-L560`, `agents-plugin-tool/internal/wsdashboard/http_auth_proposals.go#L165-L209`.
  - *Rejected:* Option `b` (fixing only tool descriptions and baseline drift while deferring `wsflow-guide`); Option `c` (backlog).

- **(10250)=ok (announced; settled autonomously under active rubber-stamp ON on `ws-curl-oauth2-raw-upload-261228`) — Ticket stem, placement, and `T0` compatibility tier:**
  - Stem `261228-chore-ws-curl-http-auth-guide-and-compat-baseline`, standalone actionable `chore` ticket targeting `v0.57.2`.
  - Compatibility tier **T0** vs `v0.57.1`: pure documentation, guide resource text, and MCP tool description clarifications with zero behavioral, wire-protocol, schema, or store changes. No new Compat Ledger row is introduced (existing rows are updated only after `git merge-base --is-ancestor` verification against `v0.57.0`/`v0.57.1`).

- **(10251)=ok (technical; settled autonomously under active rubber-stamp ON on `ws-curl-oauth2-raw-upload-261228`) — Guide placement in existing `capabilities-and-flows` topic, `toolsot` regeneration, ancestry-verified baseline reconciliation, and single phase:**
  - Place the new `ws/curl` and `ws/http_auth` guidance inside the existing `agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md` topic (alongside `:45 Permissions`, `:180 Whiteboard`, and `:213 Runtime Capability Diagnosis`, updating its `guide_summary` frontmatter `:2` so `{{.GuideIndex}}` surfaces HTTP/auth lookup clearly) rather than adding a 4th topic file — retains the existing topic placement; `internal/mcp/guide_render_test.go:64-68` asserts presence of the three current stems, not an exact topic count. The existing-topic placement avoids unnecessary topic fragmentation.
  - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` via `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest` (`wsflow-mirroring.md:54-78`) and regenerate `internal/mcp/tools_generated.go` via `go generate ./internal/mcp` (`server_schemas.go:8`) plus `internal/mcp/testdata/tools_golden.json` using `WS_REGEN_TOOLS_GOLDEN=1 go test -count=1 ./internal/mcp -run '^TestToolsGoldenParity$'` from `agents-plugin-tool/` (`internal/mcp/tool_golden_test.go#L11-L33`).
  - For `ai-docs/manuals/release-compatibility.md`, run `git merge-base --is-ancestor <commit> v0.57.0` / `v0.57.1` (`release-compatibility.md:182-187`) on every row currently marked `Unreleased as of ...` before removing the Unreleased mark from proved-shipped rows; record each first shipped tag and ancestry check in `### Result`. Keep truly post-`v0.57.1` rows marked `Unreleased as of v0.57.1`, including composite marks; do not archive or renumber rows.
  - Keep all changes in one cohesive `Phase 1`.
  - *Rejected:* Adding a separate 4th `wsflow-guide` topic file; hand-editing `tools_generated.go` without `go generate`.

- **(10252)=a (policy; settled autonomously under active rubber-stamp ON on `ws-curl-oauth2-raw-upload-261228`) — Promote to `ready/` immediately for `v0.57.2` execution via Home Main:**
  - Promote `261228-chore-ws-curl-http-auth-guide-and-compat-baseline` to `ready/` immediately for `v0.57.2`.
  - *Rejected:* Option `b` — parking in `todo/` backlog.


- **(10253) [announced, auto-confirmed from autonomous review finding] — Shipped-row marking:** Follow `ai-docs/manuals/release-compatibility.md#L182-L187`: remove the Unreleased mark from rows proved shipped, record first shipped tag and ancestry evidence in `### Result`, and re-mark still-unshipped rows `Unreleased as of v0.57.1`, including composite marks. Update marking-rule prose; do not archive or renumber rows in this ticket.
- **(10254) [technical, auto-confirmed from autonomous review finding] — README example value:** Use `v0.57.1` for the current stable release and `0.57.1-dev` in both build examples, derived from `agents-plugin-wsflow/.claude-plugin/plugin.json#L3`. Rejected: leaving the dev example value ambiguous between current package and future target release.
- **(10255) [technical, auto-confirmed from autonomous review finding] — Curl version diagnosis:** Add the older-daemon-unavailability versus live-permission-refusal distinction to the `22_curl.d.ts` detail prose, retaining its accurate existing gate description. Rejected: leaving Phase 1 satisfied by an unchanged description despite the stated diagnostic gap. Preserve the existing wire shape and schema-size budget.
- **(10256) [announced, auto-confirmed from autonomous design finding] — Interactive availability caveat:** Phase 1 guide must state that empty `githubOAuthAppClientID` disables built-in github.com Device sign-in, while PATs, owner-configured GitHub Enterprise, and GitLab remain available (`agents-plugin-tool/internal/wsdashboard/http_auth_oauth_flow.go#L27-L34`).
- **(10257) [announced, auto-confirmed from autonomous design finding] — Stored-slot approval boundary:** Phase 1 guide must distinguish top-level leads' stored-slot access, session-granted subagent access, and pending subagent approvals decided by a lead above or the user; the identical approved call is repeated once within 90 seconds (`agents-plugin-tool/internal/mcp/toolsot/22_curl.d.ts#L3-L7`).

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
- **Do NOT alter runtime security code (`curlAccessRefusal`):** `internal/mcp/curl.go:49-78` is live security enforcement (hosted-only, open-session, non-companion, non-web-research, write-authority check) — leave runtime logic untouched in this ticket.
- **No unverified claims in shipped docs:** Do not describe generic interactive OAuth2 or `ws/curl` raw/byte-range upload as already shipped (those live in separate follow-up `todo/` tickets).

## Prior Art

- `agents-plugin-wsflow/rsrc/wsflow-guide/wsflow-guide.md:44-52`, `agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md:1-240`, `agents-plugin-wsflow/rsrc/lead-workflow-manual/wsflow-lookups-and-artifacts.md:8`, `agents-plugin-wsflow/rsrc/manifest.json:97-100`.
- `agents-plugin-tool/internal/wsrsrc/guide_index.go:17-43`, `guide_index_test.go:11`, `internal/mcp/guide_render_test.go:15-73`.
- `agents-plugin-tool/internal/mcp/toolsot/22_curl.d.ts:3-55`, `toolsot/24_http_auth.d.ts`, `server_schemas.go:8`, `tools_generated.go:754,772,1353-1359`, `testdata/tools_golden.json`, `curl.go:49-78`, `http_auth_request.go:17-59,90-163`.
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
- Current curl detail already states live permission checks and stored-slot approval boundaries (agents-plugin-tool/internal/mcp/toolsot/22_curl.d.ts#L3-L7); clarify version diagnosis without treating the current gate as obsolete. Subagent calls needing stored auth may return pending with approval_id; a lead above or the user decides, then the identical request is retried once within 90 seconds. Session-granted slots do not require that approval.
- Existing guide test checks topic membership, not exact cardinality (agents-plugin-tool/internal/mcp/guide_render_test.go#L49-L68). The ready ticket 261228-feat-companion-werkschaft-self-knowledge-and-product-guide independently plans two product topics and shares manifest regeneration; its additions are not a prerequisite for this existing-topic edit.
- Declared related tickets are not present in this checkout: exact-stem tickets.query returned not found on 2026-12-28. Both bodies exist in todo/ on branches impl/develop/ticket-http-auth-generic-oauth2 and impl/develop/ticket-ws-curl-raw-upload respectively, verified using git show <branch>:ai-docs/tickets/todo/<stem>.md. These are soft follow-ups, not hard prerequisites; retain both frontmatter entries.
- Local main and v0.57.1 resolve to 60208b08d968863574000ebf7119045f79cc5710. Per-row introducing-commit ancestry remains implementation verification; historical archived-v0.56.2 statements at ai-docs/manuals/release-compatibility.md#L197-L198 describe the archive cutoff rather than the current baseline.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names the existing guide topic, resource manifest, toolsot source and generated artifacts, release-compatibility.md, AGENTS.md, and README.md. |
| scope.surface | public-interface | Shipped guide prose and MCP tool descriptions; toolsot/22_curl.d.ts#L3-L7 and toolsot/24_http_auth.d.ts#L4-L8 under agents-plugin-tool/internal/mcp. |
| scope.new_public_symbol | no | Decisions (10250) limits the delta to text; existing curl and http_auth.request_secret declarations remain. |
| scope.new_type_contract | no | Decisions (10250) excludes wire-protocol, schema, and store changes. |
| scope.test_surface | existing | Existing guide_render_test.go, playbook_guide_test.go, tool_golden_test.go, tool_catalog_test.go, tool_schema_size_test.go, curl_test.go, http_auth_request_test.go, and wsrsrc/guide_index_test.go. |
| complexity.reuse_points | confirmed | Existing guide_summary index in agents-plugin-tool/internal/wsrsrc/guide_index.go#L17-L43; codegen in internal/mcp/server_schemas.go#L8; tools golden regeneration in internal/mcp/tool_golden_test.go#L11-L33. |
| complexity.side_effect_risk | low | Decisions (10250) and Constraints exclude runtime security, transport, credential storage, and wire-shape changes; edits are documentation and regenerated descriptions. |
| risk.correctness | moderate | General proposals versus forge-specific interactive sign-in must match wshttpauth/policy.go#L526-L560; ledger shipment claims require per-row ancestry verification. |
| risk.fit | low | Decisions (10251) uses the existing capabilities-and-flows topic; guide_render_test.go#L49-L68 verifies current topic membership without fixing cardinality. |
| risk.test | moderate | tool_golden_test.go#L21 requires explicit regeneration separate from go generate; tool_schema_size_test.go#L21 caps listed schemas at 1450 bytes. |
| risk.security_or_contract | moderate | Shipped text describes live authority and stored-credential approval boundaries; internal/mcp/curl.go#L48-L79 and toolsot/22_curl.d.ts#L3-L7 constrain the claims. |

## Phases

### Phase 1: Update `wsflow-guide`, Regenerate MCP Tool Descriptions, and Reconcile `v0.57.1` Baseline Drift

**Goals:**
1. **Augment `agents-plugin-wsflow/rsrc/wsflow-guide-capabilities-and-flows.md`:**
   - Add a concise, downstream-first section covering:
     - `ws/curl` (available to writable hosted sessions outside companion/web-research modes; sync/async `curl.result`/`curl.list`/`curl.stop`; current attachment modes `multipart`/`data_url`/`base64` with 100 MiB raw / 140 MiB encoded caps; workspace/read-grant checks and stored-slot approval boundaries: top-level leads use authorized stored slots directly, session-granted subagents need no approval, and other subagent requests needing stored auth return pending with approval_id for a lead above or the user to decide; repeat the identical approved call once within 90 seconds; distinguishing permission refusal from older-daemon unavailability).
     - `ws/http_auth` (`ws/http_auth.request_secret` top-level-lead-only general policy-valid non-interactive proposals vs current Forge-specific Dashboard Settings interactive GitHub Device / GitLab PKCE sign-in, and slot delegation/grant boundaries). State that built-in github.com Device sign-in is disabled while `githubOAuthAppClientID` is empty; PATs, owner-configured GitHub Enterprise, and GitLab remain available (`internal/wsdashboard/http_auth_oauth_flow.go#L27-L34`).
   - Update `guide_summary` frontmatter (`:2`) so `{{.GuideIndex}}` clearly directs callers asking about HTTP requests, `ws/curl`, or `http_auth` to `wsflow-guide-capabilities-and-flows`.
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`).
2. **Clarify `ws/http_auth.request_secret` and `ws/curl` tool descriptions (`toolsot`):**
   - Edit `agents-plugin-tool/internal/mcp/toolsot/24_http_auth.d.ts`: explicitly state that `request_secret` supports general policy-valid non-interactive proposals while current Settings interactive sign-in uses GitHub Device / GitLab PKCE flows, remove obsolete `"Curl access is not required."` wording, and keep the Settings interactive-sign-in boundary clear.
   - Edit `agents-plugin-tool/internal/mcp/toolsot/22_curl.d.ts`: retain the accurate live session permission gating prose (writable hosted sessions) and add the distinction between a live permission refusal and older-daemon tool unavailability to the detail description, without implying obsolete toggle controls.
   - Sweep shipped `toolsot` descriptions for any other stale `"Curl access"` toggle-era wording and clean if found.
   - Run `go generate ./internal/mcp` to update `tools_generated.go` and regenerate/check `internal/mcp/testdata/tools_golden.json` with `WS_REGEN_TOOLS_GOLDEN=1 go test -count=1 ./internal/mcp -run '^TestToolsGoldenParity$'` from `agents-plugin-tool/` (plus any affected catalog/description tests). Golden bytes may remain unchanged when only non-wire detail prose changes.
3. **Reconcile `v0.57.1` compatibility baseline drift:**
   - Update `ai-docs/manuals/release-compatibility.md:157-159,185,191` to `v0.57.1`.
   - Verify git ancestry (`git merge-base --is-ancestor <commit> v0.57.0` and `v0.57.1`) for every ledger row currently marked `Unreleased as of v0.56.2` or `v0.57.0`, removing the Unreleased mark from proved-shipped rows per `release-compatibility.md#L182-L187` and recording their exact first shipped tag (`v0.57.0` or `v0.57.1`) plus ancestry evidence in `### Result`. Keep truly post-`v0.57.1` rows marked `Unreleased as of v0.57.1`, normalizing composite marks such as Row 143. Do not introduce a shipped-tag label, archive rows, or renumber them.
   - Update stale baseline mentions in `AGENTS.md:75` (`v0.57.0` -> `v0.57.1`) and `README.md:102,160,168` (`v0.56.2` -> `v0.57.1` at line 102; `0.57.0-dev` -> `0.57.1-dev` in both build examples at lines 160 and 168).

**Verification:**
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` (or `--regen-manifest` with clean diff) and `python3 -m unittest discover agents-plugin-wsflow/tests` pass.
- Targeted Go tests pass: `go test -count=1 ./internal/wsrsrc` and `go test -count=1 ./internal/mcp -run '^Test(GuideRender|GuideTuning|GuideSurfaces|ShippedGuide|ToolsGolden|ToolCatalog|ListedToolSchemas|AllToolSchemas|CurlStructuredInput|HTTPAuthRequest)'`.
- Fresh-reader & shipped-surface-boundary audit confirms zero `devenv`-only strings, zero ticket stems, and zero unshipped-feature claims in `agents-plugin-wsflow/rsrc/` and `internal/mcp/toolsot/`.
- Every updated `release-compatibility.md` row has its `v0.57.0`/`v0.57.1` ancestry check confirmed and recorded in `### Result`.
