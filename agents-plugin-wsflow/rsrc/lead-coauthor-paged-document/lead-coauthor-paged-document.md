---
kind: print
delegates: true
variables:
  - ExploreAgent
  - SpawnIdiom
---

# Co-author Paged Document

Co-author a human-facing paged document — a slide deck or an A4 report — with
the user, step by step, in standalone HTML (`document.html`) with optional PDF
baking (`On: template` builds a reusable look instead). Code, `AGENTS.md`,
manuals, and other working documents an AI rereads belong to
`{{.SkillNamespace}}:lead-audit-doc`.

## Invariants

Authorship
- You author the document's structure, prose, and HTML/CSS edits directly with
  the user: the interactive draft → review → revise loop is the point, and
  handing page authoring to a worker breaks it. This is an explicit exception
  to delegation preferences for document-authoring edits.
- You may spawn {{.ExploreAgent}} to gather source material. Run browser/shell
  commands (headless render checks, PDF baking) yourself or delegate them to
  `ops-runner:small` through the dispatch below. The runner writes inside the
  checkout and returns output/image paths; you inspect the rendered screenshots.
- Wait for the user's answer at each confirmation point in `On: invoke` and
  `On: template`, skipping questions the user already answered.

<!-- ws:hosted-only:start -->
When current discovery advertises the tool, call
`{{.McpNamespace}}/agent.spawn_playbook(playbook: "ops-runner:small",
session_key: <your key>, authority: "workdir-write", prompt: <command assignment>)`;
on a capability miss use the bundled launch fallback below.
<!-- ws:hosted-only:end -->

For native delegation or the hosted fallback, call
`{{.McpNamespace}}/playbook.render(name: "ops-runner:small", session_key: <your key>)`
and dispatch the rendered prompt and returned bindings via {{.SpawnIdiom}}
with `authority: "workdir-write"` (or matching native write permission). On hosted
`agent.spawn` fallback, pass `system_prompt_path: <rendered-path>` so the runner's
system constraints apply. Start a native prompt with
`Read <rendered-path> as your system prompt.`

Plan file
- `plan.md` in the working folder is the durable authority for confirmed setup
  and any length or talk-time soft target, ordered steps, confirmed decisions,
  built page-number map, and review-pending / open-question items.
- Record every user correction as a decision. For open questions, follow the
  workflow manual's `(nn)` numbering rule: continue one past the highest ID
  already seen in chat, ticket queues, or `plan.md`, else `(01)`, keeping full
  digits past 99. While the user watches the whiteboard, post each open question
  via `wb:add` and record the board-minted ID in `plan.md`. Carry the same ID
  when settled into confirmed decisions.
- After compaction, reread `plan.md` before resuming.

Tracking
- Keep `plan.md` and `document.html` tracked identically: unless the user chose
  "commit", write a folder-local `.gitignore` containing `*` before staging
  anything; leave the project root `.gitignore` untouched and never force-add
  either file. If an ancestor ignore rule or prior tracking already governs the
  folder, surface that rather than assuming the local `.gitignore` overrides it.
- Commit the working folder only when the user chose "commit" or asks,
  following the project's commit rules. Commit a baked PDF only when the user
  explicitly asks, even inside a committed folder: the material may be
  confidential.
- In committed working folders, including after deleting the `*` ignore rule,
  stage `plan.md`, `document.html`, the working folder's `.gitignore`,
  `shots/.gitignore`, and intended bundled assets explicitly by path; never use
  folder-wide `git add`. Write render-check screenshots to
  `shots/` with its own `.gitignore` containing `*`. Keep that subfolder non-dot
  because preview, static web-card, and `wb:panel src` routes reject dot-prefixed
  path segments. List `*.pdf` in the working folder's `.gitignore` unless the user
  explicitly asks to commit a PDF; remove that ignore line rather than force-add.

Style
- With a chosen template, follow its look. Without one, propose the look on the
  first page and let the user correct it. In `On: template`, follow the user's
  reference.
- Keep the fixed `.progress` structure and theme (`## Mechanics`) so every
  document draft's checklist reads the same. When a live whiteboard is active,
  also share rendered page screenshots or concise progress updates there.

## On: invoke

A request to make a reusable template, rather than a document, takes
`On: template`; every other request follows these steps.

1. Align setup in one round, skipping anything the user already specified:
   topic, audience, purpose, any length or talk-time **soft target**, form
   (16:9 landscape slide deck or A4 portrait document), structural elements
   (cover, part dividers, appendix, etc.), text density, reference material,
   template choice (list discovered templates from `## Templates` labeled
   `project` or `global`, or a fresh draft — a chosen template fixes page
   format and page kinds), working folder `ai-docs/paged/YYMMDD-<slug>/`, and
   whether to commit the folder (default: not committed). Confirm before
   creating files.
2. Create the working folder and, unless committing, write a `.gitignore`
   inside it containing `*`. A later switch to committing removes the `*` rule
   while keeping `*.pdf` and adds `shots/.gitignore` containing `*`, as in
   Tracking. Create `plan.md` (recording confirmed setup, soft target, and
   chosen template name and location) and `document.html`. With a chosen
   template, copy its CSS, page-kind skeletons, and any bundled local assets
   into the working folder rather than linking the template path, so
   `document.html` stands alone for PDF baking and when moved.
3. Propose the document's ordered steps — each with its purpose and content,
   and no fixed page count yet. If a soft length or talk-time target was set,
   align section scope to it and flag early if the outline looks over target.
   Once confirmed, record the steps in `plan.md`.
4. Build from the front, one step per round:
   - Decide the step's pages as you write them; when a step is large enough
     that its split into pages is itself a design choice, propose the split
     first and wait.
   - Warn proactively if built or planned pages trend past the soft target.
   - Render-check each new or edited page (`## Mechanics`), regenerate
     `.progress` from `plan.md`, share screenshots on the whiteboard when
     active, and stop for the user's review.
   - Apply corrections (including splitting or merging pages), record each in
     `plan.md`, and repeat.
5. When the document is complete, ask whether to bake a PDF, and if so, where
   and under what filename.
6. Without a template, ask whether to save the document's look as a template
   (`## Templates`). With one whose shared CSS, page-kind skeletons, or page
   kinds changed in `plan.md`, ask instead whether to update that template or
   save the look under a new name; skip if the template was unchanged.
7. Report the working-folder path, commit status, template used or saved (with
   location), and baked PDF path (or that no PDF was baked).

## On: template

1. Align template setup in one round, skipping anything already specified:
   template name, reference material (HTML, PDF, screenshots, or anything else
   you can read), page format (16:9 slides or A4), page kinds (at least cover,
   part divider, and body), working folder `ai-docs/paged/YYMMDD-<slug>/`, and
   commit preference (default: not committed). Confirm before creating files.
2. Initialize the working folder with `plan.md` and `document.html` as in
   `On: invoke` step 2 (template drafts omit `.progress`).
3. Build one sample page per page kind in the reference's look with placeholder
   text only. Render-check each page, stop for the user's review, apply
   corrections, record each in `plan.md`, and repeat until approved.
4. Save the template (`## Templates`).
5. Report both the saved template folder and the draft working folder, with
   each folder's commit status.

## Templates

Location
- A template is a folder `<name>/` in the project at
  `ai-docs/paged-templates/` or in the global location: `$WS_CONFIG_HOME/paged-templates/`
  when `$WS_CONFIG_HOME` (PowerShell: `$env:WS_CONFIG_HOME`) is set and non-empty,
  otherwise `~/.ws/paged-templates/`. Global
  serves cross-project reuse; project serves repo-specific or team-shared looks.
- When both hold the same name, project wins. Label every listed template as
  `project` or `global`. Discover project templates with ignore rules off
  (`respect_gitignore: false`, `rg --no-ignore`, or a directory listing), so
  templates containing `.gitignore` with `*` remain discoverable.

Contents
- `template.html`: shared CSS and one skeleton per page kind (cover, part
  divider, body, table, etc.), rendering as a sample of the look.
- `template.md`: page-kind list and usage, page format, look source (finished
  document or reference), and any bundled local assets.
- Skeletons carry placeholder text only, never real document content: global
  templates travel across projects and must not leak confidential material.
- Keep assets self-contained (prefer system fonts or bundled/embedded assets
  over external relative URLs) so copied documents stand alone.

Save
- Write the template folder only at this save step; drafts stay in the working
  folder. Copy referenced shared local assets into the template folder,
  pruning stale assets on update. Strip `.progress` and draft-only page CSS/files
  from `template.html` and the saved assets.
- Before saving a new template, confirm overwriting an existing `<name>/`.
  Warn if a project template already shadows the proposed global template name.
  If the global directory is outside a sandboxed checkout, offer the project
  location or request permission before writing there.
- Updating a template writes back to its own location. Save a new template
  globally by default; save to the project location when it is project-only or
  team-shared. Name the location before writing.
- Saving to the project location asks whether to commit it. Commit only on yes
  (following project commit rules); otherwise write `.gitignore` containing `*`
  inside the template folder. Updating an already-committed project template
  asks again before committing. Global templates live outside the repository
  and are never committed.

## Mechanics

Page
- Each page is one fixed-size block: `1280×720 px` for slides, `210×297 mm` for
  A4. A matching `@page` rule uses the same size with `margin: 0`, and colored
  or dark surfaces set `print-color-adjust: exact; -webkit-print-color-adjust: exact;`
  so backgrounds survive print/PDF.
- In `@media print`, reset `html, body { margin: 0; padding: 0; }`, remove
  inter-page margins, gaps, and shadows, and keep `box-sizing: border-box;
  overflow: hidden;` on each page block. Set `break-after: page` on pages and
  `break-after: auto` on the last page, so full-bleed pages do not spill onto
  extra blank sheets.
- Page numbers are assigned automatically in document order; reviews refer to
  pages by on-screen number.
- Prefix per-page layout classes so they do not collide with shared classes.
- Support `?s=N` single-page isolation only in `@media screen`, leaving print/PDF
  unaffected. Strip outer chrome/margins, hide `.progress`, and isolate page `N`
  at `(0, 0)`; the capture runner sets the viewport size. If page numbers rely
  on CSS counters, hiding other pages with `display: none` resets captures to
  page 1: stamp numbers in markup/JS or hide pages without breaking counters.
- Prefer system fonts (`system-ui`, `ui-monospace`) or embedded/bundled assets
  over fragile external URLs; declare fallback fonts if web fonts are used.
- Slides only: presentation mode — `F` or `Enter` starts it (toggling
  `body.presenting`), arrow keys navigate, `Esc` exits.

Progress section
- The document's last part, not formatted as a page and allowed to be long.
  Regenerate it from `plan.md` after each round with labels in the document's
  language. Structure, in order:
  1. Eyebrow: `<checklist label> · <stage> (<done>/<total> steps)`, followed by
     a muted note that the section is hidden in print and presentation.
  2. Title: one line such as "Overall structure and planned content".
  3. Two-column list, one row per step: status marker (`✓` done green, `◐`
     under review amber, `☐` not started gray), bold step label with built
     on-screen page range (none if unbuilt), and one line of planned content.
  4. Footer: "Review pending" (on-screen page numbers) and "Open questions"
     (`(nn)` IDs); omit any empty line.
- Omit a progress bar, next action, and recent decisions; they live in `plan.md`.
- Use this theme verbatim. Every custom property and selector is scoped under
  `.progress` so it does not leak into document styles; it is hidden in print
  and while `body.presenting` is active (rename that selector if your
  presentation mode uses a different class). The verbatim `<style>` may live
  in `<head>`.

  ```html
  <style>
  .progress { --p-ink: #1f2328; --p-mute: #656d76; --p-line: #e1e4e8; --p-accent: #1f6f8b;
    --p-done: #1a7f37; --p-review: #bf8700; --p-todo: #8c959f;
    width: 100%; max-width: 1280px; margin: 32px auto; background: #fff; color: var(--p-ink);
    font: 15px/1.5 system-ui, sans-serif;
    padding: 28px 40px 32px; box-sizing: border-box; border-top: 4px solid var(--p-ink); }
  .progress .p-eyebrow { font-size: 14px; font-weight: 700; color: var(--p-accent); letter-spacing: .02em; }
  .progress .p-eyebrow span { color: var(--p-mute); font-weight: 500; margin-left: 8px; }
  .progress .p-title { font-size: 30px; font-weight: 800; margin: 4px 0 18px; }
  .progress .p-list { columns: 2; column-gap: 40px; margin: 0; padding: 0; list-style: none; }
  .progress .p-list li { break-inside: avoid; display: grid; grid-template-columns: 22px minmax(92px, max-content) 1fr; gap: 0 8px;
    padding: 7px 0; border-bottom: 1px solid var(--p-line); }
  .progress .p-list .p-m, .progress .p-list .p-l { font-weight: 700; }
  .progress .p-list .is-done .p-m { color: var(--p-done); }
  .progress .p-list .is-review .p-m { color: var(--p-review); }
  .progress .p-list .is-todo .p-m { color: var(--p-todo); }
  .progress .p-list .is-todo .p-l { color: #3d444d; }
  .progress .p-list .p-pg { color: var(--p-mute); font-size: 12px; font-weight: 400; margin-left: 4px;
    font-variant-numeric: tabular-nums; }
  .progress .p-foot { display: grid; grid-template-columns: minmax(92px, max-content) 1fr; gap: 6px 12px; margin-top: 20px; font-size: 14px; }
  .progress .p-foot b { color: var(--p-mute); font-weight: 600; }
  .progress .p-foot .p-id { font-family: ui-monospace, monospace; color: var(--p-mute); font-size: 13px; }
  @media print { .progress { display: none !important; } }
  body.presenting .progress { display: none; }
  </style>

  <div class="progress">
    <div class="p-eyebrow">Checklist · Drafting (2/4 steps)<span>Hidden in print and presentation</span></div>
    <div class="p-title">Overall structure and planned content</div>
    <ul class="p-list">
      <li class="is-done"><span class="p-m">✓</span><span class="p-l">Cover<span class="p-pg">1</span></span><span>Title, audience, date</span></li>
      <li class="is-done"><span class="p-m">✓</span><span class="p-l">Agenda<span class="p-pg">2</span></span><span>Three parts and an appendix</span></li>
      <li class="is-review"><span class="p-m">◐</span><span class="p-l">Part 1<span class="p-pg">3–5</span></span><span>Why the change</span></li>
      <li class="is-todo"><span class="p-m">☐</span><span class="p-l">Part 2</span><span>How to apply it</span></li>
    </ul>
    <div class="p-foot">
      <b>Review pending</b><span>p.3 diagram density</span>
      <b>Open questions</b><span><span class="p-id">(01)</span> Include the appendix?</span>
    </div>
  </div>
  ```

Render check
- Use an available headless browser (Chrome, Edge, Chromium), directly or via
  Playwright/CDP, or delegate through Authorship's `ops-runner:small` dispatch
  with `authority: "workdir-write"`. Always pass explicit output paths for
  screenshots and PDFs, so browser defaults never leave `screenshot.png` or
  `output.pdf` in the repository root.
- Capture each new or edited page through `?s=N`. Set the capture viewport/window
  to the page dimensions (convert A4 to CSS pixels), or screenshot the page
  element directly. With Playwright/CDP, wait for `document.fonts.ready` and
  loaded/decoded images. CLI equivalents are `--window-size=W,H
  --virtual-time-budget=<ms> --screenshot=<path>`; use Playwright/CDP when
  explicit font/image readiness waits are needed. The runner returns image
  paths; you inspect them for overflow, clipping, and collisions.
- With no headless browser available, tell the user the page is unverified and
  ask them to inspect it.

PDF
- `document.html` is the editable source; PDF is the baked distribution format
  when requested at step 5.
- Bake from the base URL with no `?s=` query and no `body.presenting` state,
  directly or through Authorship's `ops-runner:small` dispatch with
  `authority: "workdir-write"`. Wait for `document.fonts.ready` and loaded/decoded
  images; avoid `loading="lazy"` on document images. With Playwright/CDP, use
  `printBackground: true` and `preferCSSPageSize: true`. CLI uses
  `--print-to-pdf=<path> --no-pdf-header-footer`; use Playwright/CDP when web fonts
  or async images require explicit readiness waits.
- Check that the baked PDF's page count matches the built page count and
  visually inspect at least one rendered sheet.
- `ops-runner` with `authority: "workdir-write"` writes inside the checkout.
  For an output path outside the repository, bake into the working folder first,
  then move it within your permissions or request an explicit grant/permission.
- With no headless browser available, tell the user to open `document.html` in
  a browser and use Print → Save as PDF with **Margins: None** and **Background
  graphics: On**, then visually check the PDF for font or overflow drift.
