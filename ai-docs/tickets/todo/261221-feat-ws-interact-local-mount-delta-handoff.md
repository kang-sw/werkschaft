---
title: "로컬 폴더 마운트·전체화면 격리 뷰·델타 저장 및 에이전트 핸드오프 코어"
related:
  261221-feat-ws-interact-thin-uikit-and-authoring: "follow-up thin UI kit & authoring guide"
---

# Local folder mount, fullscreen isolated view, delta persistence and agent handoff core

## Background

Owner decision (17)=a cuts an overbuilt interactive-viewer platform to a slim
Local-First pair: this ticket is the UI-agnostic core; the optional thin UI kit
and authoring guide follow in
`261221-feat-ws-interact-thin-uikit-and-authoring` (blocked-by this ticket).

Empirical downstream audit (Autolabel_TGV): 5 distinct visual review galleries
in 3 weeks, plus 2 more galleries observed in `D:/Temp/`:

- 4/5 were 100% offline local-disk data; 5/5 worked on local snapshots
  (AutoLAB 400-hole Pilot #1 fetched locally in ~10s, 1.88 MB total:
  400 JPEGs 1.11 MB, `data.js` 724 KB, `index.html` 82.8 KB / 2,299 lines).
- 0/5 needed a daemon-side Goja backend (even the 68,312-hole SEC-261215 case
  used agent Python pre-aggregation + browser JS).
- Real pain on throwaway `file:///` HTML bundles: (1) broken read-only feedback
  loop (no click -> agent delta), (2) detached orphaned browser tab outside the
  Whiteboard trail, (3) ~87% repeated boilerplate per gallery (measured on
  2,299 lines: 51.3% CSS 1,179L, 23.1% lightbox/zoom-pan/
  brightness-contrast/keyboard/helpers ~530L, 12.6% shell ~290L, only 13%
  ~300L domain logic), (4) large-folder `data.js` inlining friction.

Local-First (`ws:interact`) also serves general UI mockups (A/B option picking
with click-to-handoff), generated report/figure QA, and offline
benchmark/diff reviews, while keeping a clean `source.kind` provider seam so a
future remote on-demand pagination source (50k+ remote datasets) is T0-additive
without rewriting the card surface, sandbox bridge, delta store, handoff, or
UI kit.

All `internal/...` paths below are relative to `agents-plugin-tool/` unless
they start with `agents-plugin-wsflow/`, `scripts/` or `ai-docs/`.

## Decisions

Confirmed by Owner decision (17)=a. Only confirmed items are recorded here;
everything unconfirmed lives in `## Open Decision Queue` below.

- **(01) Dedicated dashboard interactive view from a Whiteboard topic card.**
  A topic card carries an inline launcher; opening it shows the mounted bundle
  in a full-viewport view. Remote Chat shows only a compact read-only
  summary/status for the same mount.
- **(05) Both bundle shapes.** Support ad-hoc agent-authored HTML bundles and
  reusable repo-tracked HTML templates through the same mount.
- **(13) Decoupled 2-layer architecture.** The UI-agnostic daemon runtime and
  host bridge (this ticket) are separate from the optional UI kit (follow-up
  ticket), with a clean provider extension seam for future remote on-demand
  pagination behind `source.kind`.
- **(14) Sandboxed local folder read + keyed delta persistence.** Zero-copy
  read of the mounted local folder, plus an optimized keyed delta UI-state
  helper — no full-file dump or full-list reload on every check (AhnLab V3-safe
  I/O discipline; see `## Constraints`).
- **(17) Slim Local-First scope.** Cut ~85-90% of the overbuilt platform scope
  and ship as 2 slim tickets: this core mount + fullscreen + delta + handoff
  ticket, then the optional thin UI kit + authoring guide ticket.

Rejected:

- External HTTP connectors & repo connector blueprints — the agent already
  holds credentials and pulls snapshots locally in seconds; deferred cleanly
  behind a future `source.kind` provider seam if >50k remote pagination demand
  emerges.
- Local wscred PAT vault & connector consent UX.
- Daemon-embedded Goja backend JS runtime — 0/5 real cases needed it; agent
  Python + browser V8 suffice.
- Closed declarative XML UI DSL (`<ws:interact>`/`<i:*>` compiler & expression
  engine) — replaced by standard HTML/CSS/JS inside an opaque-origin sandboxed
  iframe + optional thin UI kit.
- External-write 1.5s hold-to-confirm modal — the card never mutates external
  servers or workspace source directly; the agent executes downstream writes
  under existing approval flows.
- Mandatory virtual grid framework in v1 — native CSS grid +
  `loading="lazy"` measured instant at 400 crops; a virtualizer is deferred
  unless >1,000+ visible DOM cards prove needed.

## Constraints

Manuals (read before implementing; `ai-docs/manuals/<name>.md`):

- `shipped-surface-boundary.md` — every emitted string/tool surface ships
  downstream; keep the mount/handoff surfaces minimal and versioned.
- `ws-mcp.md` — MCP operational runbook for the new Tier-2 mount tool.
- `release-compatibility.md` (T0) — additive-only fields; no schema bump.
- `performance.md` — AhnLab V3-safe: zero-copy mount (no zip/copy of the local
  folder), bounded hot RAM cache with lazy cold access, append-only coalesced
  delta flush, no whole-file rewrite on a check/patch.
- `testing.md` — unified wait criteria (`wstestutil.Wait`-family), the
  `TestTestwaitRatchet`, and `TestWindowsTestStaticGuards` OS/CI parity; no new
  unbaselined timer/sleep sites.
- `dashboard-style.md` — borderless Material tonal surface system for the
  launcher card and overlay host chrome.
- `frontend-authoring.md` — zero-framework strict vanilla TS, single
  Read-Compute-Write scheduler, bounded residency, `hidden`=zero-work, no
  `generated/` committed.
- `live-ui-workflow.md` — FE-first live-source loop for the card/overlay work.

Compatibility boundary: this ticket must stay T0 patch-compatible with old
binaries. It observes (does not change) these verified seams:

- `internal/wswhiteboard/store.go:296,335` (TopicDoc, State);
  `entries.go:33-69` (Entry); `commands.go:32` + `acceptance_test.go:131,240`
  (wb:panel attrs strict); `panel_src.go:30-31,54-176` (ReadPanelSource root
  confinement & symlink/junction guard); `mockup.go:40-44,113-160`
  (CollectMockupBundle snapshot zip — explicitly NOT used for zero-copy mount);
  `board_db.go:22,164-213` (schema_version=1);
  `board_db_import.go:160-166` (rejects schema != 1, ignores unknown JSON);
  `board_db_holds_test.go:120-127,255-265` (additive table T0 proof);
  `entry_json.go:9-42` (Entry unknown-field round-trip preservation T0 proof);
  `internal/mcp/whiteboard_tools.go:171,240-260`.
- `internal/wsdashboard/daemon_http.go:43,88,207-212` (mux + accessGuard +
  /overlay-sandbox); `access.go:20-55,224,260-285` (deny-by-default guard);
  `localhost_auth.go:95-128` (accessExempt);
  `fs_capability.go:118,201-229,260-329` (shape-only previewCapability + HMAC
  validation + 404 + capRefused + capCORS + CSP);
  `mockup_route.go:138-205` (mintMockCapability, fsMockCSP);
  `overlay_sandbox.go:8-19` + `frontend/src/ws-overlay-broker.ts:14,29`
  (full-viewport sandboxed overlay + wsOverlayBoot);
  `internal/wswhiteboard/render.go:465-505` (inert placeholder, frameSandbox
  without allow-same-origin);
  `internal/wsdashboard/assets/dashboard-frames.js:92-149`;
  `internal/wswhiteboard/assets/doc-frame.js:2-14,45`;
  `page_history_routes.go:286-290`.
- `internal/wsinbox/inbox.go:162-243,364-390` (Entry JSON unknown-field T0);
  `inbox_drain.go:76`; `user_message.go:56-78,94-186` (Text() branch +
  scanEnvelopes verbatim kinds); `cron.go:26-49` (escape + render precedent);
  `cron_test.go:415-435` (T0 proof); `inbox_routes.go:582,623`.

## Prior Art

Reuse, do not reinvent: the capability-URL route shape from
`fs_capability.go:260-329` / `mockup_route.go:138-205`; the identical
deny-by-default HTTP guard (`access.go:20-55,224,260-285`); the full-viewport
sandboxed overlay pattern (`overlay_sandbox.go:8-19`,
`frontend/src/ws-overlay-broker.ts:14,29`, `render.go:465-505`); the
root-confinement + symlink/junction guard of `panel_src.go:30-31,54-176`; and
the `<ws:cron>`-style additive wsinbox field + verbatim envelope-kind precedent
(`cron.go:26-49`, `cron_test.go:415-435`, `user_message.go:56-78,94-186`).
`CollectMockupBundle` (`mockup.go:40-44,113-160`, snapshot zip) is explicitly
NOT used: the mount is zero-copy.

## Contract Sketches (literal)

### 1. MCP tool `ws/interact.mount` (Tier 2, on-demand)

```json
{
  "tool": "ws/interact.mount",
  "input": {
    "source": { "kind": "local-dir", "root": "D:/Temp/gallery-400", "entry": "index.html" },
    "topic": "AutoLAB 400-hole Pilot #1 visual review",
    "title": "400-hole crop review",
    "recap": "Agent-aggregated crops; click/tag the bad holes and hand off.",
    "session_key": "<caller session key>"
  },
  "output": {
    "mount_id": "mnt_01J...",
    "entry_id": "ent_01J...",
    "panel_id": "pnl_01J...",
    "status": "mounted"
  }
}
```

`source` is an extensible provider union keyed by `kind`; `local-dir` is the
v1 arm (`root`, optional `entry`, default `index.html`). A future remote arm
is additive and must not change this shape.

### 2. Capability URL + CSP

```text
/s/<reply-id>/interact/mount/<cap>/<relpath>
GET/HEAD-only, HMAC capability (<cap>), 404 on bad capability (no oracle).
Example: /s/<reply-id>/interact/mount/<cap>/index.html
         /s/<reply-id>/interact/mount/<cap>/crops/hole-0001.jpg
```

```http
Content-Security-Policy: default-src 'none'; script-src 'self' <mount-prefix>; style-src 'self' <mount-prefix> 'unsafe-inline'; img-src 'self' <mount-prefix> data: blob:; media-src 'self' <mount-prefix> data: blob:; connect-src <mount-prefix>; font-src 'self' <mount-prefix> data:; object-src 'none'; base-uri 'none'; form-action 'none'; sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox
```

`<mount-prefix>` is `/s/<reply-id>/interact/mount/<cap>`. The frame is
opaque-origin (`sandbox` without `allow-same-origin`); the in-frame page may
fetch only its own mount prefix (`connect-src <mount-prefix>`), which the
trusted host bridge serves. If the follow-up UI kit is served statically, its
assets are additionally allowed under `script-src`/`style-src` for that exact
static path only.

### 3. In-frame bridge API (`window.wsInteract`, host-mediated)

```ts
window.wsInteract = {
  state: {
    load(): Promise<{ items: Record<string, unknown>, handoffSeq: number, dirtySinceHandoff: number }>;
    patch(id: string, delta: Record<string, unknown> | null): Promise<{ rev: number, dirtySinceHandoff: number }>;
    patchBatch(entries: Array<{ id: string, delta: Record<string, unknown> | null }>): Promise<{ rev: number, dirtySinceHandoff: number }>;
    delete(id: string): Promise<{ rev: number, dirtySinceHandoff: number }>;
    reset(): Promise<{ rev: number, dirtySinceHandoff: number }>;
  },
  handoff(req: { summary?: string, counts?: Record<string, number>, scope?: "all" | "since_last_handoff" }): Promise<{ handoffSeq: number, feedbackPath: string, itemCount: number }>;
};
```

All writes go through the trusted host bridge to the host-owned delta store;
the frame never writes the mounted folder directly. `patch` with
`delta: null` clears the item's delta (same effect as `delete` for that id).

### 4. Append-only delta log + compacted feedback output

Host-owned store, one append-only JSONL per mount. Each line is one delta
operation (coalesced flush; never a whole-file rewrite):

```jsonl
{"rev":1,"op":"patch","id":"hole-0001","delta":{"verdict":"bad","note":"cracked edge"}}
{"rev":2,"op":"patch","id":"hole-0002","delta":{"verdict":"ok"}}
{"rev":3,"op":"patchBatch","entries":[{"id":"hole-0010","delta":{"brightness":120}},{"id":"hole-0011","delta":{"zoom":2.5}}]}
{"rev":4,"op":"delete","id":"hole-0002"}
{"rev":5,"op":"reset"}
```

On handoff the host compacts the log to `feedback-<seq>.jsonl` (one record
per currently-dirty item, plus the handoff header record):

```jsonl
{"record":"handoff","seq":1,"summary":"37 holes tagged","counts":{"bad":12,"ok":25}}
{"record":"item","id":"hole-0001","state":{"verdict":"bad","note":"cracked edge"}}
{"record":"item","id":"hole-0010","state":{"brightness":120}}
```

`handoffSeq` is host-allocated and monotonic per mount; `feedback-<seq>.jsonl`
is allocated by the host, never chosen by the frame.

### 5. Verbatim wsinbox handoff envelope

```xml
<ws:interact-handoff mount_id="mnt_01J..." title="400-hole crop review" seq="1" total_tagged="37" delta_since_last="37" feedback_path="D:/.../feedback-1.jsonl">
summary / counts JSON
</ws:interact-handoff>
```

Rendered as one verbatim envelope kind in `scanEnvelopes` (following the
`<ws:cron>` precedent, `cron.go:26-49`): attributes carry machine-readable
counters, the body carries the summary/counts JSON produced by the host from
the compacted feedback file.

### 6. Graceful expiry semantics

If the mounted local root (e.g. `D:/Temp/...`) is deleted after mounting, the
mount is expired, not broken:

- The capability route returns `410 Gone` for every relpath under that mount.
- The Whiteboard launcher card renders an "assets expired" status instead of
  the open action.
- Topic-stored handoff summaries and feedback records are preserved
  indefinitely; expiry never deletes the delta log or past feedback files.

```json
{ "mount_id": "mnt_01J...", "status": "expired", "expired_reason": "root-missing", "handoffSeq": 2 }
```

## Open Decision Queue

Last ID: (21) — shared numbering across this 2-ticket pair; this ticket
carries (18)-(20), and (21) lives in the follow-up UI-kit ticket.

- (18) [open] [announced] Ticket placement and clean branch replacement:
  replace the 5 unmerged heavy draft tickets (kept only on obsolete local
  branch `docs/ws-interact-tickets`) with 2 sequential `todo/` tickets on
  clean branch `docs/ws-interact-local-first` off `origin/develop` (no epic
  wrapper needed for a 2-ticket linear pair).
  Citation: (17)=a, ticket-conventions, rule.hub-role-boundary.
- (19) [open] [technical] Dedicated Tier-2 MCP mount tool + additive
  Entry/wsinbox fields over new `wb:panel` XML attributes or schema version
  bumps — preserves T0 patch compatibility across old binaries.
  Details: `ws/interact.mount` (Tier 2) with extensible `source.kind` provider
  union + additive `Entry.Interact` field (preserved by `entry_json.go:9-42`)
  + `<ws:cron>`-style `InteractHandoff` pointer field on `wsinbox.Entry`
  (`cron_test.go:415-435`) over adding `wb:panel` attributes (rejected by old
  parsers at `commands.go:32`, `acceptance_test.go:131,240`) or bumping
  `boardDBSchemaVersion != 1` (rejected at `board_db_import.go:160-162`).
- (20) [open] [technical] Capability-URL zero-copy read-only mount +
  host-mediated MessagePort writes over same-origin iframe or direct folder
  writes — enforces airtight security and AhnLab V3 I/O discipline.
  Details: GET/HEAD-only HMAC capability route
  (`/s/<reply-id>/interact/mount/<cap>/...`, cloned from `previewCapability`
  in `fs_capability.go:260-329` and `mockup_route.go:138-205`) with CSP locked
  to that mount (and opt-in static kit assets) inside an opaque-origin
  full-viewport iframe
  (`sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox"`, no
  `allow-same-origin`), routing all delta persistence (append-only JSONL in
  host-owned store) and handoff (host-allocated compacted
  `feedback-<seq>.jsonl` + monotonic `handoff_seq`) through the trusted host
  bridge over same-origin mounting or iframe-chosen write paths.

## Phases

### Phase 1: Daemon Mount Registry, Zero-Copy Capability Route, Keyed Delta Persistence Store, MCP `ws/interact.mount` & T0 wsinbox Handoff

Goal: the complete UI-agnostic server side — register a local folder, serve it
zero-copy under a capability URL, persist keyed deltas append-only, and hand
feedback back to the agent as a T0 envelope.

Scope:

- Mount registry: `mount_id`, `source.kind="local-dir"` (`root`, `entry`),
  topic/entry/panel linkage, expiry state; root confinement via the
  `ReadPanelSource` guard pattern (`panel_src.go:30-31,54-176`) — reject
  escapes and symlink/junction traversal outside `root`.
- Zero-copy capability route `/s/<reply-id>/interact/mount/<cap>/<relpath>`
  (GET/HEAD only, HMAC `previewCapability`-shape validation, 404/capRefused/
  capCORS semantics cloned from `fs_capability.go:118,201-229,260-329` and
  `mockup_route.go:138-205`); exact CSP from Contract Sketch 2; `410 Gone`
  once expired. No snapshot zip (`mockup.go:40-44,113-160`) is built.
- Keyed delta persistence store: in-RAM hot map + append-only JSONL log
  (Contract Sketch 4), coalesced flush, bounded residency; `load` returns the
  compacted current items, `dirtySinceHandoff` counts ids changed since the
  last handoff; handoff compacts to host-allocated `feedback-<seq>.jsonl`.
- MCP `ws/interact.mount` (Tier 2) per Contract Sketch 1, following
  `internal/mcp/whiteboard_tools.go:171,240-260`; additive `Entry.Interact`
  (`entry_json.go:9-42` round-trip) and additive wsinbox `InteractHandoff`
  pointer field; verbatim `<ws:interact-handoff>` envelope (Contract
  Sketch 5) via the `cron.go:26-49` render precedent. No `wb:panel` attribute
  and no `boardDBSchemaVersion` bump (T0; see (19)).

Verification:

- Go tests on the remote Linux host (per `testing.md` wait criteria, no new
  timer/sleep sites): capability accept/reject (404, no oracle), relpath
  escape + symlink guard, zero-copy (served bytes never copied), delta
  patch/patchBatch/delete/reset + `dirtySinceHandoff` accounting, compaction
  to `feedback-<seq>.jsonl`, monotonic `handoff_seq`, expiry `410 Gone` with
  preserved feedback.
- T0 proofs: old-shape `Entry`/wsinbox JSON round-trips the new additive
  fields untouched (`entry_json.go:9-42`, `inbox.go:162-243,364-390`,
  `cron_test.go:415-435` patterns); board schema stays `1`
  (`board_db.go:22,164-213`).
- `gofmt -l` / `go vet` clean for touched packages.

### Phase 2: Whiteboard Launcher Card, Full-Viewport Opaque-Origin Overlay Host, Isolated Keyboard Focus & `window.wsInteract` Client Bridge

Goal: the visible surface — launch from a topic card, browse the bundle
fullscreen-isolated, and mutate state only through the host bridge.

Scope:

- Whiteboard launcher card on the topic (`store.go:296,335`,
  `entries.go:33-69`): inline launcher button + mount status
  (`mounted` / `expired` per Contract Sketch 6) + last handoff summary;
  Remote Chat renders only the compact read-only summary/status (decision
  (01)). The card is an inert placeholder in board render
  (`render.go:465-505`), never an inline same-origin frame.
- Full-viewport opaque-origin overlay host cloned from
  `overlay_sandbox.go:8-19` + `ws-overlay-broker.ts:14,29`
  (`wsOverlayBoot`): `sandbox="allow-scripts allow-popups
  allow-popups-to-escape-sandbox"`, no `allow-same-origin`; served under the
  deny-by-default guard (`daemon_http.go:43,88,207-212`, `access.go:20-55`).
- Isolated keyboard focus: keys typed in the frame (e.g. `<-`/`->`/`Esc`
  gallery navigation owned by the bundle) never leak to dashboard/whiteboard
  shortcuts, and dashboard shortcuts never reach the frame; focus returns to
  the launcher card on close.
- `window.wsInteract` client bridge (Contract Sketch 3) over host-mediated
  MessagePort: `state.load/patch/patchBatch/delete/reset` and
  `handoff(...)` with the exact signatures above. The opaque frame holds no
  write capability of its own.
- Graceful expiry in UI (Contract Sketch 6): missing root flips the launcher
  to "assets expired" and the overlay route to `410 Gone`, while stored
  handoff summaries/feedback remain visible.

Verification:

- Targeted (untagged) frontend/Go tests for the card, overlay host, focus
  isolation, and bridge round-trip against the Phase 1 store — fast gates
  first per local frontend policy; no unfiltered browser suites.
- Manual dogfood: mount the AutoLAB 400-crop local snapshot, tag several
  items, hand off, and confirm the agent receives exactly one
  `<ws:interact-handoff>` envelope with the compacted feedback file; then
  delete the local root and confirm the "assets expired" card state.
