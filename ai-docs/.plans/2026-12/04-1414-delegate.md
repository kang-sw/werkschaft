# Implementation Brief: Existing-UI Base Principle for `lead-mockup` & `mockup-writer`

## Context & Settled Decisions
- Owner approved `(03)=a` and `(04)=a` in whiteboard topic `lead-mockup-existing-ui-base`.
- Problem: `mockup-writer` already has permission and instructions to spawn a read-only `explore` subagent, yet it still tends to rebuild synthetic approximations of existing UI surfaces from scratch (causing layout/proportion drift from real production chrome).
- Target branch & checkout: `impl/develop/lead-mockup-existing-ui-base` in `D:\Workspace\Repos\.ws-worktrees\devenv\degrease-unadvised-nutcase` (parallel worktree mode; never touch root checkout or switch branches).

## Mandatory Reading Before Editing
Read all applicable manuals declared in `AGENTS.md` `### Implementation Conventions`:
1. `ai-docs/manuals/shipped-surface-boundary.md` — **Strict rule:** `lead-mockup.md` and `mockup-writer.md` are shipped to downstream projects. Zero references to `devenv`, `wsdashboard`, or repo-specific paths/frameworks.
2. `ai-docs/manuals/skill-authoring.md` — Concise, crisp, current-model-oriented prose; avoid bloated paragraphs or duplicate rules.
3. `ai-docs/manuals/wsflow-mirroring.md` — Follow exact rules for updating `agents-plugin-wsflow/rsrc/manifest.json` (hashes) and any mirrored files/contracts.
4. `ai-docs/manuals/release-compatibility.md` — Confirm T0 compatibility (prompt/playbook text + manifest hash only; no breaking wire/schema/config changes).
5. `ai-docs/manuals/testing.md` — If adding or updating Go tests under `agents-plugin-tool/`.

## Exact Changes Required

### 1. `agents-plugin-wsflow/rsrc/lead-mockup/lead-mockup.md`
- In Step 1 (Clarify scope and mode) and Step 2 (Spawn `mockup-writer` task block):
  - Add `Base: existing (<target surface / known paths>) | greenfield` to the task block fields (alongside `Mode:` and `Target:`).
  - Clarify succinctly:
    - Use `Base: existing` whenever mocking edits, extensions, or variations of an existing UI surface, listing known template/component/stylesheet/token paths when available (or naming the target surface so `mockup-writer` can locate them via `explore`).
    - Use `Base: greenfield` only for brand-new surfaces with no existing production UI to base on.

### 2. `agents-plugin-wsflow/rsrc/mockup-writer/mockup-writer.md`
- Refine `## Research` (and add concise existing-base guidance without bloating the playbook):
  - **`Base: existing` principle:** When the task block specifies `Base: existing` (or modifies/extends an existing UI surface), start from the real production surface rather than rebuilding a synthetic lookalike from scratch. Extract or adapt the surface's real markup/template structure, design tokens, stylesheets, layout/viewport proportions, and untouched surrounding chrome into the sandboxed mockup folder, then layer only the proposed delta on top.
  - **Self-directed `explore` lookup:** If `Base: existing` omits or only partially lists the source/CSS/token paths, first spawn a read-only `explore` subagent (using the existing `explore` spawn idiom already in `mockup-writer.md`) to locate the exact UI files, stylesheets, design tokens, and viewport layout before authoring; read the located files directly as ground truth.
  - **`Base: greenfield` exemption:** When `Base: greenfield` is named, skip existing-surface lookup (still read any cited style guide or design-token files).
  - **Minimal-snapshot guardrail:** Because mockups live in Git-tracked `ai-docs/assets/mockups/YYMMDD/<topic>/` and must stay within the 256-file / 8 MiB sandbox bundle cap, copy or extract only the minimal shell, CSS rules/tokens, and small static assets needed to faithfully represent the target surface — never copy unrelated application code, `node_modules`, or large runtime bundles unless explicitly required by the mockup's stated verification goal.

### 3. Manifests, Synced Assets, and Tests
- Update `agents-plugin-wsflow/rsrc/manifest.json` (and run any manifest/mirror sync check defined in `wsflow-mirroring.md` so all checksums and bundle contracts pass).
- Check existing tests under `agents-plugin-wsflow/tests/` and `agents-plugin-tool/internal/wsrsrc/`, `internal/mcp/`, `internal/wspackage/`.
- Add focused, non-brittle test assertions covering:
  - `lead-mockup` renders the `Base: existing` / `greenfield` contract,
  - `mockup-writer` renders the existing-UI base guidance, `explore` lookup when paths are omitted, and minimal-snapshot guardrail (plus hosted `explore` idiom rendering if covered cleanly in existing playbook render tests).

## Constraints & Verification
- **No `Co-Authored-By:` trailer** on commits (non-Claude worker policy).
- **No local `go test`** (V3 antivirus policy).
  - Run local Python tests under `agents-plugin-wsflow/tests/` (fast, 1-3s).
  - Run targeted Go tests on `w5090`:
    ```bash
    bash D:/sys_lock.sh remote w5090 parallel-run lead-mockup-base 10 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\degrease-unadvised-nutcase' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test ./internal/wsrsrc/... ./internal/mcp/... ./internal/wspackage/...'
    ```
- Commit your changes cleanly on `impl/develop/lead-mockup-existing-ui-base` via `ws/git.commit` with `## AI Context` explaining the T0 rationale and design choices.
- **Stop boundary:** Do NOT merge into `develop`, do NOT push, and do NOT release the worktree. Return your `delegate-report` with commit SHA(s), changed files, and full verification output.
