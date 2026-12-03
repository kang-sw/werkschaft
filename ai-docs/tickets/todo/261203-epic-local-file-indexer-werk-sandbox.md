---
title: "로컬·NAS 자동 시맨틱 파일 인덱서 및 Werk 샌드박스 검색 에픽"
related:
  261203-research-local-file-indexer-werk-sandbox: verified findings and original owner decisions
  261127-feat-ws-plugin-marketplace-python-ipc: optional extraction plugin host and lifecycle contract
  261201-feat-ws-ext-chat-mcp-integration: lead-menu toggle and T0 record retention pattern
sage-review-design: required
---

# Local File Indexer and Werk Sandbox Search Epic

## Scope

Deliver a per-PC local/NAS file index with three search layers, a dedicated
read-only Werk search profile and optional lead access, and minimal dashboard
management and search. This is a living board, never an execution target.
Children own implementation phases, detailed schemas and verification fixtures.

Authority: the research Outcome Ledger supplies verified findings and confirmed
axes (52)=a–(55)=a and (58)=a. Owner decisions (65)=a–(68)=a and (69)=ok,
(70)=ok settle the previously exploratory engine, ownership and acceptance
boundaries below. Unselected research sketches and numerical estimates are not
performance promises.

## Non-Scope

HWP, CAD and OCR belong to v2 parser plugins. Dense-vector infrastructure,
runtime LLM schema mutations, multi-hop expansion, shared read-write SQLite on
SMB/NAS, and cloud inference enabled by default are excluded.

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
   Markdown/plain text). Establish the Go internal Read-Only Query Service
   interface `Search`, `GetCard`, `RelatedTerms`, `Peek` with
   `root_id`/ACL context hook.
2. **Planned P2 — 4 KiB Keyword Cards & Nightly/Idle Checkpoint Scheduler.**
   Build structured compressed keyword cards capped at 4 KiB through local or
   internal OpenAI-compatible LLM endpoints only by default. Block external
   cloud endpoints by default. Provide checkpoint-resumable nightly/idle work,
   manual on-demand triggers, crash/restart resume and V3 syscall-minimized
   batching. Depends on P1.
3. **Planned P3 — Deterministic Semantic Map, 1-Hop Thesaurus & Werk/idx.*
   Sandbox.** Layer 2 deterministic PMI/locality semantic map and Layer 3
   dynamic one-hop thesaurus over local SQLite. Deliver the dedicated
   read-only Werk profile, exact four-tool allowlist and root-jailed,
   byte-capped `idx.peek`. Add optional per-lead session access in the lead
   menu, with conversation-history/external-chat toggle parity, for direct
   queries or delegation to the sandboxed search worker. Depends on P1–P2.
4. **Planned P4 — Minimal Dashboard UI & Benchmark/V3 Acceptance Gate.**
   Root registration, schedule/manual trigger controls, live crawl/index
   progress and search preview using the dashboard style and TypeScript
   manuals. Gate on a synthetic Korean+English mixed corpus covering compound
   Korean words, exact code/part identifiers and paraphrased queries with
   Top-10 recall, plus Windows V3 syscall and NAS SMB latency telemetry.
   Depends on P1–P3.

## Cross-Child Decisions

- **(52)=a, (65)=a — Ownership and isolation.** Go daemon owns crawling,
  scheduling, checkpoints, dedicated SQLite/FTS5 storage, deterministic
  semantic map/thesaurus and MCP search service. Optional Python
  `ws-ext/v1` plugins perform pure document text extraction and optional
  preprocessing only; `indexer.extract` is a new additive capability,
  not permission to crawl or open the index DB. Retain the existing optional
  install, consent and plugin lifecycle boundary.
- **(53)=a — Formats.** v1 supports text, code, config, Markdown/plain text,
  CSV, PDF, DOCX, XLSX and PPTX; v2 plugins handle deferred formats.
- **(54)=a — Inference and execution.** Local/internal OpenAI-compatible
  endpoints only by default, cloud blocked by default. Nightly/idle runs and
  manual execution share resumable checkpoints, including crash/restart.
- **(55)=a, (68)=a — Query boundary.** Fix only the internal Go Read-Only Query
  Service interface in v1: `Search`, `GetCard`, `RelatedTerms`, `Peek`,
  carrying `root_id` and an ACL context hook. Keep it separate from storage
  and the main dashboard listener so the deferred v2 listener requires no
  reopening of v1 storage ownership. Detailed DTOs belong to P1.
- **(66)=a — Complete v1.** All three search layers, sandbox access and minimal
  management/search UI are v1 closure requirements.
- **(67)=a — Agent access.** A dedicated read-only `werk` search profile
  admits ONLY `idx.search`, `idx.get_card`, `idx.related`, `idx.peek`
  through `WS_MCP_ALLOWED_TOOLS`. Block shell, writes, web and arbitrary
  `fs.*`, including indirect/by-name dispatch. `idx.peek` canonicalizes
  paths and checks registered-root containment, rejecting symlink/junction
  and `..` escapes outside roots, with a byte cap. The internal root/ACL
  hook applies across query operations.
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

### Rejected Alternatives

- Core-Go document parser bundling loses optional plugin isolation (52).
  Python-owned crawl/SQLite indexing and a separate standalone Go IPC binary
  lose the settled daemon ownership boundary (65).
- Text/code-only v1 and including HWP/CAD/OCR in v1 contradict the agreed
  format boundary (53).
- External cloud endpoints enabled by default contradict the local/internal
  inference boundary (54).
- SQLite on SMB/NAS and binding the main dashboard to all interfaces violate
  storage and loopback isolation (55). Reusing the extension cache exposes
  interactive chat to bulk-index maintenance locks (69).
- Slim Layer-1-only v1 and headless UI-less v1 omit agreed deliverables (66).
- Direct lead exposure without a dedicated Werk profile and worker-only
  access without an optional lead toggle each omit half the access design (67).
- Fixing v2 listener operations now exceeds the v1 internal-interface boundary
  (68). Runtime LLM SQL mutations and multi-hop thesaurus expansion are
  rejected in favor of controlled facets and bounded associations (70 and
  the research's rejected alternatives).

## Evidence and Compatibility

Coordinates describe this checkout; locate symbols when authoring children.

- `agents-plugin-tool/internal/wsagent/werk.go:19,22,59,65,80,88-93` defines
  the builtin Werk harness/profiles and lifecycle support; line 93 sets
  `NoNativeTools: true`. Its generic worker additionally admits file/web
  tools, so the new search profile must narrow admission explicitly.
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
  escape, byte caps, root/ACL context and live session revocation.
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
- **Deferred:** v2 parser formats and separately reviewed external listener
  operations remain outside closure; internal interface separation must survive.
