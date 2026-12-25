---
title: project.tree 경로별 git check-ignore 반복 실행 배치화 및 아카이브 티켓 지연 조회 (#389)
related:
  261225-bug-wsagent-conv-rec-unsynchronized-read-race: sibling post-cutover bug queue item (disjoint packages)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4d10ab5c0facea46
sage-review-completeness-reviewed: 4d10ab5c0facea46
completed: 2026-12-25
---

# Batch git check-ignore by depth and lazily resolve archived parent anchors in project.tree

## Background

Office Canary #109 Block E (Windows + V3/DLP, 16,894 tracked files, 2,394 tickets — 133 active / 1,870 .done / 391 .dropped = 44.4 MB) measured **`ws/project.tree` taking 102,712 ms (102.7 s)** for a 1,423-line (40.9 KB) output, driving `ASDSvc.exe +105.52 s CPU / +15,983 read_ops / +177.32 MB` and `PFDlpMon.exe +98.08 s CPU / +31,183 read_ops`.

Source inspection of `agents-plugin-tool/internal/wsdoc/project_tree.go` isolated two pure internal `ai-docs/manuals/performance.md` violations (Rule 6 for the spawn loop; Rules 1 and 5 for the eager archive read):

1. **Per-path `git check-ignore -q -- <rel>` process spawn loop (`project_tree.go:72-128`):** `gitIgnoreMatcher` spawns a separate `git -C <root> check-ignore -q -- <rel>` OS process for every single uncached file and directory walked under `ai-docs/` (`project_tree.go:123`). A 1,423-line tree triggers ~1,400 `git.exe` process launches in a single MCP call (each scanned by AV/DLP on Windows). The in-repo precedent `agents-plugin-tool/internal/wsdashboard/fs_routes.go:269-300` (`gitIgnoredContext`) already batches `git check-ignore -z --stdin` per directory.
2. **Eager full-archive ticket scan (`project_tree.go:138-141`):** `renderTickets` calls `scanTickets` with `IncludeDone: true, IncludeDropped: true`, listing and (when cold or within the 2 s freshness window at `wsdoc/tickets_cache.go:19`) reading/parsing all ~2,261 `.done/` and `.dropped/` files (~44 MB) even though `renderTickets` renders only live tickets plus dead-ancestor parent anchors (`project_tree.go:130-137, 189-207`) and discards every unreferenced archived ticket.

Both defects can be eliminated with **byte-identical output** and zero MCP schema, output-shape, or compatibility changes.

## Decisions

Last ID: 7748

- (7740) [technical] Replace per-path `git check-ignore -q -- <rel>` spawning in `wsdoc/project_tree.go` with **BFS depth-level batched `git check-ignore -z --stdin`** (at most 1 git spawn per directory depth under `ai-docs/`, plus the initial `git rev-parse --is-inside-work-tree` check), pruning ignored directories immediately at each depth before descending, over per-directory batching or post-walk batching — per-directory batching still spawns ~100–200 `git.exe` processes under `ai-docs/assets/**`, and post-walk batching would `ReadDir` inside large ignored subtrees (e.g., `node_modules/`), whereas BFS depth batching bounds total spawns by the maximum entry depth under `ai-docs/` (7 in this checkout: 2,538 non-ticket entries at depths 1–7) while never descending into ignored directories.
  - Exact git invocation contract (matching in-repo precedent `wsdashboard/fs_routes.go:269-300` and `wsdoc/gitenv.go:15`):
    - Invoke via `gitCommand(env, root, "check-ignore", "-z", "--stdin")` (signature `gitCommand(env []string, root string, args ...string)` at `wsdoc/gitenv.go:15`; do **not** pass `--no-index`, so tracked files remain unignored just like today; do **not** append trailing slashes to directory paths, matching `TestProjectTreeSkipsGitIgnoredEntries` at `project_tree_test.go:216`).
    - Pass root-relative slash-separated paths (`filepath.ToSlash(rel)`) as NUL-terminated records (`strings.Join(paths, "\x00") + "\x00"`, as `fs_routes.go:285` does) on `cmd.Stdin`; skip spawning when a depth level has zero candidate paths.
    - Map results by exact string per `(7748)`.
    - Exit code handling: exit `0` = parse NUL-separated ignored paths from stdout; exit `1` = none ignored (empty set); any other exit code or spawn error = fall back to the per-path `check-ignore -q -- <rel>` probe for that depth level's candidates only, per `(7745)` (each per-path failure = not ignored, exactly the current fallback at `project_tree.go:123-126`).
  - Rendering parity: collect surviving nodes per directory and render with the exact existing `sortedEntries` order (`project_tree.go:302-314`, directories first then byte order), top-level-only dot-skip and `tickets` skip (`:77-78`), empty-dir printing (`name/` even when all children are ignored), and symlink handling (`entry.IsDir() == false`, printed as file without descent). Output must be byte-identical to the prior implementation.
  - Rejected: per-directory batching (~100–200 spawns still excessive on Windows+V3); post-walk single batch (walks inside large ignored directories); in-process `.gitignore` parser (higher risk of subtle `.gitignore` / `info/exclude` / global excludes parity drift); `git ls-files --cached --others --exclude-standard` (diverges on tracked-but-ignored edge cases and empty-dir representation).
- (7741) [technical] Replace the eager `IncludeDone: true, IncludeDropped: true` archive scan in `renderTickets` (`project_tree.go:138-141`) with **live-only scan + lazy multi-hop archive parent-anchor lookup**:
  - Scan only live tickets (`IncludeDone: false, IncludeDropped: false`) via the existing `scanTickets` / `ticketCache` path, building `byStem` with existing first-wins status rank (`ready > todo > idea`, `tickets_parse.go:68-81`).
  - Iteratively resolve any unresolved non-empty `Parent:` stem (including multi-hop dead-ancestor chains such as dropped grandparent -> done parent -> live child, `project_tree_test.go:155`, with a visited set to terminate cycles): probe `ai-docs/tickets/.done/<stem>.md` first, then `ai-docs/tickets/.dropped/<stem>.md` via targeted single-file read (`readTicketFile` / `os.Stat` + read, zero `ReadDir` over `.done/` or `.dropped/`), preserving live > `.done` > `.dropped` first-wins precedence.
  - Reject unsafe `Parent:` stems containing path separators (`/` or `\`) or `.` / `..` (treat as missing placeholder `?/stem`, never escaping `.done/` or `.dropped/`). If neither archive probe yields a file hit (`os.ErrNotExist` or any other probe error per `(7747)`), leave unresolved so existing shared `?/stem` placeholder rendering (`project_tree_test.go:181`) stays unchanged.
  - Probe error handling per `(7747)`.
  - Trim each `Parent:` value (as `project_tree.go:164,258` do) before probing, and append every resolved archive stem to `order` so the `children`/`placeholders` loop (`project_tree.go:163-180`) sees it.
  - Feed the resulting `byStem` map into the existing cycle guard (`:240-288`), `shouldRender` (`:189-207`), and renderer unchanged. Output must be byte-identical.
  - Rejected: keeping full archive scan (wastes ~2,261 file opens / ~44 MB on cold cache only to discard all unreferenced archived tickets); changing `project.tree` output to drop dead-parent anchors (breaks existing contract and `project_tree_test.go:117,155`).
- (7742) [technical] Keep `wsdashboard/workspace_drop.go:46` out of scope — it runs per user-dropped path (not a tree walk) and its call counts are pinned by `workspace_drop_test.go:123,168`. Keep output-shape changes (such as collapsing `ai-docs/assets/**`) out of scope (deferred as a separate Owner product decision).
- (7743) [technical] Add deterministic regression tests in `agents-plugin-tool/internal/wsdoc/project_tree_test.go` (obeying `ai-docs/manuals/testing.md` unified wait criteria — zero `time.Sleep` or `TestTestwaitRatchet` baseline additions):
  - **Bounded git-spawn count & ignored-dir pruning test:** verify a multi-depth `ai-docs/` fixture with many files invokes `git check-ignore` strictly `<= maxDepth` times (not `O(files)`), skips spawning on empty levels, handles zero-ignored (exit 1) and some-ignored (exit 0) cleanly, falls back per-path on a batch exit other than `0`/`1` without un-ignoring siblings (`(7745)`), and never reads entries inside a `.gitignore`d directory. (No spawn-count or `ReadDir` seam exists in `project_tree.go` today — `sortedEntries` calls `os.ReadDir` directly at `:303`; the in-package seam precedent is the `readTicketFile` / `lstatTicketFile` / `readTicketDir` package vars at `wsdoc/tickets_cache.go:21-31`.)
  - **Lazy archive lookup & byte-parity test:** verify (through the `readTicketFile` / `readTicketDir` seams, `wsdoc/tickets_cache.go:23,30`) that `renderTickets` does not list `.done/`/`.dropped/` nor open/read unreferenced `.done/` or `.dropped/` tickets while preserving byte-identical output across live tickets, single- and multi-hop dead-ancestor chains (`dropped -> done -> live`), duplicate stems across `live`/`.done`/`.dropped` (first-wins precedence), missing-parent shared `?/stem` placeholders, unsafe `Parent:` stem traversal guards, invalid-name / probe-error parents rendering `?/<value>` without failing the call (`(7747)`, e.g. a NUL byte or an injected `lstatTicketFile` error), and `live <-> dead` parent cycles.
  - **Seams:** add package-private test variables in `project_tree.go` (e.g. a wrapper over `gitCommand` and over `os.ReadDir` in `sortedEntries`) to count spawns and reads, or count via `GIT_TRACE` in the env passed to git; neither conflicts with the 260720 env-not-runner rule. For the `(7745)` exit-128 fallback test, a gitlink index entry (`git update-index --add --cacheinfo 160000,<sha>,ai-docs/sub` plus a file under `ai-docs/sub/`) triggers `fatal: Pathspec ... is in submodule` without a real submodule clone.
- (7745) [technical] On a batched `check-ignore` result other than exit `0`/`1` (or a spawn error), re-probe that depth level's candidates with the existing per-path `gitCommand(env, root, "check-ignore", "-q", "--", rel)` over treating the whole level as unignored — git aborts the entire `--stdin` batch with exit `128` at the first fatal path (verified 2026-12-25: a path inside a registered submodule yields `fatal: Pathspec '<rel>' is in submodule '<sub>'`, exit 128, while sibling paths in the same batch are still ignored per-path), so a whole-level "nothing ignored" fallback would un-ignore siblings the per-path implementation hides and break byte parity. The per-path cost is paid only on that error path.
- (7746) [technical] Accept that filesystem name aliasing — letter case on case-insensitive filesystems (macOS APFS default, Windows NTFS) and Windows 8.3 short names (e.g. `parent: 261225~1`) — lets a `parent:` value that does not byte-match an archived ticket file name resolve through the targeted `.done/`/`.dropped/` probe to an archived anchor instead of the current `?/<stem>` placeholder, over listing `.done/`/`.dropped/` to confirm exact case — only malformed boards (a `parent:` that does not byte-match any ticket file name) are affected, `loadTicketMapRef` (`wsdoc/tickets_map.go:468-518`) already resolves closed refs with the identical targeted probe, and listing would reintroduce the Rule 1/5 cost this ticket removes. This is the sole carve-out from the byte-identical contract.
- (7747) [technical] Archive probe errors: any `lstat` error (not only `os.ErrNotExist` — e.g. Windows `ERROR_INVALID_NAME` for `<>|"?*` in an unfilled `parent: <epic-stem>`, `EINVAL` for a NUL byte, `ENOTDIR` when `.done` is a plain file), a directory hit, or a hit that is neither a regular file nor a symlink leaves the stem unresolved (`?/<stem>`); only a read error on a confirmed hit is returned, matching the current scan (`scanStatusEntries` returns read errors, `wsdoc/tickets_cache.go:179-186`, and `isDir` skips a non-directory status path, `wsdoc/tickets.go:436`) — over returning every non-`ErrNotExist` error as `loadTicketMapRef` does (`wsdoc/tickets_map.go:472-477`), because today a `parent:` value is never turned into a file path, so an unmatched value always renders `?/<value>`; requiring a regular-file (or symlink) hit also keeps the probe from opening Windows device names such as `CON.md`.
- (7748) [technical] Map batched `check-ignore -z --stdin` output back to candidates by exact string (set of echoed paths, as `fs_routes.go:293-299` does) over positional `--verbose --non-matching -z` parsing — git echoes stdin paths unchanged (verified 2026-12-25 on macOS git: a decomposed-Unicode file name (`cafe` + U+0301 combining acute + `.log`) under `core.precomposeunicode=true` is echoed byte-identical), and the exact-string form keeps the precedent's simpler exit-code contract.
- (7744) [announced] Compatibility tier: **T0 transparent** (`AGENTS.md` Compatibility Tiers, `ai-docs/manuals/release-compatibility.md`). Purely internal `wsdoc` rendering optimization with byte-identical output; zero wire, MCP tool/schema, on-disk store, tracker event, or manifest change. No release-compatibility scenario-sheet row required.

## Constraints

- **Byte-identical output contract:** All existing `wsdoc/project_tree_test.go` and `internal/mcp` `project_tree` tests must pass unchanged with identical rendered output (sole carve-out: `parent:` values aliasing an archived file name through case folding or Windows 8.3 short names, `(7746)`).
- **Cross-platform Windows parity (`ai-docs/manuals/testing.md`):** Use `filepath.ToSlash` relative paths, NUL-delimited `-z --stdin`, `gitCommand(env, root, ...)` (`wsdoc/gitenv.go:15`), and pass `TestWindowsTestStaticGuards` and `TestTestwaitRatchet` (`./internal/wstestutil/`).
- **Performance (`ai-docs/manuals/performance.md`):** Strictly satisfy Rule 6 (replace `O(files)` git spawns with `O(depth)` batched stdin calls) and Rules 1 and 5 (closed tickets loaded lazily on explicit reference only: zero `ReadDir` or full-archive reads of `.done/`/`.dropped/` during `project.tree`).
- **Out of scope:** `wsdashboard/workspace_drop.go`, `ai-docs/assets/**` output elision, and `tickets.query`/`rationale.query`/`fs.glob`/`fs.grep` cliffs (tracked separately).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 260615-bug-project-tree-vendored-directory-noise (2026-06-15, commit eb4a28065e): "The hotfix uses the user-selected simple git check-ignore strategy instead of hard-coding node_modules so generated/vendor noise follows repository ignore policy." — bearing: supports
- 260615-bug-project-tree-vendored-directory-noise (2026-06-15, commit 082dffb2b4): "The user accepted treating the project_tree node_modules expansion as a hotfix and chose the simple git check-ignore approach." — bearing: constrains
- 260907-feat-ws-project-tree-parent-nested-ticket-render (2026-09-07, commit b3670d4bdc): "renderTickets now emits a parent-nested status/stem tree with dead-anchor pruning" — bearing: constrains
- 260720-wsdoc-commit-boundary (2026-11-10, commit b76af960cb): "wsdoc threads an environment rather than a runner on purpose" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdoc/project_tree.go and project_tree_test.go |
| scope.surface | internal | unexported renderAIDocs, renderDirTree, gitIgnoreMatcher, renderTickets; ProjectTreeEnv signature unchanged, sole caller internal/mcp/server_dispatch.go:681 |
| scope.new_public_symbol | no | none; any new helper or test seam is package-private |
| scope.new_type_contract | no | none; output text, MCP schema and TicketInfo unchanged |
| scope.test_surface | existing | wsdoc/project_tree_test.go (TestProjectTree* at :11-:216); internal/mcp/tickets_scope_test.go:444 TestProjectTreeCarriesScopeAnnotation |
| complexity.reuse_points | confirmed | gitIgnoredContext wsdashboard/fs_routes.go:277-300 batch pattern; loadTicketMapRef wsdoc/tickets_map.go:468-518 and ticketMapClosedDirs :38 targeted closed-ref probe; readTicketFile/lstatTicketFile/readTicketDir seams wsdoc/tickets_cache.go:21-31; gitCommand wsdoc/gitenv.go:15 |
| complexity.side_effect_risk | moderate | every project.tree call goes through the rewritten git subprocess handling and ticket resolution; batch exit 128 aborts the whole stdin batch (7745) |
| risk.correctness | moderate | byte parity across BFS reordering, per-level error fallback, multi-hop archive resolution with live > .done > .dropped precedence and cycles |
| risk.fit | low | mirrors in-repo precedents gitIgnoredContext and loadTicketMapRef |
| risk.test | moderate | no spawn-count or ReadDir seam exists in project_tree.go; sortedEntries calls os.ReadDir directly at :303 |
| risk.security_or_contract | low | T0 per (7744); Parent stems with separators or dot segments rejected before any file probe (7741) |

## Phases

### Phase 1: Batch `git check-ignore` by BFS depth and lazily resolve archived parent anchors in `project.tree`

1. **BFS depth-batched `git check-ignore -z --stdin` (`(7740)`):**
   - Refactor `renderAIDocs` / `renderDirTree` / `gitIgnoreMatcher` in `agents-plugin-tool/internal/wsdoc/project_tree.go` to walk `ai-docs/` level-by-level, running at most one batched `gitCommand(env, root, "check-ignore", "-z", "--stdin")` per non-empty depth level, pruning ignored directories immediately before descending, and rendering the surviving tree in exact `sortedEntries` order.
   - Preserve exact fallback when outside a git worktree (all unignored) and on batch git error (exit > 1 or spawn error: per-path re-probe of that level, `(7745)`), exact exit-1 (none ignored) handling, top-level dot/`tickets` skip, empty-dir printing, and symlink handling.
2. **Lazy multi-hop archive parent resolution in `renderTickets` (`(7741)`):**
   - Scan live tickets only (`IncludeDone: false, IncludeDropped: false`), then iteratively resolve unresolved `Parent:` stems by probing `.done/<stem>.md` then `.dropped/<stem>.md` via single-file read (guarding against path separators / `..`, terminating on visited stems, preserving live > `.done` > `.dropped` precedence; any probe error or non-file hit leaves the stem unresolved per `(7747)`). Existing analog: `loadTicketMapRef` (`wsdoc/tickets_map.go:468-518`) probes `.done/` then `.dropped/` via `lstatTicketFile` + `readTicketFile` and parses with `readTicketFromBytes`; it skips directory hits, matching `scanStatusEntries` (`wsdoc/tickets_cache.go:153`), but do not copy its error handling — it returns non-`ErrNotExist` lstat errors (`:472-477`), whereas `(7747)` leaves the stem unresolved. Unlike the ticket map's ref collection (`ticketMapRefStems` drops refs failing `ValidTicketStem`, `wsdoc/tickets_map.go:446`), do not gate on `ValidTicketStem` (`scanStatusEntries` lists any `*.md` name, so a non-standard archived stem resolves today).
3. **Regression tests & verification (`(7743)`):**
   - Add bounded git-spawn count, ignored-dir pruning, lazy-archive non-read, path-traversal safety, and byte-parity tests in `agents-plugin-tool/internal/wsdoc/project_tree_test.go`.
   - Run:
     - `go test -race ./internal/wsdoc/...`
     - `go test -race -run 'Test.*ProjectTree|TestDocTool' ./internal/mcp/...` (matches `TestProjectTreeCarriesScopeAnnotation`, `internal/mcp/tickets_scope_test.go:444`)
     - `go test -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil/`
     - `go vet ./internal/wsdoc/... ./internal/mcp/...`
   - **Done when:** all commands above pass, existing `TestProjectTree*` tests pass unmodified, and the new tests prove `<= maxDepth` `check-ignore` spawns, no reads inside ignored directories, and zero listing of `.done/`/`.dropped/`.

### Result (a8d87a954c) - 2026-12-25

Landed on `impl/develop/bush-zippy-stoke` (29068b82e0..a8d87a954c), scope `agents-plugin-tool/internal/wsdoc/project_tree.go` + `project_tree_test.go` only:

- `28fa4b03db` — `(7740)`/`(7745)`/`(7748)`: `renderAIDocs` walks `ai-docs/` breadth-first by depth; `gitIgnoreMatcher` now returns a batch func running one `check-ignore -z --stdin` per non-empty level (exit 0 = exact-string NUL set, exit 1 = none, anything else/spawn error = per-path `check-ignore -q --` over that level only). Ignored dirs are never listed; output re-rendered depth-first in `sortedEntries` order. `renderDirTree` removed. Test seams `projectTreeGitCommand`, `sortedEntriesReadDir` (wraps every `sortedEntries` caller incl. `scanStatusDir`).
- `0875f587e9` — `(7741)`/`(7747)`: `renderTickets` scans live statuses only; `resolveArchiveParents` probes each unknown trimmed `parent:` once via `lstatTicketFile` + `readTicketFile` in `.done` then `.dropped` (reusing `ticketMapClosedDirs`), multi-hop via the growing `order`, cycles ended by the probed set; unsafe stems (`/`, `\`, `.`, `..`) never probed; any lstat error / dir / non-regular-non-symlink hit leaves `?/<stem>`; only a read error on a confirmed hit is returned. No `.done`/`.dropped` listing.
- `b0350b1cac` — review repair (Round 1 correctness hypothesis, empirically confirmed on macOS git 2.50.1): with `core.precomposeunicode=true` git precomposes argv but not `--stdin` paths, so an NFD file name matched by an NFC literal pattern was hidden by the old per-path probe but shown by the batch. On darwin only, when a level has a non-NFC candidate, the matcher reads `git config --type=bool core.precomposeunicode` once and, when `true`, sends NFC forms and maps echoes back to the original rels. Plus test hardening (raw NUL parent, symlinked `.done` anchor, `.done`-as-file, extended BFS parity fixture with top-level dot/nested dot/nested `tickets`/dir symlink) and fit renames.
- `a8d87a954c` — test comment fix.

Tests: byte-parity oracles (test-only verbatim copies of the pre-change `renderAIDocs`/`gitIgnoreMatcher` and `renderTickets` from 29068b82e0) across all fixtures; bounded check-ignore spawns (<= non-empty levels) with no reads inside ignored dirs; exit-128 gitlink per-path fallback keeping ignored siblings hidden; non-git dir; zero `.done`/`.dropped` listings and reads limited to referenced anchors; unsafe stems; probe errors; darwin NFD parity; no `config` spawn on ASCII trees. Existing `TestProjectTree*` unmodified.

Verification (at b0350b1cac; a8d87a954c is comment-only, re-checked with gofmt + `go test -run TestRenderTicketsProbeErrors`): `go vet ./internal/wsdoc/... ./internal/mcp/...` clean; `GOOS=windows go vet ./internal/wsdoc/` clean; `go test -race ./internal/wsdoc/...` ok; `go test -race -run 'Test.*ProjectTree|TestDocTool' ./internal/mcp/...` ok; `go test -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil/` ok; 0 warnings.

Review: full (correctness/fit/test/performance at :large) over 29068b82e0..0875f587e9, all clean (Minor only); Round 2 correctness:large over repair 0875f587e9..b0350b1cac clean.

Decisions / deviations:
- Spawn bound note on `(7740)`: on darwin, a render whose tree contains a non-NFC name adds exactly one `git config` spawn (O(1), required for byte parity); all-NFC trees and non-darwin hosts add none.
- NFC approximates git's iconv UTF-8-MAC precomposition; composition-excluded/singleton code points (e.g. U+212B, CJK compatibility ideographs) under a literal non-ASCII ignore pattern could still differ — accepted as synthetic.
- Follow-ups (Minor, deferred): whole-level per-path fallback repeats per depth under a gitlink (accepted by `(7745)`); test helper names `tkt`/`renderNew`; `wsdashboard/fs_routes.go` `gitIgnoredContext` likely has the same stdin-vs-argv NFD gap (out of scope).
