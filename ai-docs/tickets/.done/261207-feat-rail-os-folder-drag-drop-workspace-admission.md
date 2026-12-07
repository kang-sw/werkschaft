---
title: "탐색기 폴더 드래그·드롭 세션 레일 워크스페이스 등록 및 워크트리 자동 승인"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 24a9c7e0c0f0ae8c
sage-review-completeness-reviewed: 24a9c7e0c0f0ae8c
completed: 2026-12-07
---

# Session rail: OS folder drag-and-drop registers workspaces and admits linked worktrees

## Background

Adding a workspace to the session rail today means opening the rail header's
add popover and pasting (or browsing to) an absolute path
(`rpWsMake`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-popovers.js:119-197`),
which posts `POST /rail/workspaces/add {"path"}`
(`dashboard-rail-popovers.js:175`, served by `handleWorkspaceAdd`,
`internal/wsdashboard/workspace_routes.go:217-236`). A linked worktree that
was not created through the rail's add-worktree form lands in the rail as a
*pending* worktree and needs a separate approve click in the admission UI
(`POST /rail/worktrees/admission`, `rail_worktree_admission_route.go:148-213`).

The owner (2026-12-07) wants Werkschaft Desktop (Electron) users to drag one
or more folders out of Explorer/Finder onto the Session Rail (`#rail`):

- While an eligible OS drag is over the window, a "Drop here" (`여기에 드롭`)
  drop zone lights up on the rail.
- On drop, each folder registers its Git root as a workspace, or the folder
  itself when it is in no repository.
- A dropped linked worktree registers its main repository root and is
  admitted (approved) on the rail in the same gesture.

Current behavior the change builds on:

- `readWorkspaceFolder` reads a pasted path as an existing folder on the
  daemon's machine, refusing empty/relative/share/distro paths, a missing
  path (`pathMissing`) and a non-folder (`pathNotDir`)
  (`workspace_routes.go:130-143`, texts in `pathRefusalText`, `:147-161`).
- `locateWorkspace` resolves a folder to its workspace without running git,
  by the nearest `.git` at or above it: a `.git` directory marks a root, a
  `.git` file whose gitdir is a linked worktree's leads to that worktree's
  main root (`Worktree` set), anything else leaves the folder a plain
  workspace (`workspaces.go:368-393`; `readWorktreeMain`,
  `peerfolder.go:34`). Because the walk goes upward, a path *inside* `.git`
  (`repo/.git`, `repo/.git/objects`) and an ignored subdirectory
  (`repo/node_modules`) both resolve to `repo` today and would register it.
- `workspaceStore.addBatch` adds several folders with one write and runs a
  commit callback under the same lock, attempting to restore the list when the commit
  fails; if that restore also fails, additions remain stored and the error
  wraps `errWorkspaceRestore` (`agents-plugin-tool/internal/wsdashboard/workspaces.go#L224-L273`).
- Workspace rejections live in `workspace-admission.json`; the workspace
  admission route's approve path clears the rejection of the approved path
  and its resolved root inside the `addBatch` commit
  (`workspace_routes.go:369-394`, `workspaceAdmissionStore.apply`,
  `workspace_admission.go:311-340`). The paste-add route does not clear
  rejections. A stored workspace shows even when a rejection names it
  (`pageview_rail_build.go:380-418`), so a leftover rejection only resurfaces
  after a later forget.
- Linked-worktree admission lives in the rail layout's
  `worktree_admission` records (`rail_worktree_admission.go:18-29`).
  `recordUserWorktree(root, path, branch)` writes `{origin: "user", state:
  "admitted"}` over any prior record for the pair, including a `rejected`
  one, after a file-only identity probe (`probeAdmission`,
  `rail_worktree_admission.go:198-280`; writer at
  `rail_worktree_admission_route.go:215-256`). `handleWorktreeAdd` calls it,
  then `d.rail.reread(root)` and `d.broker.wake(railListRepoKey)`
  (`workspace_routes.go:566-568`).
- Pooled worktrees (agent-managed, under the repository's `worktree_pool`)
  are hidden from the rail: `railPooled` (`pageview_rail_repo.go:43-50`)
  over `worktreePoolRoots`, which always adds the default and legacy pool
  roots (`railworktreedelete.go:230-235`); `observe` skips them
  (`rail_worktree_admission.go:333`). The configured pool comes from the
  rail source's read (`ReadRepoWorktrees`,
  `internal/mcp/dashboard_worktrees.go:51-67`, which resolves
  `worktree_pool` only through a listed session's registration and
  otherwise uses the default). `d.repoPools(root)` re-reads it through that
  source, a git list (`railworktreedelete.go:292-314`); the rail lister
  caches each shown repository's `railRepo{Pools}` (`railworktrees.go:425-433`).
- The rail (`r-rail` region) is refreshed through SSE subject to the existing
  swap gate (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.js#L24-L40`); the toast for
  worktree-admission batches (`rtoastEl`) hangs on `#rail` itself, outside
  the region, so a swap keeps it (`dashboard-rail.js:497-529`). Every page
  that renders the rail wraps the region in `<aside id="rail">`
  (`assets/dashboard.tmpl:50`, `:132` (shell), `:538`); framed pages render
  a placeholder and the shell document holds the rail.
- Below `1600px` the rail is an overlay drawer opened by `#railbtn`
  (`RAIL_WIDE`, `dashboard-rail.js:41`; `railOpen`, `:82-93`;
  `#railbtn`, `dashboard.tmpl:190`). At wide widths the IDE shell can
  collapse the rail (`ideRailCollapsed`, `dashboard-ide-shell.js:18-24`).
- Rail reveal already expands collapsed ancestors and scrolls a row into view
  (`railRevealExpand` / `railRevealApply`, `dashboard-rail.js:195-252`).
- OS-drag paths: Electron is `45.3.2` (`desktop/package.json:15`), where
  `File.path` no longer exists; `webUtils.getPathForFile(file)` is the
  renderer-side replacement and is available in a sandboxed preload. The
  window runs `contextIsolation: true`, `sandbox: true`,
  `navigateOnDragDrop: false` (`desktop/electron/main-policy.cjs:26-42`).
  The preload requires only `contextBridge` and `ipcRenderer`
  (`desktop/electron/preload.cjs:27`), installs bridges in `installAll`
  (`preload.cjs:330-343`) only for the pinned dashboard's top frame, same
  origin, past the login gate (`start`, `preload.cjs:396-431`), and freezes
  the declared capabilities into `window.__wsDesktopCaps`
  (`installCaps`, `preload.cjs:91-102`; feature list from `BASE_FEATURES` /
  `buildCaps`, `main-policy.cjs:12-15`, `:67-82`). The page reads them
  through `WsDesktopCaps.has(feature)`, which falls back to a `LEGACY`
  bridge-global probe when no declaration exists
  (`assets/dashboard-desktop-caps.js`).
- Explorer rows inside the dashboard start OS drags through the native drag
  bridge; while one runs, `WsFilesDnd.nativePaths()` returns its paths and
  drop targets must not read the drag as external files
  (`files-dnd.js:106-190`; the composer's `nativeExplorer` / `hasFiles`
  guard, `dashboard-composer-images.js:405-407`).

## Decisions

- **Owner requirement (2026-12-07) - Desktop OS folder drop onto `#rail`.**
  Eligible OS drag over the window shows a "Drop here" drop zone on the rail
  (all 11 locale tables); drop registers each folder's Git root, or the
  folder itself outside any repository; a linked worktree registers its main
  root and is admitted on the rail.
- **Owner (2730)=a - nested repositories, ignored subdirectories, and
  `.git` internals.**
  - A dropped folder with its own `.git` (for example
    `parentRepo/vendor/childRepo`) registers that nested repository, the
    nearest-`.git` result of `locateWorkspace`; this holds even when the
    nested repository sits inside an ignored directory of the parent.
  - A dropped path that is `.git` itself or inside a `.git` directory
    (`repo/.git`, `repo/.git/objects`, `repo/.git/worktrees/x`) is refused
    with toast guidance. Detection is pure path inspection: any component of
    the cleaned path equal to `.git` (case-insensitively where the
    filesystem folds case, the same rule as `admissionPathKey`), checked
    before `locateWorkspace` and before any `git` process.
  - A dropped proper subdirectory (resolved `dir != Root` and `dir !=
    Worktree`) that git ignores (`repo/node_modules`, `repo/dist`,
    `repo/build`, or a folder inside one) and has no `.git` of its own is
    refused with toast guidance. Only such a subdirectory runs
    `git -C <base> check-ignore -q -- <rel>/`, `<base>` being the containing
    linked worktree when there is one, else the root, and `<rel>` the
    slash-separated path relative to `<base>` with a trailing `/` so
    directory-only patterns (`build/`) match. A root or worktree drop, and a
    plain-folder drop, run no `git` process (`ai-docs/manuals/performance.md`,
    Windows AV process cost). A subdirectory git does not ignore registers
    its root, as paste-add does.
- **Owner (2731)=a - multi-folder drops and pooled worktrees.**
  - A drop of several folders is one batch request; each item reports its own
    outcome, refusals do not block the others, and one toast summarizes the
    batch (first line counts, small lines per refused or noteworthy item).
  - A dropped linked worktree under the repository's worktree pool
    (`railPooled`) registers the main root, records no admission, and the
    toast explains that agent-managed pooled worktrees are intentionally not
    shown separately on the rail.
- **Owner (2732)=a - Track A straight to `ready/` (no `/lead-mockup`
  prerequisite), with these UX rules:**
  - The drop zone is an overlay mounted on `#rail` outside the SSE-swapped
    `r-rail` region (a sibling, as `rtoastEl` is), styled with rail tokens per
    `ai-docs/manuals/dashboard-style.md` (borderless tonal surface,
    `color-mix()` wash, theme tokens only, no light-only hardcoded colors), so
    a rail swap mid-drag never removes it or the result toast.
  - After a drop, the registered workspace (and the admitted worktree when
    there is one) is expanded and scrolled into view in `#rlist` once the
    rail swap that contains it lands; the worktree row arrives later than
    the workspace (the lister's async reread), so the pending reveal survives
    swaps until the target row appears or a bounded timeout passes.
  - Below `1600px` (overlay drawer mode), an eligible OS drag over `#railbtn`
    opens the rail drawer so the user can drop onto `#rail`.
  - Activation is Desktop-only, gated on a new Desktop capability
    (`WsDesktopCaps.has(...)`) whose preload bridge exposes
    `webUtils.getPathForFile(file)` synchronously. A plain browser never
    activates the OS drop zone.
  - `dragover` eligibility (Chromium protected mode exposes only item kind and
    type): no native explorer drag is under way (`WsFilesDnd.nativePaths()`
    is null), `dataTransfer.types` contains `"Files"`, and at least one
    `DataTransferItem` has `kind === "file" && type === ""`. Known-MIME files
    are filtered out on `dragover`; an extensionless file that passes is sent
    and refused per item on `drop` (`pathNotDir`).
  - Explicit drop overrides prior rejections: a dropped linked worktree whose
    `worktree_admission` record is `rejected` becomes admitted
    (`recordUserWorktree` already overwrites the record), and a dropped
    workspace (or its resolved root) named in `workspace-admission.json`
    has that rejection cleared, as the workspace admission route's approve
    does.
- **Compatibility tier: T0 transparent** (`ai-docs/manuals/release-compatibility.md`
  tier table, `:62`; "a new tool, optional argument, or defaulted field is
  T0", `:76`).
  - Stores: `workspaces.json` keeps schema 1 and its `{path}` records
    (`workspaces.go:21`, `:33-40`); admission writes reuse the existing
    `worktree_admission` record shape with `origin: "user"` /
    `state: "admitted"` (`rail_worktree_admission.go:22-29`,
    `rail_worktree_admission_route.go:244`); `workspace-admission.json` only
    loses entries through the existing `apply` (`workspace_admission.go:311-340`).
    No new field, file or version.
  - HTTP: one new same-origin route used only by the embedded dashboard page,
    which ships in the same binary as the daemon; no existing route changes.
  - Desktop/daemon skew: an older shell declares no new feature, so
    `WsDesktopCaps.has` is false and the drop zone stays off (declared lists
    are authoritative; the `LEGACY` probe needs the new bridge global, absent
    there). A newer shell against an older daemon's page installs a bridge
    nothing reads. Both directions keep every existing behavior.
- **(2744) Route: new batch route `POST /rail/workspaces/drop {"paths":[...]}`.**
  Drop semantics (`.git`/ignored refusals, rejection override, worktree
  admission, per-item batch outcome) differ from paste-add, so a separate
  route leaves the paste-add contract and its tests untouched and gives one
  store write, one rail wake and one summary per gesture. Same shared checks
  as add (`readWorkspaceBody`: POST, `sameOrigin`, body limit), no extra
  local-browser requirement: it does nothing the add and admission routes do
  not already allow a same-origin viewer. The body limit is the admission
  routes' `workspaceAdmissionBodyLimit` (256 KiB, `workspace_routes.go:57`),
  not `workspaceBody`'s 16 KiB (`:56`, `:76`), which 100 long JSON-escaped
  Windows paths can exceed (design review).
  Rejected: extending `POST /rail/workspaces/add` - would change the
  paste-add contract and give one write and one wake per folder.
- **(2745) Pooled-worktree detection without a git process in the common
  case.** Use the rail lister's cached `Pools` for the root (a new read-only
  `railLister` accessor over `l.repos` via `railRepoKeys`), else
  `worktreePoolRoots(nil, root)` (default and legacy roots), which is exactly
  what `ReadRepoWorktrees` yields for a repository with no listed session;
  call `d.repoPools(root)` (one git read) only when the cache lacks the root
  and a listed session registers in it (the Constraints carve-out).
  The match uses `worktreePooledCanonical(roots, worktree)`
  (`railworktreedelete.go:271`), which retries with the symlink-resolved
  path (filesystem only, no git), because the dropped path comes from the OS
  and the pool roots from git metadata and the two can differ by aliasing
  (design review).
  Rejected: always calling `d.repoPools(root)` - a git process per worktree
  drop against the (2730) performance rule.
- **(2746) A `check-ignore` that cannot answer counts as not ignored.** Exit
  status other than 0/1, timeout, or git missing: the item registers its root
  as paste-add would, with a log line.
  Rejected: refusing the drop - would block every subdirectory drop on a
  machine with a broken git, while the fallback is existing paste-add
  behavior.
- **(2747) A dropped proper subdirectory of a linked worktree that git does
  not ignore also admits that containing worktree.** The drop names the
  worktree as clearly as dropping its top folder, and `locateWorkspace`
  already reports it.
  Rejected: registering only the root.
- **(2748) Browser side is a new TypeScript module**
  `agents-plugin-tool/frontend/src/rail-folder-drop.ts` (with
  `rail-folder-drop.test.ts`), served as a hashed generated module like
  `topbar-git-diff` (`topbar_git_diff_asset.go`, `page_routes.go:268-273`,
  `assets/dashboard.tmpl:107`), plus a narrow host facade set by the classic
  rail script. Citation: `ai-docs/manuals/frontend-typescript.md` "Rule" -
  new independent frontend modules and new pure frontend logic are authored
  in TypeScript; the existing concatenated `.js` fragments are not migrated.
- **(2749) The drop zone also requires `data-sysopen`** (the browser runs on
  the daemon's machine). `getPathForFile` yields a path on the browser's
  machine, which only names the same folder when that is the daemon's
  machine; the rail's Browse button uses the same gate
  (`dashboard-rail-popovers.js:71`, `:127`).
  Rejected: the Desktop capability alone - a remote-daemon Desktop would post
  paths from the wrong machine.
- **(2750) The admitted worktree's branch is read from its admin directory's
  `HEAD` file** (`ref: refs/heads/<name>` → `<name>`, detached → empty). A
  file read keeps the zero-process rule, and the record's `branch` field is
  what the rejected-worktree prompt shows (`railRejectedPrompt`).
  Rejected: spawning git (a process per admit) or recording no branch (the
  prompt would lose its label).
- **(2751) At most 100 paths per drop.** The client sends the first 100 and
  the toast says how many were skipped; the route answers 400 for an empty
  list or more than 100.
  Rejected: the admission routes' 500 cap - each drop item may run a
  `git check-ignore`, and a drag of hundreds of folders is not realistic.
- **(2752) `#railbtn` opens the drawer on the first eligible
  `dragenter`/`dragover` over it, with no dwell timer, and the drawer stays
  open** after the drop or a cancelled drag. The button is small and a drag
  onto it is deliberate; leaving it open shows the result.
  Rejected: a spring-load delay.
- **(2753) Per-item lines and the summary line are rendered server-side in
  the request language (`requestLang`).** One source of text, tested in Go,
  as every existing rail route's message is. The browser keeps only the
  overlay label, the unreachable/timeout line and the skipped-count line
  (`js.*` keys).
  Rejected: composing the lines in the browser.
- **(2754) Desktop capability `folder-drop.v1`** in `BASE_FEATURES` (all
  platforms), bridge global `werkschaftFolderDrop`
  (`Object.freeze({ pathFor(file) })`) installed from `installAll` only when
  the declared features include it, and a matching `LEGACY` entry in
  `dashboard-desktop-caps.js`. Citation: the established bridge pattern -
  `BASE_FEATURES` (`main-policy.cjs:12-15`), feature-gated installs in
  `installAll` (`preload.cjs:339-341`), and the `LEGACY` bridge-global map
  (`dashboard-desktop-caps.js`).
- **Owner (2755)=a - a collapsed wide IDE rail expands on an eligible drag.**
  At `>= 1600px` with the IDE shell's rail collapsed (`ideRailCollapsed`;
  the collapsed state shows `#railbtn`, `dashboard-ide-shell.css:714`), an
  eligible OS drag over `#railbtn` expands the rail on the same trigger as
  the drawer (2752) and leaves it expanded, persisted like a manual toggle by
  reusing `ideRailToggleCollapse` (`dashboard-ide-shell.js:72-73`).
  Rejected: b) leaving the collapsed IDE rail alone - the gesture would
  dead-end with no visible `#rail`.
- **(2756) Phase 2 includes a manual native acceptance step in the Desktop
  dev build** (real Explorer folder drags onto the rail in
  `AppData\Local\Werkschaft-Dev`, never the installed app). Playwright cannot
  prove Chromium's protected-mode `dragover` item types for a real folder or
  `webUtils.getPathForFile` on a real OS drag, the two facts the eligibility
  heuristic and the bridge rest on.
  Rejected: synthetic browser events alone.
- **(2757) Commit failure with a failed restore answers 500
  `uncertain: true`.** When the drop batch's rejection-clearing commit fails
  and `addBatch`'s restore also fails (`errWorkspaceRestore`), the route
  answers 500 with `uncertain: true` and the store-failed text, and still
  wakes the rail so it shows what stayed stored. Citation: the workspace
  admission route's handling of the same `addBatch` outcome
  (`workspace_routes.go:395-409`) and its precedent 4e67012f4 ("show the rail
  and a partly-saved notice when a workspace admission undo fails").
- **(2761) Framed session pages forward drag state to the shell.** The rail
  lives in the shell document; a framed session page is an iframe, so a drag
  over it never reaches the shell's listeners. On framed pages the module
  runs in forwarder mode: the same `dragover` eligibility predicate (no caps
  or bridge check there - the preload installs caps only in the top frame),
  posting `shPost("rail-drop-drag", {active, native})` (`shPost`,
  `dashboard-shell-host.js:147-152`) on an eligible `dragenter`, refreshed at
  most every 250 ms during `dragover`, and `active: false` on leaving the
  document, `drop`, or `dragend`; `native` is true while the frame's own
  `WsFilesDnd.nativePaths()` is set (an explorer-row native drag started in
  that frame), posted at that drag's start and end even when `active` is
  false. `files-dnd.js` offers only the `nativePaths()` snapshot (`:168`), so
  it gains a small change-callback registration (for example
  `WsFilesDnd.onNativeChange(fn)`, exported beside `nativePaths` at `:363`)
  fired when `nativeStart` sets a drag (`:137-145`) and when `nativeEnd`
  clears it (`:114`, which also covers the `nativeRelease` grace expiry,
  `:122-126`), over polling `nativePaths()` (design review). The kind is registered in the shell message allowlist
  (`"rail-drop-drag": { active: "boolean", native: "boolean" }` in
  `KINDS`, `shell.js:104-158`; unknown kinds are dropped by
  `WsShell.message`, `:162-171`) and handled in the shell listener's general
  session-frame path (after `shEnt(e.source)`,
  `dashboard-shell-bridge.js:242-244`), accepted only from the visible
  session frame, which passes it to the shell's module instance. The shell
  shows the overlay while its own or the forwarded `active` state holds,
  expiring a forwarded `active` after 1 s without a refresh, and suppresses
  both overlay and drop while its own `nativePaths()` is set or a forwarded
  `native` is true (cleared by the frame's end message, a frame swap, or a
  30 s safety expiry), so internal explorer drags never light the zone in
  either direction (design review). The shell still decides eligibility
  through its own caps, bridge and `data-sysopen` gates, so a plain browser
  shows nothing. This meets the owner's "while an eligible OS drag is over
  the window".
  Rejected: lighting the overlay only over shell-owned areas (rail, topbar) -
  the drop zone would stay dark over the central session frame, against the
  owner requirement.
- **(2762) Pending-reveal state lives in the TS module; the classic rail
  script exposes only thin hooks.** The module owns the pending `{root,
  worktree}` request, the exact then case- and separator-insensitive path
  match, and the 15 s timeout; the facade in `dashboard-rail.js` offers an
  after-swap callback hook called from `railMarks` and a `revealRow(el)` that
  expands like `railRevealExpand` and scrolls. This keeps new rail logic out
  of `dashboard-rail.js` (size budget, 127688fdc) and puts the matcher where
  `rail-folder-drop.test.ts` tests it.
  Rejected: the matcher and timeout in the classic facade.

## Constraints

- Do not change `POST /rail/workspaces/add`, `/rail/workspaces/preview`, the
  paste-add popover, or `locateWorkspace`'s resolution; the new refusals
  apply to drops only.
- No git process for a root drop, a linked-worktree top-folder drop, a
  plain-folder drop, or a `.git`-internal refusal, except the (2745)
  pool-read fallback (one `repoPools` read when the lister cache lacks a
  root that a listed session registers in). Per-item git work is at most
  one `check-ignore`, bounded by a short timeout, run sequentially.
- No new on-disk field, file, or schema version (T0 above).
- The overlay and toast live outside the `r-rail` region; no rail swap gating
  is added for the drag (the swap gate stays as it is).
- The drop zone must ignore internal drags: rail row drags (Pointer Events,
  `dashboard-rail-interactions.js`) and explorer-row native drags
  (`WsFilesDnd.nativePaths()`), and must not break the composer's image /
  explorer drop (`dashboard-composer-images.js:405-450`).
- The preload bridge returns only a string path (empty on failure) for a
  `File` argument and exposes nothing else; it stays inside the existing
  top-frame / same-origin / login-gate install conditions.
- Shipped strings: every new key in all 11 tables under
  `agents-plugin-tool/internal/wsi18n/tables/`; browser-read keys carry the
  `js.` client prefix (`wsi18n/i18n.go:48`).

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)

## Prior Decisions

- 7ac0976de (2026-12-03, commit): "unified pointer drag + empty-folder Archive/Trash fix + dashboard-rail/dashboard-rail-interactions split" — bearing: constrains
- 261120-feat-ws-dashboard-rail-workspace-admission (2026-11-22, commit): "The rollback from 3e6414db6 (which fixed c6160d4b7's non-atomic batch) ran unlocked, so it could overwrite a concurrent add or forget, and a failed restore was only logged." — bearing: constrains
- 4e67012f4 (2026-11-22, commit): "show the rail and a partly-saved notice when a workspace admission undo fails" — bearing: constrains
- c6160d4b7 (2026-11-21, commit): "Use a separate schema-1 admission file so older binaries keep workspaces.json untouched (T0)." — bearing: supports
- 127688fdc (2026-11-21, commit): "Kept workspace admission JavaScript in its own assembled module to avoid growing rail.js and dashboard-rail.js beyond their size budgets." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | workspace_routes.go; dashboard-rail.js; dashboard-rail.css; desktop/electron/preload.cjs; desktop/electron/main-policy.cjs; frontend/src/rail-folder-drop.ts; wsi18n/tables/*.json |
| scope.surface | cross-module | new dashboard HTTP route and Electron preload bridge connect daemon, renderer and Desktop |
| scope.new_public_symbol | yes | werkschaftFolderDrop.pathFor; folder-drop.v1 capability |
| scope.new_type_contract | yes | POST /rail/workspaces/drop batch request/reply; host facade and preload bridge |
| scope.test_surface | new-files | planned frontend/src/rail-folder-drop.test.ts and workspace_drop_test.go or existing workspace_routes_test.go; existing desktop/test/preload.test.cjs and rail_workspace_admission_browser_test.go |
| complexity.reuse_points | confirmed | readWorkspaceFolder, locateWorkspace, addBatch, recordUserWorktree, worktreePoolRoots, admissionToast and railRevealExpand read in tree |
| complexity.side_effect_risk | high | gesture updates workspace and admission stores with partial failure and asynchronous rail rereads |
| risk.correctness | high | ignored-directory classification, pool detection, rejection override and failed compensating restore affect persisted admission |
| risk.fit | moderate | follows existing bridges and TypeScript modules; collapsed-wide-rail policy settled by (2755) |
| risk.test | high | synthetic browser drags cannot prove native Explorer/Finder File bridge behavior; async SSE reveal spans multiple swaps |
| risk.security_or_contract | high | same-origin route accepts filesystem paths and admits worktrees; preload exposes native file paths |

## Phases

### Phase 1: Drop route, classification, and admission

Add `POST /rail/workspaces/drop` beside the workspace routes
(`workspaceRoutes`, `workspace_routes.go:61-71`).

- Request `{"paths": [string]}`: shared checks via
  `readWorkspaceBody(w, r, workspaceAdmissionBodyLimit, ...)` per (2744); 400
  for an empty list, more than 100 entries, or a malformed body. Duplicate paths
  (by `admissionPathKey` of the cleaned path) collapse to one item.
- Per path, in order:
  1. `readWorkspaceFolder` (existing refusals and texts).
  2. `.git` component check → refusal `gitdir`.
  3. `locateWorkspace`.
  4. Proper subdirectory (`dir != Root && dir != Worktree`) → `check-ignore`
     as in (2730); exit 0 → refusal `ignored`; other failures per (2746).
  5. Linked worktree (`Worktree != ""`, including a subdirectory per (2747)):
     pooled per (2745) (`worktreePooledCanonical`) → `pooled: true`, no
     admission; else admit.
- Accepted items register in one `d.workspaces.addBatch(...)`, its commit
  clearing workspace rejections for every accepted dropped path and its
  resolved root via `d.wsAdmission.apply(nil, paths)` (the approve pattern,
  `workspace_routes.go:382-391`). A failed write answers 500 with
  `rail.ws.storefailed` and registers nothing; a failed commit whose restore
  also failed answers per (2757).
- After the batch, each admit item calls `d.recordUserWorktree(root,
  worktree, branch)` with the branch per (2750); a failure marks that item
  (`admitted: false`, its message saying the workspace was added but the
  worktree must be approved manually) and does not undo the workspace. Then
  `d.rail.reread(root)` for each touched root and one
  `d.broker.wake(railListRepoKey)`.
- Answer 200:
  `{"items":[{"path","ok","result","root","repo","worktree","admitted","pooled","refusal","message"}],"summary","reveal":{"root","worktree"}}`
  where `result` is the existing `workspaceResult` value, `refusal` a
  `pathRefusal` value or `gitdir` / `ignored`, `message` the item's line and
  `summary` the batch line in the request language, and `reveal` the last
  accepted item's root and (admitted) worktree.
- i18n (server keys, all 11 tables): refusals for `.git` internals and
  ignored subdirectories (each saying what to drop instead: the repository
  folder), the admitted-worktree line, the pooled-worktree line, the
  admission-failed line, and the batch summary (added / already present /
  refused counts).

Verification (Go, `internal/wsdashboard`, new `workspace_drop_test.go` or
alongside `workspace_routes_test.go`; real temp repos built with git in the
test, per `ai-docs/manuals/testing.md`):

- Root drop, plain-folder drop, and linked-worktree top-folder drop: correct
  result, and zero `check-ignore` invocations (inject the ignore-check
  function behind a test seam and count calls).
- `repo/.git`, `repo/.git/objects`, `repo/.git/worktrees/<x>`, and a
  differently cased `.GIT` on a folding filesystem (the
  `foldWorkspacePaths` seam): refused `gitdir`, nothing stored, no
  `check-ignore` call.
- Ignored subdirectory (`node_modules/` and `dist/` patterns), a folder
  inside an ignored directory, and a non-ignored subdirectory (registers
  root) - each with exactly one `check-ignore` call.
- Nested repository inside an ignored directory of the parent registers the
  nested repository.
- Linked worktree: root stored, `worktree_admission` record
  `{origin: user, state: admitted, branch}`; a detached worktree records an
  empty branch; a worktree subdirectory admits the worktree.
- Rejected-state override: a `rejected` worktree record becomes `admitted`;
  a path and a root in `workspace-admission.json` are cleared.
- Pooled worktree (default pool root and a configured pool from the lister
  cache): root stored, no admission record, `pooled: true`, pooled message;
  also when the dropped path reaches the pool through a symlinked parent
  (skipped where the test cannot create symlinks).
- Multi-path batch with mixed outcomes (added, noop, refused `pathNotDir`,
  `gitdir`, `ignored`): one store write, per-item results, summary counts;
  duplicates collapse; 101 paths → 400; 100 distinct long paths (about
  240 characters each, backslash-separated so JSON escaping doubles them)
  are read, not refused 413.
- Commit failure with a failed restore (seamed) → 500 `uncertain: true`,
  rail woken (2757).
- Store failure (unwritable workspace file) → 500, nothing stored; admission
  store failure on one item → that item `admitted: false`, workspace kept.
- `go test` of the package's existing workspace/admission tests still pass;
  `wsi18n` tests (table parity across 11 locales) pass.

### Result (fbec085e9) - 2026-12-07

Landed `POST /rail/workspaces/drop` (`workspace_drop.go`, registered in `workspace_routes.go`), read-only cached pool lookup (`railLister.cachedRepoPools` in `railworktrees.go`), six server i18n keys across all 11 locale tables (`internal/wsi18n/tables/*.json`), and unit/integration coverage in `workspace_drop_test.go`.

- **Key implementation notes:**
  - Enforces 1..100 paths over `workspaceAdmissionBodyLimit` (256 KiB), deduplicates by `admissionPathKey(filepath.Clean(raw))` while keeping empty/blank paths distinct from `"."`, rejects `.git` path components (`gitdir`, respecting `foldWorkspacePaths`) prior to `locateWorkspace` and any git spawn, runs bounded `badgeGitCommand` `check-ignore` strictly for proper subdirectories (failing open on git errors/timeouts per Decision 2746), resolves pools from `cachedRepoPools` with memoized `d.repoPools` fallback only on cache miss for a listed session registration (Decision 2745), reads worktree branch directly from admin `HEAD` (Decision 2750), clears workspace rejections atomically inside one `addBatch` commit (returning 500 `uncertain: true` + broker wake on `errWorkspaceRestore` per Decision 2757), and deduplicates worktree admissions by root/worktree identity.
  - Zero new on-disk fields, files, or schema versions (T0 transparent); `POST /rail/workspaces/add`, `/rail/workspaces/preview`, and `locateWorkspace` remain unchanged.
- **Verification (on `w5090`):**
  - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsi18n` — PASS (`7.383s` in final gate; 11-locale parity + key usage).
  - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsdashboard -run "TestWorkspaceDrop|TestWorkspace|TestRailWorktreeAdmission"` — PASS (`6.481s` standalone, `63.214s` in consolidated final gate).
  - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wstestutil -run "^TestTestwaitRatchet$"` — PASS (`1.703s`).
  - `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...` — PASS.

### Phase 2: Desktop capability, rail drop zone, and reveal

Depends on Phase 1 (the route and its answer shape).

- Desktop: per (2754), `folder-drop.v1` in `BASE_FEATURES`; the preload
  requires `webUtils` and, when the feature is declared, exposes
  `werkschaftFolderDrop.pathFor(file)` returning
  `webUtils.getPathForFile(file)` or `""` (non-`File` input or a throw).
  `LEGACY["folder-drop.v1"]` probes `typeof window.werkschaftFolderDrop?.pathFor === "function"`.
- Host facade from the classic rail script (`dashboard-rail.js`), set only
  where `#rail` exists and the page is not framed: open the drawer, report
  wide/collapsed state, expand the collapsed IDE rail per (2755)
  (`ideRailToggleCollapse` only when `ideRailCollapsed`, so it never
  collapses an expanded rail), show a rail toast (extract the `rtoastEl` placement from
  `admissionToast` into a shared helper that `admissionToast` keeps using),
  and per (2762) only two reveal hooks: an after-swap callback called from
  `railMarks`, and `revealRow(el)` that expands like `railRevealExpand`
  (collapsed workspace, collapsed worktree) and scrolls with
  `scrollIntoView({block: "nearest"})` honoring reduced motion.
- `files-dnd.js`: the native-drag change callback per (2761), fired on
  start and on every clear path; existing explorer native-drag behavior
  unchanged.
- On framed pages the classic script exposes `shPost` and the native-drag
  change callback to the module for the (2761) forwarder; `shell.js` registers the
  `rail-drop-drag` kind and the shell listener's session-frame path routes
  it to the shell's module instance.
- TS module per (2748): drop-zone mode only when
  `WsDesktopCaps.has("folder-drop.v1")`, the bridge exists, `data-sysopen`
  is set (2749), and `#rail` is in this document; forwarder mode per (2761)
  on framed pages. Document-level `dragenter`/`dragover`/`dragleave`/`drop` track an
  eligible drag (the `dragover` heuristic above); while eligible, the overlay
  on `#rail` shows (`js.rail.drop.here`), `#rail` accepts with
  `dropEffect = "copy"`, and an eligible drag over `#railbtn` opens the
  drawer below `1600px` per (2752) or expands the collapsed IDE rail at
  `>= 1600px` per (2755). Leaving the window, `drop`, or `dragend` hides the overlay. On drop
  on `#rail`: collect file items' paths through `pathFor` (skip empty),
  cap per (2751), post to `/rail/workspaces/drop` with a timeout, show the
  `summary` line plus per-item lines in the rail toast, and hold the
  `reveal` as the pending request (2762): after each swap, find
  `.rws[data-ws]` / `.rwt[data-g]` by exact path, then by case- and
  separator-insensitive comparison, call `revealRow`, and keep the request
  across swaps until the worktree row (or the workspace, when there is no
  worktree) is revealed, or 15 s pass.
- CSS for the overlay in `dashboard-rail.css` (rail tokens, both themes).
- Client i18n (`js.` keys, all 11 tables): overlay label, unreachable /
  timeout line, skipped-count line.

Verification:

- `frontend`: `npm run verify` with `rail-folder-drop.test.ts` covering the
  eligibility predicate (no `Files`; image MIME only; one `type === ""`
  item; native explorer drag under way), path collection and cap, and the
  path-match function and timeout of the pending reveal (2762), and the
  forwarded-state expiry and native suppression (2761).
- `files-dnd.js` native-drag change callback: fires once on `nativeStart`,
  once on `nativeEnd`, and once when the `nativeRelease` grace window
  expires (beside its existing tests in `files_dnd_client_test.go`).
- `shell.js` message validation (beside its existing tests in
  `shell_test.go`): `rail-drop-drag`
  with boolean `active`/`native` is accepted, a missing or non-boolean field
  is rejected.
- Electron unit tests (`agents-plugin-tool/desktop/test/`):
  `preload.test.cjs` mocks `webUtils` and asserts `werkschaftFolderDrop` is
  exposed only with `folder-drop.v1`, returns the mocked path, and returns
  `""` for a throw; the caps test asserts `buildCaps` lists `folder-drop.v1`.
- `dashboard-desktop-caps.js` `LEGACY` entry covered by its existing vm test
  (or a new one).
- Playwright/Chromium browser tests (Go `*_browser_test.go` beside
  `rail_workspace_admission_browser_test.go`), stubbing
  `window.__wsDesktopCaps` (declared `folder-drop.v1`) and
  `werkschaftFolderDrop.pathFor` via an init script that maps synthetic
  `File` names to temp-folder paths, and dispatching synthetic `DragEvent`s
  with a constructed `DataTransfer`:
  - overlay shows for an eligible drag, not for an image-MIME drag, not
    without the capability, and not while `WsFilesDnd.nativePaths()` is set;
  - a rail SSE swap during an active overlay keeps the same overlay element
    visible, and a swap after the drop keeps the toast;
  - in the shell with a framed session page, an eligible synthetic drag
    dispatched in the session iframe shows the shell's overlay, and its
    `dragleave` out of the iframe document (or 1 s with no refresh) hides
    it; a forwarded drag while the shell's explorer native drag runs, and a
    shell-side drag while the frame reports `native: true`, show no overlay
    and a drop posts nothing (2761);
  - at `1200px` width an eligible drag over `#railbtn` opens the drawer;
  - at `1700px` width in the IDE shell with the rail collapsed, an eligible
    drag over `#railbtn` expands the rail and the uncollapsed state is
    persisted (a reload keeps it expanded); a second eligible drag over the
    button while expanded does not collapse it;
  - a drop of a linked worktree and a plain folder registers both, the
    toast shows the summary, and the worktree row ends expanded and inside
    `#rlist`'s visible box after the async reread (with the workspace
    pre-collapsed through rail storage);
  - capture the overlay in dark and light themes (screenshots kept with the
    test artifacts for the Result).
- Native acceptance per (2756) in the Desktop dev build: drag a repository
  root, a linked worktree, a plain folder, a multi-folder selection, and a
  single image file from Explorer; the overlay shows for the folders and not
  for the image (including while the pointer is over the central session
  frame), and the rail and toast match the browser-test outcomes.
  Record what was dragged and the outcome in the Result.
- `wsi18n` 11-locale parity tests pass.

### Result (85c9d3c27) - 2026-12-07

Landed Desktop capability & preload bridge + classic rail/shell hooks (`cdfa8656c`), the TypeScript drop-zone/forwarder module + hashed Go asset + borderless Material tonal overlay CSS + 11-locale client `js.rail.drop.*` keys (`790a61756`), and the Chromium Playwright acceptance suite (`85c9d3c27`).

- **What landed:**
  - Desktop (`desktop/electron/main-policy.cjs`, `preload.cjs`, `desktop/test/main.test.cjs`, `preload.test.cjs`) and `assets/dashboard-desktop-caps.js`: additive `folder-drop.v1` in `BASE_FEATURES`, feature-gated frozen `werkschaftFolderDrop.pathFor(file)` backed by `webUtils.getPathForFile`, and `LEGACY["folder-drop.v1"]` probe.
  - Classic JS plumbing (`assets/files-dnd.js`, `shell.js`, `dashboard-shell-bridge.js`, `dashboard-shell-host.js`, `dashboard-rail.js`): `WsFilesDnd.onNativeChange(fn)` transition callback, `rail-drop-drag` shell message allowlist + visible-frame routing + swap reset, shared `railToast`, and thin `WsRailDropHost` facade (`openDrawer`, `isWide`, `isIdeCollapsed`, `expandIdeRail`, `showToast`, `onAfterSwap`, `revealRow`).
  - Frontend module & styling (`frontend/src/rail-folder-drop.ts`, `rail-folder-drop.test.ts`, `rail_folder_drop_asset.go`, `pages.go`, `page_routes.go`, `assets/dashboard.tmpl`, `assets/dashboard-rail.css`, `generated_assets_test.go`, and 11 `internal/wsi18n/tables/*.json` files): drop-zone mode gated on `folder-drop.v1` + bridge + `data-sysopen` + `#rail`, framed session forwarder mode (250 ms refresh, 1 s active TTL, 30 s native TTL, mutual native suppression), immediate `#railbtn` drawer open (`<1600px`) and persisted collapsed IDE rail expand (`>=1600px`, non-collapsing), 100-path cap + skipped toast line, server-rendered summary/item toast, multi-swap pending worktree/workspace reveal with exact then case-/separator-insensitive matching (15 s timeout), and borderless Material tonal `#rail-drop-overlay` outside `#r-rail` using canonical theme tokens only.
  - Browser acceptance (`rail_folder_drop_browser_test.go`, `testdata/rail-folder-drop.browser.cjs`): covers all 6 Chromium synthetic `DragEvent` scenarios plus dark and light overlay screenshot captures.
- **Automated verification & review:**
  - `cd agents-plugin-tool/desktop && node --test test/preload.test.cjs test/main.test.cjs` — PASS (`54/54`, `0` skipped).
  - Consolidated `w5090` final gate:
    - `node frontend/build.mjs --install` — PASS (`38` bundles).
    - `npm run --prefix frontend verify` — PASS (`tsc` both configs + `2386/2386` tests pass, `0` fail, `0` skipped, including all 8 `rail-folder-drop.test.ts` suites).
    - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsi18n` — PASS (`7.383s`).
    - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsdashboard -run "TestWorkspaceDrop|TestWorkspace|TestRailWorktreeAdmission|TestFilesDnd|TestShell|TestDesktopCaps|TestGeneratedAsset|TestRailFolderDrop|TestCSSClassesDoNotCollide"` (with `WS_PLAYWRIGHT_MODULE` + `PLAYWRIGHT_BROWSERS_PATH`) — PASS (`63.214s`; includes `TestRailFolderDropBrowser` across all 6 Chromium scenarios + dark/light PNGs).
    - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wstestutil -run "^TestTestwaitRatchet$"` — PASS (`1.703s`).
    - `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...` — PASS.
  - Visual inspection of rendered Chromium screenshots (`overlay-dark.png` and `overlay-light.png`, inspected and deleted from temp staging): borderless Material tonal wash and centered `"여기에 드롭"` card clip cleanly to `#rail` with crisp contrast in both dark and light themes.
  - Fresh `code-review-lite` over `efe8cb0e16e420c4bf50aac6cf4c879fdb43d8a4...85c9d3c27ed5a81a357df2ce9539a02fb7ba7101`: **clean** (`Remaining: none`).
- **Pending owner manual acceptance (Decision 2756 — Windows Explorer in `AppData\Local\Werkschaft-Dev`, never touching `AppData\Local\Werkschaft`):**
  Physical Windows Explorer OS drag-and-drop verification cannot be automated in headless Chromium and remains pending owner sign-off on the 5-case checklist:
  1. Drag a repository root folder from Explorer onto `#rail` (overlay lights up, registers root, toast + reveal).
  2. Drag a linked worktree folder from Explorer onto `#rail` (registers main root, admits worktree, toast + expands/scrolls worktree row).
  3. Drag a plain non-repo folder from Explorer onto `#rail` (registers folder, toast + reveal).
  4. Drag a multi-folder selection from Explorer over the central session frame and onto `#rail` (overlay lights up over the iframe too, batch registers + summarizes).
  5. Drag a single image file from Explorer over both the central session frame and `#rail` (rail overlay stays hidden; composer image drop continues working).
