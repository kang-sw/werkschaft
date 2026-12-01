# Brief: Companion Unread Normal-Message Popup Icon (Option C)

## Outcome
Implement a small clickable unread-message popup icon anchored to the **right of the Companion's 3D laptop** whenever the Companion Brain sends unread **normal messages** (strictly excluding tool calls / tool results / system events), matching the owner-approved **Option C — Tail Speech-Bubble Pop** mockup.

## Approved Visual Reference (Mandatory Side-by-Side LOOK Match)
- Mockup path: `ai-docs/assets/mockups/261201/companion-unread-popup-icon/index.html`
- Owner decision `(66)=c`: **Option C — 꼬리 말풍선 노티 (`Tail Speech-Bubble`)**
- Inspect Option C in the mockup carefully and perform an explicit side-by-side LOOK check against its CSS tokens, borderless tonal styling (`ai-docs/manuals/dashboard-style.md`), 26px rounded speech bubble with left-pointing SVG tail toward the laptop lid, chat-bubble icon + tabular unread count (`1..9`, `9+`), 2-cycle arrival pulse animation (`prefers-reduced-motion` respected), hover lift, and Korean tooltip (`안 읽은 컴패니언 메시지 N건 · Shift+Space`).

## Backend Requirements (Go, RAM-only, T0 Transparent)
- Inspect `agents-plugin-tool/internal/wsdashboard/` (companion Brain routes, `/rail/events` WebSocket stream, `companion_phone*.go`, `companion_messenger_ring.go`) and `agents-plugin-tool/internal/wslive/ring.go`.
- Track unread normal assistant replies for the Companion Brain session in **daemon RAM only** (zero extra file I/O per `ai-docs/manuals/performance.md`, matching `companion_messenger_ring.go:25`).
- **Strictly filter to normal messages**: count only non-empty assistant `reply` items (`Kind == "reply"` or equivalent normal text reply semantics in `wslive/ring.go`); **never** count `tools` (tool calls / tool results), thinking-only blocks, or system/lifecycle events.
- Expose Brain unread count in initial companion snapshot / Brain status AND push updates over the existing `/rail/events` stream so the popup icon appears immediately even before the user has ever opened the Brain iframe, and stays synchronized across browser tabs.
- Add a lightweight RAM-only mark-read endpoint (e.g. `POST /api/companion/brain/read` or additive handler) that advances the Brain session's in-memory read cursor and broadcasts `0` over `/rail/events`.
- Keep changes **T0 transparent** (additive JSON fields / optional route; old binaries ignore unknown fields cleanly). Record source-backed T0 citations in `## AI Context`.

## Frontend Requirements
- Inspect `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion.css`, `dashboard-companion-stage.js`, `dashboard-companion-stage-layout.js`, `dashboard-companion-stage-signals.js`, `dashboard-companion-messenger-control.js`, and `dashboard-stream.js`.
- Render the clickable Option C tail speech-bubble popup button anchored **to the right of the projected 3D laptop bounds** (`dashboard-companion-stage-layout.js:225`), clamped cleanly within the companion slot / rail bounds so it does not overlap the laptop hit-zone, bottom-left gear, resize grip, or bottom footer bar.
- Hide cleanly when `unread === 0`, or when the Companion/laptop is hidden or in `roam` mode.
- **No duplicate badge**: replace/suppress the old non-clickable dock unread badge (`dashboard-companion-stage.js:83`, `dashboard-companion.css:161`) in avatar/stage mode so only this laptop-side popup icon shows unread count; also route legacy phone `unreadClient` into this same popup icon when legacy mode is active.
- **Interaction & Read Semantics**:
  - Clicking the popup icon opens the Companion chat window and marks messages read.
  - Register the button in modal dimming pointer-events exclusion (`dashboard-companion.css:39`) and outside-pointerdown toggle-target exclusion (`dashboard-companion-stage-layout.js:806` / `dashboard-companion-messenger-control.js:403`).
  - Opening the Companion chat via any method (laptop click, popup icon click, or keyboard shortcut) marks Brain messages read.
  - While the Companion chat is open and `document.visibilityState === 'visible'`, newly arriving Brain replies are immediately marked read (no spurious unread icon while reading).

## Constraints & Verification
- Read all matching `AGENTS.md` convention manuals: `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/frontend-typescript.md`.
- Preserve LF line endings in edited JS/CSS assets.
- Avoid unnecessary conflicts with sibling branches modifying `dashboard-shell-bridge.js` / `dashboard-companion-vrm-props.js` (keep changes scoped strictly to the unread tracking + laptop-side popup icon).
- Add focused Go unit tests (`reply` vs `tools` filtering, mark-read cursor, `/rail/events` push, zero file I/O) and Node tests (Option C DOM/count formatting `9+`, clamping/anchoring right of laptop bounds, click-to-open + mark-read, visible-open auto-read, legacy fallback, no duplicate dock badge).
- Do NOT run local `go test` (AhnLab V3 false-positive). Run all verification EXCLUSIVELY on `w5090`:
  `bash D:/sys_lock.sh remote w5090 run companion-unread-popup 10 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/ascend-exhaust-enactment' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`
- Commit via `ws/git.commit` (`expected_branch: "impl/develop/companion-unread-popup"`) with `## AI Context` (include T0 citations, file-touch budget = 0, and side-by-side Option C mockup verification; keep your Claude model `Co-Authored-By` trailer). Do NOT merge or release the worktree. Return the `delegate-report` block.
