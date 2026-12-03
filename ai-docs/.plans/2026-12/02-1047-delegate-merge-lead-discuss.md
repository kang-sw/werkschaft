# Delegate Plan: Decompose `lead-discuss` into `lead-workflow-manual` (T0 Soft-Redirect)

## Goal
Absorb `lead-discuss`'s unique discussion posture into `lead-workflow-manual.md` (`### Discussion`), retire the standalone `lead-discuss` skill/playbook with a **T0-compatible** redirect in `readPlaybook("lead-discuss")`, add a 1-line rationale/history check to `explore.md`, preserve the orphaned `whiteboard_text.go:31` sentence in `whiteboard.md`, and update all 7 sibling references and tests/goldens/manifests.

## Required Manuals to Read First
- `ai-docs/manuals/skill-authoring.md`
- `ai-docs/manuals/shipped-surface-boundary.md`
- `ai-docs/manuals/wsflow-mirroring.md`
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/testing.md`

## Settled Decisions & Exact Specification
1. **`agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md`:**
   - Insert immediately after `### Asking the user` (`:80`) and before `### Spawning helpers` (`:82`). Do NOT modify `### Asking the user` (`:41-80`) so `whiteboard_text.go:120` (`lineDiscussionNoCounter`) keeps matching verbatim.
   - Insert this exact approved English block (1,114 bytes LF):
     ```markdown
     ### Discussion

     When direction or design is open:

     - Stress-test premises and trade-offs before endorsing; evaluate claims
       alone, raise a risk once with reasoning, then follow the user's call
       (prevents false consensus).
     - When docs and code disagree or rationale is unclear, have
       {{.ExploreAgent}} trace `{{.McpNamespace}}/rationale.query` or `git log`
       (`## AI Context`), and read `AGENTS.md` `### Binding Anchor` on matching
       topics; state gaps instead of guessing.
     - Never infer unstated intent, invent requirements, or assume ambiguous
       preferences are settled: ask explicitly. Batch independent policy asks,
       hold dependent ones, and in chat prose use `(nn)` IDs with no queue
       (announced/technical need no ack).
     - For UI or visual interaction design, propose
       `{{.SkillNamespace}}:lead-mockup` before ticketing or delegating UI code
       unless settled or non-visual.
     - Edit no files or tickets while open. Once settled, capture via
       `{{.SkillNamespace}}:lead-ticket`, run via `{{.SkillNamespace}}:lead-delegate`
       or `{{.SkillNamespace}}:lead-run`, or propose the follow-up so work never
       stalls.
     ```
   - Verify ZERO occurrences of `"whiteboard"` (case-insensitive) in the rendered manual when `workflow.whiteboard_enabled=off` (`whiteboard_tools_test.go:872`).

2. **`agents-plugin-wsflow/rsrc/explore/explore.md`:**
   - Add one sentence to `## Process` (`:27-29`):
     ```markdown
     When docs and code disagree or prior intent is unclear, check `git log`
     (`## AI Context`) or `{{.McpNamespace}}/rationale.query`.
     ```

3. **T0 Soft-Redirect & Retirement of `lead-discuss` (`(144)=a`):**
   - Retire `agents-plugin-wsflow/rsrc/lead-discuss/` and `agents-plugin-wsflow/skills/lead-discuss/` (and remove `lead-discuss` from plugin skill manifests/mirrors per `wsflow-mirroring.md`).
   - In `agents-plugin-tool/internal/mcp/playbook_tools.go` (`readPlaybook`), intercept `name == "lead-discuss"` after namespace / `PlaybookCommands` formatting and return this T0-safe redirect (rendered with `{{.SkillNamespace}}` / `{{.McpNamespace}}` or harness equivalents so `ws:`, `wsflow:`, and `/lead-*` all render cleanly and `TestEmbeddedResourcesAcceptOlderSkillShims` stays green):
     ```markdown
     # Discuss (Retired)

     `{{.SkillNamespace}}:lead-discuss` has been retired into the workflow manual's
     `### Discussion` section. Apply `### Discussion` and `### Asking the user`
     from the manual already in your lead instructions (or load it via
     `{{.McpNamespace}}/workflow_manual` if absent); no separate playbook read is
     needed.
     ```
   - Check any other Go code referencing `"lead-discuss"` (e.g. `whiteboard_text.go:126-127`, `lineDiscussNotPersisted`, `whiteboardCaptureLine`, embedded resource tests, dashboard command lists) and clean them up consistently.

4. **Preserve Orphaned Sentence from `whiteboard_text.go:31`:**
   - Move `"Authoritative topic folders remain after the session key expires; do not treat key expiry as board deletion."` onto `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md:59-60` right after the ticket capture sentence before removing `whiteboardCaptureLine` / `case "lead-discuss":` from `whiteboard_text.go`.

5. **Update All 7 Sibling References (`(146)=a`):**
   - Audit every live reference to `lead-discuss` across `agents-plugin-wsflow/` (e.g., `lead-review.md`, `lead-bootstrap.md`, `lead-delegate/SKILL.md`, `lead-run/SKILL.md`, `.codex-plugin/plugin.json`, `agents-plugin-wsflow/skills/*`), `AGENTS.md`, and `agents-plugin-tool/` (excluding historical tickets under `ai-docs/tickets/.done/` or `.old/` and archived `ai-docs/ref/`).
   - Replace references to invoking `lead-discuss` with the workflow manual's `### Discussion` posture (or plain discussion) cleanly.

6. **Regenerate Manifests, Goldens, and Package Assets (`wsflow-mirroring.md`):**
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`) and harness wording goldens (`WS_REGEN_HARNESS_WORDING_GOLDEN=1 go test ./internal/mcp -count=1 -run TestHarnessWordingGolden`, including `{claude,codex,pi}-render-explore.golden` and any `lead-workflow-manual` / `lead-discuss` goldens).
   - Run `python3 agents-plugin-tool/scripts/generate-package-assets.py` and `pytest` / `unittest` for `test_wsflow_skill_bundle.py` (check `wsflow-mirroring.md` for exact verification commands).

## Operational Constraints
- **Remote Go tests on `w5090` ONLY (never run `go test` locally on Windows due to AhnLab V3):**
  ```bash
  bash D:/sys_lock.sh remote w5090 run discuss-merge 15 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\faction-cathouse-helpline' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test ./internal/wsrsrc/... ./internal/mcp/... ./internal/wsdoc/...'
  ```
  Note: `--sync` uploads local -> remote only; if you generate `manifest.json` or `*.golden` on `w5090`, capture/pull those exact regenerated files back into this worktree before committing and re-run the clean verification test pass!
- **Non-Claude commit rule:** Carry NO `Co-Authored-By` trailer and no implementer marking in commits.
- **Commit:** Commit cleanly on `impl/develop/merge-lead-discuss-into-manual` via `ws/git.commit` (`expected_branch: "impl/develop/merge-lead-discuss-into-manual"`). Do NOT merge into `develop` or release the worktree.
- Return with the standard `delegate-report` block listing commits, exact files changed, and full test evidence.
