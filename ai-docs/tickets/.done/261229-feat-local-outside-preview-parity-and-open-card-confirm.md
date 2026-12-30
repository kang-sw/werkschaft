---
title: 로컬 소유자 외부 프리뷰·전역 갤러리(T1) 정상화 및 에이전트 open_card 1클릭 확인 카드
related:
  261229-feat-outside-static-webcard-isolation-and-lifecycle: sibling local/Electron outside-root ticket from whiteboard topic static-site-card-mount
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 90bedaa63bb135b5
sage-review-completeness-reviewed: 90bedaa63bb135b5
promoted: 2026-12-29
completed: 2026-12-30
---

# Local-Owner Outside-Root Preview & Global Gallery Parity (T1) and Agent `open_card` 1-Click Confirmation Card

## Background

Even though local loopback and Electron sessions already run as the local owner, four non-webcard outside-root preview gaps remain, alongside agent-initiated card opening:
1. Opening an outside-root HTML/HTM file in the file-view tab falls back to raw source text because the `fsViewURL` redirect checks `ownRootFile`; SVG already takes the sandboxed image response branch.
2. Outside-root Markdown files strip relative links and images in both preview cards (`TextTargets` empty) and file-view tabs (`fileViewTargets` omits outside targets/`OutsideImage`).
3. The preview UI's `OPAQUE`/`takes()` extension filter blocks formats already handled in-root or by the browser (PDF and common audio/video); outside PDF also lacks a server mint branch and displays misleading "not in workspace root" error copy.
4. Outside-root previews cannot be pinned or restored in the global gallery (blocked client-side by `!d.out`, rejected server-side by `validatePreviewData`, and tied to a session's `Project` for minting).
5. `ws/session.open_card` rejects outside-root paths outright instead of letting a local owner explicitly confirm and open the target with one click.

Owner decisions on whiteboard topic `static-site-card-mount` (`(7760)=a`, `(10462)=a`, `(10465)=a`, plus active `[rubber-stamp]` ON for low-risk placement and technical defaults) authorize closing these local-owner preview/gallery gaps while preserving strict LAN/PWA root containment, keeping `global-panels.json` at `schema_version = 1` (T1), and adding a path-only 1-click confirmation card for agent-initiated outside `open_card` requests with anti-automation guards.

## Decisions

- **Local-owner outside-root preview & file-tab parity (`(7760)=a`, `(10465)=a`):**
  - **File-view tab HTML/HTM rendering:** When `file_route.go` serves an outside-root HTML/HTM file to a verified local owner (`d.fileViewer(r).owner`), mint a sandboxed `oview` capability grant and redirect/render in the sandboxed viewer instead of serving raw text.
  - **Outside-root Markdown relative links & images:** Enable owner-only resolution of relative links and images against the Markdown file's directory in both outside preview cards (`fs_outside.go` `TextTargets`) and file-view tabs (`file_route.go` `fileViewTargets` / `OutsideImage`, leveraging loopback `image_route.go`).
  - **Preview extension filter & error copy:** Relax `preview.js` `OPAQUE`/`takes()` filtering for formats already supported by the server/browser (PDF, server-supported audio/video) while keeping unsupported binary formats (office docs, archives, fonts) routed cleanly without regressing in-root links; replace misleading root-only error copy (keeping i18n keys in sync).
  - **Wide-folder single-file guard preserved (low-risk security default settled under active rubber-stamp):** Keep `wideFolder` single-file-only (`g.Only = true` in `fs_outside.go`) for direct files inside volume roots, `$HOME`, or direct `$HOME` children (e.g., `~/Downloads/demo.html`) so one downloaded HTML file cannot read sibling files across `~/Downloads`, while files inside subdirectories (`~/Downloads/site/index.html`) retain directory-scoped relative asset loading.
  - **Strict LAN/PWA containment preserved:** Zero relaxation for remote/LAN/PWA viewers (`localViewer` on mint & serve, redeem-time viewer re-evaluation, `capRefused`/`capCORS`/sandbox CSP, zero capability tokens or absolute paths in shared streams/markup). Outside-root file editing remains out of scope.
  - *Rejected:* Enabling outside-root editing; granting directory-wide relative asset access for files sitting directly in `$HOME` or `~/Downloads`; exposing outside previews to LAN/PWA clients.
- **Global gallery outside-preview persistence via T1-safe `preview_outside` kind (`(7760)=a`, `(10465)=a`, kind name settled under active rubber-stamp):**
  - Keep the primary wsmeta schema and the `global-panels.json` fallback at version `1` (NEVER bump to `schema_version = 2`, which triggers the T3 read-only guard on older binaries).
  - Persist `preview_outside` global entries with ONLY an opaque ref and optional line; canonical paths and display metadata reside in the separate local-only mapping required by (10479). Never store absolute paths, path-derived titles, source workspace or capability tokens in global panel entries. Verified in `global_panels.go` that the existing v1 loader and saver preserve unknown kinds and field values across load+save, with JSON compaction/reformatting (T1-safe).
  - Add an owner-only non-session-bound localhost mint route (`localViewer && sameOrigin && d.fileViewer(r).owner`) so pinned `preview_outside` global gallery entries restore across sessions and daemon restarts without requiring a session `Project`. Remote LAN/PWA clients receive a clean refusal/unavailable state with zero absolute path exposure.
  - *Rejected:* Bumping `global-panels.json` `schema_version` to 2 (forbidden T3 boundary); persisting capability tokens on disk; storing `out: true` inside existing `kind: "preview"` where older binaries' `validatePreviewData` rejects writes.
- **Agent `ws/session.open_card` outside-root 1-click confirmation card (`(10462)=a`, `(10465)=a`):**
  - When an open top-level hosted lead calls `ws/session.open_card` with a valid existing outside-root path (still rejecting NUL/oversized/network/device paths and credential locations, final-component symlinks and all tilde-prefixed input under (10480)), store a bounded TTL pending confirmation item in the card-open hub (`request_id`, canonical resolved path, target kind, optional line, lead identity, expiry).
  - Emit ONLY `{ request_id, kind: "confirm", focus }` over the shared `"card-open"` SSE stream — ZERO absolute paths on the shared stream so remote LAN/PWA viewers cannot observe local paths. Older `WsCardOpen` pages safely ignore unknown `kind: "confirm"` (verified in `card-open-classic.mjs`), and existing asset-id opt-in prevents stale-page consumption.
  - Localhost clients receiving `kind: "confirm"` fetch display metadata (resolved path, file/dir kind) from a localhost-only endpoint gated by `localViewer && sameOrigin && d.fileViewer(r).owner` (refused for LAN/PWA) and render a compact path-only confirmation card (no file contents loaded yet) with one-click Open and Dismiss actions.
  - On owner confirmation click, consume the one-shot `request_id`, re-verify symlink resolution against the originally confirmed path (`errCardOpenMoved` pattern if moved/swapped), and open the target through the existing file-preview or directory-Explorer contract, as confirmed in (10480), independently of static-site mounting.
  - Return an additive non-error MCP tool status `pending_user_confirmation` alongside existing `delivered` | `queued` (updating `internal/mcp/testdata/tools_golden.json` and `tools_generated.go`).
  - *Rejected:* Reusing `RequestDaemonConfirmation` as-is (auto-approves under standing grants and pauses companion phone flows); sending absolute paths over the shared SSE stream.
- **Mandatory 3-layer anti-automation guard on the 1-click confirm card (`(10462)=a`, `(10465)=a`, low-risk defense stack settled under active rubber-stamp):**
  - Because `daemon.ui` executes clicks inside the user's own browser tab (inheriting `localViewer` and session cookie), local-owner HTTP checks alone do NOT block an agent from clicking the confirmation button. Enforce ALL THREE layers:
    1. Apply `data-ws-dom-exclude="1"` on the confirm card root and action buttons (enforced by `daemon_dom_ui.go`, `dashboard-daemon-bridge-frame.js`, and `daemon_guide.go`).
    2. Require `e.isTrusted === true` in the client click handler (matching `dashboard-daemon-confirm.js`) so synthetic `.click()` calls are ignored.
    3. Add the confirm metadata/approve/dismiss HTTP paths to `isDaemonCurlForbiddenPath` (`daemon_curl.go`) in addition to `fileViewer(r).owner` exclusion.
  - *Documented residual boundary:* Opt-in OS-level `computer_use` (gotto-hando) or external Playwright/CDP driving a logged-in browser produces OS-trusted input that no server-side check can distinguish from human clicks.
- **Compatibility Tier (`T0/T1`, zero T3 bump — `(10465)=a`):**
  - `global-panels.json` `preview_outside` kind: **T1** (metadata/fallback schemas stay `1`; old binaries preserve unknown kinds and field values, with serialization differences; opaque references prevent older-binary LAN path exposure under (10479), with paths retained in the separate private store).
  - `ws/session.open_card` `pending_user_confirmation` status and SSE `kind: "confirm"`: **T0/T1 additive** (old `WsCardOpen` drops unknown kind; agents consume `status` text).
  - Record new cross-version rows in `ai-docs/manuals/release-compatibility.md` Scenario Sheet.

- (10484) [technical] Auto-confirmed from both reviews' autonomous privacy-projection findings: keep `preview_outside` paths, path-derived titles and source-workspace values out of shared global-panels SSE payloads and non-owner GET responses. Send a generic unavailable placeholder for that kind; eligible owner clients hydrate display/path metadata from the owner-gated GET after updates. Use RAM-backed projections without request-path disk I/O. Rejected: relying on mint-route refusal while broadcasting persisted panel data unchanged.
- (10485) [technical] Auto-confirmed from the design review's autonomous SVG/PDF finding: limit new file-tab `oview` redirects to HTML/HTM, preserve SVG's existing sandboxed image response, and implement outside PDF classification plus owner-only `application/pdf` serving as well as the client filter update. Rejected: rerouting SVG into a weaker script-capable viewer or assuming a client filter change adds outside PDF server support.
- (10486) [technical] Auto-confirmed from the design review's autonomous capability/lifecycle finding and completeness store/tool-source finding: use the existing local browse anchor `host0` for non-session owner preview capabilities across mint, serve, remint, PDF/media and Markdown-image paths; wire `preview_outside` through gallery restore/demotion, view-state and Ctrl+R mounts. Enable Markdown relative targets only when `!g.Only`. Keep pending confirms in a separate bounded TTL store through delivery and reload, deliver only to owner-eligible streams, and use an outside-aware delivery recheck. Add an explicit `preview_outside` validator, both-store round trips, and canonical toolsot regeneration. Rejected: a session-free mint with session-bound serving, bypassing wideFolder through image resolution, treating a remote delivery as confirmation completion, and accepting arbitrary custom-kind JSON for opaque-ref persistence.
- (10487) [technical] Auto-confirmed from the design review's autonomous confirmation diagnostics finding: apply `crossSiteFetch` refusal in addition to localhost/same-origin/owner checks, preserve path-free logging, and visibly resolve stale cards on expiry, already-consumed requests or `errCardOpenMoved`. Rejected: silent confirmation failures or routes protected only by loopback origin.

- (10479) [policy] Confirmed by Owner quote "10477,10479=a" and the lead's exact contract; supersedes the earlier path-in-preview_outside decision: global panel rows and global-panels.json contain only opaque preview_outside references and optional line, with no path, path-derived title, source workspace or capability token. Persist ref -> canonical path and optional display title in a separate local-only additive wsmeta table, keeping wsmeta.SchemaVersion=1, and a separate private 0600 fallback JSON file when d.meta==nil. Delete orphan mappings when a panel is removed. Older binaries preserve/project only opaque references, so downgrade LAN GET/SSE cannot expose outside paths; upgrade restores owner previews. New binaries keep the RAM-backed placeholder projections and hydrate metadata only through an owner-gated localhost GET. Rejected: raw paths in global panel Data and accepting downgrade-in-LAN path exposure. T1, fallback schema_version=1 and zero T3 bump remain fixed.
- (10480) [announced] Confirmed by lead under the active rubber-stamp: files use kind=preview; directories use kind=explorer through the existing local-owner Explorer, with no static-webcard dependency. Apply strict credential denial and final-component symlink refusal at request/queue and approval; refuse every tilde-prefixed agent path. Citation: internal/mcp/toolsot/13_session.d.ts#L78-L89, internal/wsdashboard/card_open_path.go#L76-L118 and the independent-sibling instruction.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Security & privacy invariants:**
  - Never put absolute outside-root paths on shared SSE streams or remote/shared markup. Persist only opaque refs in global panel entries; keep canonical paths/display metadata in the separate local-only store under (10479); never persist capability URLs/tokens or publish them on shared streams/markup.
  - Never allow `daemon.ui`, `daemon.guide`, synthetic DOM `.click()`, or `daemon.curl` to approve the `open_card` outside confirmation card.
  - Never relax LAN/PWA root containment or bypass `localViewer` + `fileViewer(r).owner` + redeem-time viewer re-checks.
  - Never bump `global-panels.json` `schema_version` above `1`.
- **Verification & compatibility hygiene:**
  - Keep `internal/mcp/testdata/tools_golden.json` and `tools_generated.go` regenerated and passing golden tests.
  - Update `ai-docs/manuals/release-compatibility.md` Scenario Sheet for `preview_outside` and `open_card` `pending_user_confirmation` / `kind: "confirm"`.
  - Follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` unified wait criteria (no raw sleeps or new ratchet baselines).

## Agreed Contracts & Interfaces

### 1. Global Panel Store T1 Entry Shape (Metadata and JSON Fallback Version 1)

```json
{
  "id": "<panel-id>",
  "kind": "preview_outside",
  "data": {
    "ref": "<opaque-id>",
    "line": 12
  }
}
```

- Global panel persistence contains no absolute path, path-derived title, source workspace or capability token. Any top-level title is generic; actual display metadata stays local-only.
- A separate additive local-only wsmeta table maps ref to canonical path and optional display title; wsmeta.SchemaVersion remains 1. With d.meta==nil use a separate 0600 local-only fallback JSON file. Neither mapping surface is exposed by the old global-panel loader/projector.
- Delete orphan ref mappings on panel removal. At owner pin time, create the opaque ref and private path/title mapping through an operation gated by localViewer, sameOrigin, fileViewer(r).owner and crossSiteFetch refusal; explicitly forbid daemon.curl on any separate mapping-creation route. Load mappings into RAM at startup and sweep or ignore mappings no longer referenced by a panel, including panels removed by an older binary; owner-only metadata hydration and shared projections perform no request-path disk I/O.
- Old binaries preserve the opaque preview_outside entry and can project only the ref, including in LAN mode. Re-upgrade restores local-owner previews from the retained private mapping. Test both SQLite and fallback downgrade/save/re-upgrade paths.
- Restore via non-session owner-only mint/serve/remint routes; shared GET/SSE carry generic placeholders/opaque refs while owner-gated localhost GET hydrates path/display metadata from RAM.

### 2. `ws/session.open_card` Outside Confirmation Protocol (T0/T1 Additive)

```text
MCP ws/session.open_card return status:
  "delivered" | "queued" | "pending_user_confirmation"

Shared SSE "card-open" event payload (zero paths):
  { "request_id": "<id>", "kind": "confirm", "focus": <bool> }

Localhost owner-only HTTP endpoints (localViewer + sameOrigin + fileViewer(r).owner + crossSiteFetch refusal + isDaemonCurlForbiddenPath):
  GET  confirm metadata (?request_id=<id>) -> { request_id, resolved_path, target_kind: "file"|"dir", line? }
  POST confirm approve  ({ request_id })   -> one-shot consume, re-check symlink resolution (errCardOpenMoved),
                                             return approved target only to requesting owner client;
                                             that client opens preview/file or Explorer/dir
  POST confirm dismiss  ({ request_id })   -> one-shot consume and discard
```

### 3. Confirm Card Anti-Automation DOM Contract

```html
<div data-ws-dom-exclude="1" ...>
  <!-- path-only display of resolved_path; no content loaded before click -->
  <button data-ws-dom-exclude="1" ...>Open</button>
  <button data-ws-dom-exclude="1" ...>Dismiss</button>
</div>
```

```js
// Click handler enforces trusted user gesture (matching dashboard-daemon-confirm.js):
if (!e || e.isTrusted !== true) return;
```

### 4. Non-Session Preview and Pending Confirmation Lifecycle

- Non-session owner capabilities use the existing `host0` local-browse anchor consistently through mint, ocap/oview serving, PDF/media, remint and Markdown-image resolution; no live session Project is required. Preserve local-owner, origin, redeem-time and sandbox checks.
- An explicit `preview_outside` validator accepts only opaque ref and optional line; reject raw paths, path-derived titles, source workspace, capability URLs/tokens and unexpected fields. Actual path/title live in a separate local-only additive wsmeta table or 0600 private fallback JSON, with RAM hydration and orphan deletion on panel removal. Test both persistence modes including old-binary unknown-kind save and re-upgrade recovery (10479).
- Global-panel shared SSE contains a generic `preview_outside` placeholder without path, path-derived title or source workspace. Non-owner GET returns the same unavailable projection. Owner-eligible GET hydrates metadata after shared updates; all projections use the RAM snapshot. Test both GET and SSE with LAN/PWA viewers and owner recovery.
- Preserve the `wideFolder` file-only grant: relative Markdown TextTargets and image resolution are enabled only when `!g.Only`, and must not widen the grant through the separate OutsideImage route.
- Pending outside confirmations live separately from delivered card-open events. Reuse the existing 30-minute card-open TTL and 16-item per-lead bound, retaining pending state across page reload until approve/dismiss/expiry. Session close or lead handoff invalidates the pending entries. Only owner-eligible streams receive/settle confirm delivery; a LAN/PWA-only subscriber cannot consume it. Use an outside-aware path/lead recheck rather than the current in-root-only delivery check.
- After one-shot approval, return the approved path/kind/line only in the owner-gated approve response; the requesting owner client opens the existing preview/Explorer flow. Do not republish an ordinary path-bearing card-open event to shared SSE.
- Metadata, approve and dismiss require `localViewer && sameOrigin && d.fileViewer(r).owner`, reject `crossSiteFetch`, and are forbidden to daemon.curl. Route names are implementation placement under this fixed gate. Keep paths out of logs. On expiry, already-consumed requests or moved paths, show a visible diagnostic and remove the stale card.
- Files open existing preview cards and directories open the existing local-owner Explorer. At queue and approve apply strict credential denial and final-component symlink refusal, and refuse all tilde-prefixed agent inputs (10480). No dependency on the sibling static-site implementation is authorized.

## Verified Source Facts

- Normal global panel persistence uses `wsmeta` SQLite rows; the `d.meta == nil` fallback is `<dir>/global-panels.json`, not `global_panels.json`. The fallback schema guard and metadata schema both stay at version 1. Evidence: agents-plugin-tool/internal/wsdashboard/global_panels.go#L150-L154, agents-plugin-tool/internal/wsdashboard/global_panels.go#L323-L390, agents-plugin-tool/internal/wsdashboard/global_panels.go#L452-L483, agents-plugin-tool/internal/wsmeta/store_schema.go#L557-L571.
- Global panel GET responses currently include full panel data; `localViewer` controls the writable flag, and mutation snapshots are published unchanged to the shared global-panels SSE stream. Evidence: agents-plugin-tool/internal/wsdashboard/global_panels_http.go#L72-L106, agents-plugin-tool/internal/wsdashboard/global_panels.go#L186-L233, agents-plugin-tool/internal/wsdashboard/global_panels.go#L486-L492, agents-plugin-tool/internal/wsdashboard/sse_stream.go#L287-L294.
- Unknown kinds and field maps survive existing load/save paths semantically, with JSON compaction/reformatting; existing preservation tests use an unknown field on scratchpad, so a preview_outside kind round trip still needs its own coverage. Evidence: agents-plugin-tool/internal/wsdashboard/global_panels.go#L392-L406, agents-plugin-tool/internal/wsdashboard/global_panels.go#L452-L483, agents-plugin-tool/internal/wsdashboard/global_panels.go#L733-L761, agents-plugin-tool/internal/wsdashboard/global_panels_test.go#L330-L400.
- File-view SVG already takes the image response branch with sandbox CSP. Only HTML/HTM takes the `ownRootFile`-gated redirect. Outside Markdown uses empty TextTargets; outside minting has audio/video branches but no PDF branch. Evidence: agents-plugin-tool/internal/wsdashboard/file_route.go#L260-L265, agents-plugin-tool/internal/wsdashboard/file_route.go#L289-L303, agents-plugin-tool/internal/wsdashboard/fs_outside.go#L403-L436.
- Outside capability MACs, serve and remint routes currently depend on the session reply ID and project. The outside grant mint is POST-only; file-view HTML redirect uses an existing GET path. Evidence: agents-plugin-tool/internal/wsdashboard/fs_outside.go#L246-L256, agents-plugin-tool/internal/wsdashboard/fs_outside.go#L335-L351, agents-plugin-tool/internal/wsdashboard/fs_outside.go#L449-L458, agents-plugin-tool/internal/wsdashboard/fs_outside.go#L540-L545, agents-plugin-tool/internal/wsdashboard/file_route.go#L289-L295.
- `wideFolder` restricts file grants, while loopback `OutsideImage` serves outside images through a separate route. Evidence: agents-plugin-tool/internal/wsdashboard/fs_outside.go#L176-L193, agents-plugin-tool/internal/wsdashboard/fs_outside.go#L380-L380, agents-plugin-tool/internal/wsdashboard/image_route.go#L108-L124.
- The open-card hub currently fans events to matching-asset streams, removes delivered items, and applies the existing in-root recheck on stream delivery. Client deduplication is page-local. Evidence: agents-plugin-tool/internal/wsdashboard/card_open_hub.go#L139-L196, agents-plugin-tool/internal/wsdashboard/card_open_hub.go#L244-L267, agents-plugin-tool/internal/wsdashboard/card_open_stream.go#L26-L36, agents-plugin-tool/internal/wsdashboard/card_open_stream.go#L85-L85, agents-plugin-tool/frontend/src/card-open.ts#L68-L78.
- Existing agent path checks include credential denial and reject tilde-prefixed inputs. Existing path-free logging has an explicit test. The canonical MCP source declaration is `internal/mcp/toolsot/13_session.d.ts`, alongside generated/golden artifacts. Evidence: agents-plugin-tool/internal/wsdashboard/card_open_path.go#L38-L95, agents-plugin-tool/internal/wsdashboard/card_open_test.go#L604-L604, agents-plugin-tool/internal/mcp/toolsot/13_session.d.ts#L78-L78.
- Old client parsing rejects unknown confirm events; DOM exclusions, trusted-click precedent and daemon curl path exclusions exist. Evidence: agents-plugin-tool/frontend/src/card-open.ts#L31-L39, agents-plugin-tool/internal/wsdashboard/daemon_dom_ui.go#L262-L272, agents-plugin-tool/internal/wsdashboard/assets/dashboard-daemon-bridge-frame.js#L53-L53, agents-plugin-tool/internal/wsdashboard/assets/dashboard-daemon-confirm.js#L503-L503, agents-plugin-tool/internal/wsdashboard/daemon_curl.go#L96-L183.
- Existing verification seams include `fs_outside_test.go`, `file_route_test.go`, `global_panels_test.go`, `card_open_test.go`, `card_open_browser_test.go`, `session_open_card_test.go` and `frontend/src/card-open.test.ts`. These are source facts, not completed verification.

## Prior Decisions

- 1584e5ef9b6c (2026-12-27, commit): "A handoff to a terminal sets HandedOffAt with ClosedAt empty and never runs the lead-closed hook" — bearing: constrains
- 261210-feat-electron-ctrl-r-card-routing (2026-12-10, Decisions): "Global gallery panels of kind `preview`, `web`, and `explorer` reload like their session-card counterparts" — bearing: constrains
- 261204-feat-pinned-gallery-new-panel-and-3-section-rail (2026-12-04, commit): "Compatibility tier T0 transparent: global_panels and global_launch_presets are additive CREATE TABLE IF NOT EXISTS tables with wsmeta.SchemaVersion kept at 1" — bearing: supports
- 261204-feat-pinned-gallery-new-panel-and-3-section-rail (2026-12-04, commit): "RAM-first cache mirrors global_memos (0 disk/SQLite I/O on GET)" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/fs_outside.go; global_panels.go; card_open.go; agents-plugin-tool/internal/mcp/session_open_card.go; frontend/src/card-open.ts |
| scope.surface | cross-module | Dashboard outside capabilities, global gallery persistence/API/SSE and MCP session.open_card return contract |
| scope.new_public_symbol | yes | Proposed owner-only mint and confirmation routes and pending_user_confirmation MCP status |
| scope.new_type_contract | yes | preview_outside opaque ref plus local-only path mapping, kind confirm event and one-shot confirmation metadata/approve/dismiss bodies |
| scope.test_surface | existing | fs_outside_test.go; global_panels_test.go; card_open_test.go; card_open_browser_test.go; session_open_card_test.go; frontend/src/card-open.test.ts |
| complexity.reuse_points | confirmed | fileViewer; wideFolder; OutsideImage; global panel raw field maps; card-open hub; DOM exclusion and trusted-click guards |
| complexity.side_effect_risk | high | Phase 1 adds a local-only mapping store and changes capability lifetime, gallery data, stream projection and owner confirmation state |
| risk.correctness | high | Remint/serve must work across sessions and restarts while confirmations remain one-shot and symlink-checked |
| risk.fit | moderate | Extends existing outside-preview, gallery and open-card flows across Go and frontend modules |
| risk.test | high | Requires owner/LAN/agent privacy matrices, mixed-version persistence round trips and trusted versus synthetic browser clicks |
| risk.security_or_contract | high | Outside absolute paths, credential guards, agent confirmation bypass and T0/T1 store/MCP/SSE compatibility |

## Phases

### Phase 1: Local-Owner Outside Preview & Global Gallery (`preview_outside` T1) and `open_card` 1-Click Confirm Card

1. **Outside-root preview & file-tab parity (`internal/wsdashboard/` & `assets/`):**
   - In `file_route.go`, add the owner-only HTML/HTM `oview` redirect with same-origin/cross-site-fetch checks, preserving SVG's sandboxed image response. Add outside PDF classification and owner-only `application/pdf` serving; changing `OPAQUE` alone is insufficient.
   - In `fs_outside.go` and `file_route.go`, restore owner-only relative link/image resolution only when `!g.Only`; `OutsideImage` must not bypass `wideFolder` single-file scope. Apply consistent non-session `host0` support across mint, serve, remint, PDF/media and Markdown images.
   - In `preview.js` (and i18n assets), relax `OPAQUE`/`takes()` filtering for browser/server-supported PDF and audio/video formats without breaking in-root links, and replace misleading "not in workspace root" error copy.
2. **Global gallery T1 outside-preview persistence (`global_panels.go`, `fs_outside.go`, `cards-gallery-global.js`, `preview.js`):**
   - Implement (10479): persist only validated opaque ref/optional line in global panel entries, with actual canonical paths/display titles in a separate additive local-only wsmeta table or 0600 private fallback JSON; create ref mappings at pin time only under localViewer/sameOrigin/fileViewer.owner with crossSiteFetch refusal (and daemon.curl exclusion for separate routes), load mappings into RAM, delete orphans on removal and sweep/ignore downgrade-deleted panel mappings on startup. Keep both schemas at version 1 and zero persisted capability tokens. Implement non-session owner mint/serve/remint, owner hydration and GET/SSE privacy projections; wire `cards-gallery-global.js`, `cards-gallery-global-panels.js`, `cards-view-state.js` and `cards-mount.js` for restore/demotion and Ctrl+R parity.
   - Add primary wsmeta and JSON-fallback round-trip compatibility tests for `preview_outside`, unknown-field preservation and explicit-validator refusals; add remote GET/SSE no-path/title/source-workspace tests with owner hydration recovery.
3. **Agent `ws/session.open_card` 1-click confirmation card (`internal/mcp/session_open_card.go`, `card_open*.go`, `daemon_curl.go`, `WsCardOpen` / frontend):**
   - Implement the dedicated bounded pending store and owner-only delivery/reload lifecycle described in Contract 4, with outside-aware lead/path rechecks; emit path-free `{ request_id, kind: "confirm", focus }` over `"card-open"` SSE; return additive `status: "pending_user_confirmation"` from `ws/session.open_card` and update canonical `internal/mcp/toolsot/13_session.d.ts` descriptions and regenerate MCP artifacts (`tools_golden.json`, `tools_generated.go`).
   - Implement localhost owner-only confirm metadata, approve (one-shot + symlink re-verify `errCardOpenMoved`), and dismiss endpoints, adding them to `isDaemonCurlForbiddenPath`.
   - Render the path-only 1-click confirmation card in `WsCardOpen` with `data-ws-dom-exclude="1"` on root/buttons and `e.isTrusted === true` enforcement on click handlers.
4. **Compatibility & Verification:**
   - Add Scenario Sheet rows to `ai-docs/manuals/release-compatibility.md`, including (10479) opaque-reference downgrade/upgrade privacy and additive local-only persistence. Coordinate row edits with the independent sibling.
   - Go unit/integration tests covering: owner-only outside HTML `oview` redirect and Markdown relative links/images; `wideFolder` single-file preservation; both-store `preview_outside` T1 load/save + non-session mint/serve/remint/PDF/media + LAN GET/SSE projection and mint refusal; `open_card` outside pending confirmation, path-free SSE payload, symlink-moved (`errCardOpenMoved`) refusal, `daemon.curl` path refusal, `daemon.ui` DOM exclusion, pending TTL/reload/owner-vs-LAN delivery, wideFolder Markdown-image refusal, SVG sandbox preservation, (10480) credential/symlink/tilde/kind checks at both queue and approval, directory Explorer independent landing, opaque-ref downgrade LAN GET/SSE privacy, owner-only ref creation with daemon.curl refusal, mapping-orphan deletion including downgrade-deleted panels at startup, and upgrade restoration, and MCP golden/contract tests.
   - Frontend/browser tests verifying PDF/media preview rendering, accurate outside error copy, global gallery restore of `preview_outside` through private ref hydration, and `open_card` confirm card rejecting synthetic (`isTrusted === false`) clicks while opening the approved target on the requesting owner client after a trusted click, with no path-bearing approval event on shared SSE.

### Result (abc569f05e) - 2026-12-30

- Local owners can preview outside HTML, Markdown, PDF and supported media. Session-free `host0` grants survive session changes through reminting. Authenticated `/fs/ofile/` links keep the original Markdown grant, including single-file limits. SVG file tabs retain the image sandbox.
- Global `preview_outside` panels contain an opaque reference and optional line. Owner GET joins private metadata from RAM. SQLite and fallback JSON stay at version 1, with separate local mappings and orphan cleanup. Scenario Sheet Row 152 records T0/T1 against `v0.57.1` and lists 153 as the next row.
- Outside `session.open_card` requests return `pending_user_confirmation` without a path. Owner streams receive a path-free prompt. Approval rechecks the target and opens a preview or Explorer only on the approving page. The prompt and buttons exclude DOM automation, require a trusted click and block access via `daemon.curl`. OS-trusted external automation remains a limitation.
- Frontend build, typecheck, npm tests and contracts, package asset generation and drift check, MCP generation and golden checks, storage, localization, dashboard and static guards passed. All six opt-in Node cases passed separately in headless Chromium. Targeted race tests passed five times per package in wsmeta, mcp and wsdashboard. All 15 browser-tagged checks passed without skips. Cross-target Go vet passed for Darwin, Linux and Windows. No test or vet warnings. The two remote vet runs each emitted one SSH key exchange warning.
- Both stores exercised simulated legacy rewrites and recovery. Headless checks covered PDF bytes, fallback and simulated viewer selection, plus desktop shortcut dispatch. Native PDF rendering and native Electron were outside this verification.
- Full review of `44b8173ec9..6bc28eac17` identified a cross-session race. Commit `abc569f05e` checks the original pending request after validation, so closing a different lead cannot consume a valid decision. Six unrelated-close cases reproduced the bug on the earlier head. The repair passed all 12 close and reopen cases, 95 confirmation results, 475 race-test results, both affected browser tests and three static guards without skips. A fresh correctness reviewer confirmed the fix on the final code head. One minor performance note remains. Expired confirmations are rejected immediately on access, but an idle lead can retain up to 16 entries in memory until another access or close.
