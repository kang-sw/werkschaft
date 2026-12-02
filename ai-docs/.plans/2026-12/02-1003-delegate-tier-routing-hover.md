# Plan: Tier routing playbook descriptions, hover tooltip (Option A), and inspector description block (Option C)

## Scope & Settled Decisions (`(1989)=a`, `(1993)=a+note`)
1. **Data source (T0 backwards-compatible)**:
   - Add concise English `description:` frontmatter field to all 26 playbooks under `agents-plugin-wsflow/rsrc/`.
   - Parse `description` in `wsrsrc.PlaybookMeta` and `PlaybookTierRole`.
   - Add Korean translations in `wsi18n` for dashboard display (falling back to the frontmatter English description if a translation is missing).
   - Expose optional `description` field on `dashboardTierNode` in `GET /api/config/tier-routing`.
   - Keep `agents-plugin-wsflow/manifest.json` and any mirrored resource hashes/tests in sync per `ai-docs/manuals/wsflow-mirroring.md`.
2. **Hover tooltip (Option A)**:
   - Reference approved mockup `ai-docs/assets/mockups/261202/tier-routing-playbook-hover/index.html` (commit `58ee2c062`).
   - On `.node.kind-role` hover, show a lightweight tooltip containing role name + tier badge + 1–2 line description.
   - `pointer-events: none`, aligned bottom/top left 8px to the node, immediately suppressed when entering `[data-port]` or dragging, and closed immediately on click.
3. **Click inspector description block (Option C partial adoption)**:
   - When a role node is clicked, render a clean playbook description block directly below the `aside.insp` header.

## Constraints & Manuals
- Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`, `ai-docs/manuals/config-settings-ui.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-typescript.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing matching paths.
- Keep interactive hover/render paths off file I/O.
- NEVER run `go test` locally on Windows; run Go tests/builds on `w5090` via `D:/sys_lock.sh remote w5090 run <who> <min> --sync '<worktree>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`.
- Do NOT add any `Co-Authored-By` trailer to commits.

## Verification
- Go tests covering `wsrsrc` frontmatter parsing, `wsi18n` translations, `/api/config/tier-routing` `description` field, and wsflow manifest integrity on `w5090`.
- Frontend build (`npm run build` if TS generated assets are touched) and JS/UI tests for hover suppression and `aside.insp` description block.
- Commit cleanly on `impl/develop/tier-routing-playbook-hover` using `ws/git.commit`.
