---
title: "Ctrl+Space/Ctrl+K 중앙 커맨드 검색 · 미니 어시스턴트 채팅 팝업 리워크 (안 A+ 무변종 결합)"
---

# Unified Command Search and Mini-Assistant Chat

## Background

Replace the fragmented search sheet with one central command/search/chat popup. The default body is a small mini-assistant conversation, with quick matches above it; prefixes select explicit search domains. Search and chat share one input and retain the conversation when switching modes. The assistant belongs to the current lead and can read context and send a requested digest only to that lead.

Approved visual and Mount Map reference: [mockup v2](../../assets/mockups/261206/ctrl-k-command-chat/index.html), merged on develop at `1eb9eb0a4ac473b1d612e5425bf453669cf975ad`. Read its `index.html`, `prod-shell.css`, `ctrlk.css`, `app.js`, `mock-api.js`, and `mock-data.js` together. Fixture delays, fixture transcripts and browser harness persistence are demonstrations, not production architecture. Owner decisions below override demo drift.

## Decisions

### Confirmed Owner Decisions

- **(2542)=a — Hybrid plain text.** Default body is mini-assistant chat. Plain text without a leading prefix shows a top quick-match strip of 3–4 available matches, prioritizing whiteboard topic titles, while keeping chat below. Down then Enter jumps to a selected match; plain Enter sends to the small mini-assistant. A leading prefix switches the full body to VS Code-style search without destroying chat history. With fewer matches show the available matches; zero matches must still permit chat submission.
- **(2543)=a — Authoritative eight-prefix contract.** The table below overrides the minor `:` / `"` / `#` demo drift in mockup v2 (`b40047bca`). Do not adopt the demo's file/symbol combination as the file-content contract.
- **(2544)=a — Durable per-lead history and restricted mail.** Each lead has independent mini-assistant history in the daemon-hosted conversation ring/index. RAM-only `mailbox.history` is not the transcript store; `localStorage` holds input draft/UI state only. Enforce `to === id:<Parent.ReplyID>` server-side for the mini-assistant role. Reject other recipients, recipient arrays, and any `cc` or `bcc`, before fan-out or enqueue. Allow read-only `conv.board`, `conv.history`, and `conv.read` subject to existing visibility/privacy rules. Explicit requests to send a digest send immediately and show a sent-confirmation card only after success. Pure lookup questions never auto-mail; a one-click preview/send affordance may be offered. An error must not appear as a successful send.
- **(2547)=c — Option A+, zero new input/transcript visual variants.** Use the literal mount contracts below. Resolve `last explicit harness || current lead harness -> small` through `config.resolve_agent` / `tier_routing_resolve.go`, and persist harness choice in daemon SQLite. Replace the legacy first-available fallback for this mini-assistant path (`support.go:534–553`); unavailable harnesses yield an actionable error rather than silently choosing a different provider.
- **(2553)=ok plus Ctrl+Space Rebinding Directive (2026-12-06).** Mockup v2 is approved for visuals and Mount Map. Rebind **Ctrl+Space** to open/toggle the unified popup alongside Ctrl+K/Cmd+K through **one global shortcut owner**, across shell, settings, ticket-map, whiteboard and compact iframes. Exclude terminal/PTY focus. Retire/reroute the standalone `ws-ctrl-space` / `ctrl-space` path and update shortcut tests. Cmd+Space remains a system shortcut. Ignore composing/IME events and modified chords outside the approved bindings; one physical chord must cause one toggle.

| Prefix | Full-body search domain |
| --- | --- |
| `?` | Help cheat-sheet for these eight prefixes |
| `>` | Commands and settings actions |
| `@` | Current session whiteboard topics, panels and items |
| `:` | Jump to item ID `(2541)` or entry `e7657` |
| `#` | Global conversation FTS through `Daemon.ConvSearch`, including other sessions |
| `/` | Workspace file paths through `/fs/find` |
| `"` | File content through `/fs/search` |
| `!` | Tracker and audit through `/audit/search` and tracker APIs |

### Literal Mount Contracts

1. Single top bar: `window.WsInput.attach()` plus `window.WsCompactComposer`; reuse `.ccomp`, `.cc-well`, `.cc-input`, `.cc-send`/Stop, `.cc-harness`, `.cc-model`, `.cc-ctx`. The harness picker opens downward cleanly, without clipping by the modal. Preserve shared IME, editing, send and stop behavior.
2. Search rows: extract the renderer in `dashboard-composer-ucmd-card.js` and reuse `dashboard-composer-ucmd.css`: `.ucmd-list`, `.uc-item.ucmd-card`, `.uc-row`, `.uc-body`, `.ucmd-acts`. Decouple rendering from `#composer`, `rid`, command registry state and dispatch globals; inject row data/actions. Keep the original command popover behavior working through the same renderer.
3. Chat body: `<iframe src="/s/<mini-rid>?compact=1&hide_composer=1">`. Add `hide_composer=1` to suppress the duplicate inner composer and bridge outer submit, stop, harness/model controls and running/context state. Reuse `.conv` / `.msg` / `.bub` / `.d-turn`, `<ws:view>` and existing WS streaming as a single source. Validate frame origin/source and mini-session ownership before accepting bridge messages. Switching prefix, closing/reopening the popup or changing the selected lead must not mix histories or create duplicate sessions/listeners.
4. Persist explicit harness choice on the daemon, resolve the effective small tier using the lead's harness when no explicit selection exists, and hydrate it on reopen/restart. Retain ring/index history across daemon restart and harness switching. Stop uses the existing hosted cancellation path. Lifecycle creation/reuse, recovery and closure must be owned by the daemon and scoped to the owning lead, with serialized creation to avoid duplicate mini-rids.

### Compatibility Tier — T0 Transparent

This is additive T0, patch-eligible; no old-version boundary or unreadable history is authorized. Evidence baseline is this checkout at `eefb2ffe7`:

- **Additive query flag:** the existing reader constructs session page data with `Compact: r.URL.Query().Get("compact") == "1"` in `agents-plugin-tool/internal/wsdashboard/fragment_route.go:159`; `page_regions.go:66` documents compact layout and `assets/dashboard.tmpl:52` retains composer-bearing page layout. Add an optional hide-composer reader/writer flag without changing absent-flag behavior. Old servers ignore the unknown query key and still render a usable compact session (possibly with a duplicate composer); existing callers omit it and retain their layout. The new client writes the URL in the mount contract above. There is no persisted query migration.
- **Additive HTTP adapters:** `agents-plugin-tool/internal/wsdashboard/conv_host.go:75–112` defines search request/results and `:893–1029` reads the existing index; `:1032–1100` supplies history/read. New HTTP ConvSearch and mini-chat adapters reuse these readers and existing hosted ring writers/observers (`:228`, `:264`, `:345`). Existing routes and MCP `conv.search` (`internal/mcp/conv_tools.go:243–317`) retain request/result semantics. Old clients never call the added routes; an older daemon may return unsupported/404 to new UI, which must show a recoverable unavailable state. No existing route is repurposed.
- **Internal mini-role mail filter:** the current writer `agents-plugin-tool/internal/mcp/mailbox_tools.go:29–61` resolves session, parses fan-out at `:39–44`, and addresses/enqueues mail; therefore guard the new mini role **before** fan-out. Existing ordinary callers keep their current scope and schema. `internal/mcp/conv_tools.go:79–106` reads live access flags; `conv_tools_companion.go:26,116` supplies board reads. Add role-scoped read access without broadening ordinary callers or changing those existing flags. Role identity/Parent.ReplyID come from trusted hosted records, never a caller-supplied recipient or role.
- **Storage direction:** existing support selection writer `internal/wsagent/support.go:273–289` uses `SetSupportLast`, reader `:224–237` loads it, and `:92–94` declares it machine-wide. Add per-lead mini state in an isolated additive SQLite namespace/table; do not repurpose or overwrite the existing support selection blob. Old binaries do not read/write the new namespace; reopening the new version reads it and the retained conversation ring/index. Existing histories remain readable. Implementation must demonstrate this downgrade/reopen scenario and cite final writer/reader lines; any destructive shared-store rewrite invalidates this T0 assessment.

## Verified Source Map

Coordinates are evidence, not mandatory edit locations. Re-run symbol searches before implementation because the target branch can advance. Asset paths below are under `agents-plugin-tool/internal/wsdashboard/assets/` unless qualified otherwise.

| Surface | Evidence and implication |
| --- | --- |
| Input controller | `ws-input.js:614–629,780–805,854`: shared keyboard/IME controller, teardown and export |
| Compact composer | `dashboard-compact-composer.js:256–285,502–510`: input, send, harness/model and callbacks; `.css:11,45,71,119–164`: shared layout/compact session selectors |
| Command rows | `dashboard-composer-ucmd-card.js:41–90`: row DOM and actions currently close over command state; `dashboard-composer-ucmd.js:24,415,490,762,813`: rid state, composer anchor, list, renderer call, command fetch; `.css:456`: shared list |
| Transcript | `dashboard-conversation.css:10–35,330–331`, `dashboard-conv-turns.css:2–22,112–126`: shared transcript, bubbles, tool turns and sandboxed views |
| Template and assets | `dashboard.tmpl:200–203,226–227,416,490`: old search slot/drawer and shared transcript; `../pages.go:711`: WsInput and compact composer bundling; `../fragment_route.go:159`: compact query reader |
| Tracker integration | `dashboard-tracker.js:336,381,540–545`: search body and tracker search adapter; `tracker.css:91–124`: old multi-cell palette layout |
| Search backends | `../conv_host.go:893–1029`: indexed global search; `../audit_routes.go:399`: audit search handler; `../fs_routes.go:33`, `../fs_search.go:179–204`: workspace candidates, find and content handlers. These are session-scoped `/s/<rid>/...` routes, not unrestricted filesystem endpoints |
| Harness and read tools | `../../wsagent/support.go:224–289,534–553`; `../../mcp/tier_routing_resolve.go:21–62`: harness/lead-aware tier resolution; `../../mcp/conv_tools.go:79–124`: read authorization/dispatch; `../../mcp/conv_tools_companion.go:116`: board reader |
| Locales | `agents-plugin-tool/internal/wsi18n/tables/{en,ko,ja,de,ru,it,zh-Hans,fr,pt-BR,es,zh-Hant}.json`: verified eleven tables |

### Obsolete Code Retirement — Seven Stale Defects

1. **Top-pulled search drawer ownership:** replace the popup entry/mount and persisted open path in `dashboard-drawer.js:15–27,79–108,133` and `dashboard.tmpl:226–227` with the central modal. Preserve unrelated gallery/tracker functions; remove dead search handles/styles/state only after callers migrate.
2. **Five-cell legacy palette instead of prefix domains:** retire the old board/content/tracker/file/note layout in `tracker.css:91–124` and palette-specific mount wiring in `tracker-mount.js:494–502`. Preserve reusable search/navigation helpers and tracker item search.
3. **Rendered-board search used as conversation search:** `dashboard-tracker-palette.js:1,32–108` only scans the rendered rail/current board and inert templates; `tracker-search.js:43–60` ranks those rows. Keep appropriate board quick-match reuse, but replace its use for global history with `ConvSearch`; do not treat DOM text as a cross-session FTS source.
4. **Competing Ctrl+K owners:** consolidate `tracker-search.js:430–436` / `tracker-mount.js:491–493`, `dashboard-shell-bridge.js:338–347`, `dashboard-tracker-palette.js:319–323`, and `dashboard-ticketmap.js:1167–1173`. These are matcher/mount, shell forwarding, pre-mount pending-open and ticket-map interception paths, not four interchangeable copies. `shell-host.js:805` from earlier discussion is not a file in this checkout; the live shell owner is the bridge. Remove duplicated global interception and retain bounded iframe forwarding to the one owner.
5. **Compact-frame refusal and missing composer-free bridge:** `dashboard-tracker-palette.js:307–310` returns early for compact; `dashboard-drawer.js:15–16` intentionally does not mount there; `dashboard-compact-composer.css:119–164` still styles the inner composer. Replace that refusal with forwarding to the global owner and implement `hide_composer=1` without forking the transcript.
6. **First-available/global support fallback:** `agents-plugin-tool/internal/wsagent/support.go:92–94,534–553` uses machine-wide last selection then first available. The mini-assistant must use per-lead persisted explicit choice or current lead harness resolved to small, without changing unrelated support-store semantics.
7. **Orphaned Ctrl+Space hook and contradictory tests:** `dashboard-shell-bridge.js:115–125` consumes Ctrl+Space and dispatches `ws-ctrl-space`; repository-wide exact-string search finds **no live event consumer**. Live transport consumers still exist: bridge `:208,270`, `dashboard-frames.js:735–736`; emitters are `dashboard-settings.js:362–366` and `agents-plugin-tool/internal/wswhiteboard/assets/doc-frame.js:510–516`; `dashboard-conversation-frames.js:8–12` permits forwarding. Reroute these transports to the unified owner (preserve visibility/source validation), remove the standalone custom-event dispatch and dead whitelist/event branches after migration. Update `testdata/search-palette.test.cjs:97–122` (false Ctrl+Space assertions at `:106,114`), `../shell_frame_test.go:351–356`, and `testdata/companion-shortcut.test.cjs:132–147` so they assert unified toggling, not an unconsumed event. Keep the separate companion shortcut working.

## Constraints

- Applicable AGENTS.md Implementation Conventions for implementation: `ai-docs/manuals/shipped-surface-boundary.md` (all tooling), `release-compatibility.md` (internal tooling), `ws-mcp.md` (MCP), `performance.md` and `testing.md` (all tooling), `dashboard-style.md` (dashboard/whiteboard assets and mockups), `frontend-typescript.md` (new frontend modules/generated integration). Read them before editing matching paths. This ticket changes no skill, convention or config catalog; if implementation expands there, load the additional matching manual first.
- 40,960 B per-file soft limit; split cohesive modules rather than adding another large fragment. LF-only text. New independent frontend modules/pure logic use strict TypeScript ESM in `agents-plugin-tool/frontend/src/`; compile through the established pipeline and keep generated output untracked.
- Borderless Material tonal surfaces, canonical tokens and `--z-modal:70`; no copied input/transcript visual variants. Minimal modal layout glue is allowed. Approved mockup supplies geometry/interaction reference; the style manual governs final styling.
- `performance.md`: memory-first state, retained daemon conversation ring/index for transcript (conversation data), SQLite for durable mini session mapping/harness choice (structured metadata). **0 file operations on interactive keystrokes**: no per-key disk scan, transcript reread, process spawn or SQLite reopen. Reuse cached workspace candidates/content and existing indexed search; measure file operations separately for keystrokes, query dispatch, explicit send, persistence/recovery and harness change. Do not claim existing file-content handlers are automatically I/O-free.
- `testing.md`: event-driven synchronization with bounded CI-aware waits; no fixed sleeps to establish ordering. Join/cancel spawned work during cleanup. Keep timing measurements in the timing lane.
- Eleven-locale i18n parity for labels, prefix help, empty/loading/error states, send confirmations and accessibility strings. Preserve existing permissions, workspace filesystem scope and unlisted-session visibility. Mini-role tool restrictions must be enforced at execution time, including direct tool calls and Code Mode, not merely by hiding tools or prompting the model.
- Scope excludes a new transcript renderer, broad support-system redesign, unrelated tracker replacement, new workflow skills and a new compatibility boundary. All owner choices are settled; ready promotion and Sage combined review are the next lead-owned steps.

## Phases

### Phase 1: Backend APIs, Mini-Assistant Lifecycle, Harness Resolution and Own-Lead Mail Guard

Implement additive authenticated HTTP adapters for global ConvSearch and per-lead mini-chat lifecycle/send/stop/history/harness controls. Reuse daemon-hosted sessions and ring/index; persist lead-to-mini mapping and explicit harness in SQLite without changing existing support blobs. Resolve small tier through the canonical resolver. Serialize create/recover/switch operations, preserve history and isolate two leads. Return structured unavailable/error state for unsupported or unavailable harness/routes rather than silently falling back. Make ownership validation apply on every operation, including restart recovery.

Enforce the mini-role read-only tool policy and strict own-lead-only mail guard before fan-out/delivery: exact scalar recipient only, no arrays/cc/bcc, trusted Parent.ReplyID. Allow board/history/read through existing visibility rules. Explicit digest request sends immediately; pure lookup performs no mail mutation. Keep ordinary mailbox users unchanged.

Verification: Go unit and race tests for two leads, concurrent creation, daemon restart/reopen, harness precedence/persistence/unavailability, history continuity, cancellation and authorization. Include allowed own-parent mail and rejection of other/stable/remote recipients, arrays, cc/bcc, forged role/parent/session and Code Mode bypass attempts; assert zero enqueue on rejection. Cover read access and hidden sessions. Record final T0 readers/writers and old/new/reopen evidence. UI integration follows in Phase 2; no new transcript UI here.

### Phase 2: Single Shortcut Owner, Compact Iframe Bridge and Extracted Command Cards

Depends on Phase 1 session/ownership contracts. Route Ctrl+Space and Ctrl/Cmd+K from shell, settings, ticket-map and whiteboard/compact frames to one owner, with terminal/PTY, IME and hidden/stale frame exclusions. Update the complete transport graph and tests in retirement item 7. Remove competing global owners including the pre-mount pending path; retain a single pending open until the modal is ready. Preserve existing standalone tracker navigation and unrelated shortcuts.

Add optional `hide_composer=1`, using the exact compact iframe mount, and bridge submit/stop/harness/context/running state to the outer shared composer. Avoid duplicate handlers/WS subscriptions after close/reopen and lead changes. Extract and inject the command-card renderer so existing command popover and new search results use one implementation with the same classes/styles.

Verification: Node shortcut/renderer fixtures, Go frame/template tests, and Chromium coverage across all frame contexts. Assert exactly one toggle per chord, editor availability, terminal pass-through, IME exclusion, validated frame messages, default compact behavior without the flag, no duplicate composer with it, streaming `<ws:view>` and tool turns, stop and reconnect. Regress original command run/edit actions after extraction.

### Phase 3: Unified Central Modal, Eight Prefixes, Hybrid Matches, Legacy Retirement and Verification

Depends on Phases 1–2. Mount the approved central modal using Option A+ with zero new input/transcript variants. Default to chat, render 3–4 quick matches with topic-title priority, and preserve Down+Enter versus plain Enter behavior. Implement all eight authoritative prefix adapters and jumps to topics/panels/items/entries, files, conversation hits and tracker/audit events. Keep history while switching modes; support empty/loading/error/no-results states, keyboard selection, Escape close, focus containment/restoration and responsive light/dark layout. Prevent stale async results from overwriting a newer query, prefix or selected lead.

Finish all seven retirement items and remove orphan search-only markup/CSS/state while keeping independent tracker, gallery and companion behavior. Implement requested digest confirmation/optional preview through shared transcript facilities. Persist only draft/UI state in localStorage. Complete all eleven translations.

Verification and acceptance:

- Run focused Go unit tests and `go test -race` for changed MCP/agent/dashboard packages; run `go test ./internal/wsi18n` from `agents-plugin-tool`, frontend `npm run verify` and `node build.mjs --check`, plus affected Node fixtures. Record commands/results and baseline failures separately.
- Chromium E2E covers all eight prefixes against real adapters, cross-session ConvSearch, current-lead board scope, `(2541)`/`e7657` jumps, workspace paths/content, tracker/audit, stale-query cancellation and empty/error cases. Exercise hybrid priority, Enter semantics, lead switching, independent restart-persistent histories/harness choice, digest explicit-send/no-auto-mail, stop, reconnect, every shortcut context and focus restoration.
- Capture the implemented modal and approved mockup v2 **side by side** in matching light/dark viewports, covering chat, quick strip, full prefix search, downward harness picker, running/Stop, tool turns/`<ws:view>` and sent card. Compare Mount Map composition and geometry; report any intentional differences required by authoritative prefix/shortcut decisions. Test narrow viewport clipping and keyboard accessibility.
- Measure the interactive file-operation budget and assert zero per-key file operations; verify LF and file-size constraints. Search for obsolete `ws-ctrl-space` consumers/dispatch and duplicated shortcut owners after retirement; retain only intentional transport aliases if needed, each forwarding to the same owner with tests. Completion requires evidence for every retirement item and T0 scenario, not just a screenshot.
