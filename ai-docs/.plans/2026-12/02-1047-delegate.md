# Delegate Plan: Hide `mailbox.*` Tools for `explore` Playbook via Playbook-Level Opt-Out (T0)

## Goal
Replace the contradicting `"Do not call mailbox.send"` prose hack in `agents-plugin-wsflow/rsrc/explore/explore.md` with a clean, **T0-compatible** playbook-level opt-out (`mailbox: false`) that strips `mailbox.*` from `WS_MCP_ALLOWED_TOOLS` (`tools/list` hidden + `-32601` rejected), guards `runner_instructions.go:40-42` so the runner never instructs a worker without `mailbox.send` to call it, and simplifies `explore.md`.

## Required Manuals to Read First
- `ai-docs/manuals/skill-authoring.md`
- `ai-docs/manuals/shipped-surface-boundary.md`
- `ai-docs/manuals/wsflow-mirroring.md`
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/testing.md`

## Settled Design & Specification (`(168)=a`, T0 Patch-Compatible)
1. **Playbook-level opt-out (`mailbox: false`):**
   - Inspect `agents-plugin-tool/internal/wsrsrc/` (playbook frontmatter parsing / `PlaybookMeta` / `manifest.json` if needed) and `agents-plugin-tool/internal/mcp/` (`agent.spawn_playbook` / `agent.spawn_batch` / `agent_tools.go`) and `agents-plugin-tool/internal/wsagent/` (`builtin.go`, `runner_process.go`, `runner_instructions.go`, `claude.go`, `codex.go`, `pi.go`, `agy.go`).
   - Add a declarative frontmatter boolean opt-out (e.g. `mailbox: false`, defaulting to `true` when omitted so all existing playbooks behave identically — **T0**!) on `agents-plugin-wsflow/rsrc/explore/explore.md`.
   - When spawning a child with `mailbox: false` (via `agent.spawn_playbook` and `agent.spawn_batch` playbook items, plus explicit render/profile path if applicable), strip all `mailbox.*` entries (`mailbox.send`, `mailbox.recv`, `mailbox.history`, `mailbox.read`, `mailbox.recipients`, `mailbox.lookup_peers`) from that child's `WSTools` / `WS_MCP_ALLOWED_TOOLS` (and harness-level MCP tool allowlists such as Codex `ws.tools` / Claude `--allowedTools` wherever `def.WSTools` feeds them).
   - **CRITICAL:** Keep `ChildSafeWSTools` (`builtin.go:83-119`) and `readOnlyRefusedTool` (`permission_gate.go:22-32`) UNCHANGED for general `read-only` / interactive / `agent.spawn_batch(mode: "any_mail")` children so existing tests (`TestChildSafeWSToolsAllowlist`, `TestCodexChildSafeMCPToolsConfig`, `any_mail` collection) remain 100% green and backward-compatible (**T0**).

2. **Runner Instruction Guard (`agents-plugin-tool/internal/wsagent/runner_instructions.go:38-46`):**
   - Guard the injected parent mailbox sentence (`"Your direct parent's mailbox reply address is id:<ReplyID>; send it reports or questions with mailbox.send."`) so it is emitted **only when `slices.Contains(p.WSTools, "mailbox.send")`** (never tell a child whose `mailbox.*` tools are hidden to call `mailbox.send`).
   - Verify whether any sibling runner/prompt builders emit similar `mailbox.send` hints for children without `mailbox.send` and guard them consistently.

3. **Simplify `agents-plugin-wsflow/rsrc/explore/explore.md`:**
   - Remove the contradicting prose override at `:19-23` (`"Do not call mailbox.send, even if the launcher supplies a parent address and generic mailbox reporting instructions."`) while keeping the crisp behavioral rule: complete the task in one turn, use final output as the sole report, put scope/evidence gaps in the final report, and finish without waiting for a reply.
   - Do NOT touch `explore.md`'s `## Process` section (`:25-29`) (a parallel branch `impl/develop/merge-lead-discuss-into-manual` is adding a 1-line rationale rule there — keeping edits disjoint avoids unnecessary merge conflicts!).

4. **Tests, Goldens, & Manifests:**
   - Add unit tests verifying:
     - `explore` spawn omits all `mailbox.*` tools from `WS_MCP_ALLOWED_TOOLS` / `tools/list`, rejects `mailbox.send` calls with tool-not-available, and omits the `mailbox.send` sentence from `composeInstructions`.
     - Non-`explore` `read-only` / `any_mail` spawns STILL retain `mailbox.send` in `WSTools` and `composeInstructions` (T0 contract preserved).
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json`, harness wording goldens (`{claude,codex,pi}-render-explore.golden`), and `python3 agents-plugin-tool/scripts/generate-package-assets.py` per `wsflow-mirroring.md`.

## Operational Constraints
- **Remote Go tests on `w5090` ONLY (never run `go test` locally on Windows due to AhnLab V3):**
  ```bash
  bash D:/sys_lock.sh remote w5090 run explore-no-mb 15 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\flyaway-fifteen-judgingly' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test ./internal/wsrsrc/... ./internal/mcp/... ./internal/wsagent/...'
  ```
  Note: `--sync` uploads local -> remote only; if you generate `manifest.json` or `*.golden` on `w5090`, pull/copy those exact regenerated files back into this worktree before committing and re-run a clean verification pass!
- **Non-Claude commit rule:** Carry NO `Co-Authored-By` trailer and no implementer marking in commits.
- **Commit:** Commit cleanly on `impl/develop/explore-hide-mailbox-tools` via `ws/git.commit` (`expected_branch: "impl/develop/explore-hide-mailbox-tools"`). Do NOT merge into `develop` or release the worktree.
- Return with the standard `delegate-report` block listing commits, exact files changed, and full test evidence.
