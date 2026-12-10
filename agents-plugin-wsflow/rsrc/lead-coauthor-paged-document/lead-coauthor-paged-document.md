---
kind: print
variables:
  - ExploreAgent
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
- You may spawn {{.ExploreAgent}} to gather source material, and you may
  delegate browser/shell commands (headless render checks, PDF baking) to a
  command runner (such as `ops-runner:small` with `authority: "workdir-write"`
  when subagent tools are available) or run them yourself.
- Wait for the user's answer at each confirmation point in `On: invoke` and
  `On: template`, skipping questions the user already answered.

Plan file
- `plan.md` in the working folder is the durable authority for confirmed setup
  and any length or talk-time soft target, ordered steps, confirmed decisions,
  built page-number map, and review-pending / open-question items.
- Record every user correction as a decision. Use `(nn)` IDs (following the
  active whiteboard counter when the user is watching the board, otherwise
  sequential `(01)`, `(02)`, … in `plan.md`) for open questions, and carry the
  same ID when settled into confirmed decisions.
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

Style
- With a chosen template, follow its look. Without one, propose the look on the
  first page and let the user correct it. In `On: template`, follow the user's
  reference.
- Keep the fixed `.progress` structure and theme (`## Mechanics`) so every
  draft's checklist reads the same. When a live whiteboard is active, also
  share rendered page screenshots or concise progress updates there.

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
   inside it containing `*` (a later change of mind is the user asking to
   delete it). Create `plan.md` (recording confirmed setup, soft target, and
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
   part divider, and body), and working folder / commit preference. Confirm
   before creating files.
2. Initialize the working folder with `plan.md` and `document.html` as in
   `On: invoke` step 2 (template drafts omit `.progress`).
3. Build one sample page per page kind in the reference's look with placeholder
   text only. Render-check each page, stop for the user's review, apply
   corrections, record each in `plan.md`, and repeat until approved.
4. Save the template (`## Templates`).
5. Report the template's folder path and commit status.

## Templates

Location
- A template is a folder `<name>/` in the project at
  `ai-docs/paged-templates/` or in the global location: `$WS_CONFIG_HOME/paged-templates/`
  when `$WS_CONFIG_HOME` is set, otherwise `~/.ws/paged-templates/`. Global
  serves cross-project reuse; project serves repo-specific or team-shared looks.
- When both hold the same name, project wins. Label every listed template as
  `project` or `global`.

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
  folder.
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
- Page numbers are assigned automatically in document order; reviews refer to
  pages by on-screen number.
- Prefix per-page layout classes so they do not collide with shared classes.
- Support `?s=N` via a small inline script/CSS toggle that hides all other
  pages and `.progress` and sizes the view to page `N` for render checks.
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
  presentation mode uses a different class).

  ```html
  <style>
  .progress { --p-ink: #1f2328; --p-mute: #656d76; --p-line: #e1e4e8; --p-accent: #1f6f8b;
    --p-done: #1a7f37; --p-review: #bf8700; --p-todo: #8c959f;
    max-width: 1280px; margin: 32px auto; background: #fff; color: var(--p-ink);
    font: 15px/1.5 system-ui, sans-serif;
    padding: 28px 40px 32px; box-sizing: border-box; border-top: 4px solid var(--p-ink); }
  .progress .p-eyebrow { font-size: 14px; font-weight: 700; color: var(--p-accent); letter-spacing: .02em; }
  .progress .p-eyebrow span { color: var(--p-mute); font-weight: 500; margin-left: 8px; }
  .progress .p-title { font-size: 30px; font-weight: 800; margin: 4px 0 18px; }
  .progress .p-list { columns: 2; column-gap: 40px; margin: 0; padding: 0; list-style: none; }
  .progress .p-list li { break-inside: avoid; display: grid; grid-template-columns: 22px 92px 1fr; gap: 0 8px;
    padding: 7px 0; border-bottom: 1px solid var(--p-line); }
  .progress .p-list .m, .progress .p-list .l { font-weight: 700; }
  .progress .p-list .done .m { color: var(--p-done); }
  .progress .p-list .review .m { color: var(--p-review); }
  .progress .p-list .todo .m { color: var(--p-todo); }
  .progress .p-list .todo .l { color: #3d444d; }
  .progress .p-list .pg { color: var(--p-mute); font-size: 12px; font-weight: 400; margin-left: 4px;
    font-variant-numeric: tabular-nums; }
  .progress .p-foot { display: grid; grid-template-columns: 92px 1fr; gap: 6px 12px; margin-top: 20px; font-size: 14px; }
  .progress .p-foot b { color: var(--p-mute); font-weight: 600; }
  .progress .p-foot .id { font-family: ui-monospace, monospace; color: var(--p-mute); font-size: 13px; }
  @media print { .progress { display: none !important; } }
  body.presenting .progress { display: none; }
  </style>

  <div class="progress">
    <div class="p-eyebrow">Checklist · Drafting (2/4 steps)<span>Hidden in print and presentation</span></div>
    <div class="p-title">Overall structure and planned content</div>
    <ul class="p-list">
      <li class="done"><span class="m">✓</span><span class="l">Cover<span class="pg">1</span></span><span>Title, audience, date</span></li>
      <li class="done"><span class="m">✓</span><span class="l">Agenda<span class="pg">2</span></span><span>Three parts and an appendix</span></li>
      <li class="review"><span class="m">◐</span><span class="l">Part 1<span class="pg">3–5</span></span><span>Why the change</span></li>
      <li class="todo"><span class="m">☐</span><span class="l">Part 2</span><span>How to apply it</span></li>
    </ul>
    <div class="p-foot">
      <b>Review pending</b><span>p.3 diagram density</span>
      <b>Open questions</b><span><span class="id">(01)</span> Include the appendix?</span>
    </div>
  </div>
  ```

Render check
- Use an available headless browser (Chrome, Edge, Chromium, or Playwright —
  run directly or via `ops-runner:small` with `authority: "workdir-write"`).
  Wait for `document.fonts.ready` (and images) before screenshotting each new
  or edited page through `?s=N`, and inspect the image for overflow, clipping,
  and collisions.
- With no headless browser available, tell the user the page is unverified and
  ask them to inspect it.

PDF
- `document.html` is the editable source; PDF is the baked distribution format
  when requested at step 5.
- Bake through the headless browser (waiting for `document.fonts.ready` with
  print backgrounds enabled), via `ops-runner` or directly.
- With no headless browser available, tell the user to open `document.html` in
  a browser and use Print → Save as PDF with **Margins: None** and **Background
  graphics: On**, then visually check the PDF for font or overflow drift.
