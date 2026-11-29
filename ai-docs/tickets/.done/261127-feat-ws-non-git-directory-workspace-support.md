---
title: "비-Git 일반 폴더 워크스페이스 일급 지원"
related:
  - 261116-feat-ws-session-outside-git-folder  # superseded-concept: this ticket absorbs its undesigned Phase 1 scope
  - 261116-feat-orchestration-profile-foundation  # file-overlap: both edit lead-workflow-manual.md
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2bd2aed869dbfd31
sage-review-completeness-reviewed: 2bd2aed869dbfd31
completed: 2026-11-29
---

# Non-Git Directory First-Class Workspace Support

## Background

Today `ws` assumes every workspace is a Git repository. `wsstate.Manager.Resolve`
(`agents-plugin-tool/internal/wsstate/paths.go`) delegates directly to
`gitIdentity(m.opts.Env, repoPath)`, which fails outside a Git repository.
Because `playbook.render`, `note.*`, `mailbox.*`, `path.generate`, `tickets.*`,
`workflow_manual`, and `workflow_state` rely on `wsstate.Manager` or Git-backed
scopes, plain (non-Git) directories registered in the dashboard cannot launch
sessions (`.rnew` renders only on worktree rows in `dashboard.tmpl`, and a
plain folder has none), fail during
tool calls, or leave partially edited ticket files on disk when `scopedGitMove`
rejects a non-Git root (`agents-plugin-tool/internal/wsdoc/tickets_mutate.go`).

Making non-Git folders first-class workspaces lets users run sessions,
whiteboards, notes, mailbox, delegation, and ticket tracking in plain folders
(such as research folders or scratch workspaces) while keeping Git-only
primitives explicit and preserving seamless promotion when `.rgit` runs
`git init`.

## Decisions

*(Settled on whiteboard `(1746..1750)=a`)*

- **First-class non-Git folder workspace support (`(1746)=a`):**
  - Enable dashboard `.rnew` / session-launch arguments, session-key minting,
    and `wsstate` path-hash fallback in plain directories so `playbook.render`,
    `lead-delegate`, whiteboard, notes, and mailbox work without `.git`.
  - Git-only primitives (`git.*`, `worktree.*`, `lead-review` diff mode,
    `lead-ship`) return explicit unsupported notices for plain directories
    rather than opaque `git` failures.
  - This deliberately reverses the 517bd63f restriction (`(290)=a`, which hid
    "+ session" on plain-folder bars because lead keys were minted only at a
    Git root, and deferred minting outside Git as `(290)=b`). `(1746)=a` is
    the owner's later decision to take on that deferred scope.
  - `.rnew` placement (`(1895)`, technical): the plain folder's bar carries
    the button, because a plain folder has no worktree rows. Rejected: a
    synthetic worktree row for the folder, which would contradict the
    no-root/no-branch plain-row rule from 261113 (Prior Decisions).
- **Canonical path-hash `wsstate` key and `.rgit` promotion migration (`(1747)=a`):**
  - When `gitIdentity` detects a plain directory (non-repository), derive the
    `wsstate` `ProjectKey` and `WorktreeKey` from a hash of the canonicalized
    folder path (`EvalSymlinks`, `filepath.Clean`, Windows case normalization,
    the last delivered by `EvalSymlinks` itself per `(1896)`, not by a
    separate fold).
  - When dashboard `.rgit` (`handleWorkspaceGitInit` in
    `wsdashboard/railgitinit.go`) promotes a plain directory to a Git repository
    via `git init`, migrate (or alias-inherit) existing non-Git `wsstate`
    (notes, cached artifacts, session/metadata records) into the new Git root
    key so nothing is orphaned.
  - Key shape (`(1896)`, announced): the plain key is
    `shortHash(canonicalPath(folder))`, laid out like a Git main checkout
    (`ProjectKey == WorktreeKey`, `wsstate/paths.go:116-122`). It uses
    wsstate's existing `canonicalPath` (`paths.go:380-400`) unchanged, with no
    plain-only lowercase fold. Windows case normalization comes from
    `filepath.EvalSymlinks`, which on Windows returns the on-disk spelling of
    an existing path. A `.rgit` promotion of the folder therefore yields the
    byte-identical Git key, so the migration is alias-inherit by identity: no
    directory move, and no live hosted session sees its layout change.
    Rejected: a plain-only case fold. Git keys must stay byte-identical (T0),
    so the plain and Git keys would diverge on Windows and force a real
    migration under live sessions.
  - Plain-resolution cache (`(1897)`, technical): cache the plain answer next
    to `gitIdentities`, keyed by the canonical folder. On every hit,
    revalidate it by one stat of `<folder>/.git`, the same cost a Git entry
    pays (`paths.go:248-259`, `:291-311`), so a `.rgit` promotion is seen at
    once. Re-run the Git probe once the entry is older than a bounded TTL
    (at most 60 s; the implementer picks the value), so a repository created
    in an ancestor folder is noticed within the TTL. Rejected: a stat-only
    rule, which stays wrong about an ancestor repository until restart.
  - Plain metadata (`(1899)`, technical): `ProjectMetadata` and
    `WorktreeMetadata` keep the main-checkout shape, with `RootPath` set to
    the canonical folder. No new persisted metadata field. The resolution
    reports plain mode to callers in memory, which feeds `project_mode: plain`.
    Rejected: a persisted plain marker. After promotion it would go stale
    under the identical key.
- **Note/mailbox layer mapping and `note.query()` symmetry (`(1748)=a`):**
  - Map the canonical folder path hash to the `worktree` layer (including
    `@worktree` mailbox scope) and fall back `clone` to the same root or an
    explicitly inactive layer cleanly.
  - Clone layer (`(1898)`, technical): the clone layer maps to the same root.
    Because the plain key has the main-checkout shape (`(1896)`), the clone
    layer gets a real `SharedDir` in the same project directory, as a Git
    main checkout has today. Rejected: an inactive clone layer, which would
    orphan clone-layer notes on `.rgit` and keep the multi-layer
    `note.query()` special case.
  - Fix the asymmetry where multi-layer `note.query()` (`searchNoteLayers` in
    `mcp/note_tools.go`) fails hard on `LayerClone` resolution while
    `wsnote.ComputeIn` (`wsnote/inject.go`) silently ignores layer errors.
- **Plain-FS `tickets.move` / `tickets.close` fallback and partial-overwrite fix (`(1749)=a`):**
  - Add an `os.Rename`-based plain-filesystem fallback for `tickets.move` and
    `tickets.close` in non-Git directories (`guardOccupiedRoot` in
    `mcp/occupied_root.go` applies to Git repositories only; `tickets.acquire`
    and `tickets.release` return explicit no-index guidance).
  - Fix the existing partial-overwrite bug in `wsdoc/tickets_mutate.go` where
    `TicketsClose` / `TicketsMove` write frontmatter, `## Resolution`, or
    sage-review posture to disk before `scopedGitMove` / `atomicGitMove` fails
    when `scope == nil` or no Git repository exists. Pre-validate moveability
    before any disk write or route non-Git directories cleanly to the plain-FS
    rename path.
- **`project_mode: plain`, Git-nudge suppression, and playbook branches (`(1750)=a`):**
  - Emit `project_mode: plain` in `workflow_manual` and `workflow_state`
    (`mcp/workflow_manual.go` and session-state rendering) for plain-directory
    sessions.
  - Suppress Git-only nudges in plain mode: `wsreview.CheckpointNudgeWith`,
    `reviewTrackNudge`, `occupiedRootAnnouncement`, and Git-only `"gitignored"`
    guidance in `noteOversizeChallengeFor` (`mcp/note_tools.go`) and
    `manualsAuthoringGuidance` (`mcp/manuals_announcement.go`).
  - Add explicit non-Git branches (skipping branch, commit, and worktree steps)
    in `lead-workflow-manual`, `lead-delegate`, and `lead-bootstrap` playbooks,
    keeping `agents-plugin-wsflow/` mirrored and downstream-neutral.
- **Bootstrap prompt card in unbootstrapped plain folders (`(1893)=a` + owner
  follow-up, 2026-11-29):**
  - Owner (verbatim): "아, 다른 건 아니고 'git directory가 아닙니다' 할 때,
    부트스트랩 권고를 이 non-git-dir에도 띄우면 좋겠다 싶어서요. 그거 하나만
    추가로?"
  - A live hosted lead session in a plain directory (`project_mode: plain`)
    with no ws workflow (no `ai-docs/WORKFLOW.md`, no `AGENTS.md`
    `Template Version` marker) shows the same inline conversation-pane
    bootstrap card as an unbootstrapped Git repository. The surface is
    unchanged: `GET /s/<reply-id>/bootstrap-prompt[?fresh=1]`,
    `POST /s/<reply-id>/bootstrap-prompt/dismiss`, and the client-side start
    (`wsComposerRunCommand("lead-bootstrap")` or the plain-message fallback;
    there is no server start route). Today the card is suppressed outside Git:
    `bootstrapTopLevel` returns `""` for a `gitNoRepo` badge
    (`wsdashboard/bootstrap_prompt.go:262-268`), `bootstrapAnswerFor` stops on
    an empty top level (`bootstrap_prompt.go:281-283`), the dismiss route
    answers 409 "in no git repository" (`bootstrap_prompt.go:333-338`), and
    `TestBootstrapPromptVisibilityGate` asserts a non-Git folder must not see it
    (`bootstrap_prompt_test.go:248-253`).
  - Plain-folder detection takes only Git's explicit non-repository badge
    (`gitNoRepo`, set solely on "not a git repository" in
    `wsdashboard/gitbadge.go:106-114`) together with the Phase 1 plain
    resolution; `gitPending` and `gitFailed` stay suppressed (no prompt on
    doubt).
  - The per-folder dismissal key is the Phase 1 `wsstate` canonical path-hash
    workspace key, namespaced so it can never collide with a canonical Git
    common-dir key (`bootstrapRepoKey`, `bootstrap_prompt.go:212-223`). It is
    stored in the existing `bootstrap_prompt_dismissals` table through
    `wsmeta.Store.PutBootstrapDismissal` (`wsmeta/bootstrap_dismissal.go:17-30`).
    On `.rgit` promotion, `handleWorkspaceGitInit` copies a plain-folder
    dismissal to the new repository's canonical `<root>/.git` key after
    `git init` succeeds (`wsdashboard/railgitinit.go:107-115`), so a folder the
    owner dismissed stays dismissed as a repository.
  - "Start" launches `lead-bootstrap`, which follows its Phase 4 non-Git branch
    (skipping `.gitignore` and commit steps; today it commits unconditionally
    at `agents-plugin/rsrc/lead-bootstrap/lead-bootstrap.md:19`, `:47`,
    `:60`, `:86`, and edits `.gitignore` at `:43`).
  - Rejected: a separate plain-only prompt route or store. Reusing the existing
    route and table keeps one client and one dismissal model.
- **Compatibility tier — T0 transparent:**
  - Additive fallback for non-Git directories only. Existing Git repositories
    retain identical `wsstate` keys, `gitIdentity` resolution, and Git-backed
    `tickets.*` / `note.*` behavior; `project_mode` is additive metadata that
    older clients ignore safely.
  - The plain-folder bootstrap prompt adds no schema, route, or JSON field.
    `bootstrap_prompt_dismissals` is a T0 additive table with `SchemaVersion`
    unchanged (`wsmeta/store.go:517-524`, `SchemaVersion = 1` at `:43`). A plain-folder key is just another
    `repo_key` row (`ON CONFLICT(repo_key) DO NOTHING`,
    `wsmeta/bootstrap_dismissal.go:25-27`). An older daemon loads every row
    into its dismissal map (`wsmeta/snapshot.go:469-475`,
    `wsdashboard/daemon_start.go:319-321`) and never matches a namespaced plain
    key, because it shows no card outside Git. The `bootstrapAnswer` JSON
    shape (`bootstrap_prompt.go:79-86`) is unchanged. The `.rgit` dismissal
    copy only inserts the Git key and leaves the plain row in place, so a
    downgrade or a re-run is idempotent.

## Constraints

- **Performance & Windows AV (`ai-docs/manuals/performance.md`):**
  - Cache non-Git canonical path-hash resolution in memory alongside
    `gitIdentities` (`wsstate/paths.go`) without spawning redundant `git`
    subprocesses on repeated tool calls, and keep interactive paths free of
    unnecessary disk I/O.
  - The plain-folder bootstrap prompt keeps the existing memory-first
    file-touch budget (`wsdashboard/bootstrap_prompt.go:26-36`): reuse the
    per-root cached check, run one `WORKFLOW.md` stat before any bounded
    `AGENTS.md` read, and add no polling. No Git watcher change notification
    arrives for a plain folder, so staleness is bounded by fresh checks (the
    click, or a conversation change while the card shows) and by
    `bootstrapCacheTTL`.
- **Release compatibility (`ai-docs/manuals/release-compatibility.md`):**
  - Preserve T0 compatibility across shared stores, MCP responses, and
    `wsstate` directory layouts; existing Git project keys and persisted data
    must remain unchanged.
  - Plain-folder bootstrap dismissals reuse the `bootstrap_prompt_dismissals`
    table with no schema or `SchemaVersion` change. Existing Git dismissal keys
    and their lookup must stay byte-identical.
- **Shipped-surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`):**
  - All new/edited playbook prose, MCP unsupported notices, and manual/nudge
    variants under `agents-plugin/`, `agents-plugin-wsflow/`, and
    `agents-plugin-tool/` must be downstream-neutral and cite zero devenv-only
    files, tickets, or repo layout paths.
- **Skill authoring (`ai-docs/manuals/skill-authoring.md`):**
  - Keep non-Git branches in `lead-workflow-manual`, `lead-delegate`, and
    `lead-bootstrap` concise, scoped (Layer 3 prose only), and failure-cited.
- **Overlap with 261116-feat-orchestration-profile-foundation (`(1900)`,
  technical):** that ready ticket splits `lead-workflow-manual.md` into core
  and sub-lead includes and pins `direct` output byte-identical across the
  split. If it lands first, put the Phase 4 non-Git branch in the core
  include, so the `orchestrate` variant carries it too. Whichever ticket
  lands second re-captures the byte-identical baseline. This is a file
  overlap, not a behavior conflict.
- **wsflow mirroring (`ai-docs/manuals/wsflow-mirroring.md`):**
  - Keep `agents-plugin-wsflow/` skill shims and `rsrc/` product-mode
    rendering synchronized with shared playbooks and covered by wsflow bundle
    tests.
- **MCP contract (`ai-docs/manuals/ws-mcp.md`):**
  - Preserve argument prechecks, `session_key` binding, and clear fail-loud
    vs advisory behavior across all MCP handlers.
- **Dashboard visual design (`ai-docs/manuals/dashboard-style.md`):**
  - Keep `.rnew` and `.rgit` rail controls on plain-folder rows consistent with
    Werkschaft's borderless Material tonal surface tokens and compact icon
    button sizing.
  - The bootstrap card in a plain folder reuses the existing `.bpcard` markup
    and styles (`assets/dashboard-bootstrap-prompt.js`,
    `assets/dashboard-bootstrap-prompt.css`) unchanged. It adds no plain-only
    visual variant.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin/rsrc/, agents-plugin/skills/, agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin/rsrc/, agents-plugin/skills/, agents-plugin/hooks/, agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 261110-feat-ws-dashboard-workspaces (2026-11-12, Decisions): "A workspace is a repository's root worktree or a plain non-git folder (user, (08) b and note; announced, (11)). Only those can be added." — bearing: supports
- 25af5b11 (2026-11-16, commit): "Use exactly git init with cmd.Dir set to the authorized folder rather than -C, branch arguments, staging, commits, or configuration. Only stored/listed-session plain-folder paths are admitted" — bearing: constrains
- 5b8e2842 (2026-11-29, commit): "T0 compatible: bootstrap_prompt_dismissals is an additive wsmeta table; SchemaVersion stays 1 so older binaries ignore it. Dismissal is never written into the repo." — bearing: constrains
- 478ab66b (2026-11-29, commit): "Cross-harness Start action runs lead-bootstrap command when in snap.Commands (Claude/AgY/Pi-RPC) and falls back safely to plain non-slash ws/playbook.read(name: \"lead-bootstrap\") message on Codex." — bearing: supports
- 261121-bug-ws-dogfood-tool-surprises (2026-11-22, commit): "Compatibility: T0, the directory name and path.generate result shape are unchanged; an older binary that expects report-paths only creates it through its own Ensure." — bearing: constrains
- d87e9f2e (2026-05-03, commit): "The user chose local path identity over origin-based identity because workflow state should remain stable for local-only repositories, forks, mirrors, and repositories whose remote changes." — bearing: supports
- 260720-wsdoc-commit-boundary (2026-11-10, commit): "wsexec is a new leaf package because wsdoc may not import wsgit (the {#260720-wsdoc-commit-boundary} rule) and wsstate sits below wsgit; one copy of the lookup beats two more." — bearing: constrains
- 261113-feat-ws-dashboard-session-rail-tree (2026-11-14, commit): "A plain-folder row's copy tag has no root and no branch, matching what the head copies outside git. Rejected: root = the workspace path, which would make the rail and head strings differ." — bearing: constrains
- 517bd63f (2026-11-11, commit): "Phase 1 showed '+ session' on plain-folder bars, but a lead key is minted at a Git worktree root and the spawn route refuses other roots. Decision 10 now limits the entry to worktree rows" — bearing: reversed by `(1746)=a` (see Decisions)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsstate/paths.go, agents-plugin-tool/internal/wsdoc/tickets_mutate.go, agents-plugin-tool/internal/wsnote/inject.go, agents-plugin-tool/internal/wsdashboard/bootstrap_prompt.go, agents-plugin-tool/internal/wsdashboard/railgitinit.go, agents-plugin-tool/internal/wsdashboard/gitbadge.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl, agents-plugin-tool/internal/wsagent/runner_create.go, agents-plugin-tool/internal/mcp/server_sessions.go, agents-plugin-tool/internal/mcp/agent_keys.go, agents-plugin-tool/internal/mcp/server_dispatch_tickets_playbook.go, agents-plugin-tool/internal/mcp/note_tools.go, agents-plugin-tool/internal/mcp/occupied_root.go, agents-plugin-tool/internal/mcp/workflow_manual.go, agents-plugin-tool/internal/mcp/manuals_announcement.go, agents-plugin-tool/internal/wsi18n/tables/*.json, agents-plugin/rsrc/lead-bootstrap/lead-bootstrap.md, agents-plugin/rsrc/lead-workflow-manual/lead-workflow-manual.md, agents-plugin/rsrc/lead-delegate/lead-delegate.md, agents-plugin-wsflow/ |
| scope.surface | cross-module | updates wsstate, wsdoc, wsnote, wsdashboard, wsagent, mcp, wsi18n, and both agents-plugin/ and agents-plugin-wsflow/ playbook surfaces |
| scope.new_public_symbol | no | none specified; modifies existing Resolve/Ensure, TicketsMove/TicketsClose, MintLead/LeadRoot, ComputeIn, and dashboard/MCP handlers |
| scope.new_type_contract | yes | additive project_mode: plain metadata in workflow_manual/workflow_state, plain wsstate fallback/namespaced bootstrapRepoKey, and plain-mode tool/playbook contracts |
| scope.test_surface | existing | agents-plugin-tool/internal/wsstate/paths_test.go, agents-plugin-tool/internal/wsdoc/tickets_mutate_test.go, agents-plugin-tool/internal/wsnote/inject_test.go, agents-plugin-tool/internal/mcp/note_tools_test.go, agents-plugin-tool/internal/wsdashboard/bootstrap_prompt_test.go, agents-plugin-tool/internal/wsdashboard/railgitinit_test.go, agents-plugin-tool/internal/wsdashboard/frontend-bootstrap-prompt.test.js, agents-plugin-tool/internal/wsi18n/i18n_test.go, agents-plugin-tool/internal/wsi18n/keys_test.go, agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py |
| complexity.reuse_points | confirmed | read wsstate.Manager, canonicalSetupRoot, TicketsClose/TicketsMove, handleWorkspaceGitInit, bootstrapPrompt, PutBootstrapDismissal, searchNoteLayers, wsnote.ComputeIn, and guardOccupiedRoot |
| complexity.side_effect_risk | high | mutates wsstate cache layout, .rgit promotion state, ticket files via os.Rename, session key stores, and wsmeta dismissals across Git and non-Git transitions |
| risk.correctness | high | must separate explicit non-repository diagnostics from corrupt, permission, or unsafe-ownership Git failures across wsstate, canonicalSetupRoot, gitbadge, and railgitinit |
| risk.fit | moderate | spans 4 phases across Go packages, frontend templates/i18n, and ws/wsflow playbooks while keeping shipped surfaces downstream-neutral and preserving wsdoc/wsgit boundaries |
| risk.test | high | needs symlink/Windows case-folding, .rgit state and dismissal carry-over, partial-overwrite prevention, and inverted TestBootstrapPromptVisibilityGate coverage |
| risk.security_or_contract | high | touches canonicalSetupRoot/MintLead root validation, guardOccupiedRoot, T0 compatibility across wsstate/wsmeta/bootstrapAnswer, and fail-closed git safety checks |

## Phases

### Phase 1: `wsstate` Path-Hash Fallback, Dashboard `.rnew`, and `.rgit` Migration

1. **Canonical path-hash fallback in `wsstate`:**
   - Update `wsstate.Manager.Resolve` / `Ensure` (`wsstate/paths.go`) so
     plain directories (explicit Git non-repository result, distinct from
     corrupt/permission failures) resolve deterministically via a hash of the
     folder path under wsstate's existing `canonicalPath`, with no separate
     case fold. The main-checkout-shaped metadata is written with the
     canonical folder as `RootPath`. The key shape and canonicalization
     follow `(1896)`, the cache and its invalidation follow `(1897)`, and the
     metadata and in-memory plain-mode report follow `(1899)`.
2. **Plain-root acceptance in MCP session setup and lead-key minting:**
   - Today every lead entry point rejects a non-Git root through
     `canonicalSetupRoot` (`mcp/server_sessions.go:14-20`), which delegates to
     `canonicalGitRoot` (`mcp/server_sessions.go:303-320`). That function runs
     `git rev-parse --show-toplevel` and fails with
     `root %q is not inside a Git worktree` (`:308-311`). The callers are:
     - session bootstrap `handleLeadLogin` (`mcp/server_sessions.go:36-39`);
     - FRESH `workflow_manual` with `root` (`mcp/workflow_manual.go:568-572`);
     - hosted lead-key minting `AgentKeyStore.MintLead` / `LeadRoot`
       (`mcp/agent_keys.go:64-70`, `:82-84`);
     - the dashboard/runner lead spawn, which answers
       `a lead session needs a git worktree` (`wsagent/runner_create.go:286-291`)
       and is the server half of `.rnew`.
     `playbook.render` `root_override` calls `canonicalGitRoot` directly
     (`mcp/server_dispatch_tickets_playbook.go:512-517`). Verified identical on
     `develop` (empty `HEAD..develop` diff for these files).
   - Make `canonicalSetupRoot` try the Git top level first. Only on Git's
     explicit non-repository result should it fall back to the Phase 1 plain
     canonical path: absolute path, then `EvalSymlinks`, then
     `filepath.Clean`, the same steps `canonicalGitRoot` already applies to a
     Git top level (`server_sessions.go:316-319`). This matches item 1, with
     no separate case fold (`(1896)`).
     Corrupt, permission, or unsafe-ownership failures and the `<cwd>`
     sentinel still fail loud. This lets `handleLeadLogin`, `workflow_manual`,
     `MintLead` / `LeadRoot`, and the runner lead spawn accept a plain folder.
     `MintCompanionLead` already tolerates a non-Git root
     (`mcp/agent_keys.go:100-103`) and needs no change. Route
     `playbook.render` `root_override` through the same plain-aware
     resolution, so `lead-delegate` and `lead-bootstrap` renders bind to a
     plain root.
   - Keep `canonicalGitRoot` strict for Git-only primitives: the `git.merge`
     session root (`mcp/git_merge.go:247`) and worktree acquisition
     (`mcp/worktree_tools.go:429`). Phase 2 owns their unsupported notices.
     Existing Git roots canonicalize byte-identically (T0).
3. **Dashboard `.rnew` and `.rgit` migration:**
   - Enable `.rnew` session creation and plain-folder workspace args in
     `wsdashboard` (`dashboard.tmpl` and workspace/session launch paths).
     Today `.rnew` renders only on worktree rows, and a plain folder has none.
     Put the `.rnew` button on the plain folder's bar instead: `data-root` is
     the folder path, `data-branch` is empty, and the title names the folder
     (`(1895)`). `TestRailMarkupHostedSessions` (`wsdashboard/rail_test.go`)
     asserts that a plain folder's bar has no `.rnew`. Invert that case, and
     keep the assertion that a repository's bar has no `.rnew`.
   - Update `handleWorkspaceGitInit` (`wsdashboard/railgitinit.go`) so
     promoting a plain directory via `.rgit` migrates or alias-inherits
     existing non-Git `wsstate` (notes, generated artifacts, session/metadata
     entries) into the new Git root key cleanly. Under `(1896)` the keys are
     identical, so the hook moves no files. It only drops the cached plain
     resolution for the folder, so the next `Resolve` reports Git.
4. **Verification:**
   - Unit and integration tests for `wsstate` plain-folder key stability,
     symlink/case normalization, `.rnew` session launch on plain folders, and
     `.rgit` promotion preserving prior `wsstate`. The promotion test asserts
     that the plain and post-`git init` `ProjectKey` / `WorktreeKey` are
     equal (`(1896)`). A cache test covers both invalidations from `(1897)`:
     a `.git` created in the folder is seen on the next hit, and a stale plain
     entry is re-probed after the TTL.
   - MCP tests for plain-root session bootstrap, FRESH `workflow_manual` with
     a plain `root`, `MintLead` / `LeadRoot`, and `playbook.render`
     `root_override`. Add a runner lead-spawn test on a plain folder. Add
     negative cases: a corrupt or unsafe Git directory still fails, and
     `git.merge` / worktree acquisition stay Git-only.

### Result (09b7e0b82) - 2026-11-29

- **Landed:** `09b7e0b82` (spine), `e8250333d`, `3b0e77c41`, `e7df4949c`,
  `878c30419`, `98f603ba3`, `d4b95b05e`.
- **`wsstate` plain fallback** (`wsstate/plain.go`, `paths.go`):
  - A folder resolves as plain only on Git's explicit diagnostic: exit 128
    plus the C-locale `fatal: not a git repository (or any` prefix.
  - The probe runs only on the Git failure path, so existing Git roots keep
    their keys and errors byte for byte (T0).
  - A folder whose own `.git` Git skipped, a dangling gitfile, dubious
    ownership, a bare repository, or a non-directory all keep the original
    fail-loud error.
  - Key: `shortHash(canonicalPath(folder))`, laid out as a main checkout
    (`(1896)`), so `git init` yields the identical `ProjectKey` /
    `WorktreeKey`.
  - Cache (`(1897)`): a `.git` appearing drops the entry, and the entry is
    re-probed after a 30 s TTL. `ForgetPlainRoot` serves the `.rgit` hook.
  - `Layout.Plain` is held in memory only (`(1899)`).
- **MCP setup roots:**
  - `canonicalSetupRoot` tries the Git top level first and falls back to the
    plain canonical path only for an absolute root.
  - It now serves `handleLeadLogin`, FRESH `workflow_manual`, `MintLead` /
    `LeadRoot`, the runner lead spawn, and `playbook.render`
    `root_override`.
  - `canonicalGitRoot` stays strict for `git.merge` and worktree
    acquisition.
- **Dashboard:**
  - A plain folder's bar now carries `.rnew` (`data-root` is the folder,
    `data-branch` is empty). A repository's bar carries none.
  - `handleWorkspaceGitInit` calls `wsstate.ForgetPlainRoot` and drops the
    folder's memoized "no repository" `railFallbacks` entries, so sessions
    registered while the folder was plain find the new repository (review
    fix in `d4b95b05e`).
- **Hosted harness survey (design-review follow-up):**
  - A read-only survey of Claude, Codex, AgY, Pi, and werk found no git exec
    and no `.git` writes in `wsagent`. Only the `LeadRoot` gate blocked plain
    folders.
  - Codex app-server trust prompting in a plain folder was not exercised and
    is a manual smoke item.
- **Verification:**
  - `wsstate` tests (`plain_test.go`): key stability, symlink
    normalization, both cache invalidations, and the negative cases.
  - `TestGitInitPromotionKeepsStateKeys`: keys stay equal across
    `git init`.
  - `TestMintLeadAcceptsAPlainFolderButNotABrokenRepository` and
    `TestDashboardGitInitUnbornRailAndSpawnEligibility`.
  - `TestPlainFolderRunnerCreatesLeadSession`: the runner with the
    production `AgentKeyStore` roots the session at the folder, and a broken
    repository never opens.
  - `TestPlainFolderPlaybookRenderRootOverrideBindsPlainFolder` and
    `TestPlainFolderGitOnlyToolsAnswerUnsupported`, which includes
    `git.merge` and `worktree.acquire`.
  - `TestRailMarkupHostedSessions` and `TestGitInitRailMarkup`.
  - `TestGitInitBrowser` passes in light and dark themes, with
    `WS_PLAYWRIGHT_MODULE` set to the cached Playwright.
- **Decision:** a subfolder of a broken ancestor repository (an invalid
  `.git` that Git skips while searching upward) still resolves as plain,
  because Git itself reports "not a git repository" there. This is an
  accepted limitation, recorded as a minor review finding.

### Phase 2: `worktree` / `@worktree` Note & Mailbox Scopes and `note.query()` Symmetry

*Depends on Phase 1 `wsstate` plain-folder resolution.*

1. **Layer and mailbox scope mapping:**
   - Map plain-folder `wsstate` keys to `wsnote.LayerWorktree` and the
     `@worktree` mailbox scope. Map `wsnote.LayerClone` to the same root
     (`(1898)`), so multi-layer queries never error.
2. **`note.query()` symmetry and Git-only MCP notices:**
   - Update `searchNoteLayers` (`mcp/note_tools.go`) so multi-layer
     `note.query()` never fails asymmetrically on plain directories while
     `wsnote.ComputeIn` (`wsnote/inject.go`) degrades cleanly.
   - Return explicit unsupported notices from `git.*` and `worktree.*` MCP
     handlers when invoked in a plain directory.
3. **Verification:**
   - Tests for `note.write` / `note.query` (single-layer and multi-layer,
     with a clone-layer note readable in the plain folder and still readable
     after `.rgit`),
     `wsnote.ComputeIn`, `@worktree` mailbox send/recv, and `git.*` /
     `worktree.*` unsupported notices in plain directories.

### Result (71f6574e1) - 2026-11-29

- **Unsupported notice:** one dispatcher gate (`plainGitOnlyRefusal`,
  `mcp/plain_mode.go`) answers every `git.*` / `worktree.*` call rooted in a
  plain folder with an explicit notice. The notice names `project_mode: plain`
  and says `git init` promotes the folder.
  - The gate runs after argument validation, so a call needs schema-valid
    arguments to reach it.
  - A root that fails to resolve falls through to the handler's own error.
- **Note layers and mailbox:** under `(1898)` the plain worktree and clone
  layers both resolve through the Phase 1 `wsstate` fallback.
  - `searchNoteLayers` keeps its fail-loud contract, with no special-case
    degrade.
  - Mailbox `@worktree` / `@clone` scopes already go through `wsstate` and
    needed only test coverage.
  - In a plain folder, `wsnote.ComputeIn`'s cleanup warning degrades silently.
- **Verification:** these tests pass:
  - `TestPlainFolderNoteLayersQueryAndSurviveGitInit`: multi-layer
    `note.query`, and a clone-layer note still readable after `git init`.
  - `TestPlainFolderMailboxWorktreeScopeDelivers`.
  - `TestPlainFolderGitOnlyToolsAnswerUnsupported`: `git.status`, `git.log`,
    `git.merge`, `worktree.list`, and `worktree.acquire` are refused, and
    `git.status` works again after `git init`.

### Phase 3: Plain-FS `tickets.move` / `tickets.close` Fallback and Partial-Overwrite Fix

*Depends on Phase 1 plain-directory detection.*

1. **Pre-write validation and plain-FS fallback in `wsdoc/tickets_mutate.go`:**
   - Fix the partial-overwrite bug in `TicketsClose` / `TicketsMove` where
     `writeFrontmatterField`, `appendResolution`, or sage-review frontmatter
     edits land on disk before `scopedGitMove` / `atomicGitMove` fails.
   - Route non-Git directories to an `os.Rename`-based move/close path (creating
     the destination status directory when needed) after all status/pre-flight
     checks pass.
2. **Lease and occupied-root handling:**
   - Limit `guardOccupiedRoot` (`mcp/occupied_root.go`) to Git repositories;
     return explicit no-index guidance from `tickets.acquire` and
     `tickets.release` in plain directories.
3. **Verification:**
   - Regression tests proving failed moves never leave partial disk mutations,
     plus plain-directory `tickets.move`, `tickets.close`, `tickets.acquire`,
     and `tickets.release` coverage.

### Result (31f444e2e) - 2026-11-29

- **Landed:** `31f444e2e`, plus a review follow-up in `d4b95b05e` and test
  updates in `e7df4949c` and `d55014d91`.
- **Plain move and close:** `TicketsClose` / `TicketsMove` take an explicit
  `Plain` option, which the MCP handlers resolve through
  `wsstate.IsPlainFolder`.
  - In a plain folder they move with `os.Rename` and never call git.
  - Decision: `Plain` is set by the caller instead of wsdoc detecting it.
    Existing wsdoc tests run mock runners in non-Git temp dirs and pin exact
    git call counts, so self-detection would have rerouted them.
- **Partial-overwrite fix:**
  - A read-only destination pre-flight refuses an occupied status path
    before any write.
  - When a move fails after its writes, an unscoped call restores (and in
    Git re-stages) the ticket's original bytes.
  - A scoped call keeps its partial-mutation notice. The notice is also
    returned when a restore fails, or when the Resolution append fails after
    the close date was written.
- **Leases and occupied root:**
  - `tickets.move` skips `guardOccupiedRoot` in a plain folder.
  - `tickets.close` drops its merge and review nudges there.
  - `tickets.acquire` / `tickets.release` answer `status: ok` with an
    explanation that the folder has no ticket ownership index.
- **Verification:** these tests pass:
  - `TestPlainTicketsCloseRenamesWithoutGit`,
    `TestPlainTicketsMoveRenamesWithoutGit`,
    `TestPlainTicketsMutationRefusesOccupiedDestinationBeforeWriting`, and
    `TestPlainTicketsCloseRollsBackWhenRenameFails`. The last one: a
    read-only `.done`, the original bytes restored, no notice, and no git
    call.
  - `wsdoc/tickets_scope_test.go`: rollback and notice coverage for the Git
    scoped and unscoped paths.
  - `TestPlainFolderTicketsMoveAndCloseRenameWithoutGit` (MCP) and
    `TestPlainFolderTicketsAcquireAndReleaseExplainNoIndex`.
  - `TestTicketsCloseDeliversPartialMutationNoticeOverMCP` and
    `TestTicketsCloseCLIDeliversPartialMutationNotice`. Both now reach the
    post-write branch through a read-only `.done`, since the pre-flight
    refuses an occupied path.

### Phase 4: `project_mode: plain`, Nudge Suppression, Playbooks, and wsflow Mirroring

*Depends on Phases 1–3. Item 1 needs Phase 1 (plain-mode report) and Phase 3
(the `guardOccupiedRoot` limit behind `occupiedRootAnnouncement`). Item 2
needs Phases 1 and 2 (the unsupported notices its branches cite). Item 3
needs Phase 1 and item 2. Phases 2 and 3 are independent of each other.*

1. **`project_mode: plain` and Git-nudge suppression:**
   - Emit `project_mode: plain` in `workflow_manual` and `workflow_state`
     (`mcp/workflow_manual.go` and session-state output) when the workspace is a
     plain directory.
   - Suppress `wsreview.CheckpointNudgeWith`, `reviewTrackNudge`,
     `occupiedRootAnnouncement`, and Git-only `"gitignored"` phrasing in
     `noteOversizeChallengeFor` (`mcp/note_tools.go`) and
     `manualsAuthoringGuidance` (`mcp/manuals_announcement.go`) in plain mode.
2. **Playbook non-Git branches and `wsflow` mirroring:**
   - Add concise non-Git branches (skipping branch, commit, and worktree steps;
     returning explicit unsupported notices for `lead-review` diff mode and
     `lead-ship`) in `lead-workflow-manual`, `lead-delegate`, and
     `lead-bootstrap` playbooks under `agents-plugin/rsrc/`.
   - Verify downstream-neutrality (`shipped-surface-boundary.md`),
     `skill-authoring.md` compliance, and `agents-plugin-wsflow/` product-mode
     mirroring and tests.
3. **Bootstrap prompt card in unbootstrapped plain folders:**
   *Uses the Phase 1 `wsstate` path-hash key and `.rgit` hook. It lands here,
   after the `lead-bootstrap` non-Git branch above, so the card never offers a
   playbook that would fail on Git steps.*
   - **Non-Git detection path (`wsdashboard/bootstrap_prompt.go`):** when
     `d.git.badge(root)` is `gitNoRepo` and Phase 1 resolves the session root
     as a plain directory, `bootstrapAnswerFor` / `bootstrapTopLevel` use the
     canonical plain folder as the detection root. It goes through the same
     `bootstrapPrompt.check` / `detect` with the badge's `At` as the cache key.
     `gitPending` and `gitFailed` keep returning no prompt.
   - **Dismissal key:** `bootstrapRepoKey`, or a sibling plain helper, returns
     the namespaced Phase 1 path-hash key for a plain folder, so
     `handleBootstrapDismiss` persists through
     `wsmeta.Store.PutBootstrapDismissal` instead of answering 409. The
     Git-path branches of `bootstrapRepoKey` stay unchanged.
   - **`.rgit` dismissal carry-over (`wsdashboard/railgitinit.go`):** after a
     successful `git init` in `handleWorkspaceGitInit`, if the folder's plain
     key is dismissed, insert the canonical `<root>/.git` key into the wsmeta
     store and the in-memory map, then drop the root's cached check
     (`d.bootstrap.invalidate`). This extends the Phase 1 `wsstate` migration
     hook in the same handler.
   - **`lead-bootstrap` non-Git execution:** a card "Start" in a plain folder
     sends the unchanged `lead-bootstrap` command or fallback message. The
     playbook's non-Git branch (item 2 above) skips the `.gitignore` and commit
     steps and finishes the scaffold, after which the next fresh check hides
     the card.
   - **Copy:** where the `js.bootstrap.body` / `js.bootstrap.dismiss` strings
     in the `wsi18n/tables/*.json` locale tables say "repository/repo",
     reword them to project-neutral phrasing in every locale. Do not add a key
     or a JSON field. Update the "git repository" wording in the
     `dashboard-bootstrap-prompt.js` header comment and in the
     `bootstrap_prompt.go` doc comments to match.
4. **Verification:**
   - MCP tests for `workflow_manual` / `workflow_state` `project_mode: plain`
     and suppressed nudges, plus `ws` and `wsflow` playbook/bundle verification
     tests.
   - `wsdashboard` bootstrap-prompt tests: invert the non-Git assertion in
     `TestBootstrapPromptVisibilityGate` so a Phase 1 plain folder shows the
     card while `gitPending` / `gitFailed` do not. Add plain-folder cases for
     dismissal persistence, extending
     `TestBootstrapPromptDismissalPersistsPerRepo`, and for the file-touch
     budget, extending `TestBootstrapCheckTouchesTheDiskOnlyWhenItMust`. Add a
     `.rgit` test proving a dismissed plain folder stays dismissed after
     `git init`, with the plain row left intact. Run
     `frontend-bootstrap-prompt.test.js` and the `wsi18n` package tests (`i18n_test.go`, `keys_test.go`).

### Result (a1a24dbc5) - 2026-11-29

- **Landed:** `6e4704a5a` (item 1), `2d0017f35` (item 2), and `a1a24dbc5`
  (item 3), plus a lite-review follow-up in `d4b95b05e`.
- **`project_mode: plain` (item 1):**
  - `workflow_manual` (FRESH-with-root and CONTINUE), `workflow_state`, and
    the hosted session-state render carry a `project_mode: plain` line under
    `## Session State` for a plain folder.
  - The line is additive: Git roots render byte-identically to before, and
    `workflow_state` stays the exact suffix of the CONTINUE manual.
  - In plain mode these are skipped: the occupied-root banner, the
    review-watermark checkpoint nudge (also on mode entry and
    `route.resolve_implement`), and the review-track nudge.
  - The Manuals guidance and the oversize-note challenge drop their Git-only
    "gitignored" phrasing. Repo-layer oversize advice keeps "tracked manual",
    because the ticket scopes the suppression to "gitignored" only.
  - Decision: `notesCleanupWarning` is left unchanged. Its `git rev-parse`
    fails in a plain folder and it returns empty, so it degrades silently
    rather than misleading.
- **Playbooks and wsflow (item 2):**
  - `lead-workflow-manual` gets a plain branch:
    - skip every branch, commit, merge, and worktree step;
    - report `lead-review` diff mode and `lead-ship` as unsupported, naming
      `git init` as the promotion path. This is stated once in the
      always-loaded `### Git` section (skill-authoring non-redundancy).
  - `lead-delegate`: the executor reports changed paths instead of
    committing.
  - `lead-bootstrap`: skips the `.gitignore`, commit, and ticket-index steps.
  - Decision: `delegate-implementer` also gets a one-paragraph plain
    carve-out, beyond the three named playbooks. Its unconditional commit
    step would otherwise hit `git.commit`'s plain refusal mid-run.
  - The wsflow rsrc mirror, the manifest, and the harness-wording goldens
    are regenerated.
- **Bootstrap card (item 3):**
  - For a `gitNoRepo` badge on a plain folder, `bootstrapTopLevel` returns
    the canonical folder, `badge.At`, and a namespaced `plain:<ProjectKey>`
    dismissal key. `gitPending` returns no prompt and `gitFailed` is
    unchanged.
  - Decision: a `gitFailed` badge that carries a TopLevel (the existing
    unborn-HEAD case) still shows the card, as before.
  - `handleBootstrapDismiss` persists the plain key through wsmeta instead
    of answering 409.
  - After a successful `git init`, `carryPlainBootstrapDismissal` inserts
    the `<root>/.git` key into the store and the in-memory map, keeps the
    plain row, and invalidates the root's check.
  - Review follow-up (`d4b95b05e`): `git init` also drops the
    `railFallbacks` memo, so a session registered while the folder was plain
    resolves to the carried key.
  - `js.bootstrap.body` / `js.bootstrap.dismiss` are reworded to
    project-neutral phrasing in all 11 locales, with no new keys. The JS
    header and Go doc comments now match.
- **Verification:**
  - MCP: `TestPlainFolderWorkflowManualAndStateReportProjectMode`,
    `TestWithProjectModeLeavesGitStateUnchanged`, and
    `TestPlainFolderOversizeNoteChallengeDropsGitignored` pass.
  - wsdashboard, all passing:
    - `TestBootstrapPromptVisibilityGate`, inverted;
    - `TestBootstrapPromptShowsInPlainFolder` and
      `TestBootstrapPromptDismissalPersistsForPlainFolder`;
    - a plain subtest in `TestBootstrapCheckTouchesTheDiskOnlyWhenItMust`
      (1 stat and 1 read across 5 answers);
    - `TestGitInitCarriesPlainBootstrapDismissal`, which fails with the
      `d4b95b05e` memo fix removed, and
      `TestGitInitWithoutPlainDismissalAddsNone`.
  - `node --test frontend-bootstrap-prompt.test.js`: 12/12 pass.
  - wsi18n and wsmeta packages: ok. wsflow Python tests: 22 ok.
  - `TestGitInitBrowser` with cached Playwright: PASS in light and dark.
  - Integrated, at `d55014d91`: `go build ./...` and `go vet ./...` are
    clean, and `go test` of wsdashboard, wsdoc, mcp, and cmd/ws-mcp passes
    wsdashboard and wsdoc. The remaining failures are unrelated to this
    ticket:
    - already failing on develop: `TestServeStdioConfigShow`,
      `TestListedToolSchemasFitByteCap`, and
      `TestConfigCLICommandsReturnConfigView` (a config-tune
      backend/harness check; config is untouched here);
    - intermittent: `TestMetaCutoverPinnedOldBinaryAgainstFencedState`
      (hook-events-log timeout). It passed 4 of 5 isolated runs under load
      average ~34 and was recorded on another track in 24a24df6.
  - In the earlier full `go test ./...` run, the remaining failures were
    either already failing on develop (`TestBuiltinBackendPolicyTable/pi-rpc`,
    `TestCITestShardSelection`) or failed only under load and pass when run
    alone (wsagent, wsawake, werk).
- **Manual smoke (not run):** Codex app-server trust prompting in a plain
  folder (see the Phase 1 Result).
