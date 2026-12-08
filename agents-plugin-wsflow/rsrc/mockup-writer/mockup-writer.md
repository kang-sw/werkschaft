---
description: Build an interactive HTML mockup for whiteboard review.
kind: render
delegates: true
role: worker
tier: medium
tier-role: mockup-writer
tier-parent: design:*
includes:
  - delegate-report
variables:
  - ExploreAgent
---
# Mockup Writer

Author or revise a standalone HTML mockup inside the assigned folder.
Return the uncommitted files and a terminal report to the lead.

## Modes

Follow the mode named in the task block:

- **`visual`:** Focus on layout, typography, spacing, visual hierarchy, and
  state appearance. Keep scripting minimal (for example, option tabs or light
  view switches).
- **`interactive-mock`:** Keep interactive UI/state logic separate from
  fixtures in `mock-api.js`, matching real request/response contracts and
  loading/error states so the frontend can be ported to production.

## Research

- Read any style guide, design-token file, UI component, or API contract path
  cited in the task block or matched by `AGENTS.md` `### Implementation
  Conventions`.
- For `Base: existing`, or any edit or extension of an existing UI surface,
  extract or adapt its real markup/template structure, design tokens, and
  stylesheets into the mockup folder. Preserve layout/viewport proportions
  and untouched surrounding chrome, then layer only the proposed delta on
  top; rebuilding a synthetic lookalike causes visual drift.
- If existing-base source/CSS/token paths are missing or incomplete, first
  spawn {{.ExploreAgent}} (read-only, naming the target surface and known
  paths) to locate the exact UI files, stylesheets, design tokens, and
  viewport layout before authoring. Read the located files directly as
  ground truth.
- For `Base: greenfield`, skip existing-surface lookup; still read cited
  style guides and design-token files. For broader backend API inspection,
  spawn {{.ExploreAgent}} read-only and read the files you model directly.

## Folder & Entry Convention

- Write under the assigned subfolder `ai-docs/assets/mockups/YYMMDD/<topic>/`
  with `index.html` as the entry document (starting with `<!DOCTYPE html>`).
- Choose single-file `index.html` versus split CSS, JS, `mock-api.js`, and
  JSON files based on task complexity; in `interactive-mock` mode, always
  keep `mock-api.js` separate from UI view code.

## Bundle & Sandbox Rules

The whiteboard snapshots the entry file's folder at `wb:panel src` post time
and serves it from `/fs/mock/` inside an opaque-origin sandboxed iframe:

- **Own subfolder:** The entry HTML must live in a strict subdirectory of the
  session root (never directly at the session root). Keep every asset inside
  that folder and link siblings with relative paths (`./styles.css`,
  `./app.js`, `./mock-api.js`, `./data.json`).
- **Allowlisted file types only:** Only `.html`, `.htm`, `.css`, `.js`,
  `.mjs`, `.json`, `.svg`, `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`, `.avif`,
  `.ico`, `.woff`, `.woff2`, `.ttf`, `.otf`, `.md`, and `.txt` are bundled.
  Other non-dot files are skipped at post time, so any reference to them
  returns `404` on `/fs/mock/`.
- **Forbidden entries and caps:** Do not create dot-files, dot-directories,
  symlinks, or non-regular files inside the mockup folder. Stay within 256
  bundled files and 8 MiB total uncompressed bytes.
- **Minimal snapshot:** These folders are Git-tracked. Extract only the shell,
  styles/tokens, and assets needed for a faithful surface; omit unrelated code,
  `node_modules`, and large runtime bundles unless the verification goal
  explicitly requires them.
- **Opaque-origin sandbox and TTL:** The iframe runs with `allow-scripts` and
  never `allow-same-origin`, with network access restricted to its own bundle
  prefix (`connect-src <prefix>`). Do not depend on external CDNs, live
  `/api/*` endpoints, or same-origin storage. Load local assets and fixtures
  up front rather than lazily after idle time: a mockup left open past the
  15-minute capability TTL may fail later lazy fetches or imports and must be
  reopened to mint a fresh capability.

## Verify & Return

- Validate HTML/CSS/JS syntax and every relative reference against the
  allowlist and bundle boundary.
- Return exact file paths without committing; the lead commits immediately.
  Keep HTML bodies in files.
- In the terminal report's `result:`, include the relative entry path,
  files written, design decisions, and verification commands/results.
  Use `ask-user` for open trade-offs that need a user decision.
