---
kind: print
delegates: true
variables:
  - SpawnIdiom
---

# Mockup

Explore UI design options or build an interactive prototype, review it with the
user on the whiteboard, and settle open design decisions before full
implementation. You own scope, mode classification, and review; a delegated
worker builds the mockup or prototype.

## Modes

Classify the request before delegating:

- `visual` — standalone HTML artifact (`mockup-writer`, mounted via
  `wb:panel src`) for layout, typography, spacing, visual hierarchy, or A/B/C
  option comparison with minimal scripting.
- `interactive-mock` — standalone HTML + `mock-api.js` artifact
  (`mockup-writer`, mounted via `wb:panel src`) exercising real user flows
  against a decoupled mock adapter for minimal-churn porting.
- `live-prototype` — live UI prototype built directly in an isolated branch or
  worktree (`delegate-implementer:design[:<size>]`) when the surface is non-HTML
  (such as native desktop/C++/mobile UI) or the project supports live-source UI
  iteration on an existing surface. Follow any live-UI procedure declared in
  `AGENTS.md`.

## Steps

1. **Clarify scope and mode.** State the mode (`visual`, `interactive-mock`, or
   `live-prototype`), target location (for HTML modes:
   `ai-docs/assets/mockups/YYMMDD/<topic>/`, entry `index.html`; for
   `live-prototype`: target branch/worktree and UI entry surface), and open
   options on the whiteboard (or in chat when inactive). Confirm open policy
   choices before spawning. Use `Base: existing` when editing or extending an
   existing UI and list known template/component/stylesheet/token paths (or name
   the target surface for the worker to locate); use `Base: greenfield` only for
   a brand-new surface.
2. **Delegate the build.**
   - **For `visual` or `interactive-mock` (spawn `mockup-writer`, override
     `medium` with `:<size>` when needed):**

     <!-- ws:hosted-only:start -->
     For hosted delegation when current discovery advertises the tool, call
     `{{.McpNamespace}}/agent.spawn_playbook(playbook: "mockup-writer",
     session_key: <your key>, authority: "workdir-write", prompt: <task block>)`.
     Append `:<size>` for an override. On a capability miss use the workflow
     manual's bundled launch fallback.
     <!-- ws:hosted-only:end -->

     For native delegation or the hosted fallback, call
     `{{.McpNamespace}}/playbook.render(name: "mockup-writer[:<size>]",
     session_key: <your key>)` and use its path and tier through
     {{.SpawnIdiom}}. A native prompt starts with
     `Read <rendered-path> as your system prompt.`

     Include in the task block: `Mode: visual | interactive-mock`,
     `Base: existing (<target surface / known paths>) | greenfield`,
     `Target: ai-docs/assets/mockups/YYMMDD/<topic>/index.html`, settled
     requirements, options to compare, and relevant style-guide or source/API
     paths from `AGENTS.md` or the codebase. Never pass mockup HTML bodies
     between agents.
   - **For `live-prototype` (render `delegate-implementer:design[:<size>]`):**
     Call `{{.McpNamespace}}/playbook.render(name: "delegate-implementer:design[:<size>]", session_key: <your key>)`
     (always via `playbook.render`, not `agent.spawn_playbook`, because
     `delegate-implementer` reserves a plan file; set `root_override` when
     targeting a pooled worktree) and launch via {{.SpawnIdiom}} (or hosted
     `agent.spawn` with the returned `system_prompt_path` and `tier`). Name the
     target surface, `Base: existing | greenfield`, prototype goals/options, and
     any project live-UI manual from `AGENTS.md`.
   - Wait for completion without polling.
3. **Present, review, and track.**
   - **HTML modes:** mount the returned entry with
     `<wb:panel name="..." recap="..." src="ai-docs/assets/mockups/YYMMDD/<topic>/index.html"/>`,
     and commit the tracked text mockup files explicitly by path (never
     `git add -A`) immediately after each return and revision (exploratory
     drafts included); keep raster captures gitignored.
   - **`live-prototype`:** present the live preview (following the project's
     live-UI procedure) or captured screenshots/summary on the whiteboard; keep
     prototype commits isolated on the prototype branch until settled.
   - Surface each open design decision as its own `wb:add` item, never bundled.
4. **Iterate and hand off.**
   - Send user feedback to the same worker (or spawn a fresh one citing the
     existing folder/branch and feedback). For HTML mockups, re-post
     `<wb:panel src="..."/>` after every edit (`wb:change` is refused on mockup
     panels).
   - Once design decisions settle, hand off to `{{.SkillNamespace}}:lead-ticket`
     or `{{.SkillNamespace}}:lead-delegate` (or the project's live-UI handoff
     step).

## Stops

- An unanswered policy question on scope, mode, or a presented design option.
- An `ask-user` or `blocked` report from the worker — relay `tell_user` and
  `ask` verbatim without adding or dropping substance.

## Output

Mounted whiteboard mockup panel(s) or prototype preview, decision items, and tracked mockup or prototype files.
