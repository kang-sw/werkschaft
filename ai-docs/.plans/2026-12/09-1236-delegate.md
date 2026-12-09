# Delegate Plan: Remote Chat PWA Group Sender Full Session Path

## Objective
In Remote Chat PWA and Desktop Drawer **group rooms** (`room.conv_kind === "group"`), show each agent's full session path (machine name / root folder / branch or worktree — Werkschaft's canonical session address format) **above** the agent's name on every agent message bubble, including daemon-hosted `display_only` room sync messages that currently bypass directory resolution and show only `sender_label` (e.g., `메인 · 11:53`).

## Compatibility
- Strictly **T0** (frontend UI-only; zero Go daemon, wire protocol, or Cloudflare relay changes).
- Do NOT alter `RoomSyncEventEnvelope` or strict `room-wire.ts` keys.

## Required Manuals
Read before editing:
- `ai-docs/manuals/frontend-typescript.md`
- `ai-docs/manuals/dashboard-style.md`
- `ai-docs/manuals/live-ui-workflow.md`

## Exact Specification

### 1. Canonical Session Path Formatter (`agents-plugin-tool/frontend/src/remote-chat/ui-strings.ts`)
- Preserve existing `memberContext(...)` output verbatim so DM/rail/list tests (`ui-dom.test.ts:103-109`) remain intact.
- Add a dedicated exported helper `memberSessionPath(member: MemberRef | undefined, contacts: ContactSession[], hosts: HostRecord[]): string`:
  1. Look up `contact = memberContact(member, contacts)` and `host = member ? hosts.find(h => h.host_id === member.host_id) : undefined`.
  2. Build non-empty trimmed segments in canonical order:
     - **Machine/host:** `host?.host_name?.trim()` — ALWAYS include when known (including when `host.is_local === true`), because in a cross-host group room local and remote agents share the same timeline and must both show their machine name symmetrically.
     - **Root folder / workspace:** `(contact?.workspace_name || contact?.dir_name || "").trim()`.
     - **Branch / worktree (when `contact` exists):**
       - If `!contact.is_root && contact.workspace_name && contact.dir_name && contact.dir_name.trim() !== contact.workspace_name.trim()`:
         - If `contact.branch_name?.trim()`: `${contact.branch_name.trim()} (${contact.dir_name.trim()})`
         - Else: `contact.dir_name.trim()`
       - Else (root checkout, same name, or plain folder):
         - If `contact.branch_name?.trim()`: `contact.branch_name.trim()`
  3. Join non-empty segments with `" / "`.
  4. Examples:
     - Root checkout: `C0000146 / devenv / develop`
     - Non-root worktree: `MacBook / devenv / impl/develop/wave2c (agent-zesty-refocus)`
     - Plain folder (no branch): `MacBook / notes`
     - Offline/stale contact not in `data.contacts`, host known: `C0000146`
     - Neither host nor contact known: `""`

### 2. Group Room Sender Resolution & Two-Line Above-Bubble Header (`ui-chat.ts`, `ui-styles.ts`)
- Fix the `display_only` bypass at `agents-plugin-tool/frontend/src/remote-chat/ui-chat.ts:63-68`:
  - For `message.role === "human"`: sender = `t("나")`, path = `""`.
  - For `message.role === "divider"` or gap markers: sender = `""`, path = `""`, `row.dataset.meta = ""`, `row.dataset.path = ""`.
  - For agent messages in **group rooms (`room.conv_kind === "group"`)**:
    - Resolve `member = message.host_id && message.session_reply_id ? { host_id: message.host_id, session_reply_id: message.session_reply_id } : undefined`.
    - `agentName`: `memberContact(member, data.contacts)?.session_label || message.sender_label || t("에이전트")`.
    - `sessionPath`: `member ? memberSessionPath(member, data.contacts, data.hosts) : (message.host_id ? (data.hosts.find(h => h.host_id === message.host_id)?.host_name?.trim() ?? "") : "")`.
    - Display **two stacked lines above the bubble**:
      - Line 1 (`.rc-msg-path`): `sessionPath` (omitted/hidden when empty) — smaller muted text (e.g. `10px`, soft/muted host-tinted or `--wb-muted-fg`, `overflow: hidden; text-overflow: ellipsis; white-space: nowrap`, full path in `title` tooltip).
      - Line 2 (`.rc-msg-meta`): `${agentName} · ${time}` — host-color tinted (`color-mix(in srgb, var(--rc-host-color) 65%, var(--wb-fg))`), sitting directly above the bubble.
  - For **1:1 DM (`room.conv_kind === "dm"`)**:
    - Keep single-line sender + time (no redundant path line above every DM bubble, since the DM header already shows the partner's host/workspace/branch).
- **DOM & CSS Layout Safety (zero overlap on 360px mobile & desktop drawer):**
  - Replace the single-line `position: absolute` `.rc-msg-row::before` pseudo-element approach with a clean flex-column layout inside `article.rc-msg-row` (e.g. `.rc-msg-head` [`.rc-msg-path` + `.rc-msg-meta`] above `.rc-msg-bubble` holding body + attachments + badges, with receipt cleanly below), OR an equivalent flow-based structure that guarantees:
    1. Zero vertical overlap with the previous bubble even on narrow mobile viewports (360–412px).
    2. `article.rc-msg-row` remains the keyed child of `.rc-messages` (`reconcileKeyedChildren`).
    3. `data-host-colored="true"` and `--rc-host-color` remain set on `article.rc-msg-row` (preserving `ui-forwarding.test.ts`).
    4. `row.dataset.meta` (`${sender} · ${time}`, or `""` for divider/gap), `row.dataset.path` (full path in group rooms, `""` otherwise), `row.title = message.ts`, and `aria-label` (including path when present) stay populated on `article.rc-msg-row`.
    5. Human bubbles stay right-aligned, system/divider/gap rows remain visually centered/clean without empty header chrome, Markdown rendering, attachments, stop-reason badges (`.rc-msg-badge`), and receipts work identically.
    6. Visual polish follows `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, crisp hierarchy, zero ugly hairlines).

### 3. Tests
- Add comprehensive unit tests in `agents-plugin-tool/frontend/src/remote-chat/ui-strings.test.ts` (or `ui-dom.test.ts`) for `memberSessionPath`:
  - Remote root checkout (`host / workspace / branch`)
  - Local root checkout (`host / workspace / branch` — includes local `host_name`!)
  - Non-root worktree (`host / workspace / branch (dir)`)
  - Plain folder without branch (`host / dir`)
  - Missing contact fallback (`host_name` only) and missing both (`""`)
- Add unit tests in `ui-room-mode.test.ts` and `ui-dom.test.ts` verifying:
  - Daemon-room `display_only` group message with `sender_label: "메인"` + `host_id` + `session_reply_id` renders the full path line ABOVE the agent name (`메인 · HH:MM`), for both local and remote hosts.
  - Fallback when contact is absent shows `host_name` above `sender_label · HH:MM`, and when both absent omits `.rc-msg-path`.
  - Human messages and 1:1 DM messages do NOT render a `.rc-msg-path` line.
  - Existing contracts (`ui-forwarding.test.ts` `--rc-host-color`, divider suppression in group rooms, gap markers, stop-reason badges) all pass.
- Update any existing DOM assertions in `ui-dom.test.ts` / `ui-room-mode.test.ts` (e.g., `row.textContent` vs `.rc-msg-bubble.textContent`) that depended on the old `::before` pseudo-element layout.

## Constraints
- LF line endings only; authored files <= 40,960 bytes; zero new `time.Sleep`/`time.After`.
- Do NOT stage or commit gitignored/generated files (`internal/wsdashboard/assets/generated/`, `site/remote/`).
- Strip all `WS_*` env vars when running Go tests.
- Commit cleanly on `impl/develop/pwa-group-sender-path` with `## AI Context` via `ws/git.commit`. Do NOT merge or push.

## Verification
1. `cd agents-plugin-tool/frontend && npm run verify`
2. `cd agents-plugin-tool/frontend && node build.mjs && node build.mjs --target=site` (verify both bundles compile cleanly; ensure `git status` shows no untracked/modified build artifacts committed)
3. Stripped-`WS_*` Go tests: `go test ./internal/wsdashboard -run 'TestRemoteChat|TestGeneratedAssets'` + `GOOS=windows GOARCH=amd64 go vet ./internal/wsdashboard` (and `GOOS=linux GOARCH=amd64 go vet ./internal/wsdashboard`)
4. Report exact test counts, commit SHA, modified files, and any visual/edge-case notes.
