---
title: "로컬·NAS 자동 시맨틱 파일 인덱서 및 Werk 샌드박스 검색 에픽"
related:
  261203-research-local-file-indexer-werk-sandbox: verified findings and original owner decisions
  261127-feat-ws-plugin-marketplace-python-ipc: optional extraction plugin host and lifecycle contract
  261201-feat-ws-ext-chat-mcp-integration: lead-menu toggle and T0 record retention pattern
sage-review-design: completed
sage-review-design-reviewed: 3987f66b297df4f0
---

# Local File Indexer and Werk Sandbox Search Epic

## Scope

Deliver a per-PC local/NAS file index with three search layers, a dedicated
read-only Werk search profile and optional lead access, and minimal dashboard
management and search. This is a living board, never an execution target.
Children own implementation phases, detailed schemas and verification fixtures.

Authority: the research Outcome Ledger supplies verified findings and confirmed
axes (52)=a–(55)=a and (58)=a. Owner decisions (65)=a–(68)=a, (69)=ok, (70)=ok,
and (76)=a–(78)=a (plus confirmed technical refinements (79)–(82)) settle the
previously exploratory engine, ownership, egress, delegation, thesaurus, and
acceptance boundaries below. Unselected research sketches and numerical
estimates are not performance promises.

## Prior Decisions

- 20160b22 (2026-12-03, commit): "Capture the settled boundaries, evidence, exploratory architecture, and open research questions for a local/NAS semantic file indexer." — bearing: constrains
- 018b66fd (2026-12-01, commit): "Created internal/wsext as a standalone package below wsdashboard and mcp so both dashboard routes (Phase 3) and future MCP consumers can share ws-ext/v1 without import cycles." — bearing: constrains
- 184452a1 (2026-11-13, commit): "Persist optional recovery fields and preserve unknown top-level agent JSON members with schema_version 1 (owner T0 exception)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Planned children span agents-plugin-tool/internal/wsagent/werk.go, internal/mcp/, internal/wsext/ and frontend/; this epic itself is a board |
| scope.surface | public-interface | Four new idx.* MCP tools, additive indexer.extract capability and dashboard controls |
| scope.new_public_symbol | yes | idx.search, idx.get_card, idx.related, idx.peek and indexer.extract are planned |
| scope.new_type_contract | yes | Planned Search, GetCard, RelatedTerms, Peek service interface with root_id/ACL context; DTOs delegated to P1 |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/server_fs_test.go and internal/wsagent/record_test.go provide existing seams; child-specific fixtures remain to be authored |
| complexity.reuse_points | confirmed | Read WerkBackend.registration, toolAllowed, fsResolvePath, InitializeResult validation, CacheStore FTS5 and Record JSON retention |
| complexity.side_effect_risk | high | Background local/NAS crawling, LLM requests, parser subprocesses and bulk SQLite maintenance share a daemon with interactive sessions |
| risk.correctness | high | Incremental invalidation, crash recovery and three-layer recall must agree across crawler, cards and associations |
| risk.fit | high | Four planned children must preserve daemon storage ownership, optional plugin lifecycle and UI/session permission contracts |
| risk.test | high | Acceptance requires Korean/English corpus recall, Windows V3 and NAS telemetry, crash recovery and downgrade fixtures |
| risk.security_or_contract | high | Root containment, symlink/junction escapes, live revocation, allowlist bypass and inference endpoint restrictions are explicit boundaries |

## Non-Scope

HWP, CAD and OCR belong to v2 parser plugins. Dense-vector infrastructure,
runtime LLM schema mutations, multi-hop expansion, shared read-write SQLite on
SMB/NAS, cloud inference enabled by default (including on the default Werk
search profile), and v1 LLM-curated Layer 3 thesaurus passes or pin/block UI
are excluded.

A v2 external read-only HTTP listener gets a separate ticket after v1 completes.
Authentication/token versus mTLS, per-root ACL policy, TLS/reverse-proxy boundary
and rate limits remain that ticket's operational design. The possible opt-in
listener uses a separate port on `0.0.0.0`, SQLite `mode=ro`, token and root ACL
middleware; v1 authorizes no such listener. The main dashboard stays strictly
`127.0.0.1`.

## Child Tickets

Create four actionable children with this epic as `parent:`, in order. These
are planned slices, not existing ticket stems. Each later child consumes the
earlier contracts; express hard landing prerequisites in its `blocked-by:`.

1. **Planned P1 — Core Store, Crawler & Extraction Plugin Contract.** Dedicated
   local `<app-data>/indexer/index.db`, WAL, `busy_timeout`,
   external-content FTS5 and trigram indexing; incremental local/NAS crawling
   with mtime/size/hash skip and batched transactions. Add the additive
   `ws-ext/v1` pure extraction capability `indexer.extract` and reference
   Python parser plugin for PDF/DOCX/XLSX/PPTX/CSV/text/code/config (including
   Markdown/plain text), defining chunked or streamed extraction results within
   `ws-ext/v1`'s 4 MiB NDJSON frame limit and daemon-mediated single-file
   handoff (no plugin-side directory crawling or DB access). Establish the Go
   internal Read-Only Query Service interface `Search`, `GetCard`,
   `RelatedTerms`, `Peek` with `root_id`/ACL context hook.
2. **Planned P2 — 4 KiB Keyword Cards & Nightly/Idle Checkpoint Scheduler.**
   Build structured compressed keyword cards capped at 4 KiB through local or
   internal OpenAI-compatible LLM endpoints only by default. Block external
   cloud endpoints by default using a concrete resolved-IP/allowlist
   local-versus-internal classification rule (with DNS-rebinding defense).
   Provide checkpoint-resumable nightly/idle work, manual on-demand triggers,
   crash/restart resume and V3 syscall-minimized batching. Depends on P1.
3. **Planned P3 — Deterministic Semantic Map, 1-Hop Thesaurus & Werk/idx.*
   Sandbox.** Layer 2 deterministic PMI/locality semantic map and Layer 3
   purely deterministic dynamic one-hop thesaurus in Go built from P2's
   validated keyword cards and L2 co-occurrence with evidence file IDs and
   pruning over local SQLite (no separate LLM thesaurus pass). Deliver the
   dedicated read-only Werk profile with local/internal-only endpoints enforced
   by default (refuse cloud-provider spawn unless explicitly opted in), strict
   four-tool `idx.*` data/search allowlist (explicitly settling Werk lifecycle
   mechanics: `ws/compact` versus empty-summary rotation fallback and gating or
   omitting Werk's native `load_skill`) and root-jailed, byte-capped
   `idx.peek`. Add optional per-lead session access in the lead menu, with
   conversation-history/external-chat toggle parity, as the single authority
   boundary gating BOTH direct `idx.*` queries AND spawning/delegating to the
   sandboxed search worker (including explicitly toggled companion leads;
   non-lead workers cannot acquire or spawn access; live revocation immediately
   cuts off both the lead and any active search worker spawned under it;
   enabling the toggle counts as explicit owner consent for search results to
   enter that lead's model). P3 names the trusted, owner-only cloud opt-in
   surface (never a caller argument or environment variable) and the dedicated
   spawn seam enforcing both the toggle check and local-endpoint classification
   (reusing `wsconfig.WerkEndpoint`), and tests that the search worker's
   allowlist excludes `agent.spawn` so lifecycle-tool choices cannot quietly
   reintroduce sub-delegation. Sequence after
   `261201-feat-ws-ext-chat-mcp-integration` Phase 1 or generalize the shared
   session-toggle snapshot machinery across `record.go`,
   `runner_lead_start.go`, `mcp_session.go`, `process_env.go`, and
   `dashboard-lead-menu.js` instead of duplicating a third copy. Depends on
   P1–P2.
4. **Planned P4 — Minimal Dashboard UI & Benchmark/V3 Acceptance Gate.**
   Root registration, schedule/manual trigger controls, live crawl/index
   progress and search preview using the dashboard style and TypeScript
   manuals (no thesaurus pin/block UI in v1). Gate on a synthetic
   Korean+English mixed corpus covering compound Korean words, exact code/part
   identifiers and paraphrased queries with Top-10 recall, plus Windows V3
   syscall and NAS SMB latency telemetry. Depends on P1–P3.

## Cross-Child Decisions

- **(52)=a, (65)=a — Ownership and isolation.** Go daemon owns crawling,
  scheduling, checkpoints, dedicated SQLite/FTS5 storage, deterministic
  semantic map/thesaurus and MCP search service. Optional Python
  `ws-ext/v1` plugins perform pure document text extraction and optional
  preprocessing only; `indexer.extract` is a new additive capability,
  not permission to crawl or open the index DB. P1 defines chunked or streamed
  extraction framing within `ws-ext/v1`'s 4 MiB NDJSON frame limit and
  daemon-mediated single-file handoff. Retain the existing optional install,
  consent and plugin lifecycle boundary.
- **(53)=a — Formats.** v1 supports text, code, config, Markdown/plain text,
  CSV, PDF, DOCX, XLSX and PPTX; v2 plugins handle deferred formats.
- **(54)=a — Inference and execution.** Local/internal OpenAI-compatible
  endpoints only by default, cloud blocked by default; P2 defines the concrete
  resolved-IP/allowlist classification (with DNS-rebinding defense) so the
  default cloud block is enforceable. Nightly/idle runs and manual execution
  share resumable checkpoints, including crash/restart.
- **(55)=a, (68)=a — Query boundary.** Fix only the internal Go Read-Only Query
  Service interface in v1: `Search`, `GetCard`, `RelatedTerms`, `Peek`,
  carrying `root_id` and an ACL context hook. Keep it separate from storage
  and the main dashboard listener so the deferred v2 listener requires no
  reopening of v1 storage ownership. Detailed DTOs belong to P1.
- **(66)=a — Complete v1.** All three search layers, sandbox access and minimal
  management/search UI are v1 closure requirements.
- **(67)=a — Agent access.** A dedicated read-only `werk` search profile
  admits ONLY `idx.search`, `idx.get_card`, `idx.related`, `idx.peek` as
  data/search MCP tools through `WS_MCP_ALLOWED_TOOLS`. Block shell, writes,
  web and arbitrary `fs.*`, including indirect/by-name dispatch. P3 explicitly
  settles Werk lifecycle mechanics (`ws/compact` versus empty-summary rotation
  fallback and gating or omitting Werk's native `load_skill`) without widening
  data/filesystem/network access. `idx.peek` canonicalizes paths and checks
  registered-root containment, rejecting symlink/junction and `..` escapes
  outside roots, with a byte cap. The internal root/ACL hook applies across
  query operations.
  Optional per-lead session access follows `conv_history_access` and the
  sibling `ext_chat_access` design: owner-controlled desired setting,
  start-time discovery snapshot, restart indication and live revocation.
  Trusted session binding supplies authority; caller arguments/environment
  and a stale discovery snapshot cannot grant it.
- **(69)=ok — Storage isolation.** Index data is Type 4 queried structured
  history in the dedicated local DB; checkpoints are Type 2 mutable state.
  Hold store handles, batch changed writes and avoid unchanged commits.
  Never place the DB on SMB/NAS or reuse `ext-cache.sqlite`: million-file
  indexing, VACUUM and FTS5 rebuild locks must not degrade interactive
  chat/dashboard latency. Source roots may be local or NAS.
- **(70)=ok — Minimal controlled facets.** Preserve this shared vocabulary;
  hints remain open strings, never LLM-created SQL schema:
  - `doc_type: code|doc|sheet|slide|config|note|other`
  - `language: ko|en|mixed|other`
  - `status: active|archived|draft|unknown`
  - `domain`, `project_hint`, `time_hint`: open-string hints.
- **(58)=a — Evidence lineage.** Keep the research as the evidence record;
  this epic captures settled authority and children carry executable detail.
- **(76)=a — Search-time data egress boundary.** Extend the default
  local/internal-only endpoint rule (using P2's resolved-IP/allowlist
  classification and reusing `wsconfig.WerkEndpoint` for local Werk endpoints)
  to the dedicated Werk search profile: refuse spawning the search profile on a
  cloud provider unless explicitly opted in through a trusted, owner-only
  surface named in P3 (never a caller argument or environment variable).
  Enabling a lead's per-session index toggle serves as explicit owner consent
  to send retrieved cards and `idx.peek` excerpts to that lead's model.
- **(77)=a — Single delegation authority and live revocation scope.** Only a
  lead (including companion leads if explicitly toggled by the owner) with the
  per-lead index toggle enabled may call `idx.*` directly or spawn/delegate to
  the Werk search profile; non-lead workers cannot acquire or spawn index
  access. P3 defines the dedicated search-profile spawn seam where both this
  toggle check and the (76) endpoint classification run, and asserts in tests
  that the search worker's allowlist excludes `agent.spawn` (preventing
  sub-delegation even across lifecycle-tool adjustments). Revoking the lead's
  toggle immediately revokes live authorization for both the lead and any
  active search worker spawned under that lead.
- **(78)=a — Purely deterministic Layer 3 thesaurus in v1.** Build Layer 3's
  dynamic one-hop thesaurus deterministically in Go from P2's validated keyword
  cards and L2 PMI/locality co-occurrence with evidence file IDs and pruning.
  No separate LLM thesaurus pass and no P4 pin/block UI in v1; any future LLM
  thesaurus curation must inherit P2's local/internal endpoint and checkpoint
  policy.

### Rejected Alternatives

- Core-Go document parser bundling loses optional plugin isolation (52).
  Python-owned crawl/SQLite indexing and a separate standalone Go IPC binary
  lose the settled daemon ownership boundary (65).
- Text/code-only v1 and including HWP/CAD/OCR in v1 contradict the agreed
  format boundary (53).
- External cloud endpoints enabled by default contradict the local/internal
  inference boundary (54). Unrestricted cloud egress from the default Werk
  search profile and blocking toggled cloud leads by default are rejected in
  favor of default local/internal-only Werk search plus explicit per-lead
  toggle consent (76).
- SQLite on SMB/NAS and binding the main dashboard to all interfaces violate
  storage and loopback isolation (55). Reusing the extension cache exposes
  interactive chat to bulk-index maintenance locks (69).
- Slim Layer-1-only v1 and headless UI-less v1 omit agreed deliverables (66).
- Direct lead exposure without a dedicated Werk profile and worker-only
  access without an optional lead toggle each omit half the access design (67).
  Allowing untoggled leads or non-lead workers to spawn the Werk search profile
  and leaving active search workers authorized after lead-toggle revocation are
  rejected in favor of one revocable authority boundary; a three-state toggle
  is not adopted for v1 (77).
- Fixing v2 listener operations now exceeds the v1 internal-interface boundary
  (68). Runtime LLM SQL mutations and multi-hop thesaurus expansion are
  rejected in favor of controlled facets and bounded associations (70 and
  the research's rejected alternatives). A periodic LLM-curated Layer 3
  thesaurus pass and P4 pin/block UI are rejected for v1 in favor of purely
  deterministic Go derivation from P2 cards and L2 co-occurrence (78).

## Evidence and Compatibility

Coordinates describe this checkout; locate symbols when authoring children.

- `agents-plugin-tool/internal/wsagent/werk.go:19,22,59,65,80,85,88-93` defines
  the builtin Werk harness/profiles and lifecycle support; line 85 sets
  `WorkerCompactionWSOnly: true` and line 93 sets `NoNativeTools: true`. Its
  generic worker additionally admits file/web tools, `builtin.go:263-269`
  (`searchAnswerBuiltinProfile`) admits `compact`, and `werk_catalog.go:16-19`
  documents Werk's native `load_skill` and `ws/compact` worker compaction, so
  the new search profile must narrow admission explicitly and settle lifecycle
  handling.
- `agents-plugin-tool/internal/mcp/server_fs.go:80,95-96,112-118,130-137`
  applies a special Rig Studio jail but the general resolver preserves
  absolute paths. General `fs.*` is not the indexer's root jail.
- `agents-plugin-tool/internal/mcp/server_inventory.go:508-521`
  enforces tool admission, `process_env.go:587-590` parses the allowlist and
  `server.go:244` names `WS_MCP_ALLOWED_TOOLS` (all under `internal/mcp/`).
- `agents-plugin-tool/internal/wsext/protocol.go:13,59,79,176,181-192`
  retains `ws-ext/v1`, reserved stage-2 methods and a string capability list;
  initialization validation does not reject unknown capability strings.
- `agents-plugin-tool/internal/wsext/cache.go:52-54,123-124,236-250`
  supplies domain-owned record registration and a daemon-held extension
  DB with external-content FTS5 (`unicode61`, not trigram). This is a
  pattern reference, not the index storage home.
  `agents-plugin-tool/go.mod:14` already provides `modernc.org/sqlite`.

**Compatibility verdict: T0 additive against the current landed baseline,
conditional on these child contracts; no protocol/schema/minor refusal is
authorized.** This grades planned surfaces, not an uninspected historical binary.

| Surface | Directional reader/writer and reopen behavior |
|---|---|
| `indexer.extract` capability | New plugins advertise an additional string in the existing initialization list. Baseline validation above accepts it without changing existing capabilities or reserved methods. Baseline hosts do not orchestrate extraction. New hosts gate extraction on advertised support; old plugins continue existing work. No shared data is rewritten; re-upgrade rediscovers the capability. |
| Dedicated DB | New daemon alone creates/reads/writes `<app-data>/indexer/index.db`. Baseline extension storage opens its own `ext-cache.sqlite` (`cache.go:123-124`); index data never enters that cache. Downgrade has no indexer reader/writer and must leave the new path untouched, so re-upgrade opens retained bytes. P1 must verify this isolation and old-data reopening; no migration of an existing shared store is approved. |
| Additive `idx.*` MCP tools | Existing calls/arguments and hello stay unchanged. Old clients keep their calls; new clients discover support before calling old daemons, whose unknown-tool refusal is not a fallback. No removed API or required launcher environment addition. Admission remains allowlist-gated at the cited inventory seam. |
| Optional session toggle | New desired and effective-snapshot fields are optional top-level Record members, absent means no access, without schema bump. `internal/wsagent/record.go:305-338,343-358` (under `agents-plugin-tool/`) retains unknown raw top-level JSON and merges it on write. `runner_meta.go:31-49,88-126` binds retained records and diff-patches marshaled JSON. Baseline unrelated edits preserve new members; re-upgrade recovers the exact desired value. Require downgrade round-trip fixtures, as in `261201-feat-ws-ext-chat-mcp-integration`; no lossy nested storage or reduced-struct rewrite. |

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

Carry these applicable AGENTS.md Implementation Conventions rows into children
whose actual edit paths match them. Manual names below are under
`ai-docs/manuals/`; no source changes are made by this board ticket.

| paths | manual |
|---|---|
| `agents-plugin-wsflow/`, `agents-plugin-tool/` | `ai-docs/manuals/shipped-surface-boundary.md` |
| `agents-plugin-tool/internal/mcp/` | `ai-docs/manuals/ws-mcp.md` |
| `agents-plugin-tool/internal/` | `ai-docs/manuals/release-compatibility.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/performance.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/testing.md` |
| `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*` | `ai-docs/manuals/config-settings-ui.md` |
| `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/dashboard-style.md` |
| `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go` | `ai-docs/manuals/frontend-typescript.md` |

New independent frontend modules use strict TypeScript and the generated asset
pipeline; settings additions keep registry/catalog/manifests/translations in
sync. Agent-facing shipped text stays downstream-neutral. Test ordering uses
fixture events; real elapsed-time measurements use the manual's timing lane.

## Completion Criteria

- **Done:** All four children land with verified incremental local/NAS ingestion,
  optional parser installation, restart-resumable cards/scheduler, three search
  layers, minimal dashboard controls/search and both access modes. Security
  verification covers allowlist bypass attempts, traversal/symlink/junction
  escape, byte caps, root/ACL context, default cloud-provider refusal on the
  Werk search profile, untoggled/non-lead spawn refusal, and live session
  revocation propagating to active delegated search workers.
- **Acceptance evidence:** Record a reproducible synthetic Korean+English mixed
  corpus and labeled query set, Top-10 recall separately for compound Korean,
  exact code/part identifiers and paraphrases. P4 fixes numeric acceptance
  thresholds in its actionable contract before execution; research latency and
  size estimates are not thresholds. Require per-batch syscall counts and NAS
  SMB latency, with Windows V3 before/after telemetry and interactive
  chat/dashboard latency during indexing/maintenance. Clean-machine or Linux
  timings alone cannot satisfy the gate. Include checkpoint crash/restart and
  T0 downgrade/round-trip evidence in child results.
- **Dropped:** Owner explicitly abandons this outcome; individual child landing
  or a Layer-1 prototype alone does not close the epic.
- **Deferred:** v2 parser formats, LLM-curated Layer 3 thesaurus passes with
  pin/block UI, and separately reviewed external listener operations remain
  outside closure; internal interface separation must survive.
