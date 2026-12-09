# Branch 1 Footgun Audit Remediation Plan (`impl/develop/playbook-diet-workers-v2`)

## Goal
Apply all 19 owner-approved (`(32)=a`, `(33)=a`) remediations from the 3-harness `xlarge` (`claude`/`codex`/`agy`) adversarial footgun audit on top of `55ed0ff34dc504c33b407ec6230629bc5432dd5a` in `impl/develop/playbook-diet-workers-v2`, regenerate manifests/assets, update/add contract tests, verify on `w5090`, and land as one clean follow-up commit on `impl/develop/playbook-diet-workers-v2`.

## Ground Rules & Constraints
- **Branch & worktree:** Work on `impl/develop/playbook-diet-workers-v2` in `D:\Workspace\Repos\.ws-worktrees\devenv\gradually-unfrozen-flanking`. Create a NEW commit on top of `55ed0ff34dc504c33b407ec6230629bc5432dd5a` (do NOT amend, do NOT push, do NOT merge).
- **Session key reminder (dogfooding C-03):** Because the live daemon does not yet contain the C-03 fix, use the **runner's spawn key** (from the bottom runtime envelope) for all `ws` tool calls (`mailbox.send`, `todo.*`, `agenda.*`, `exec.*`, `git.*`), never a rendered header key.
- **Shipped-surface boundary (`AGENTS.md` Rule 4 & `ai-docs/manuals/shipped-surface-boundary.md`):** Zero `devenv`-only paths, hosts, remotes, or repo-local rules in shipped `rsrc/` playbooks or Go runtime prompt strings.
- **Before editing:** Read matching manuals per `AGENTS.md` `### Implementation Conventions` (`shipped-surface-boundary.md`, `skill-authoring.md`, `wsflow-mirroring.md`, `ws-mcp.md`, `release-compatibility.md`, `testing.md`).
- **Remote testing (`w5090`):** Routine `go test` MUST run on `w5090` via `ws/exec.locked(profile: "w5090", lane: "parallel", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental", ...)` with `export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH` (never run local `go test` on Windows due to V3). Keep this plan file committed unchanged with your commit.
- **Commit attribution:** Non-Claude worker commits carry NO `Co-Authored-By` trailer.

---

## Part 1 — Bucket A-1: Branch 1 Regressions & T3 Protection (5 items)

1. **S-01 — Restore deprecated `builtin:explore` compatibility alias (avoid T3 break):**
   - Files: `agents-plugin-tool/internal/wsagent/builtin.go` (around L178–183; check `profile.go:298–300`).
   - Problem: Removing `"explore"` from the builtin instruction map breaks existing saved user profiles with `instructions: "builtin:explore"` at launch (`names no builtin instruction text`).
   - Fix: Restore `"explore"` as a deprecated compatibility entry in `builtin.go` (using a concise deprecated text or restored compatibility text) while keeping all default/shipped usage removed. Add a unit test in `internal/wsagent` confirming `"builtin:explore"` still resolves cleanly.

2. **U-02 — Fix `lead-mockup.md` `live-prototype` plan-path, `authority`, and `worktree`:**
   - Files: `agents-plugin-wsflow/rsrc/lead-mockup/lead-mockup.md` (~L66–73). First inspect `agents-plugin-tool/internal/mcp/playbook_tools.go` to check exact `playbook.render` parameters (only mention `context: {plan_stem: ...}` if `playbook.render` actually supports it; otherwise stay 100% schema-accurate).
   - Fix: Instruct the lead to:
     - Write the settled prototype brief to the returned `plan-path` BEFORE spawning, leave it immutable afterward, and delete it if uncommitted.
     - Pass `authority: "workdir-write"` AND the same acquired `worktree: <path>` to hosted `agent.spawn` (explicitly noting that `root_override` selects only the render destination, not the spawned child's checkout).

3. **U-03 — Narrow over-broad stop rows in `worker-stop-protocol.md`, `delegate-report.md`, `impl-playbook.md`:**
   - `agents-plugin-wsflow/rsrc/worker-stop-protocol.md` (~L70–73):
     - Qualify the `main`-class / protected merge target row so it applies **only after all phases are recorded and the ticket is closed to `.done/`** (never at Route before editing, and never overriding `done / keep-branch` when later phases remain).
     - Define protected target downstream-neutrally: e.g. `All phases closed to .done/ and merge target is a protected/release branch (e.g. default branch, main, master, release/*, or any branch AGENTS.md marks protected)` → `ask-user` / `merge`.
     - Narrow row `Unresolved decision` to `Unresolved policy, scope, or contract decision` (keep "decide routine local technical details yourself and note them in `decisions:`").
   - `agents-plugin-wsflow/rsrc/delegate-report.md` (~L22):
     - Change `- A decision the assignment does not settle → ask-user; never guess it.` to `- A material policy, scope, or contract decision the assignment does not settle → ask-user; decide routine local technical choices yourself and note them under result:.`
   - `agents-plugin-wsflow/rsrc/impl-playbook.md` (~L29–31):
     - Qualify structural deviations to when a required existing dependency or contract is broken (not a file you are creating or a minor rename/move), cross-referencing `Worker Protocol` → *Broken ticket contract* (`blocked / revise`); adapt renamed/moved paths and note them under `decisions:`.

4. **S-02 — Restore repair-allowance qualifiers on Critical review stop row:**
   - File: `agents-plugin-wsflow/rsrc/worker-stop-protocol.md` (~L76).
   - Fix: Restore qualifiers matching `session_state.go:487–488`: `Critical review finding remains after Round 2, cannot be fixed in lite, or second failed repair with the same root cause` → `blocked` / `retry`.

5. **S-07 — Fix `mockup-writer.md` role metadata:**
   - File: `agents-plugin-wsflow/rsrc/mockup-writer/mockup-writer.md` (L5).
   - Fix: Change `role: worker` to `role: delegate` (matches its `delegate-report` contract and prevents lead-scoped key injection). Update any pin tests/manifests.

---

## Part 2 — Bucket A-2: Consensus Core Runtime & Playbook Defects (9 items)

6. **U-01 + S-08 — Remove `full output` footgun and false `blocked` escalation in `ops-runner.md`:**
   - File: `agents-plugin-wsflow/rsrc/ops-runner/ops-runner.md` (L20, L30–32).
   - Fix L20: Replace `"Read the full command output before reporting a pass."` with: `"Before reporting a pass, verify each command's exit status, summary, and any failures, skips, or warnings; on large or truncated logs, inspect the tail/summary and filter for errors or warnings instead of reading verbose passing output in full."`
   - Fix L30–32 (`S-08`): Clarify: `"Report status: done with the failure summary when the assignment was to run and report; use status: blocked only when a command could not run or the assignment's goal cannot be reached."`

7. **U-04 — Enforce `delegates=false` marker and fix `mailbox=false` delegation leak:**
   - Files: `internal/mcp/playbook_render.go` (~L153, L240–246, L291), `internal/wsagent/agent_playbook.go` (~L72–79), `internal/wsagent/hosted_prompt.go` (~L62–94) / `runner_instructions.go`, `internal/mcp/hosted_worker_prompt_test.go`.
   - Fix:
     1. Emit a `delegates=false` comment marker (e.g. `PlaybookNoDelegatesMarker = "<!-- ws:playbook delegates=false -->"`, mirroring `PlaybookNoMailboxMarker`) in `playbook_render.go` when `!selfExecuted && !pb.Meta.Delegates`.
     2. In `wsagent/agent_playbook.go` (`playbookProfile`), when `PlaybookNoDelegatesMarker` is present, strip `agent.spawn`, `agent.spawn_playbook`, and `agent.spawn_batch` from `p.WSTools`.
     3. In `wsagent` prompt assembly (`composeInstructions` / `hosted_prompt.go`), strip `hostedSpawnSteer` (keeping only `"Never use the native <tool> tool."` where applicable) when neither `agent.spawn` nor `agent.spawn_playbook` is in `p.WSTools` (or when `delegates=false`).
     4. In `mcp/playbook_render.go:240`, gate `delegationTip` on `pb.Meta.Delegates && pb.Meta.Mailbox` so `mailbox.send` tip never leaks when `mailbox: false`.
     5. In `mcp/playbook_render.go:153`, decouple daemon spawn terminology (`agent.spawn` / `agent.spawn_playbook`) from `mailbox.send` availability so `delegates: true, mailbox: false` keeps daemon spawn wording instead of reverting to forbidden native subagent wording.
     6. Add assertions in `hosted_worker_prompt_test.go` covering `explore` (`delegates: false, mailbox: false`), `ops-runner` (`delegates: false, mailbox: true`), and `delegates: true, mailbox: false`.

8. **C-01 — Fix `final-action-gate` todo ordering (Record/Close before `merge` & report):**
   - File: `agents-plugin-tool/internal/mcp/session_state.go` (~L417–428, L512–527).
   - Fix: Keep the existing 5 stable todo keys (`route`, `edit`, `[review]`, `final-action-gate`, `merge`).
     - Start `final-action-gate`'s instruction with: recording and committing `### Result (<short-hash>) - YYYY-MM-DD` for each completed in-scope phase, and calling `tickets.close(stem, status: "done")` + committing ONLY when every phase has a `### Result`.
     - Reword `final-action-gate`'s ending so it does NOT claim `"the worker ends at the report"` before the `merge` todo; instead direct completing `merge` (verifying retained-branch handoff without merging from the worker) and then writing the terminal report.

9. **C-02 + S-06 — Surface installed todos & `Binding Anchor` on `route.resolve_implement`, remove `routeFactsMissing` escape hatch:**
   - Files: `internal/mcp/session_state.go` (~L472–480, L1182–1188), `internal/mcp/implement_resolver.go` (~L1015, L1096), `agents-plugin-wsflow/rsrc/worker-stop-protocol.md` (L44).
   - Fix:
     1. In `handleEnterImplement` (`session_state.go:1182–1188`), append a concise footer to `raw` listing the installed todo keys and instructing the worker to advance via `todo.check` (to view the next step's full instruction) or inspect full instructions with `todo.list(mode: "full")` / `todo.read(key)`. Also emit `Binding Anchor:` directly in `result.Raw` when declared.
     2. In `worker-stop-protocol.md:44`, add: `Advance steps via {{.McpNamespace}}/todo.check (or read full instructions with {{.McpNamespace}}/todo.list(mode: "full") / {{.McpNamespace}}/todo.read).`
     3. (`S-06`) In `implement_resolver.go:1015`, for ticket targets, remove `"If you continue anyway, note that every fact below resolved to unknown."` and in `session_state.go:472–480`, when `routeFactsMissing`, gate the `edit` todo instruction to `"Do not start source edits: route facts are missing; report blocked / revise."`.

10. **C-03 — Eliminate dual `session_key` headers on `playbook.render` + `agent.spawn` & fix `agent_playbook.go:173` `topLevelLead`:**
    - Files: `internal/mcp/playbook_render.go` (~L249–276), `internal/mcp/agent_playbook.go` (~L146–176), `internal/mcp/hosted_worker_prompt_test.go`.
    - Fix:
      1. In `playbook_render.go:249–276`, skip minting/splicing `playbookCredential` when `daemonAgents && childScope == roleDelegate` (hosted `agent.spawn`'s `MintChild` already injects the child's single authoritative delegate-scoped spawn key). For explicit renders where a rendered lead-scoped key (`roleLead` / `role: worker`) IS still spliced, keep clear two-key wording (`"Use the runner's spawn key for session state and mailbox calls; use this rendered key only for a tool requiring its additional scope."`).
      2. In `agent_playbook.go:146–176`, determine `topLevelLead` from `s.lookupSession(key)` instead of hardcoding `true`, and pass real `topLevelLead` to `renderPlanStem(name, nil, topLevelLead)` so `ticket-worker-elevated` (non-top-level) can launch `delegate-implementer` (and `prose-writer`) directly via `agent.spawn_playbook` without spurious plan-file refusal.
      3. Add tests in `hosted_worker_prompt_test.go` covering: (a) `playbook.render("delegate-implementer")` + hosted `agent.spawn` has exactly one `session_key` header (spawn key only, zero conflicting rendered keys), and (b) non-top-level worker `renderAgentPlaybook("delegate-implementer")` succeeds without plan-reservation refusal.

11. **C-04 — Clarify `runner_instructions.go:51` parent `mailbox.send` vs automatic turn-end `TurnReport`:**
    - File: `agents-plugin-tool/internal/wsagent/runner_instructions.go` (~L50–52).
    - Fix: Update the parent mailbox sentence to:
      `Your direct parent's mailbox address is \`id:%s\`. Your final message at turn end is delivered to your parent automatically; use \`mailbox.send\` only for mid-turn updates or non-final questions while continuing work, never to duplicate or replace your final report.`
    - Update affected pin tests.

12. **C-05 — Align `ticket-worker-elevated` ↔ `delegate-implementer` / `prose-writer` / `delegate-report` / `session_state.go:486`:**
    - `agents-plugin-wsflow/rsrc/ticket-worker-elevated/ticket-worker-elevated.md`:
      1. Specify `authority: "workdir-write"` when spawning implementation/prose leaves (prefer bundled `agent.spawn_playbook` for `delegate-implementer` / `prose-writer` now that C-03 fixes `topLevelLead`, with explicit `playbook.render` fallback).
      2. Commit your spine edits before each leaf spawn so every leaf starts from a clean tree; tell leaves to stage only their own paths.
      3. Tell leaves NOT to edit the ticket, append `### Result`, close/re-route the ticket, or switch branches, and to note any deferred batched build under `omitted:`.
      4. Distinguish `prose-writer` leaves: implementation leaves build, test, and commit; prose leaves run named prose checks and only commit if explicitly requested (or you commit their returned files).
      5. Review findings: you own review dispositions; send non-trivial repair edits to a fresh leaf (this is not a relay-only wrapper delegate).
      6. Multi-phase runs: route once; for each later phase reset `edit` and `review` via `todo.check(..., "pending")` and repeat Lifecycle steps 2–4.
    - `agents-plugin-wsflow/rsrc/delegate-implementer/delegate-implementer.md` (~L28): allow explicit caller-deferred verification (`(unless the assignment explicitly defers verification to the caller; record deferred checks under omitted:)`).
    - `agents-plugin-wsflow/rsrc/delegate-report.md` (~L20): clarify scope growth (`Scope grows beyond the assignment's outcome (a needed adjacent helper or test file is not growth) → stop before it; blocked.`).
    - `agents-plugin-tool/internal/mcp/session_state.go` (~L486): clarify `(no relay-only wrapper delegate; an elevated orchestrator may assign bounded repair leaves)`.

13. **C-06 — Bind captured commit range `<base>..<head>` and Round 2 findings/SHA in review handoff:**
    - Files: `internal/mcp/session_state.go` (~L487, L495–503) and check `agents-plugin-wsflow/rsrc/code-reviewer.md` (~L29).
    - Fix:
      - In `session_state.go:495–503`, update `(supply ticket path and branch)` to `(supply ticket path, branch, and commit range <base>..<head>)`.
      - In `session_state.go:487` (`implementReviewRoundsClause`), specify supplying `the Round 1 findings artifact path and repair range <prior-sha>..<head>` to the Round 2 fresh reviewer.
      - In `code-reviewer.md:29`, ensure `git.diff(mode: "stat", range: ...)` explicitly uses the supplied review range when given so clean committed branches never diff empty.

14. **C-07 — Fix `executor-wrapup.md` denied `note.write` and broad `ai-docs/` commit:**
    - File: `agents-plugin-wsflow/rsrc/executor-wrapup.md` (~L9–10, L25–26).
    - Fix:
      - L9–10: state that top-level leads record volatile context via `note.write(layer: "repo", ...)`, while spawned workers return proposed repo notes in their report for the lead to persist.
      - L25–26: replace `"commit all ai-docs/ changes"` with `"stage and commit only the explicitly named ai-docs/ paths changed by this assignment; leave unrelated changes untouched"`.

15. **C-08 — Fix `implementer.md` deprecation stub (`delegates: true`, `session_key`, legacy plan note):**
    - File: `agents-plugin-wsflow/rsrc/implementer/implementer.md` (~L4, L19–20).
    - Fix:
      - Set `delegates: true` (matching `delegate-implementer` so U-04 does not strip spawn tools from redirected callers).
      - Pass `session_key: <your key>` in `{{.McpNamespace}}/playbook.read(name: "delegate-implementer", session_key: <your key>)`.
      - Add 1 line: `"If the task block or render names a plan file or verification hint, read and follow it as your brief (never edit the plan file)."` Keep declared legacy template vars intact for T0 compatibility.

---

## Part 3 — Bucket B: Concise Wording Refinements (3 items)

16. **S-05 — Narrow shared-symbol caller mapping & direct-grep fallback:**
    - `agents-plugin-wsflow/rsrc/worker-stop-protocol.md` (~L20–22) & `agents-plugin-wsflow/rsrc/delegate-implementer/delegate-implementer.md` (~L42–45):
      - Narrow to: `"Before changing the signature, type, lifecycle, visibility, deletion, or observable contract of a shared/exported symbol..."`
      - In `delegate-implementer.md:44–45`, replace `"(if you cannot spawn, report open scope instead of guessing)"` with `"(if spawning is unavailable, run targeted grep directly; report unverified scope only if it cannot be bounded)"`.

17. **S-09 — Narrow unbounded manual reads:**
    - `agents-plugin-wsflow/rsrc/delegate-implementer/delegate-implementer.md` (~L40–41): replace `"plus any relevant manual in # Manuals"` with `"and any manual cited in the assignment (consult # Manuals only for an uncovered domain you are modifying)"`.
    - `agents-plugin-wsflow/rsrc/worker-stop-protocol.md` (~L15): replace `"files the ticket names"` with `"files your in-scope phase names"`.

18. **S-10 — Uniform async-wait no-sleep/end-turn rule & supervisor empty-diff exception:**
    - Add uniform async-wait guidance (`"While waiting for an async ws/exec job or child agent, do not sleep, poll, or set timers; end your turn so the host wakes you on completion."`) in the shared hosted worker prompt (`hosted_prompt.go` or `agent-worker-agy.md` / `worker-stop-protocol.md:37–38`, avoiding duplication with `agent-worker-codex.md`).
    - In `agents-plugin-wsflow/rsrc/worker-supervisor-triage/worker-supervisor-triage.md` (~L36–38) and `agents-plugin-wsflow/rsrc/worker-supervisor-alert/worker-supervisor-alert.md` (~L36–38), add 1 sentence: `"Empty diff is also normal for command-only (ops) or orchestrating workers delegating to child agents."`

---

## Part 4 — Bucket C: Deterministic Go Runtime Deadlocks (2 items, `(32)=a` + `(33)=a`)

19. **S-03 — Fix `implement_resolver.go` infinite `blocked / vouch` loop:**
    - File: `agents-plugin-tool/internal/mcp/implement_resolver.go` (~L861–891, L1027–1030) and `implement_resolver_test.go`.
    - Problem: When starting on a base branch (`!isImpl && !isImplement`) and `obs.TargetExists && obs.TargetAheadOfMergeRoot > 0`, `L861–891` sets `Action = "stop"` + `SuspectedOwnerStem` without checking `n.IdentityVouch`, and `L1029` interpolates `CurrentBranch` (`develop`) instead of `TargetBranch` (`impl/develop/<slug>`). Re-invoking with `identity_vouch` loops forever.
    - Fix:
      1. When `!isImpl && !isImplement && obs.TargetExists && obs.TargetAheadOfMergeRoot > 0`, check if `n.IdentityVouch` matches (`vouch.Branch == targetBranch && vouch.TicketStem == n.TicketStem`); if it matches, honor the vouch by emitting a non-destructive checkout/continue plan for `targetBranch` (matching the existing `finishImplementBranchPlanTail` / checkout semantics safely without clobbering work).
      2. At `L1027–1030`, when emitting the vouch request text, interpolate `TargetBranch` (not `CurrentBranch`) whenever `!strings.HasPrefix(CurrentBranch, "impl/") && !strings.HasPrefix(CurrentBranch, "implement/")`.
      3. Add unit tests in `implement_resolver_test.go` verifying both: (a) unvouched stop on base branch names `TargetBranch` (not `develop`), and (b) re-invoking with matching `IdentityVouch` succeeds instead of looping on `stop`.

20. **S-04 (`(33)=a`) — Keep `checkSpawnTier` strict; clamp reviewer `:<size>` to worker tier:**
    - Do NOT weaken `internal/wsagent/agent_spawn.go:226–236` (`checkSpawnTier`).
    - In `internal/mcp/session_state.go` (`implementReviewLaunchClause` / `implementReviewInstruction`, ~L484–503) and `agents-plugin-wsflow/rsrc/delegate-implementer/delegate-implementer.md` (~L55–59), add a concise rule: if a reviewer's tier (`large`, etc.) exceeds your own tier (or `agent.spawn*` refuses a higher tier), clamp the reviewer `:<size>` to your own tier and record the downgrade under `omitted:`.

---

## Verification & Final Gate (Run on `w5090` via `ws/exec.locked`)
1. Regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`go run ./cmd/ws-rsrc-manifest` or repo's manifest regen command) and verify `scripts/sync_package_assets.py --check` (or equivalent package asset check).
2. Run Go tests on `w5090` (`sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"]`, `sync_mode: "incremental"`):
   - `./internal/wsrsrc/...`
   - `./internal/wspackage/...`
   - `./internal/wsi18n/...`
   - `./internal/wsagent/...` (including `-race` on affected tests and new `builtin:explore` / `delegates=false` / `runner_instructions` tests)
   - `./internal/mcp/...` (all affected tests: `TestHostedWorkerPlaybookPrompt*`, `implement_resolver`, `session_state`, `playbook_render`, `agent_playbook`, `-short -race` on changed suites; if any pre-existing unrelated `mcp` failure appears, verify against base `460c0dbc4` only if new/unclear).
3. Run Python test suite (`python3 -m unittest` / `pytest` for plugin/package tests if applicable).
4. Commit all intended changes (including this immutable plan file `ai-docs/.plans/2026-12/09-1509-delegate.md`) in one clean commit on `impl/develop/playbook-diet-workers-v2` with `## AI Context` explaining the 3-harness footgun audit findings and decisions `(32)=a`, `(33)=a`.
5. Report commit SHA, exact verification commands and outputs, any test pin updates, and any `dogfood_surprises:` if encountered. Do NOT push or merge.
