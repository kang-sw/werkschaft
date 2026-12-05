---
title: "2층 구조 /insights (0-토큰 정적 대시보드 + 온디맨드 개인 분석 HTML 리포트·갤러리)"
related:
  261205-feat-retention-180d-usage-rollup-and-compaction-native-discard: "soft dependency: Layer 1 reads that ticket's daily usage rollups keyed by (day_start, project_root) and its usage_project_workspaces map for 180-day and per-workspace token/cost when present, and degrades to the existing account-wide 35-day usage buckets before it lands; neither ticket blocks the other"
  261120-feat-ws-dashboard-numbers-screen: "context: (2464)=a integrates already-durable harness/model telemetry into Layer 1; the new per-turn instrumentation (TPS for every harness, per-turn model, turn outcome class) stays that ticket's scope and appears in Layer 1 cells when it lands"
  261201-feat-ws-telemetry-cost-pricing-table: "context: Layer 1 and Layer 2 reuse its pure internal/wspricing estimate, coverage rules and honest 'estimated API-equivalent' labeling"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 49e0c00670500c51
sage-review-completeness-reviewed: 49e0c00670500c51
completed: 2026-12-06
---

# Two-layer insights: zero-token static dashboard and on-demand personal HTML report gallery

## Background

The owner wants a personal retrospective of how they work with Werkschaft,
benchmarked on Claude Code's `/insights`, without paying LLM tokens for the
numbers that the daemon already stores. Settled on the owner board on
2026-12-05: `(2463)` and `(2465)=a` split the feature into two layers,
`(2464)=a` integrates the numbers-screen telemetry into Layer 1, `(2469)=a`
adds an estimated `$` column with an `추정치` (estimate) badge, `(2470)=a`
separates official review verdicts from background exec failures, and
`(2471)=a` approved the v2 mockup with the eight editorial report sections
and the Personal Full / Shareable Summary variant toggle.

- **Layer 1 — zero-token static insights.** A live, interactive overview read
  from the daemon's existing SQLite stores and rings. No LLM call, ever.
- **Layer 2 — on-demand personal HTML report.** Generated only on an explicit
  user action (the Generate press in the dashboard drawer, which the
  dashboard `/insights` composer command and the Insights page open), saved
  locally as one self-contained HTML file, and browsed in a Report Gallery and
  an Editorial Viewer.
- **Scope.** Both layers default to every session of every workspace the
  machine's daemon knows, with a workspace filter and per-workspace
  breakdown; the report gallery is machine-wide.

Approved visual reference (owner `(2471)=a`; committed on `develop` at
`20b331a06`): `ai-docs/assets/mockups/261205/insights-two-layer/index.html`,
`styles.css`, `app.js`. Tab 1 is Layer 1, Tab 2 the Report Gallery with the
generate drawer, Tab 3 the Editorial Viewer of a v2 report. Mockup numbers are
spike values and per-harness rows are illustrative; they are not test
expectations.

## Decisions

### Owner-settled

- **Two layers `(2463)`, `(2465)=a`:** Layer 1 is deterministic and
  zero-token; Layer 2 spends tokens only on an explicit user action. No
  scheduled, background, or automatic report generation exists in any phase.
- **Numbers-screen integration `(2464)=a`:** Layer 1 hosts the harness/model
  quantitative view (section B of the mockup).
- **Estimated cost `(2469)=a`:** Cost cells carry the `추정치` badge (localized
  "estimate" label) and use the `internal/wspricing` estimate over token usage
  buckets, with coverage disclosed as `261201-feat-ws-telemetry-cost-pricing-table`
  defines it. Costs are never presented as billed invoices.
- **Verdicts versus exec failures `(2470)=a`:** Official review verdicts
  (`PASS` / `NEEDS_FIX` / `BLOCK`) and background exec failures
  (`background_exit` wakes with a failing exit) are separate metrics on
  separate cards; neither is ever folded into the other.
- **Editorial report `(2471)=a`:** A Layer 2 LLM report has the mockup's eight
  sections in order: 01 At a Glance (persona, four-metric strip, four glance
  cards), 02 What You Work On, 03 How You Work (style story, intervention
  meters, fan-out and peak-hour charts, loop strip), 04 Impressive Things
  (highlight newsfeed), 05 Where Things Go Wrong (friction category bars and
  grounded incident cards with raw quotes), 06 Prescriptions (copyable
  blocks plus under-used features), 07 On the Horizon, 08 Fun Ending; then
  the frozen Layer 1 snapshot inside `<details>` and the footer with sha256
  and schema version. The viewer offers the Personal Full / Shareable Summary
  variant toggle; Shareable hides section 08 and the raw friction quotes.
- **User-only trigger `(2481)`:** `/insights` is a user-executed dashboard
  command plus the dashboard UI only. No MCP tool and no wsflow skill exposes
  it, so no agent can start a report or spend report tokens; tokens are spent
  only when the user presses Generate in the dashboard drawer. Rejected: an
  MCP tool whose call counts as consent, an MCP tool that only opens a pending
  job, and a static-only MCP tool.
- **Retention relation:** `261205-feat-retention-180d-usage-rollup-and-compaction-native-discard`
  is a soft `related:` dependency, not `blocked-by:`.
- **Machine-wide scope (owner requirement relayed by the lead, 2026-12-05):**
  Both layers aggregate every session of every workspace the machine's
  daemon knows, not only the active repository. The default view in Layer 1
  and the default report scope in Layer 2 are machine-wide; a workspace
  filter narrows to one workspace and a per-workspace breakdown shows them
  side by side. Generated reports live in one machine-wide gallery, never
  inside a repository. Downstream multi-workspace users are the design
  target; no shipped text assumes this repository.

### Technical (settled here)

- **(T1) Layer 1 data plane — incremental structured rollup.** A daemon-held
  in-memory insights aggregate is updated from structured `wslive` ring
  records (`RingUser`, `RingTools`, `RingTurn`, `RingCompact`, `RingWake`,
  and reply/mail records needed by the verdict rule) at the point where the
  daemon already ingests ring records into the conversation index (agents-plugin-tool/internal/wsdashboard/conv_host.go#L270-L311; agents-plugin-tool/internal/wsconvidx/store.go#L425-L477), keyed by
  hourly UTC bucket × workspace × harness × role (lead/worker). It persists as
  Storage Type 4 (queried structured history) in new additive tables in the
  held `wsmeta` store (`metadata.sqlite`), flushed on the same debounce
  pattern as `harness_token_usage_buckets`, read once at startup, and served
  from RAM. Per-tool counters live in a sibling table keyed by day × workspace
  × harness × canonical tool name; latency uses fixed log-scale duration
  bins so p50/p95 are bin-interpolated. Rejected: aggregating
  `conv-index.sqlite` per request (its `text` column holds display strings
  such as `tools: N calls (M failed)`, so metrics would parse display text,
  and the query is file I/O on the interactive path, performance.md Rules 1
  and 5); a separate insights database file (an extra held handle and lock
  for small data).
- **(T2) Backfill and coverage.** On first start with no insights cursor the
  aggregate ingests each retained session's ring history once, through the
  same ring reader the conversation index uses but with its own per-session
  insights cursor (the conversation index's high-water has already advanced
  on existing installs and is never reused), then continues incrementally;
  the cursor persists with the buckets. Eviction deltas from the ring
  observer never decrement stored aggregates: buckets record what happened,
  independent of ring retention. The header
  shows the sync pill (last sync time, entries ingested) and a coverage pill
  (sessions covered / sessions known), as in the mockup.
- **(T3) Horizons.** Insights buckets are aggregate-only rows (no
  conversation text). Each flush prunes rows older than the UTC day floor of
  `now - max(180d, effective session retention)`
  (`Daemon.sessionRetention()`,
  agents-plugin-tool/internal/wsdashboard/session_retention.go#L14). That is
  the cutoff the retention ticket's daily usage rows use (its `(2478)`), so the
  page has one horizon. Rows do not depend on session directories: deleting a
  session directory removes no rows. Token and cost data use whatever the
  usage store retains: the 35-day `harness_token_usage_buckets` today, and the
  daily usage rollups of the related retention ticket
  (`261205-feat-retention-180d-usage-rollup-and-compaction-native-discard`,
  `ready/` at `75afaaeed`: `harness_token_usage_daily` and
  `werk_model_usage_daily` keyed by `day_start` and `project_root`, plus
  `usage_project_workspaces`) once it lands, read through its in-memory
  copy-returning accessor rather than a schema this ticket defines. The range control offers the mockup's `7일 / 30일 / 전체`;
  `전체` means the retained horizon, and every card states its actual covered
  span when it is shorter than the selected range.
- **(T4) Scope dimensions and workspace identity.** "Machine-wide" means every
  session registered with this daemon: one daemon and one state directory
  serve all workspace roots of one OS user and cache environment
  (agents-plugin-tool/internal/wsdashboard/endpoint.go#L64-L74;
  agents-plugin-tool/internal/wsstate/paths.go#L100-L111). Another OS user, a
  WSL distribution, or a custom `WS_CACHE_HOME` is a separate daemon with its
  own insights; a project never run under ws has no data. The coverage pill's
  tooltip states this.
  - Workspace identity: a session's workspace is the cleaned
    `Registration.Project`, falling back to the agent root, as the
    conversation index already records it
    (agents-plugin-tool/internal/wsdashboard/conv_host.go#L356-L365). Worktrees
    of one repository collapse to its main root with the rail's existing rule
    (agents-plugin-tool/internal/wsdashboard/pageview_rail_repo.go#L52-L68); a
    non-git, bare or submodule root stays its own cleaned path, and its git
    and ticket cards render `—`. The label is the root's basename,
    disambiguated by a parent segment on collision; the full path is a tooltip.
  - Known workspaces are enumerated from the daemon's session registrations
    (`d.index.Sessions()`) plus the insights rows' own workspace keys, so a
    workspace whose sessions aged out still appears for its retained buckets.
  - Header controls: the mockup's role scope (`전체 / 리드만 / 워커만`) and a
    workspace selector (`전체 워크스페이스` default, then one entry per known
    workspace). Ring-derived counters filter by workspace and role. Token and
    cost are role-agnostic. Before the retention ticket lands they are also
    account-wide, because usage buckets are keyed only by bucket, harness,
    account and model (agents-plugin-tool/internal/wsmeta/store.go#L569-L580).
    Once its daily rollups exist, the workspace filter narrows token/cost over
    the days they cover through `usage_project_workspaces`. Its unattributed
    row (`project_root = ''`, the reconciled pre-upgrade history) counts only
    in the machine-wide view, as its own "unattributed" breakdown row. The
    cards say "account-wide" or state the attributed span whenever a filter
    is active.
  - Usage-to-insights workspace join: each usage `project_root` (an agent
    `Record.Root`) resolves to `usage_project_workspaces.workspace`, or to the
    root itself when that value is empty or missing. The result then goes
    through the same worktree-collapse rule above and joins on the collapsed
    key. A root that still collapses to no known workspace keeps its own row,
    labeled by the same basename rule. The multi-workspace fixture covers a
    worktree root with no map entry.
  - Per-workspace breakdown: in the machine-wide view, section A gains a
    compact breakdown table (workspace, sessions, tool calls, tool failure
    rate, tickets done, last activity) whose rows switch the selector; the
    project-scoped cards (ticket lifecycle, git throughput, ledger verdicts)
    show the machine-wide sum with per-workspace rows, and a single
    workspace's values when one is selected.
  - Rejected: an active-repository-only view (owner requirement); a
    per-worktree insights page (fragments one repository and account-wide
    usage).
- **(T5) Metric definitions (deterministic, zero-token).** Each Layer 1 metric
  maps to one durable source; a metric with no durable source renders `—`
  with a muted tooltip, never an invented zero.
  - Sessions lead/worker: a session-start counter written into the insights
    rows at the hour of a session's first ingested ring entry (once per
    session, guarded by the insights cursor), so counts survive registration
    and session-directory retention for the full 180 days. Role from the
    agent record for hosted sessions (Lead and Parent), with registration.Agent for terminal sessions that have no agent record (agents-plugin-tool/internal/wsagent/record.go#L78-L82; agents-plugin-tool/internal/wsagent/record.go#L918-L934; agents-plugin-tool/internal/wsdashboard/registry.go#L22-L32).
  - Tool calls and failure rate, top tools and failure hotspots: `RingTools`
    calls/failed per canonical tool name where retained; summaries cap distinct tools at 16, overflow into OtherCalls, and approximate attribution for legacy batches without calls (agents-plugin-tool/internal/wslive/toolsummary.go#L9-L35).
  - Lead turn latency p50/p95, turn count, long turns (>10 min): `RingTurn`
    `DurationMs`.
  - Turn failures: only durable failure signals (`RingTurn` reason classified
    as failure, structured login/model/usage-limit notices); the numbers-screen
    ticket owns a canonical outcome class.
  - User inputs by hour (local time from UTC buckets), by day, and the
    intervention split: `RingUser` entries; `<wb:answers` envelope = structured
    answer, otherwise direct chat; a `<ws:voice-input .../>` marker counts the
    input as voice
    (agents-plugin-tool/internal/wsdashboard/voice_input_badge_test.go#L21).
    The interrupt ratio has no durable marker today and renders `—`.
  - Compactions and compaction failures: `RingCompact` (`CompactFailed`).
  - Background exec failures: `RingWake` with cause `background_exit` whose
    Text notice, parsed by the fixed English prefixes the runner emits
    (agents-plugin-tool/internal/execjob/hosted_notice.go#L112-L130), reports
    `exited with code N` with N ≠ 0, `was ended by signal N`,
    `failed to start: …` or `was lost: …`; `exited with code 0` and the
    user-initiated `was stopped` are not failures, and an unrecognized text is
    counted as "unclassified" rather than failure; RingWake has Cause/Source/Caption/Text but no structured exit-code field (agents-plugin-tool/internal/wslive/wake.go#L12-L26; agents-plugin-tool/internal/wsagent/exec_notice.go#L3-L50); counted only on the exec card.
  - Official review verdicts, two sources shown as sub-rows of one card and
    summed (they are distinct reviews, so no cross-source dedup): (a) reviewer
    runs, from code-reviewer terminal status lines
    (`clean: <path>` / `clean with N minor remaining: <path>` → PASS,
    `non-clean: M critical/important: <path>` → NEEDS_FIX;
    agents-plugin-wsflow/rsrc/code-reviewer.md#L87-L90). The one
    authoritative record per run is the last `RingReply` of a turn in a
    spawned child session (agent record with a parent), and only when that
    reply's last non-empty line matches the grammar exactly; the run is
    counted once per (session, turn) and timed by that entry. Copies of the
    line in the parent's `RingMail` or `RingWake` (`mail`, `subagent_report`),
    and any relay or quotation in another session, never count. (b)
    review-ledger sweep stamps of each workspace (`pass` → PASS, `concern` →
    NEEDS_FIX, `block` → BLOCK; `routed` and `bootstrap` excluded), read from
    the workspace's ledger file at its review-track ref (not the main
    checkout's working copy, which may be on another branch) inside the same
    per-workspace git query. Ledger entries carry no timestamp, so each is
    windowed by its head commit's committer date from that query. Never
    derived from exit codes.
  - Ticket lifecycle funnel: entry counts of each workspace's ticket status
    directories; recent completions from the git window below.
  - Git throughput: one git query per workspace over its review-track branch
    window: commits, reverts (`Revert` subject or `revert:` type), hotfixes
    (`hotfix` in subject), and reflog reset back-outs.
  - Tokens, cache-hit ratio, estimated cost per harness and total: usage
    buckets × `internal/wspricing`, with coverage.
  - Harness table: sessions, output TPS only where a durable producer exists
    (otherwise `—`), tool error rate, p50/p95 turn latency, token composition,
    estimated cost, 14-day daily sparkline. Harness attribution uses the
    session's backend; a mid-session harness switch is attributed to the
    record's backend at ingest time (documented approximation).
  - Friction signals: the counter chips above plus a fixed per-locale keyword
    list matched on user inputs through the conversation index FTS at refresh.
- **(T6) Refresh off the request path.** Project-scoped values (ticket
  directory listings, the git query, the review ledger file) are recomputed
  for every known workspace root that still exists by a background refresh
  when the Insights page opens and at most once per five minutes while it
  stays open, at most two workspaces concurrently, then served from RAM with
  a per-workspace `as of` stamp. A missing or unreadable root keeps its last
  values marked stale. The overview request never waits on file I/O, a process, or the
  network (performance.md Rules 1, 5, 6).
- **(T7) Placement.** A new global dashboard page `/insights` (sibling of
  `/settings`) with three tabs matching the mockup: Insights (Layer 1),
  Report Gallery, Report Viewer. An entry point is added next to the rail usage
  meter. JSON comes from `/api/insights/...` routes. Rejected: embedding Layer 1
  in the usage popover (the mockup's density does not fit a popover).
- **(T8) Mockup-only affordances.** The mockup's section review bar and
  per-section `유지 / 보류 / 컷` toggles, its top tab bar styling, and its
  Dark/Light switch are review instruments, not product UI. The product keeps
  every approved section and follows the dashboard theme.
- **(T9) Frontend authoring.** The Insights page and the report runtime script
  are new independent modules authored in TypeScript under
  `agents-plugin-tool/frontend/src/` (frontend-typescript.md Rule) and served
  as content-hashed generated modules. Charts are inline SVG built by the
  module, as in the mockup; no chart library and no external URL.
- **(T10) Report pipeline — LLM writes structured JSON, the daemon renders
  HTML.** A generation job (1) freezes the Layer 1 snapshot for the chosen
  range/scope/project at job start, (2) for a static-only report renders
  immediately with zero tokens, (3) for an LLM report builds a bounded
  evidence pack (the frozen snapshot plus top-N friction incidents and
  highlight candidates, each with an evidence id, source reference and a short
  redacted quote), runs one call on the daemon's existing ephemeral pool in
  one-shot mode, and (4) validates the reply against a versioned report schema
  before rendering. The job's default scope is machine-wide; the drawer adds
  a workspace field (`전체 워크스페이스` or one workspace), and every evidence
  item carries its workspace label so the narrative attributes work per
  workspace. The validation runs in the daemon on the raw reply; the
  companion runner interface is not extended to forward a response schema
  (agents-plugin-tool/cmd/ws-mcp/dashboard.go#L664-L688), because daemon-side
  validation is required regardless and the shared interface keeps its
  single companion contract. Validation rejects unknown keys, over-long
  fields, and any numeric claim or quote not tied to a snapshot key or
  evidence id, by these citation rules:
  - Every schema item that shows a figure (strip tiles, meters, domain
    shares, incident evidence chips, prescription `why` lines) holds a
    snapshot metric key, never a number; the renderer formats the value from
    the frozen snapshot.
  - Narrative strings carry a `cites` list of metric keys and evidence ids. A
    digit run in a narrative string is accepted only when it equals the
    renderer's formatted value of a cited metric, or a date/time of a cited
    evidence item; otherwise the reply is rejected.
  - A quoted span (raw friction quote, Fun Ending quote) must be a
    whitespace-normalized substring of the quote of the evidence item it
    cites.
  - Ids not in the evidence pack, and metric keys not in the snapshot, are
    rejected.
  Rejection fails the job with a readable reason and writes nothing; no
  automatic retry spends tokens again. The daemon renders the final HTML from an embedded template with HTML-escaped
  text, inlined CSS and the report runtime script, and a restrictive CSP
  meta tag. Rejected: letting the model emit raw HTML (injection, unstable
  style, ungrounded numbers); running generation in the lead's own context
  (spends lead context; the UI button must work without a lead); spawning a
  hosted worker (needs a worktree and session files for a single call).
- **(T11) Model, audit and language.** The ephemeral call resolves its model
  the way the companion director does: the chosen harness's `medium` tier
  slot from `wsconfig.HarnessTiers`, with no fallback to another harness's
  account (agents-plugin-tool/internal/wsdashboard/companion_director.go#L645-L685).
  The pool request receives that already-resolved harness/model/effort
  (agents-plugin-tool/cmd/ws-mcp/dashboard.go#L664-L688) with the role
  label `insights`. The drawer offers the harnesses the pool supports
  (`SupportsHarness`) that have a `medium` slot, defaulting to the harness of
  the most recently active lead session. Rejected: registering a new
  `TierRole` in tier routing (agents-plugin-tool/internal/wsconfig/tier_routing.go#L306-L308),
  which adds a config/manifest surface with its own compatibility analysis
  for one caller. The call also appears in the existing bounded in-memory
  ephemeral call log (agents-plugin-tool/internal/wsagent/ephemeral_log.go#L141-L164);
  because that log is not durable, the report's index row and footer record
  the harness, model and reported token usage (input, output, cache read,
  cache write), so each report's spend stays auditable for its lifetime. The
  narrative is written in `workflow.lang`. Report chrome labels use
  the dashboard locale at generation time. The drawer's token/time estimate is
  computed from the evidence-pack size and the output cap before the user
  confirms.
- **(T12) Presets and variants.** Drawer presets follow the mockup: Personal
  Full (all sections, LLM on, internal session ids kept) and Shareable (LLM
  off by default, section D detail off, ids and paths masked). The stored
  report always carries both variants' content markers. The viewer's
  variant toggle hides `full-only` nodes; **HTML download in Shareable mode
  is produced server-side by removing every `full-only` node and masking
  session ids, absolute paths and home-directory names**, so a shared file
  never contains hidden personal content. Masking is its own deterministic
  pass, separate from `internal/wsredact` (which masks credential shapes
  only): known session and reply ids become ordinal placeholders, every known
  workspace root and the home directory are replaced by the workspace label
  or `~`, and any remaining absolute path is reduced to its basename.
  Rejected: CSS-only hiding in the downloaded file (the hidden quotes would
  still ship).
- **(T13) Report storage.** Each report is a write-once Storage Type 5 file
  under the daemon state directory (`insights/reports/<id>.html`, size-capped; resolved by wsstate.CacheRoot then dashboard, shared across workspace roots within one OS/user cache environment, not across users or WSL environments: agents-plugin-tool/internal/wsdashboard/endpoint.go#L64-L74; agents-plugin-tool/internal/wsstate/paths.go#L100-L111)
  plus one Type 2 index row in `wsmeta` (id, title, created, range, scope
  label, workspace keys covered, preset, LLM flag, harness, model and reported
  token usage for LLM reports (T11), persona line, teaser, three gallery
  metric tiles, size, sha256), loaded into RAM at startup. The gallery
  is machine-wide: it lists every report whatever dashboard page opened it,
  each card shows its scope (`전체 워크스페이스 · N` or one workspace label),
  and the report header shows the same scope where the mockup shows the
  repository name. Nothing is written inside any repository. The gallery
  renders from RAM; opening a report reads its one file. Delete uses the mockup's 1.5-second hold-to-confirm and
  removes the file and the row in one action. No retention auto-delete.
- **(T14) Viewer isolation.** The viewer shows a stored report in an iframe with
  `sandbox="allow-scripts"` (no same-origin) served from a route that sets
  the same CSP, so report script can toggle variants and copy prescriptions
  but cannot reach dashboard state or the network. The iframe carries
  `allow="clipboard-write"`; the copy button tries
  `navigator.clipboard.writeText` and, when it is unavailable or refused
  (sandboxed frame, standalone `file://` open), selects the block's text and
  shows a localized "press Ctrl/Cmd+C" hint instead of reporting success. The
  report also opens standalone offline.
- **(T15) `/insights` trigger (`(2481)`).** `/insights` is a dashboard-local
  composer command, like the existing `/sleep` and `/alarm`. The composer adds
  it to the command list on every session page
  (agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-pickers.js#L146-L153)
  and intercepts it before delivery
  (agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-delivery.js#L127-L145),
  so the text never reaches the agent. The command navigates to `/insights`
  with the Gallery tab and the generate drawer open, machine-wide scope
  preselected. The drawer shows its token/time estimate; tokens are spent only
  when the user presses Generate. A host command of the same name is dropped
  from the dashboard composer's list, as `sleep` and `alarm` are (dashboard-local
  precedence, pickers.js#L147). The harness's own command stays available in
  its terminal. The `/insights` page and the rail entry point (T7) reach the
  same drawer.
  - The generation job is started and polled only through the `/api/insights/...`
    UI routes: start returns a job id, a status query returns the outcome, and
    the job resolves to a report id only on success (a rejected LLM reply writes
    no report, T10).
  - Nothing is agent-callable: no MCP tool, no wsflow skill, and no agent-facing
    text names these routes.
  - Rejected: an MCP tool or skill (owner `(2481)`).
  - Rejected: a new TypeScript module for the command. It is a few lines in the
    existing composer scripts next to `/alarm`; the Insights page itself stays
    TypeScript (T9).
- **(T16) Privacy.** Evidence quotes pass through `internal/wsredact` before
  they enter the prompt and before they are stored. Reports are local files
  with no external requests (CSP and template audit).
- **(T17) Compatibility: T0 transparent.** Additive `wsmeta` tables via
  `CREATE TABLE IF NOT EXISTS` with no schema-version bump, new dashboard
  routes, a new state subdirectory, and a dashboard-local composer command
  (no MCP tool, no skill, no `tools/list` change). An older binary ignores the
  tables and directory and never sees the routes;
  reopening the new binary resumes from its retained cursor and rows. No
  hello/protocol change and no rejection boundary. Implementation cites old
  and new reader/writer source lines and an old-schema write / new reopen test,
  as `261201-feat-ws-telemetry-cost-pricing-table` did.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

- `ai-docs/manuals/performance.md` (all of `agents-plugin-tool/`): name the
  storage type of each new datum (T1, T13); RAM reads; one WAL commit per
  change and none when unchanged; held handles; the overview, gallery and
  viewer-shell requests touch zero files and wait on no process or network;
  Frontend Minimal Updates (keyed patches on range/scope change, no idle frame
  work, batched writes before reads). Report measured per-action file
  operations in each phase Result.
- `ai-docs/manuals/dashboard-style.md` (dashboard assets and mockups):
  borderless tonal surfaces, canonical `--wb-*` / `--d-*` tokens,
  `font-variant-numeric: tabular-nums`, `d-` prefix for new CSS classes
  (`css_collision_test.go`), LF line endings.
- `ai-docs/manuals/frontend-typescript.md`: new modules in TypeScript with
  `node:test` unit tests; a tracked Go test reads each module through
  `generatedAssetFrom`; nothing committed under `assets/generated/` except
  `PLACEHOLDER`.
- `ai-docs/manuals/release-compatibility.md`: keep T0 (T17); no T3/T4.
- `ai-docs/manuals/shipped-surface-boundary.md`: the report-writer prompt,
  report chrome and every shipped string stay downstream-neutral (no devenv
  ticket stems, commits, or layout); ticket directory names are ws
  conventions and allowed.
- `ai-docs/manuals/skill-authoring.md`: the report-writer prompt is an agent
  prompt and follows that authoring standard. No skill, playbook or MCP tool is
  added (`(2481)`), so `wsflow-mirroring.md` and `ws-mcp.md` do not apply.
- Every user-visible string is an i18n key present in all 11 locale tables
  under `agents-plugin-tool/internal/wsi18n/tables/`
  (`TestOtherTablesHoldEveryEnglishKey`).
- Each UI phase compares result captures against the mockup tab it implements,
  side by side, in both themes, at 1280 px and a narrow width.
- No token is spent without an explicit user action, the Generate press in
  the dashboard drawer; static-only generation and Layer 1 make no LLM call.
  No MCP tool, skill or other agent-callable surface starts a generation job
  (`(2481)`).
- Out of scope: new per-turn instrumentation (numbers-screen ticket), usage
  retention changes (retention ticket), automatic or scheduled reports, PDF
  rendering beyond the browser's print dialog, report sharing to any external
  service.

## Prior Decisions

- 20b331a06 (2026-12-05, commit): "Zero code changes: 3 text mockup files (index.html, styles.css, app.js) under ai-docs/assets/mockups/261205/insights-two-layer/." — bearing: supports
- 5161a7552 (2026-11-30, commit): "wsmeta holds one SQLite handle; dashboard token usage updates hit RAM immediately, flush to SQLite on a 30s debounce + shutdown close via relaxed WAL tx" — bearing: constrains
- 92d7563e2 (2026-12-03, commit): "preserve explicit Checkpoint and shutdown TRUNCATE while background work uses PASSIVE with non-resetting dirty-age and write ceilings." — bearing: constrains
- d2388c29c (2026-11-28, commit): "Type 4 SQLite FTS5 conversation index (internal/wsconvidx), wslive ring observer hooks for incremental + evicted updates" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/, agents-plugin-tool/internal/wsmeta/, agents-plugin-tool/frontend/src/ |
| scope.surface | public-interface | T7 adds the `/insights` page and `/api/insights/...` routes; T15 adds a dashboard-local composer command; no MCP tool or skill (2481) |
| scope.new_public_symbol | yes | `/insights` page, `/api/insights/...` routes, and the dashboard composer command (T7, T15) |
| scope.new_type_contract | yes | T10 versioned JSON report schema and T1 additive SQLite tables |
| scope.test_surface | new-files | Phases 1–3 require new metric, report and trigger tests; existing composer tests (agents-plugin-tool/internal/wsdashboard/slash_command_test.go) |
| complexity.reuse_points | confirmed | conv_host.go onRingDelta/convDeltaLoop; CompanionEphemeralRunner and companionPoolAdapter; wspricing/pricing.go; composer-local `/alarm` command path |
| complexity.side_effect_risk | high | Ring ingest, durable cursors, report deletion and explicit token-spending jobs cross modules |
| risk.correctness | high | Backfill deduplication, bounded source coverage and workspace attribution affect every aggregate |
| risk.fit | high | New global page, eight-section reports, composer command and model routing require coordinated interfaces |
| risk.test | high | Three phases require source fixtures, restart compatibility, browser captures and a real ephemeral call |
| risk.security_or_contract | high | Model evidence, private HTML downloads, sandbox/CSP, and the user-only token-spend invariant |

## Phases

### Phase 1: Layer 1 rollup, overview API and Insights tab

Implement T1–T9 and T17 for Layer 1: the insights aggregate fed from
structured ring records with backfill and cursor, the additive `wsmeta`
tables with debounced flush and startup load, the background project refresh
(ticket listings, git query, review ledger), the cost/coverage join with
`internal/wspricing`, and `/api/insights/overview` served from RAM. Build the
`/insights` page shell with its three tabs and implement Tab 1 sections A–D
from the mockup (KPI cards, harness table and three bar charts, hour/day
activity and intervention split, tool hotspots, ticket funnel, git
throughput, official verdict card, separate background exec failure card,
compaction churn, friction signal chips), the range, role-scope and
workspace controls with the machine-wide default and the per-workspace
breakdown (T4), sync and coverage pills, and the rail entry point. The Gallery and Viewer
tabs show an empty state in this phase. The `+ HTML 리포트 생성` button is
present but disabled with a tooltip until Phase 2.

Verification boundary:

- Go tests: every T5 metric from fixture rings (including a session with a
  failing `background_exit` wake and a reviewer `non-clean` report, proving
  the two never cross), backfill-then-incremental equivalence, cursor resume
  after restart, bucket pruning at `max(180d, effective session retention)`, local-time hour folding, harness
  attribution, `—` for sources that do not exist, cost/coverage parity with
  the Telemetry View D totals for the same window.
- Multi-workspace fixture (two git repositories, one with two worktrees, plus
  one non-git root): worktrees collapse to one workspace, the machine-wide
  totals equal the sum of the per-workspace rows, the workspace filter
  narrows ring-derived counters, token/cost stay account-wide without the
  retention ticket's daily tables and narrow per workspace with them (with
  the unattributed row shown only machine-wide), the
  non-git root renders `—` git/ticket cards, label collisions disambiguate,
  a workspace whose sessions aged out still appears from retained rows, and
  a usage `project_root` worktree with no `usage_project_workspaces` entry
  joins its repository's workspace.
- Old-schema write / new reopen test and cited old/new source lines for T0.
- Counting seams: overview requests perform zero file reads/stats/writes,
  zero process spawns, zero network waits; a steady ingest tick commits at
  most one WAL delta per flush and nothing when unchanged.
- TypeScript unit tests for range/scope/project patching (keyed updates, DOM
  operation counts) and chart builders; `npm run verify`.
- Browser captures of Tab 1 side by side with the mockup Tab 1 in dark and
  light at 1280 px and a narrow width.

### Result (2431d0a40) - 2026-12-06

Landed in three serial leaves on `impl/develop/empty-worst-sedan`:

- `a3c5d68e6`: data plane. New pure `internal/wsinsights` package (hourly
  bucket × workspace × harness × role counters, day × tool counters, log-scale
  latency bins with interpolated p50/p95, the background_exit classifier, the
  reviewer-verdict grammar on a spawned child's last turn reply). Three additive
  `wsmeta` tables (`CREATE TABLE IF NOT EXISTS`, no schema bump; T0) with
  atomic delta + cursor + prune writes and a once-at-startup load.
  `wsdashboard/insights_host.go` registers its own ring observer, so ingest
  works without the conversation index. It backfills each retained ring once
  under its own cursor, flushes on a 30 s debounce and at shutdown, and prunes
  at the day floor of `now - max(180d, sessionRetention())`.
- `e0e474f94`: `GET /api/insights/overview` (range/role/workspace),
  served from RAM. It covers worktree-collapsed workspace identity, installed
  before backfill, and labels disambiguated by a parent segment. Background
  project refresh runs at most 2 workspaces at a time and at most every 5 min,
  using one `git cat-file --batch` process per workspace for the git window
  and the ledger read at its review-track ref. Ticket directory counts are
  kept with stale marking. Friction keyword counts come from the conversation
  index full-text (FTS) search at refresh. Token and cost use the Telemetry
  View D pricing path (parity test). The optional copy-returning daily-usage
  source interface is nil until the retention ticket lands; it is tested with
  a fake for workspace narrowing and the machine-wide-only unattributed row.
  Metrics without a durable source are `null`.
- `2431d0a40`: framed `/insights` page with a per-response nonce CSP and the
  shell cached in RAM. TypeScript entry `frontend/src/insights-page.ts` and
  `src/lib/insights/*` use a keyed DOM patcher and inline SVG charts. Three
  tabs: Gallery and Viewer show empty states, and the generate button is
  disabled with a tooltip. Also landed: `dashboard-insights.css`, a rail entry
  next to the usage meter, and 150 `js.insights.*` keys in all 11 locale
  tables.

Verification (from `agents-plugin-tool/`):

- Passing:
  - `go test ./internal/wsinsights ./internal/wsmeta ./internal/wsconvidx ./internal/wsi18n`
  - focused and `-race` `TestInsights*` selections
  - `GOOS=windows go vet ./...`
  - `npm run --prefix frontend verify` (1116 pass / 0 fail / 2 skip)
  - `TestInsightsPageBrowser` (Chromium, dark/light × 1280/760)
  - `TestCSSInfiniteAnimationBudget`, `TestCSSClassesDoNotCollideAcrossModules`
- `go test ./internal/wsdashboard` fails only the nine tests that fail
  identically on fork base `8f4ff7e96`, checked with a Go source overlay:
  Lucide vendoring, two companion gesture tests, conversation follow, rail
  icon, session script hooks, topic close, outbox, whiteboard-only.
  `TestTestwaitRatchet` also fails on three pre-existing unused `wsawake`
  baseline entries; that tree is unchanged from base.
- T0 evidence: base `wsmeta/store.go:222-254` creates only known tables and
  `snapshot.go:206` reads only named tables. The new tables are at
  `store.go:264-277`, the writer and loader at `wsmeta/insights.go:43,108`.
  `TestInsightsPriorSchemaWriterPreservesRowsAndCursor` runs old → new → old
  usage write → new reopen with no loss.
- Measured file operations (macOS fixture seams, supporting evidence):
  - a steady ingest tick: 0 wrapper file operations + 1 WAL commit per dirty
    flush
  - an unchanged flush plus 30 reads: 0 operations, 0 commits
  - 9 overview requests: 0 reads/stats/writes/spawns
  - a framed `/insights` page: 4 operations, equal to the authenticated-404
    baseline of the cookie guard itself
- Visual comparison, captures in `/tmp/insights-captures/phase1/`:
  - compared tab1-dark-1280 vs mock-tab1-dark-1280: match
  - compared tab1-light-1280 vs mock-tab1-light-1280: match
  - compared tab1-dark-760 vs mock-tab1-dark-760: match
  - compared tab1-light-760 vs mock-tab1-light-760: match

Decisions and deviations:

- Tool hotspots and project cards are role-agnostic (`tool_role_scope="all"`,
  `role_scope="all"`), because durable tool rows and git/ticket/ledger data
  have no role dimension. Other ring counters filter by role.
- Harness attribution is the backend at ingest time.
- The verdict state persists only the pending classification until `RingTurn`,
  never reply prose.
- The tool KPI shows a failure-ratio bar instead of a sparkline, because the
  API has no per-day tool series. The hour chart has one series and the harness
  trend plots daily turns. TPS shows `—`.
- Mockup review instruments are omitted (T8).

### Phase 2: Static report generation, storage, Gallery and Viewer

Depends on Phase 1's landed Result. Implement T10 (steps 1, 2 and 4 for
static-only reports), T12–T14 and T16: the generation job and its snapshot
freeze, the versioned report schema, the embedded HTML template with the
frozen Layer 1 snapshot `<details>`, footer sha256 and schema version, the
report runtime script (variant toggle, copy buttons, print), write-once
storage plus the `wsmeta` index, the Gallery tab (report cards, generate
drawer with range, workspace scope, preset, sections and LLM switch disabled
until Phase 3,
size estimate and file name, hold-to-confirm delete, HTML download), and the
Viewer tab (sandboxed iframe, variant toggle, back to gallery, server-side
Shareable download with masking). Enable the Layer 1 generate button.

Verification boundary:

- Go tests: schema validation rejects unknown keys, over-long fields and
  untied numbers; rendered HTML escapes hostile text from every field; the
  output contains no external URL and carries the CSP; Shareable download
  contains no `full-only` node, no session id, no absolute path, no home
  directory and no workspace root path (labels only); delete removes file
  and row; index reload after restart; the gallery lists machine-wide and
  single-workspace reports together with their scope labels, and no file is
  written under any workspace root.
- Counting seams: gallery listing touches zero files; opening a report reads
  one file; generation writes one file and one index commit.
- Browser captures of Tab 2 (with the drawer open) and Tab 3 side by side with
  the mockup tabs, both themes; the stored report opened standalone offline.

### Result (3cd6dbada) - 2026-12-06

Landed in two serial leaves:

- `81ee45521`: report backend.
  - Static generation jobs (job state in RAM) freeze the RAM overview at job
    start.
  - Strict v1 report schema: figures hold snapshot metric keys, and unknown
    keys, over-long fields and untied numbers are rejected.
  - Embedded `html/template` renderer with escaped text, inlined CSS, a CSP
    meta tag plus a matching header on the frame route, the frozen snapshot
    in `<details>`, and a footer with sha256 and schema version. The hash
    covers the canonical validated, redacted document JSON.
  - Independent TypeScript runtime `frontend/src/insights-report-runtime.ts`
    for variant toggle, copy with a select-and-hint fallback, and print. It is
    inlined into the report; without the bundle, native checkbox and CSS
    variants remain.
  - Storage: write-once Type 5 files at `<daemon dir>/insights/reports/<id>.html`
    and an additive Type 2 `wsmeta` index loaded into RAM.
  - Server-side Shareable download: full-only nodes are removed, session and
    reply ids become ordinals, roots and home become labels or `~`, and any
    remaining absolute path becomes its basename.
  - Routes `POST /api/insights/jobs`, `GET /api/insights/jobs/{id}`,
    `GET /api/insights/reports`, `GET .../{id}/frame`,
    `GET .../{id}/download?variant=`, `DELETE .../{id}`, documented in
    `internal/wsdashboard/insights_reports_contract.go`.
  - `daemon.curl` now refuses `/insights` and `/api/insights/*` for every
    method (owner `(2481)`).
- `f2abde2`, `3cd6dbada`: Gallery tab with machine-wide cards and scope
  labels, Full download, and a 1.5 s hold-to-confirm delete. Generate drawer
  with range, workspace scope, presets, sections, size estimate and file name;
  the LLM switch is disabled with a tooltip. The Viewer embeds the report in
  `sandbox="allow-scripts"` (no same-origin) with `allow="clipboard-write"`,
  switches variants by postMessage, offers Full and Shareable server
  downloads, and prints in a new tab. URL state is
  `/insights#tab=gallery&drawer=1` and `#tab=viewer&report=<id>`, and the
  query form is forwarded. The Layer 1 generate button is now enabled. Leaf 5
  also fixed `lib/insights/vdom.ts`, which dropped `false` DOM properties.

Verification (from `agents-plugin-tool/`):

- Passing:
  - `go test ./internal/wsi18n ./internal/wsmeta`
  - `TestInsights*` and `-race` selections
  - `TestDaemonCurlRefusesInsights`
  - `TestInsightsReportPriorSchemaWriteAndReopen` (T0: old → new report → old
    usage write → new reopen; base `store.go:225`, new
    `wsmeta/insights_reports.go:52,56,75`, schema version unchanged)
  - `npm run --prefix frontend verify` (1133 pass / 0 fail / 2 skip)
  - `TestInsightsPageBrowser` (Chromium, dark/light × 1280/760)
  - CSS budget and collision tests
  - `GOOS=windows go vet ./...`
- Full `go test ./internal/wsdashboard` fails only the nine fork-base tests.
- Measured file operations (macOS fixtures): 10 gallery lists = 0; opening a
  report = 1 read; generation = one file create/write/close + 1 index WAL
  commit. No write under any workspace root.
- Visual comparison, captures in `/tmp/insights-captures/phase2/`:
  - compared tab2-{dark,light}-{1280,760} vs mock-tab2-*: match, after
    taller metric tiles and a 720 px drawer breakpoint
  - compared tab3-{dark,light}-{1280,760} vs mock-tab3-*: match for the
    viewer chrome. The report body differs in renderer width and the
    in-document action row, and the LLM sections are absent until Phase 3.
  - The stored report opened standalone over `file://` offline with zero
    network requests (`standalone-*.png`).

Carried into Phase 3:

- The report `<meta>` CSP repeats `frame-ancestors`, which browsers ignore
  and log.
- Section 05 prints a literal `{0}` when no keyword is present.
- The created line shows a raw ISO timestamp.
- The report body width and in-document action row differ from mockup Tab 3.

### Phase 3: LLM editorial sections and the `/insights` composer command

Depends on Phase 2's landed Result. Implement T10 step 3, T11 and T15: the
evidence pack builder with redaction and evidence ids, the one-shot
ephemeral call for the `insights` role, the eight editorial sections in the
template and schema, the drawer's LLM switch with its token/time estimate, and the dashboard-local
`/insights` composer command that opens the drawer. No MCP tool or skill is
added (`(2481)`).

Verification boundary:

- Go tests with a fake ephemeral runner: a valid reply renders all eight
  sections in order; a reply citing an unknown evidence id, inventing a
  number, or exceeding caps is rejected with a readable job error and no
  file written; a Shareable download drops section 08 and raw quotes; no
  ephemeral call happens for a static-only job or from any non-user path.
- Composer tests beside `slash_command_test.go`: `/insights` is listed on a
  session page, a same-named host command is dropped from the list, and
  sending it navigates to the drawer and posts nothing to the session.
- Surface test: `tools/list` and the shipped skill inventory gain no insights
  entry; the report-writer prompt passes the downstream-neutral shipped-text
  checks.
- One real generation on a dogfood machine with its ephemeral call log
  entry (tokens) recorded in the Result, and browser captures of the
  generated report side by side with mockup Tab 3 in Personal Full and
  Shareable variants.

### Result (943ee4f49) - 2026-12-06

Landed in three serial leaves plus one review-fix leaf:

- `7cbf7172a`, `549274c4a`: grounded editorial backend.
  - Bounded evidence pack held in RAM, built on the existing ring
    backfill/ingest. Quotes pass through `wsredact` before the cap. Each
    item carries an evidence id, source ref, workspace label and time.
  - Caps: 12 excerpts per kind, 480 runes per quote, 256 KiB pack, 64 KiB
    reply, 8000 output tokens, 4096 cached excerpts.
  - One-shot call on the existing ephemeral pool, role `insights`, with the
    harness's cached `medium` slot. The runner interface is unchanged: the
    raw reply is validated in the daemon.
  - Strict v2 eight-section schema plus snapshot, with the T10 citation
    validator. A rejected reply fails the job with a readable reason, writes
    no file and no index row, and is not retried. v1 static reports still
    render and reopen.
  - Index row and footer record harness, model and token usage through the
    existing additive JSON index fields (T0, no schema bump, reopen test
    extended).
  - Report-writer prompt is embedded and downstream-neutral; the existing
    neutral-text classifier passes.
  - `GET /api/insights/llm/options`: harnesses, default (latest active
    lead's harness), and the token/time estimate. RAM only.
  - `llm:true` is accepted only on the user POST, and `daemon.curl` still
    refuses `/api/insights/*`. Surface tests: `tools/list` and the staged
    skill inventory gain no insights entry.
  - Phase 2 follow-ups fixed:
    - the meta CSP no longer repeats `frame-ancestors` (the frame route
      header keeps it), and the browser test's tolerance was removed;
    - section 05 no longer shows a literal `{0}`;
    - the created line is localized;
    - the report body matches the mockup width and action row.
- `5fb81bd80`: drawer LLM switch and `/insights`.
  - Drawer: harness picker; estimate shown before Generate; Personal Full
    turns the LLM on, Shareable turns it off; running and readable failure
    states; disabled with a tooltip when unavailable.
  - `/insights` added to the classic composer scripts next to `/alarm`. It
    navigates to `/insights#tab=gallery&drawer=1`, posts nothing to the
    session, and drops a same-named host command.
- `09ee4cb51`: renderer and gallery fixes found in the dogfood: hour-chart
  alignment, persona spacing, the section 03 loop strip, zero-count keyword
  rows skipped, and the gallery teaser clamped to two lines.
- `943ee4f49`: lite-review fixes (all five Important findings, each with a
  test that failed first) plus three dogfood gaps:
  - F-01: quoted figure captions are rejected.
  - F-02: paired ASCII single quotes are grounded and marked full-only;
    prose apostrophes are kept.
  - F-03: a signed, fractional or exponent number is validated as one
    claim.
  - F-04: Shareable masks backtick- and bracket-delimited POSIX, Windows
    and UNC paths.
  - F-05: the masking manifest freezes current native session ids from live
    RAM agent records, through the optional in-process
    `AgentPrivateIdentityHost`. No HTTP field and no storage read.
  - G-1: the editorial timeout and the estimate come from shared constants.
    The timeout is the worst-case estimate plus 60 s (about 349 s); the
    frontend poll ceiling is 420.
  - G-2: the prompt no longer lets summaries start with section names.
  - G-3: the drawer shows whole minutes at 60 s and above (two literal keys
    in all 11 locales).

Verification (from `agents-plugin-tool/`):

- Passing:
  - `TestInsights*` with `-race`, including the fake-runner suite:
    - a valid reply renders all eight sections in order;
    - unknown id, invented, scientific or signed number, ungrounded quote,
      unknown key and exceeded caps each fail before any write, with one
      runner call;
    - Shareable drops section 08, raw quotes, delimited paths and live
      session ids;
    - a static job makes no runner call.
  - `TestInsightsComposerCommand` and the updated sleep/alarm composer
    contracts.
  - Targeted `TestInsightsPageBrowser` (Chromium, dark/light × 1280/760,
    saved-file CSP).
  - `go test ./internal/wsi18n ./internal/wsmeta ./internal/wsinsights
    ./internal/wsrsrc` and the `cmd/ws-mcp` inventory test.
  - CSS budget and collision tests.
  - `npm run --prefix frontend verify`
  - `GOOS=windows go vet ./...`
- Full `go test ./internal/wsdashboard` fails only the nine fork-base
  tests. `TestTestwaitRatchet` fails only on its three fork-base wsawake
  entries.
- Measured file operations:
  - Options: 0 per request, 0 runner calls.
  - Rejected reply: 0 report file operations and 0 index writes.
  - Successful LLM report: one file create/write/close and 1 index WAL
    commit.
- Real generation, on an isolated probe daemon built from this branch with
  real HOME and scratch cache/config roots; the live daemon was untouched:
  - Report `33cb76ef036d4d9403a67deef33152ad`: Personal Full, 7d,
    machine-wide (16 workspaces), codex / gpt-6.1-sol / medium.
  - Ephemeral log `ep_37ff86fa0b4981f5`: succeeded, `pure_one_shot`, role
    `insights`, input 78,479 / output 4,023 tokens, 110.1 s.
  - The index row records the same tokens (cache read/write 0) and 433,058
    bytes.
  - The drawer's estimate before spending was 74.7K input tokens with an
    8K output cap.
  - Its Shareable download has 0 session refs, 0 quotes and 0 username
    hits.
  - A first claude attempt (`ep_3bca07ad7d017abd`) failed after 1.7 s on
    the account's weekly quota, and the drawer showed the readable failure.
- Visual comparison (`/tmp/insights-captures/phase3/`):
  - compared report-{full,shareable}-{dark,light}-{1280,760} vs
    mockup-tab3-*: match. The report captures are the real LLM document
    with the `09ee4cb51` CSS/template applied to a copy, because stored
    reports are frozen. Static reports from the rebuilt binary confirm the
    same rendering.
  - compared drawer-llm-{dark,light}-{1280,760} vs mockup-tab2-drawer-*:
    match.
- Lite review: `review-paths/3a09708b-01-findings.md` reported 0 Critical
  and 5 Important findings; all five were fixed in `943ee4f49`.

Decisions:

- The private identity bridge is an optional in-process interface. It does
  not widen the HTTP agent snapshot.
- Quoted figure captions are rejected rather than grounded.
- Zero-count keyword rows are skipped only in the rendered report; the
  frozen snapshot keeps them.

Not done (minor, outside this ticket's decisions):

- Numbers render without thousands separators. The formatter is shared
  with the grounding validator.
- The narrative follows `workflow.lang` as T11 requires. When it is unset,
  the narrative was English inside a Korean UI.
- Mockup-only affordances are not built: keep/hold/cut chips, the cost
  tile, and a headline/body persona split.
- In a Full file, the in-page Shareable checkbox only previews. The
  server-side Shareable download is clean.


## Resolution (2026-12-06)

Two-layer Insights landed: Layer 1 RAM dashboard, static + grounded LLM HTML reports with gallery/viewer, /insights composer command; lite review findings fixed.
