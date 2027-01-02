---
title: "v0.57.3 Windows 런타임 결함 3건 수정 (card_open 상대경로·prepare 중첩·8.3 단축경로 격리)"
related:
  270102-bug-ci-wsdashboard-mcp-remote-lock-test-portability: sibling
  270102-bug-ci-rest-test-portability-shard-split-and-checksum-script: sibling
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c594fe2a87d75850
sage-review-completeness-reviewed: c594fe2a87d75850
promoted: 2027-01-02
completed: 2027-01-02
---

# Fix v0.57.3 Windows Runtime Defects (card_open Relative Path, Nested Prepare Spill Read, and 8.3 Short-Name Worktree Confinement)

## Background

Pre-Final-Gate GHA CI Run 1 (`53253400036`, `release/0.57.3 @ f28828fdc397`, cut `cf718309a6f3`) finished RED (22 pass / 23 failing jobs + verdict / 2 skip). The mandatory `explore:xlarge` disproof audit (`id:ruckusdeservingcreativereferee`) audited all 23/23 failing jobs and returned `BRANCH_B_PRODUCTION_DEFECTS`: 3 confirmed shipped Windows production defects (false refusals or lost linked-worktree gitignore rules, zero security bypasses, zero wire/store/protocol changes) plus 20 non-production test/CI/script failures.

Per `ai-docs/ship/ws.md:181-191,260-292`, any confirmed shipped defect requires Branch B remediation: minimal production fixes on `develop`, independent review, and cherry-pick onto `release/0.57.3`.

This P1 ticket owns the 3 confirmed Windows production defects (`7b`, `5h`, `5e`+`5f`) plus two Windows test fixes in the same file (`5c`, `5d` in `agents-plugin-tool/internal/mcp/fs_read_git_metadata_test.go`) so P1 is 100% file-disjoint from sibling CI-portability tickets C1 (`270102-bug-ci-wsdashboard-mcp-remote-lock-test-portability`) and C2 (`270102-bug-ci-rest-test-portability-shard-split-and-checksum-script`).

## Decisions

- **(11095) (RS ON, `release-ship-scope-audit-270102`) — Split `v0.57.3` CI Run 1 remediation into three disjoint standalone T0 `bug` tickets on `develop` (`P1` production defects + same-file `5c`/`5d`; `C1` wsdashboard/mcp/remote-lock `*_test.go`; `C2` rest `*_test.go`, CI `x/sys@v0.30.0` prefetch & shard split, `build-release-assets.sh` checksum).** Zero `blocked-by:` so all three run in parallel with zero file overlap and P1 enters the free implementation slot immediately. Owner confirmed `(11084)=a` at `2027-01-02T15:25+09:00` so `C1`+`C2` also cherry-pick onto `release/0.57.3` alongside `P1`; `P1`'s scope remains strictly unchanged. Compatibility tier: **T0 transparent** against `v0.57.1` (zero wire, store, MCP schema, or manifest changes; additive/corrective runtime behavior only).
  - *Rejected:* Bundling all 23 failures into one giant ticket (blocks P1 behind unrelated test/CI edits); autonomously shipping under Branch A `force_skip_ci_gate` while shipped production defects remain (`ai-docs/ship/ws.md:181-191`).

- **(11096) (RS ON) — Minimal T0 fixes for the 3 confirmed Windows runtime defects (`7b`, `5h`, `5e`+`5f`) and co-located `fs_read_git_metadata_test.go` fixes (`5c`, `5d`):**
  1. **`7b` (`agents-plugin-tool/internal/wsdashboard/card_open_confirm_path.go:25`, intro `cd9bbec569`):** Keep `deviceElementBeforeClean` (which already skips `".."`), size, NUL, UTF-8, network, and credential checks on the raw input, and apply full `deviceElement`/valid-path checks (`fs_denied.go:388-390`) to the resolved absolute path at `card_open_confirm_path.go:28-38` instead of rejecting still-relative cleaned `".."` via `filepath.IsLocal("..") == false` on Windows (`files_route.go:396-418`). Restores path-free owner confirmation for valid relative parents without broadening access or bypassing outside refusal.
  2. **`5h` (`agents-plugin-tool/internal/mcp/prepare_spill_read.go:25-41`, intro `6df84e4e26`):** Apply the forbidden-character check to `filepath.ToSlash(rel)` so native Windows path separators in nested own-session spill paths (e.g. `nested\payload.md`) are not falsely rejected with `prepare_locked`, while preserving `filepath.IsLocal`, canonical equality, colon/ADS (`:`), and reparse-point checks. Verified descendants are explicitly in scope (`ai-docs/tickets/.done/261231-feat-ws-prepare-hybrid-spill-and-bundle-slimming.md:172`). Split `prepare_spill_read_test.go:38-49` subtests by path/transport so CI logs identify exact failing cases.
  3. **`5e`+`5f` (Windows 8.3 short-name child worktree binding; intro `329dafb825`, `b18e0c71f1`, `79065e7d79`, `cd4f684016`):** Canonicalize trusted child worktree roots once at binding (`wsagent/agent_spawn.go:180-199,224` -> `wsagent/spawn.go:219-252` -> `wsagent/runner_create_flow.go:102-108,321-354,400` -> `wsagent/mcp_session.go:398-407`, consumed by `mcp/fs_pipe_config.go:15-42` and `mcp/fs_read_confinement.go:63-73`), or perform proven same-object, no-reparse prefix reconciliation, so `RUNNER~1` vs canonical `runneradmin` does not fail opened-handle containment (`fs_handle_path_windows.go:12-42`, `fs_cache_guard.go:519-534`, `fs_read_confinement.go:117-125,222-239,320-324`) and break linked-worktree gitignore/metadata protection (`5e`: `fs_gitignore.go:408-424`, `fs_read_git_metadata.go:57-84`) or `ws/fs.pipe` child execution (`5f`: `fs_pipe.go:52-69`, `wsfspipe/budget.go:92-104`, `vfs.go:186-190`, `fs_pipe_guard.go:54-64`). Never re-resolve grants on every request and never relax `outside_reach`, symlink, credential, or reciprocal-link proofs globally. Add a real Windows 8.3 short-name spawn regression alongside canonicalized test fixtures (`wstestutil/wstestutil.go:16-24`), verifying both common `info/exclude` enforcement and explicit external-read denial.
  4. **`5c` & `5d` (`agents-plugin-tool/internal/mcp/fs_read_git_metadata_test.go`, intro `b18e0c71f1`, `a0c8ec4a70`):** Co-located test portability fixes in `fs_read_git_metadata_test.go` (avoiding any file overlap with C1): for `5c` (`TestFSReadGitRawWalkSpelling`, `:248-266`), assert using actual directory identity or native enumeration where Windows resolves `link/..` lexically while keeping lexical and handle checks; for `5d` (`TestFSReadGitRelativeLinkedWorktree`, `:99`), rewrite the hidden linked `.git` marker using existing-file `O_WRONLY|O_TRUNC` (matching `wsdashboard/rail_worktree_admission_test.go:76-86`) instead of `WriteFile` create and use canonical fixture roots.
  - *Rejected:* Relaxing `outside_reach` globally or disabling opened-handle path containment on Windows; re-resolving worktree grants on every `fs.*` request; stripping `deviceElementBeforeClean` or ADS/colon/reparse guards in `card_open` / `prepare_spill_read`.

- **(11099) (RS ON, `release-ship-scope-audit-270102`) — Narrow `(11096)` item 3 to bounded Windows-only no-reparse 8.3-to-long authority-root reconciliation inside `internal/mcp` (Option A).** Mirror Darwin's `fs_read_case_darwin.go` (`9456b6fcd8`): prove same-object identity with zero reparse points/symlinks along the authority-root prefix, cache at most one proven canonical root per invocation with zero per-request grant re-resolution, and leave `wsagent` `Record.Root`/`Record.Cwd`/`FileWriteSession.Root` untouched so both live spawns and already-persisted/rehydrated child records are covered with minimal T0 cherry-pick blast radius.
  - *Rejected:* Option (B) (`wsagent` binding-time canonicalization across spawn and rehydration) — risks false `splitBaseRefusalText` via `distinctLaunchCwd` (`wsagent/runner_create.go:63-73`), Unix symlink/test contract fallout (`rec.Root == h.root` / `files.Root == rec.Root`), and unnecessary cross-package `wsagent` churn.

- **(11100) (RS ON, `release-ship-scope-audit-270102`) — Reuse the same bounded Windows-only no-reparse 8.3-to-long identity proof inside `5e` `linkedIgnore` / `readIgnoreInputProtected` metadata validation (Option A).** Preserve `b18e0c71f1`'s zero-symlink/reparse, conventional `worktrees/<id>`, reciprocal `gitdir` backlink, `commondir`, and exact-opened-handle invariants so real Windows `%TEMP%` (`RUNNER~1`) `git worktree add` pointers inside `.git` or `worktrees/<id>/gitdir` still enforce `info/exclude` instead of silently dropping it.
  - *Rejected:* Option (B) (scoping `5e` strictly to canonical/relative Git metadata and leaving 8.3 `.git`/`gitdir` pointers as silent fail-closed drops) — leaves real Windows `%TEMP%` linked worktrees silently losing `info/exclude` enforcement.

- **(11101) (RS ON, `release-ship-scope-audit-270102`) — Explicit fail-closed diagnostics, shared fixture scope/selectors, and macOS-vs-Windows verification handoff.**
  - Failed Windows 8.3 no-reparse/same-object proofs (reparse point, symlink, missing/replaced ancestor, or ambiguous identity) fail closed to `outside_reach` with existing confinement diagnostic reporting (never widening reach); `linkedIgnore` metadata mismatches remain silent (`d.active == false`, matching `TestFSReadGitLinkedMetadataGuards`).
  - Canonicalize shared test fixture roots in `note_tools_test.go` (`twoWorktreesOfOneRepo`), `hosted_key_test.go` (`newHostedKeyFixture`), and `prepare_surface_matrix_test.go` (`matrixRole`) via `wstestutil.CanonicalTempDir` and verify their callers locally, alongside a dedicated C1-disjoint Windows 8.3 regression test file in `internal/mcp` exercising uncanonicalized 8.3 child roots (live + rehydrated) and 8.3 `.git`/`gitdir` pointers.
  - Verification handoff: a macOS `develop` worker runs local Go tests plus `GOOS=windows GOARCH=amd64 go vet` and `go test -c` compilation checks on touched packages; native Windows confirmation (Office PC `C0000146` or post-cherry-pick Windows GHA CI Run 2) is completed by the lead / release pipeline.
  - *Rejected:* Leaving fail-closed diagnostics, shared fixture edits/selectors, or macOS-vs-Windows verification ownership implicit.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **T0 transparent against `v0.57.1`:** Zero wire, store, MCP tool schema, or manifest changes. All security boundaries (`outside_reach`, symlink/reparse rejection, colon/ADS rejection, credential/reciprocal Git metadata checks, raw device guard, and `card_open` owner-confirmation gate) remain strictly enforced.
- **Cherry-pick cleanliness:** Keep commits scoped strictly to P1 files so the landed `develop` commits cherry-pick cleanly onto `release/0.57.3`.
- **Disjoint scope:** Do NOT touch files owned by sibling C1 (`agents-plugin-tool/internal/wsdashboard/fs_outside_parity_test.go`, `agents-plugin-tool/internal/mcp/fs_read_confinement_unit_test.go`, `agents-plugin-tool/internal/mcp/prepare_grace_test.go`, `agents-plugin-tool/internal/mcp/fs_read_confinement_walk_test.go`, `agents-plugin-tool/cmd/ws-mcp/lock_remote_*_test.go`, `agents-plugin-tool/internal/wsdashboard/delivered_*_test.go`, `agents-plugin-tool/internal/wsdashboard/minor_floor_test.go`, `agents-plugin-tool/internal/wsdashboard/daemon_test.go`) or sibling C2 (`agents-plugin-tool/internal/wslive/*`, `agents-plugin-tool/internal/wsmailbox/*`, `agents-plugin-tool/internal/wsharnessupdate/*`, `agents-plugin-tool/internal/execjob/*`, `.github/workflows/ws-mcp-ci.yml`, `agents-plugin-tool/scripts/build-release-assets.sh`).
- **Testing guardrails (`testing.md`):** Preserve `TestWindowsTestStaticGuards`, `TestTestwaitRatchet`, and `TestCommonCodeHasNoHarnessNameBranch` with zero new ratchet baselines or raw sleeps.

## Prior Art

- **`7b` (`card_open` relative parent path):**
  - `agents-plugin-tool/internal/wsdashboard/card_open_confirm_path.go:25-38`
  - `agents-plugin-tool/internal/wsdashboard/card_open.go:120-133`
  - `agents-plugin-tool/internal/wsdashboard/card_open_path.go:31-47`
  - `agents-plugin-tool/internal/wsdashboard/card_open_path_test.go:170,271-276`
  - `agents-plugin-tool/internal/wsdashboard/fs_denied.go:388-390`
  - `agents-plugin-tool/internal/wsdashboard/files_route.go:396-418`
- **`5h` (nested prepare spill read):**
  - `agents-plugin-tool/internal/mcp/prepare_spill_read.go:14-42`
  - `agents-plugin-tool/internal/mcp/prepare_spill_read_test.go:38-84`
  - `agents-plugin-tool/internal/mcp/prepare_spill.go:15-47`
  - `agents-plugin-tool/internal/mcp/prepare_gate.go:119,144`
  - `ai-docs/tickets/.done/261231-feat-ws-prepare-hybrid-spill-and-bundle-slimming.md:172`
- **`5e`+`5f` (8.3 short-name child worktree confinement & linked Git metadata):**
  - Pattern reference (Darwin case-alias no-symlink prefix proof, `9456b6fcd8`): `agents-plugin-tool/internal/mcp/fs_read_case_darwin.go:15-17`, `agents-plugin-tool/internal/mcp/fs_read_case_other.go:5`
  - Read-only caller/binding context (untouched under `(11099)` Option A): `agents-plugin-tool/internal/wsagent/agent_spawn.go:180-199,220-226,598-618,645`, `agents-plugin-tool/internal/wsagent/spawn.go:146-148,219-252`, `agents-plugin-tool/internal/wsagent/runner_create.go:63-73`, `agents-plugin-tool/internal/wsagent/runner_create_flow.go:102-109,140,226,273,288,321-354,396-403`, `agents-plugin-tool/internal/wsagent/mcp_session.go:398-408,413-426,505`, `agents-plugin-tool/internal/wsagent/runner_conv.go:898-907`, `agents-plugin-tool/internal/wsagent/router_silent.go:334-353,430`
  - `agents-plugin-tool/internal/mcp/fs_pipe_config.go:15-43`
  - `agents-plugin-tool/internal/mcp/fs_pipe.go:52-70`
  - `agents-plugin-tool/internal/mcp/fs_pipe_guard.go:54-65`
  - `agents-plugin-tool/internal/wsfspipe/budget.go:92-105`
  - `agents-plugin-tool/internal/wsfspipe/vfs.go:186-191`
  - `agents-plugin-tool/internal/mcp/fs_read_confinement.go:60-74,117-126,222-240,320-381`
  - `agents-plugin-tool/internal/mcp/fs_handle_path_windows.go:12-43`
  - `agents-plugin-tool/internal/mcp/fs_cache_guard.go:519-535`
  - `agents-plugin-tool/internal/mcp/fs_gitignore.go:408-424,502`
  - `agents-plugin-tool/internal/mcp/fs_read_git_metadata.go:16-23,57-85`
  - `agents-plugin-tool/internal/mcp/server_fs_walk.go:101-116`
  - `agents-plugin-tool/internal/mcp/note_tools_test.go:43-53`
  - `agents-plugin-tool/internal/mcp/hosted_key_test.go:82,108`
  - `agents-plugin-tool/internal/mcp/prepare_surface_matrix_test.go:34-95`
  - `agents-plugin-tool/internal/mcp/fs_pipe_surface_test.go:147-182`
  - `agents-plugin-tool/internal/wstestutil/wstestutil.go:16-24`
- **`5c` & `5d` (co-located `fs_read_git_metadata_test.go` portability):**
  - `agents-plugin-tool/internal/mcp/fs_read_git_metadata_test.go:14-37,63-66,99,196-212,248-282,310-346`
  - `agents-plugin-tool/internal/wsdashboard/rail_worktree_admission_test.go:76-92`

## Prior Decisions

- `6df84e4e26` (2027-01-01, commit): "Trust only FileWriteSession.Scratch.SessionDir(), reject raw normalization/traversal, foreign/prefix/non-prepare paths and nonordinary or linked targets, and recheck only exception-admitted reads" — bearing: constrains
- `79065e7d79` (2026-12-31, commit): "Reuse Stage 1 admission and fsProtection rather than introducing another filesystem policy. Force enforce only for pipe child admission; regular fs tools retain off/warn/enforce." — bearing: constrains
- `9456b6fcd8` (2026-12-30, commit): "Keep normalization inside fsReadReach because fsReadWithin also guards unrelated linked Git metadata. Preserve unconditional credential/cache checks and exact ignore discovery boundaries." — bearing: constrains
- `b18e0c71f1` (2026-12-30, commit): "Raw symlink/.. spellings stay intact for opens, with ignore rules matched against verified physical directory scopes." — bearing: constrains
- `329dafb825` (2026-12-30, commit): "T0 additive opt-in policy defaults off. Trusted conversation records and bound live file authority select reach and config; caller arguments cannot switch roots, settings or artifact ownership." — bearing: constrains
- `cd9bbec569` (2026-12-30, commit): "Retain original agent spelling and canonical target so parent-link swaps are caught again during delivery and approval. Strict credential, alias, final-symlink, kind, syntax and tilde checks" — bearing: constrains
- `2eaa7aadd9` (2026-11-22, commit): "sync.OnceFunc makes the explicit unlock after startConvWith and the error-path defer safe together." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/card_open_confirm_path.go`, `agents-plugin-tool/internal/mcp/prepare_spill_read.go`, `agents-plugin-tool/internal/mcp/{fs_read_confinement.go,fs_read_git_metadata.go,fs_gitignore.go}` + Windows no-reparse 8.3 helper/stub files in `internal/mcp`, plus test/fixture files |
| scope.surface | internal | edits stay inside unexported helpers of `internal/wsdashboard` (`7b`) and `internal/mcp` (`5h`, `5e`+`5f`, `5c`+`5d`); `wsagent` production code is untouched under `(11099)` Option A and zero cross-package interfaces change |
| scope.new_public_symbol | no | edits stay in unexported helpers (`cardOpenOutsideTarget`, `prepareSpillReadPath`, Windows no-reparse 8.3 helper in `internal/mcp`); zero new exported symbols required |
| scope.new_type_contract | no | T0 transparent against `v0.57.1`; zero wire, store, MCP schema, manifest, or Go interface/type-contract changes |
| scope.test_surface | new-files | updates existing test/fixture files (`card_open_path_test.go`, `prepare_spill_read_test.go`, `fs_read_git_metadata_test.go`, `note_tools_test.go`, `hosted_key_test.go`, `prepare_surface_matrix_test.go`) and adds a dedicated C1-disjoint Windows 8.3 regression test file in `internal/mcp` |
| complexity.reuse_points | confirmed | `deviceElementBeforeClean`/`deviceElement` (`files_route.go:396-429`), `validEntrySyntax` (`fs_denied.go:386-390`), `fsReadCasePrefix` pattern (`fs_read_case_darwin.go:15-17`, `9456b6fcd8`), `fsHandlePath` (`fs_handle_path_windows.go:12-43`), `wstestutil.CanonicalTempDir` (`wstestutil.go:16-24`), `rewriteAdmissionMarker` (`rail_worktree_admission_test.go:76-92`) |
| complexity.side_effect_risk | moderate | Windows-only no-reparse 8.3-to-long helper in `internal/mcp` affects invocation-scoped `fsReadReach` root matching and `linkedIgnore`/`readIgnoreInputProtected` metadata validation; leaves `wsagent` `Record.Root`/`Record.Cwd`/`FileWriteSession.Root` and on-disk stores untouched |
| risk.correctness | high | Windows-specific path semantics (8.3 short names vs `GetFinalPathNameByHandle`, `filepath.IsLocal("..")`, native `\` separators, lexical `link/..` resolution, hidden `.git` overwrite) across `wsdashboard` and `mcp` require native Windows verification |
| risk.fit | moderate | extends the `9456b6fcd8` Darwin confinement pattern inside `internal/mcp` while preserving `b18e0c71f1` exact-handle Git metadata invariants, T0 compatibility, cherry-pick cleanliness onto `release/0.57.3`, and strict file disjointness from sibling C1/C2 tickets |
| risk.test | high | requires native Windows confirmation of `TestCardOpenPathRefusedAtPublish/dotdot_dir`, per-path/transport `TestPrepareSpillReadAdmission`, `TestFSReadGit*`, dedicated Windows 8.3 confinement/linked-Git/pipe regressions, `TestFSPipeSurfacePrepareBaselineAndLatch`, and static test guards |
| risk.security_or_contract | high | modifies active security checks (`card_open` outside-root confirmation and raw-device/credential guards, `prepare_spill_read` enforce exemption and ADS/reparse checks, `fsReadReach` `outside_reach` / no-reparse 8.3 proof, and reciprocal Git metadata proofs) |

## Phases

### Phase 1: Fix Windows `card_open` Relative Path, Nested Prepare Spill Read, and 8.3 Child Worktree Confinement

#### Behavioral Contract

- **`7b` (`card_open` relative parent confirmation):**
  - Raw input keeps `deviceElementBeforeClean` (skipping `".."`), size, NUL, UTF-8, network, and credential checks.
  - Full `deviceElement`/valid-path checks (`fs_denied.go:388-390`) apply to the resolved absolute path at `card_open_confirm_path.go:28-38` rather than rejecting still-relative cleaned `".."` via `filepath.IsLocal("..") == false` on Windows (`files_route.go:396-418`).
  - Path-free owner confirmation works for valid relative parents while Windows device names in raw segments (except `".."`) and resolved segments (`deviceElement(full)`), raw/resolved credential paths, symlinks, and outside-path refusal remain strictly enforced.
- **`5h` (nested own-session prepare spill read):**
  - The forbidden-character check in `prepare_spill_read.go:25-41` evaluates `filepath.ToSlash(rel)` so native Windows path separators in nested own-session spill paths (e.g. `nested\payload.md`) are accepted rather than falsely failing with `prepare_locked`.
  - Unix literal `\` refusal, `filepath.IsLocal`, canonical equality, colon/ADS (`:`), and reparse-point/symlink checks remain strictly enforced.
  - `prepare_spill_read_test.go:38-84` subtests are split by path/transport so CI logs identify exact failing cases.
- **`5e`+`5f` (Windows 8.3 short-name child worktree confinement & linked Git metadata — `(11099)` Option A, `(11100)` Option A, `(11101)`):**
  - Implement a bounded Windows-only no-reparse 8.3-to-long prefix/path identity proof inside `internal/mcp` (mirroring Darwin `fsReadCaseMatch`/`fsReadCasePrefix` in `fs_read_confinement.go:244-290` and `fs_read_case_darwin.go`, with a no-op `!windows` stub), leaving `wsagent` `Record.Root`/`Record.Cwd`/`FileWriteSession.Root` untouched so both live child spawns and already-persisted/rehydrated child records work without triggering `distinctLaunchCwd` false `splitBaseRefusalText` or Unix symlink test churn.
  - **`fsReadReach` & `ws/fs.pipe` (`5e`+`5f`):** When an admitted child authority root in `r.roots` (worktree root or `CurrentGrants().ReadRoots`) contains a Windows 8.3 short-name component (e.g., `RUNNER~1`) while `fsHandlePath` (`GetFinalPathNameByHandle`, `fs_handle_path_windows.go:12-43`) returns the canonical long name (`runneradmin`), prove same-object identity (`SameFile`) with zero reparse points/symlinks along every component of the authority prefix and memoize at most one proven canonical spelling per authority root on the invocation-scoped `fsReadReach` (no per-entry ancestor probes, no cross-request grant mutation/re-resolution of retargeted grants). `ws/fs.pipe` (`5f`) shares the exact same proof automatically because `callFSPipe` (`fs_pipe.go:56-69`) constructs `fsReadReach` via `admitFSReadPolicy` and passes the resulting `fsProtection` to `fsPipeGuard`, which `wsfspipe` (`budget.go:92-105`, `vfs.go:186-191`, `fs_pipe_guard.go:54-65`) invokes via `CheckOpened`. Non-8.3 long-name paths take the existing fast path unchanged.
  - **`linkedIgnore` / `readIgnoreInputProtected` (`5e`: `fs_read_git_metadata.go:57-85`, `fs_gitignore.go:408-424`):** Reuse the same bounded Windows-only no-reparse 8.3-to-long identity proof when matching `repo`/`reach.root`, `<repo>/.git` pointer -> `worktrees/<id>` admin path, reciprocal `<admin>/gitdir` backlink, `commondir`, and `fsHandlePath` opened-handle path (`metadata=true`), preserving `b18e0c71f1`'s zero-symlink/reparse, credential, cache-guard, and exact-opened-handle invariants so real Windows `%TEMP%` `git worktree add` 8.3 pointers inside `.git`/`gitdir` still enforce `info/exclude` (without loosening `fsReadWithin` globally).
  - **Fail-closed, diagnostics & blast radius:** Any failed Windows 8.3 no-reparse/same-object proof (reparse point, symlink, missing/replaced/inaccessible ancestor, `GetFinalPathNameByHandle` error, or ambiguous identity) fails closed rather than falling back to lexical matching: `fsReadReach` refuses with `outside_reach` and existing confinement diagnostic reporting (never widening reach), and `linkedIgnore` metadata mismatches remain silent (`d.active == false`, matching `TestFSReadGitLinkedMetadataGuards`). Valid non-8.3/long-name worktrees and non-Windows platforms remain unaffected.
  - **Shared fixtures & dedicated regression:** Canonicalize shared temp roots in `note_tools_test.go` (`twoWorktreesOfOneRepo`), `hosted_key_test.go` (`newHostedKeyFixture`), and `prepare_surface_matrix_test.go` (`matrixRole`) via `wstestutil.CanonicalTempDir` (`wstestutil/wstestutil.go:16-24`). Add a dedicated C1-disjoint regression test file in `internal/mcp` (e.g., `fs_read_shortpath_windows_test.go` / `fs_read_shortpath_test.go`) exercising uncanonicalized Windows 8.3 child roots (live and rehydrated shapes) and 8.3 `.git`/`gitdir` pointers across `fs_gitignore`/`fs_read_git_metadata` and `ws/fs.pipe`, verifying `info/exclude` enforcement, `ws/fs.pipe` admission, explicit external-read denial, and reparse-point fail-closed denial.
- **`5c` & `5d` (`internal/mcp/fs_read_git_metadata_test.go`):**
  - For `5c` (`TestFSReadGitRawWalkSpelling`, `:248-282`), assert using actual directory identity or native enumeration where Windows resolves `link/..` lexically while keeping lexical and handle checks.
  - For `5d` (`TestFSReadGitRelativeLinkedWorktree`, `:99`), rewrite the hidden linked `.git` marker using existing-file `O_WRONLY|O_TRUNC` (matching `wsdashboard/rail_worktree_admission_test.go:76-92`) instead of `WriteFile` create and use canonical fixture roots.

#### Verification

Local `develop` worker verification (macOS/Linux, from `agents-plugin-tool/`):

- `go test -count=1 ./internal/wsdashboard -run '^TestCardOpen.*$'`
- `go test -count=1 ./internal/mcp -run '^Test(FSReadGit.*|FSReadShortPath.*|FSPipeSurfacePrepareBaselineAndLatch|PrepareSpillRead.*|PrepareToggleSurfaceMatrix|HostedSessionKey.*|NoteWorktreeLayerIsolatedAcrossWorktrees|NoteCloneLayerIsProjectScopedAndWorktreeAgnostic)$'`
- `GOOS=windows GOARCH=amd64 go vet ./internal/wsdashboard ./internal/mcp`
- `GOOS=windows GOARCH=amd64 go test -c ./internal/wsdashboard -o /dev/null` and `GOOS=windows GOARCH=amd64 go test -c ./internal/mcp -o /dev/null`
- `go test -count=1 ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'`
- `go test -count=1 ./internal/wstestutil -run '^Test(WindowsTestStaticGuards|TestwaitRatchet)$'`

Native Windows verification (completed by the lead / release pipeline on Office PC `C0000146` or Windows GHA CI Run 2 after cherry-pick onto `release/0.57.3`; a macOS `develop` worker runs the local + `GOOS=windows` checks above and leaves native Windows confirmation for the lead/release gate):

- `TestCardOpenPathRefusedAtPublish/dotdot_dir`
- Per-path/transport `TestPrepareSpillReadAdmission`
- `TestFSReadGit*` and the dedicated Windows 8.3 short-name confinement/linked-Git/pipe regression (verifying `info/exclude`, `ws/fs.pipe`, external-read denial, and reparse-point fail-closed denial)
- `TestFSPipeSurfacePrepareBaselineAndLatch`

### Result (321776cd35) - 2027-01-02

Implemented all Phase 1 fixes on `impl/develop/curry-pecan-zesty` across 6 self-contained, T0-transparent, C1/C2-disjoint code/test commits (`40ae7a6a3376a92f6e08b2d2cd1f63063a36b58b..321776cd35e5a9210198ed4a0b8b80d5713ed1f4`), strictly separated from this ticket closure commit for clean cherry-picking onto `release/0.57.3`:

- **`7b` (`card_open` relative parent confirmation — `b8d6bb1699`, `47d9fd9412`):** Updated `cardOpenOutsideTarget` in `agents-plugin-tool/internal/wsdashboard/card_open_confirm_path.go` to keep raw checks (UTF-8, max length, NUL, `!networkPath`, `!deviceElementBeforeClean`) on the relative input while running full `validEntrySyntax` / `driveOrRootPath` validation on the resolved absolute path, with regressions in `card_open_confirm_path_test.go`.
- **`5h` (nested Windows prepare spill read — `ee8763d6f4`):** Updated `prepareSpillReadPath` in `agents-plugin-tool/internal/mcp/prepare_spill_read.go` to check `strings.ContainsAny(filepath.ToSlash(rel), "\\:")` so nested Windows spill paths pass while Unix literal backslash, colon/ADS, `IsLocal`, canonical equality, and reparse/symlink denials remain enforced; split `TestPrepareSpillReadAdmission` subtests by path/transport and added boundary denial cases in `prepare_spill_read_test.go`.
- **`5e`+`5f` (Windows 8.3 confinement, linked Git metadata, and `ws/fs.pipe` — `79a1c8f225`, `321776cd35`):** Added bounded Windows-only no-reparse 8.3-to-long prefix/path identity proof inside `internal/mcp` (`fs_read_shortpath.go`, `fs_read_shortpath_windows.go`, `fs_read_shortpath_other.go`, `fs_read_confinement.go`, `fs_cache_guard.go`, `fs_read_git_metadata.go`, `fs_gitignore.go`), walking from drive root with `OBJ_DONT_REPARSE`/`FILE_OPEN_REPARSE_POINT` and rejecting reparse points/devices/non-disk handles, with per-root positive/negative `shortRoots` memoization, `containsFast` in-memory short-circuit, bounded `verifiedDirs` (`fsVerifiedDirCap = 256`) eliminating per-entry `DeniesEntry` short-path probes, single-walk Windows `fsReadMetadataPathPlatform`, `fsReadSamePath` case-insensitive boundary stops in `initialIgnore`, and both cross-platform (`fs_read_shortpath_test.go`) and native Windows (`fs_read_shortpath_windows_test.go`) regressions. Left `wsagent` production code untouched (`(11099)` Option A).
- **`5c`+`5d` & shared fixtures (`57830a2771`):** Updated `TestFSReadGitRawWalkSpelling` and `TestFSReadGitRelativeLinkedWorktree` (`rewriteExistingFile` with `O_WRONLY|O_TRUNC`) in `fs_read_git_metadata_test.go`, and canonicalized shared temp roots via `wstestutil.CanonicalTempDir` in `note_tools_test.go` (`twoWorktreesOfOneRepo`) and `hosted_key_test.go` (`newHostedKeyFixture`, which also covers `hostedBackendConnection` / `prepare_surface_matrix_test.go` `matrixRole`).

#### Verification Evidence (`321776cd35e5a9210198ed4a0b8b80d5713ed1f4`)

- `go test -v -count=1 ./internal/wsdashboard -run '^TestCardOpen.*$'` -> PASS (0 fail, 0 skip, 0 warnings)
- `go test -v -count=1 ./internal/mcp -run '^Test(FSReadGit.*|FSReadShortPath.*|FSReadIsShortSegment|FSReadConfinementCase.*|FSPipeSurfacePrepareBaselineAndLatch|PrepareSpillRead.*|PrepareToggleSurfaceMatrix|HostedSessionKey.*|NoteWorktreeLayerIsolatedAcrossWorktrees|NoteCloneLayerIsProjectScopedAndWorktreeAgnostic)$'` -> PASS (0 fail, 0 skip, 0 warnings)
- `go test -v -count=1 ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'` -> PASS
- `go test -v -count=1 ./internal/wstestutil -run '^Test(WindowsTestStaticGuards|TestwaitRatchet)$'` -> PASS (0 new ratchet rows)
- `GOOS=windows GOARCH=amd64 go vet ./...` -> PASS (0 issues)
- `GOOS=windows GOARCH=amd64 go test -c ./internal/wsdashboard` and `./internal/mcp` (into isolated temp dir, cleaned) -> PASS
- Full 4-lens `:large` independent review over `40ae7a6a3376a92f6e08b2d2cd1f63063a36b58b..321776cd35e5a9210198ed4a0b8b80d5713ed1f4` (Round 1 resolved in `321776cd35`; Round 2 all 4 lenses CLEAN: correctness, fit, performance, test; zero escalation signals).
- Native Windows runtime confirmation (`TestCardOpenPathRefusedAtPublish/dotdot_dir`, `TestPrepareSpillReadAdmission`, `TestFSReadGit*`, `TestFSReadShortPathWindows*`, `TestFSPipeSurfacePrepareBaselineAndLatch`) deferred to post-cherry-pick Office PC `C0000146` / Windows GHA CI Run 2 per Decision `(11101)`.

#### Decisions

- Kept `fsShortPathFinalName` local in `fs_read_shortpath_windows.go` instead of refactoring `fs_handle_path_windows.go` (optional `r1-fit` minor) to keep the `release/0.57.3` cherry-pick footprint minimal.
- Confirmed `prepare_surface_matrix_test.go` (`matrixRole`) inherits `s.root` from `hostedBackendConnection` -> `newHostedKeyFixture` (`hosted_key_test.go:82`), so canonicalizing `newHostedKeyFixture` covers both without modifying `prepare_surface_matrix_test.go`.
