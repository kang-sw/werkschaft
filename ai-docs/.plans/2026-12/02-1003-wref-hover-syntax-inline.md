# Plan: ws:wref topic+panel syntax, hover summary popover, and Option B inline topic highlight

## Scope & Settled Decisions
1. **Topic + panel reference syntax (`(1990)=a`, T0 backwards-compatible)**:
   - Extend `<ws:wref>` parsing in `agents-plugin-tool/internal/wswhiteboard/wref.go` (`ParseReference`) to accept the `(topic, panel)` attribute combination (e.g. `<ws:wref topic="rollout" panel="state"/>`, plus paired custom text `<ws:wref topic="rollout" panel="state">custom</ws:wref>`).
   - Extend `NewReferenceLookup` with a `(topic, panelName) -> PanelID` index so named panels resolve reliably to their target panel.
   - Default rendered label for self-closing `<ws:wref topic="..." panel="..."/>`: `<topic title> · <panel name>` (e.g. `토픽명 · state`).
   - Update `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (and sync any required manifest/mirror per `ai-docs/manuals/wsflow-mirroring.md`) to document `topic`+`panel` AND add a clear authoring note: write `<ws:wref .../>` as bare markup, NOT wrapped in backticks (wrapping it in backticks renders it as literal `<code>` text).
2. **Hover summary popover (`(1991)=a`)**:
   - Works for all `<ws:wref>` kinds (`q`, `p`, `topic+panel`, `topic`, `e`) across both whiteboard panels/logs and chat messages.
   - Lookup path: DOM-first in-memory lookup on the `/s/<id>` shared page, falling back to a lightweight in-memory daemon endpoint (`GET /s/<id>/board/ref`) for lazy/closed topics and older entries, with client-side caching. Zero file I/O on hover (follow `ai-docs/manuals/performance.md`).
   - UI: singleton floating popover mounted on `document.body` (following `.icapsule-pop` / `.dw .pop` styling per `ai-docs/manuals/dashboard-style.md`, ~120ms hover delay, viewport clamping and vertical flip).
3. **Topic inline highlight styling (`(1996)=b`)**:
   - Follow approved mockup `ai-docs/assets/mockups/261202/wref-topic-inline-highlight/index.html` (commit `72e53198b`, Option B).
   - Switch `<ws:wref topic="..."/>`, `<ws:wref topic="..." panel="..."/>`, and long paired labels to `display: inline` + `box-decoration-break: clone` so multi-word Korean/English labels wrap naturally across lines; keep short numeric references (`q`, `p`, `e`) as compact pills.
   - Option B styling: calm violet tint (~10–12%) + subtle underline (`text-underline-offset: 3px`) at rest, strengthened tint/underline on hover; insert `\u2060` word joiner between inline tag icon and first character to prevent orphan icons at line wrap; CJK-friendly line-height (1.65–1.72) and subtle vertical padding (`0.04–0.05em`) to prevent wrap overlap.

## Constraints & Manuals
- Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-typescript.md` (if TS modules apply), and `ai-docs/manuals/testing.md` before editing matching paths.
- Keep live state in memory; zero file touches on hover or interactive rendering.
- NEVER run `go test` locally on Windows (AhnLab V3 false positive); run Go tests/builds on `w5090` via `D:/sys_lock.sh remote w5090 run <who> <min> --sync '<worktree>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`.
- Do NOT add any `Co-Authored-By` trailer to commits.

## Verification
- Go unit/HTTP tests for `wref.go`, `GET /s/<id>/board/ref`, and wsflow/manifest tests on `w5090`.
- Frontend build (`npm run build` if TS generated assets are touched) and JS/browser tests covering syntax rendering, inline wrap/word-joiner, DOM-first + endpoint fallback hover preview.
- Commit cleanly on `impl/develop/wref-hover-syntax-inline` using `ws/git.commit`.
