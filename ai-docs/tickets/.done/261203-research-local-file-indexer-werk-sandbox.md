---
title: "로컬·NAS 자동 시맨틱 파일 인덱서 (Werk 샌드박스)"
related:
  261127-feat-ws-plugin-marketplace-python-ipc: provides ws-extension-marketplace/v1, the ws-ext/v1 extension host, and Go SQLite WAL+FTS5 cache patterns
  261113-refactor-ws-dashboard-drop-lan-serving: establishes the 127.0.0.1 loopback-only boundary for the main Werkschaft dashboard port
completed: 2026-12-12
---

# Local & NAS Automatic Semantic File Indexer (Werk Sandbox)

## Background

This idea investigates a local and NAS-aware semantic file indexer that can
support read-only search from a Werk sandbox. The research captures the
currently settled boundaries and evidence, while keeping the indexing pipeline,
search engine, and protocol details below explicitly exploratory. It is an
`idea/` research ticket, not an implementation contract.

The intended problem is to make large collections of project files searchable
by exact identifiers, structure, controlled facets, and carefully bounded
semantic associations without exposing arbitrary filesystem access or external
cloud inference to a sandboxed agent. The design must account for incremental
crawls, checkpoint recovery, local and NAS storage behavior, Windows antivirus
overhead, and the security boundary of the existing Werkschaft dashboard.

## Evidence and Scope

The following observations and choices are recorded in the Outcome Ledger. The
design sketches later in this ticket are deliberately non-authoritative and
must be re-evaluated against implementation evidence before any follow-up
ticket treats them as scope or contract.

## Exploratory Design Sketches (Non-authoritative)

The following is an exploratory two-stage hybrid indexing pipeline, not a
confirmed implementation plan. Stage 1 would perform a deterministic fast
scan with no LLM: path and filename tokens, extension, size, modification time,
and structural extractors would populate SQLite FTS5 immediately. Candidate
extractors include spreadsheet sheet names, top headers, and summary rows, plus
titles, tables of contents, headings, and regex-detected identifiers or drawing
numbers from PDF, DOCX, and PPTX files. Size and modification time could drive
incremental work, and checkpoints could allow recovery across nightly runs.

Stage 2 would be a nightly or idle lightweight LLM pass over priority-queued
batches, for example 10–20 snippets per call. It could synthesize compressed
semantic cards with a maximum size of 4 KiB containing entities, keywords,
controlled facets, and fixed document status or intent slots such as approved,
rejected, draft, final, cancelled, and revision-requested. Only outputs that
pass strict JSON Schema and size validation would be stored. This is an
exploratory defense against prompt injection and schema drift, not a settled
card schema.

Another exploratory sketch is a three-layer search and association engine over
SQLite WAL and FTS5:

1. L1 would use deterministic structural extraction to produce a validated
   card capped at 4 KiB, add atomic spacing for Korean compound-word recall,
   and index filenames and identifiers with trigram FTS5.
2. L2 would derive deterministic co-occurrence (PMI) and folder or project-tree
   locality maps without LLM cost, making the result rebuildable and free of
   generated semantic claims.
3. L3 would periodically curate a dynamic thesaurus with an LLM, separating
   high-weight strict synonyms from auxiliary related terms. Each entry could
   retain evidence file IDs and confidence, cap expansion at one hop, prune
   entries whose evidence disappears, and support user pin or block controls.

The scale estimate for this sketch is approximately one million valid
documents, excluding build artifacts, caches, and binaries, with 1–2 KiB
average cards and a 4 KiB cap. That implies roughly 1–2 GB of raw cards and
approximately 2.5–5 GB for a single SQLite database using external-content
FTS5 (`content='files'`). The sketch targets 10–80 ms BM25 top-K queries and
prioritizes exact project codes, drawing numbers, vendor names, and bilingual
acronyms such as BOM, ECO, and RFQ over dense vector embeddings. These figures
are estimates requiring corpus and benchmark validation.

The candidate query surface is also exploratory: root-jailed read-only tools
such as `idx.search`, `idx.peek`, and `idx.related` could be exposed to a
dedicated Werk profile. A future query service could use `Search`, `GetCard`,
and `RelatedTerms` DTOs and a service interface separated from storage and from
the dashboard listener. These names and shapes are sketches only.

## Exploratory Pipeline Diagram (Non-authoritative)

```mermaid
flowchart LR
    A[Raw Files] --> B[Deterministic Structural Extractor]
    B --> C[Lightweight LLM <=4KiB Card]
    C --> D[SQLite WAL+FTS5]
    D --> E[Deterministic PMI/Locality Map]
    D --> F[Dynamic Thesaurus]
    E --> G[Deterministic 1-hop Query Expansion]
    F --> G
    G --> H[Werk Read-Only Search Agent]
```

This flowchart is a communication aid for the exploratory sketch. It does not
authorize the LLM card format, database schema, query names, expansion policy,
or agent profile.

## Exploratory Sandbox and Operational Mitigations (Non-authoritative)

A candidate implementation would use dedicated root-jailed read and search
MCP tools, with `EvalSymlinks`-style resolution intended to reject symlinks,
junctions, parent-directory traversal, and UNC escapes. General `fs.*` tools
would remain outside the Werk indexer profile. Extraction could stream in
memory without temporary files, write in 1,000–5,000-row transactions, and
throttle nightly or idle work with NAS concurrent-read caps. These are
candidate mitigations for Windows antivirus syscall cost and SMB contention,
not verified performance requirements.

## Outcome Ledger

### Verified Findings

- The `werk` harness has zero native shell, process, or file tools: see
  `agents-plugin-tool/internal/wsagent/werk.go:92`, where `NoNativeTools: true`
  is configured.
- `ws-mcp` enforces `WS_MCP_ALLOWED_TOOLS` allowlist filtering in
  `agents-plugin-tool/internal/mcp/server_inventory.go:501-514`. This enables
  structural blocking of shell execution, writes, and network access for a
  sandboxed agent profile.
- The current `fs.read`, `fs.grep`, and `fs.list` handlers accept absolute paths
  outside the worktree in `agents-plugin-tool/internal/mcp/server_fs.go:112-117`.
  General `fs.*` tools therefore must not be exposed to a path-jailed indexer
  or search Werk profile; dedicated root-jailed read and search tools are
  required.
- The Go binary has no built-in PDF, XLSX, or DOCX parsers; the relevant
  dependency surface is visible in `agents-plugin-tool/go.mod`.

### Confirmed Decisions

- **(52)=a, packaging and runtime boundary:** Use a `ws-ext` plugin-first
  architecture to isolate Python document parsers and keep installation
  optional, paired with daemon-side Werk path-restricted sandboxing and
  `WS_MCP_ALLOWED_TOOLS` allowlisting.
- **(53)=a, v1 target formats:** Include text, code, and configuration files,
  plus common office documents: PDF, DOCX, XLSX, PPTX, CSV, and Markdown or
  plain text. Defer HWP, CAD drawings, and OCR to v2 parser plugin extensions.
- **(54)=a, scheduling and LLM security boundary:** Permit only local and
  internal OpenAI-compatible LLM endpoints by default; block external cloud
  endpoints by default. Combine checkpoint-resumable nightly or idle
  background runs with manual on-demand execution.
- **(55)=a, storage and the v2 read-only query API seam:** Store the v1 index
  only in a per-PC local SQLite database, avoiding SQLite locking over SMB or
  NAS. Keep a read-only query API boundary (`Search`, `GetCard`, and
  `RelatedTerms` DTOs plus a service interface) separate from storage and the
  main dashboard listener. A future v2 server-hosted mode may optionally serve
  that read-only API through a dedicated opt-in listener (`0.0.0.0` on a
  separate port, SQLite `mode=ro`, token and root ACL middleware), while the
  main Werkschaft dashboard port remains strictly `127.0.0.1` loopback-only.
- **(58)=a, ticket capture posture:** Capture the currently settled axes and
  non-authoritative architecture sketches in an `idea/` research ticket before
  detailed design or prototyping.

### Proposals

The two-stage pipeline, three-layer engine, 4 KiB semantic-card limit,
external-content and trigram FTS5 arrangement, PMI and locality map, one-hop
dynamic thesaurus, candidate `idx.search`/`idx.peek`/`idx.related` tools,
candidate DTOs, checkpoint layout, parser lifecycle, batching, and Mermaid
flowchart are all non-authoritative proposals. They are retained to guide
future investigation, but none is an approved schema, API, performance target,
or implementation requirement.

### Open Questions

- What authentication, per-root ACLs, TLS or reverse-proxy boundary, and rate
  limiting should protect a v2 separate-listener read-only query API?
- Which capabilities belong in `ws-ext/v1` plugins versus daemon-side indexer
  orchestration, including parser process lifecycle, checkpoint storage, and
  incremental NAS crawl scheduling?
- What concrete read-only search profile and `WS_MCP_ALLOWED_TOOLS` contracts
  should define `idx.search`, `idx.peek`, and `idx.related`?
- What controlled facet schema should cover `doc_type`, `domain`,
  `project_hint`, `time_hint`, `status`, and `language`?
- What benchmark corpus and metrics should measure Korean compound-word recall,
  exact identifier recall, and semantic precision?
- What are the real-world throughput, NAS SMB contention, and Windows V3
  syscall costs under representative nightly or idle workloads?

### Rejected Alternatives

- Bundling document parsers directly into the core Go daemon was rejected under
  (52)=a in favor of `ws-ext` plugin-first isolation and optional installation.
- Limiting v1 to text and code only, or bundling HWP, CAD, and OCR into v1, was
  rejected under (53)=a.
- Allowing external cloud LLM APIs by default for local or NAS indexing was
  rejected under (54)=a.
- Placing a shared read-write SQLite database directly on an SMB or NAS share
  was rejected under (55)=a because of file-locking and corruption risk.
- Binding the main Werkschaft dashboard port to `0.0.0.0` to expose index
  queries was rejected to preserve the `127.0.0.1` loopback security boundary
  for sessions, execution, and credentials.
- Runtime LLM-driven SQLite schema mutations were rejected in favor of fixed
  tables, controlled facets, and validated JSON cards.
- Multi-hop thesaurus expansion was rejected because it risks semantic drift;
  the exploratory sketch is capped at one-hop expansion.


## Resolution (2026-12-12)

Research decisions (52)=a–(55)=a transferred to design-reviewed todo epic 261203-epic-local-file-indexer-werk-sandbox; implementation remains there.
