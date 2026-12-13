---
title: "도그푸드 보안 후속: read-only ws/exec.shell·ws/exec.run 경로 인자 봉쇄 및 데몬 캐시 차단"
related:
  261213-bug-fs-cache-root-deny-by-default-allowlist: sibling ws/fs.* CacheRoot deny-by-default allowlist guard
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5d3ecf2bb08e3bdd
sage-review-completeness-reviewed: 5d3ecf2bb08e3bdd
completed: 2026-12-13
---

# Read-only ws/exec.shell and ws/exec.run Launch-Time Path Confinement

## Background

During the `ws/fs.*` cache-root security audit (`261213-bug-fs-cache-root-deny-by-default-allowlist`), a sibling read-only sandbox bypass was identified in `agents-plugin-tool/internal/execjob/readonly_policy.go`: both `ws/exec.shell` (`ReadOnlyShellLaunchReach`) and `ws/exec.run` (`ReadOnlyArgvLaunchReach`) currently validate `cwd`, shell metacharacters/expansions (`~`, `$HOME`, `$WS_CACHE_HOME`, subshells, redirects), `git -C`/`--git-dir`, and write side effects (`find -exec/-delete`, `sort -o`, etc.), but **do not confine file/path operands or indirect file-reading flags**.

As a result, a `read-only` agent can bypass `ws/fs.*` confinement by passing arbitrary absolute paths, `../../` traversals, symlinks, or indirect-file flags to allowed read-only utilities (for example `cat`, `head`, `tail`, `sed`, `grep`, `rg`, `find`, `ls`, `stat`, `diff`, `wc`, `file`, `jq`, `git diff --no-index`, checksum tools) to read daemon secrets (`~/.cache/ws@.../dashboard/localhost-secret`, `endpoint.json`), other projects' caches (`~/.cache/ws@*`), or host files (`~/.ssh`, `/etc`, etc.).

## Decisions

- **(2814)=a — Separate security ticket:** Address read-only `ws/exec.shell` and `ws/exec.run` path confinement in its own dedicated security ticket following `261213-bug-fs-cache-root-deny-by-default-allowlist`.
- **(2816)=a — Pure T0 launch-time argument confinement (OS runtime sandbox separated):**
  - Enforce an allowlist-based launch-time path boundary on file/path operands for both `ws/exec.shell` and `ws/exec.run`: allow only `{workspace root + active agent.grant ReadRoots + narrow CacheRoot allowlist matching ws/fs.* + /dev/null}`.
  - Block daemon cache files (`dashboard/localhost-secret`, `endpoint.json`, SQLite stores), other projects' `~/.cache/ws@*`, and arbitrary host paths outside the allowed roots.
  - Reject indirect-file, external-read, and symlink-following flags under read-only policy — including `find -L`/`-H`, `grep -R`/`-f`/`--file=`, `rg` indirect file flags (`-f`/`--file`, `--ignore-file`, etc.), `file -f`/`--files-from`, `jq -f`/`--from-file`/`--rawfile`/`--slurpfile`/`--argfile`, `git diff --no-index`, and checksum manifest/list-file modes — plus ensure unquoted globs or path-bearing options cannot escape allowed roots.
  - Explicitly scope out nested in-workspace symlinks traversed by recursive tools, TOCTOU races after launch validation, and internal opens by parent-granted arbitrary binaries into a separate follow-up OS-level runtime filesystem sandbox track (macOS Seatbelt / Linux Landlock / Windows Job/AppContainer in `wsholder`).
  - **Rejected:** `(2816)=b` (deny-list only daemon cache/secrets while leaving arbitrary external host paths readable — rejected because `readonly_policy.go` already confines `cwd` to `{workspace + grants}` and an allowlist consistently closes `~/.ssh` and cross-project caches).
  - **Rejected:** `(2816)=c` (bundling multi-OS `wsholder` runtime sandboxing into this ticket — deferred to a separate follow-up track so launch-time T0 confinement lands immediately without holder protocol or OS-sandbox coupling).
- **(2817) Sibling linkage stays `related:`:** `261213-bug-fs-cache-root-deny-by-default-allowlist` is a reuse prerequisite but already landed on develop (merge 0736b93a80; `.done/` on develop), so a `blocked-by:` edge would gate nothing at dispatch; the lead's `related:` linkage stands. Dispatch must branch from a develop that contains 0736b93a80.
- **(2818) Checker injection, guard stays in `internal/mcp`:** `internal/mcp` builds the per-call path checker (workspace root + current `ReadRoots` + the caller-key-bound `newFSCacheGuard(key).checkPath` for paths under guarded cache/state roots + `/dev/null`) and passes it to `internal/execjob` as a function/interface field on the launch request (e.g. alongside `Reach`/`CurrentReach`). Rejected: extracting the guard into a shared pure package now — the guard is an unexported `*Server`-bound type that needs caller identity (`mailboxReplyID`, lineage walk) for attachment/screenshot allowances, so extraction would drag session lineage into a neutral package and duplicate the identity model; injection keeps one implementation with no `execjob -> mcp` import.
- **(2819) Launch-path scope:** In scope are every read-only launch built through `ReadOnlyArgvLaunchReach`/`ReadOnlyShellLaunchReach` — `ws/exec.run`, `ws/exec.shell`, and local (no-`profile`) `ws/exec.locked`, which routes through the same two functions (`server_exec_hosted.go#L224-L268`). Out of scope: remote read-only launches, already refused wholesale — `profile` on `exec.shell`/`exec.run` requires write authority (`permission_gate.go` `permissionRefusal`), and `CheckRemoteReadOnly` (`hosted_lock_readonly.go#L5-L18`) unconditionally refuses read-only remote `exec.locked` and probe launches (`server_exec_locked.go#L277-L281`, `server_exec_probe.go#L148`).
- **(2820) Granted extra programs are path-checked word by word:** every non-option word and every `=`-attached option value of a parent-granted extra program is treated as a path operand (resolved against the validated cwd) and refused when it escapes the allowed roots. Rejected: refusing granted programs outright whenever any argument looks path-like — it breaks legitimate granted usage that `(2816)=a` preserves; exempting granted programs — it reopens the bypass this ticket closes.
- **Compatibility Tier — T0 transparent:** Daemon-internal launch-policy validation only (`internal/execjob/` and `internal/mcp/`); zero MCP wire schema, `/mcp` hello, holder protocol, or on-disk store format changes. Old binaries continue working unchanged; new binaries enforce tighter read-only launch confinement.

## Constraints

- **Package boundary:** `internal/mcp` computes the session/lineage/cache allowlist policy once and injects it into `internal/execjob` as a path checker per `(2818)` (rebuilt from current grants for the spawn-lock re-check, like `CurrentReach`); do not introduce an `execjob -> mcp` reverse import.
- **Both entrypoints + spawn-time re-check:** Apply identical operand and flag confinement across both `ReadOnlyShellLaunchReach` (`ws/exec.shell`) and `ReadOnlyArgvLaunchReach` (`ws/exec.run`), and re-verify under the spawn approval lock (`hosted_launch.go`) so revoked `agent.grant` roots cannot race past validation.
- **Share narrow CacheRoot semantics:** Align allowed `CacheRoot` artifact paths with the fail-closed allowlist introduced by `261213-bug-fs-cache-root-deny-by-default-allowlist` (`agents-plugin-tool/internal/mcp/fs_cache_guard.go`, landed on develop via merge 0736b93a80: `newFSCacheGuard(key)` `#L93`, `fsGuardResolve` `#L188`, `fsCacheGuard.classify` `#L220`, `fsCacheGuard.checkPath` `#L353`), including symlink canonicalization and macOS firmlink / Windows path normalization, without leaking existence via error messages).
- **Preserve non-existent sample operand compatibility:** Existing unit tests passing non-existent sample paths or literal pattern arguments (e.g., `readonly_policy_test.go`, `permission_exec_test.go`) must remain valid by canonicalizing the nearest existing ancestor rather than requiring the target file to exist on disk.
- **Honest security boundary:** Document clearly in code comments and error messages that launch-time confinement covers explicit/indirect arguments and link-following flags, while nested symlink traversal / TOCTOU / arbitrary granted binaries require the separate OS runtime sandbox track.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261123-bug-ws-exec-cutover-worker-authority (2026-11-23, Decisions): "Enforcement (5017, owner-confirmed): a daemon-side command policy for `read-only` workers ... Rejected: re-applying each harness's native sandbox ..., and OS-level confinement now (per-OS work needing Windows verification)" — bearing: supports
- 261123-bug-ws-exec-cutover-worker-authority (2026-11-25, Resolution): "OS-level confinement remains open." — bearing: supports
- 261213-bug-fs-cache-root-deny-by-default-allowlist (2026-12-13, done; merged to develop via 0736b93a80): ws/fs.* CacheRoot deny-by-default allowlist guard; cache-root artifacts stay readable only under named workflow subtrees — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/execjob/readonly_policy.go, hosted_launch.go, reach.go; agents-plugin-tool/internal/mcp/server_exec_hosted.go |
| scope.surface | cross-module | execjob consumes policy constructed in internal/mcp; execjob does not import internal/mcp (only comments mention it, execjob_test.go#L160, resolve_path_windows.go#L74) |
| scope.new_public_symbol | yes | new exported policy/evaluator type or Reach field expected (Reach today has only Roots and Programs, reach.go) |
| scope.new_type_contract | yes | Reach (reach.go) or a new interface must carry CacheRoot allowlist and path evaluator |
| scope.test_surface | existing | readonly_policy_test.go, reach_test.go, hosted_reach_test.go, internal/mcp/permission_exec_test.go; new cases added |
| complexity.reuse_points | confirmed | execjob.Reach, ResolveWorkingDirRoots, withinLaunchRoots, canonicalWorkingPath (reach_paths.go#L12-L47); internal/mcp fs_cache_guard.go newFSCacheGuard/checkPath (on develop since 0736b93a80) |
| complexity.side_effect_risk | moderate | tighter refusal could break legitimate read-only worker launches and granted extra commands |
| risk.correctness | high | per-command operand and flag extraction is fail-closed across about 33 programs with path canonicalization |
| risk.fit | moderate | CacheRoot semantics reuse the sibling guard (develop, 0736b93a80) through an injected checker; guard is caller-key-bound (newFSCacheGuard(key)) |
| risk.test | moderate | needs symlink, firmlink and cross-OS fixtures; existing fixtures use relative nonexistent names |
| risk.security_or_contract | high | security boundary; OS-sandbox, TOCTOU and nested-symlink cases explicitly out of scope |

## Phases

### Phase 1: Launch-time operand & indirect-flag confinement for read-only exec.shell and exec.run

Implement unified launch-time path-operand and dangerous-flag validation for `read-only` `ws/exec.shell` and `ws/exec.run` launches (and local read-only `ws/exec.locked`, which shares both entrypoints per `(2819)`).

#### Goals
1. **Shared path-allowance policy injection:** Expose a narrow policy/evaluator interface consumed by `internal/execjob` and constructed by `internal/mcp` from `{workspace root, active agent.grant ReadRoots, narrow CacheRoot artifact allowlist, /dev/null}`, handling relative paths against validated `cwd`, `..` traversal, symlinks (bounded resolution), macOS firmlinks, and Windows path normalization without requiring target existence (nearest existing ancestor canonicalization).
   - Admission per `(2818)`: a canonical operand is admitted when it lies inside the workspace root or a current ReadRoot, when `newFSCacheGuard(key).checkPath` positively places it in a sanctioned artifact subtree, or when it is `/dev/null`. A path the guard classifies as outside the cache/state roots (`fsGuardOutside`) is not thereby admitted — it must still fall inside the workspace or a ReadRoot. Precedence is safe because `canonicalGrantPath` (`internal/wsagent/capability_grant.go#L209-L238`) already refuses ReadRoots that overlap cache/state roots or credential paths. Resolve the caller key the same way `ws/fs.*` does (`server_fs.go#L107`).
2. **Command-aware operand extraction & flag denial:** Audit every read-only allowlisted command in `internal/execjob/readonly_policy.go` (shell and argv paths):
   - Identify positional path operands and path-taking option values (`--file=`, `-f`, `-I`, etc.) vs non-path pattern/expression operands (`grep <pattern> <file...>`, `jq <filter> <file...>`, `rg <pattern> <path...>`, etc.) fail-closed when ambiguous. (Verified on origin/develop: `awk` is not in `readOnlyPrograms` (`readonly_policy.go#L35-L41`); `sed` is already limited to `-n '<N,Mp>'` line-address print scripts with no option after the script (`readonly_policy.go#L160-L168`); `uniq` already admits no operand (`readonly_policy.go#L151-L159`); unquoted globs, `$`, leading `~`, redirects and `git -C` are already refused (`readonly_policy.go#L604-L609`, `#L453`, `readonly_policy_test.go#L101-L119`). Currently unguarded: `find -L/-H`, `grep -R/-f`, `rg -f/--file/--ignore-file` (only `--pre`, `-z`, `--pre-glob`, `--search-zip`, `--hostname-bin` refused, `#L190-L196`), `file -f/--files-from`, `jq` file flags, and `git diff --no-index` (`gitRefusedOptions` at `#L91` lacks `no-index`).)
   - Reject indirect-file, external-diff, magic-file and symlink-following flags. The audit bound is every entry of `readOnlyPrograms` plus every flag in its man page that names a file to read; the named set below is the minimum, not the checklist:
     - `find -L`/`-H`/`-follow`/`-files0-from`; `ls`/`du`/`stat` `-L`; `tree -l`; `rg -L`/`--follow`.
     - `grep -R`/`-f`/`--file=`/`--exclude-from`; `rg -f`/`--file`/`--ignore-file`/`--pre`.
     - `file -f`/`--files-from`/`-m`/`--magic-file`; `diff --from-file`/`--to-file`/`-X`/`--exclude-from`; GNU `--files0-from=` on `wc`/`du`/`sort`; checksum manifest/list-file modes.
     - `jq -f`/`--from-file`/`--rawfile`/`--slurpfile`/`--argfile`/`-L`/`--library-path`.
     - GNU long-option abbreviations (e.g. `--fi` for `--file`) match through the existing `longMatches` prefix rule.
   - **jq module loading:** the jq filter is not a pure expression — `import`/`include` with a `search:` path, and `modulemeta`, read arbitrary `*.json`/`*.jq` files (confirmed on jq 1.7.1: `jq -nc 'import "<name>" as $x {search: "<abs dir>"}; $x'` reads outside cwd under the current policy). Refuse any read-only jq filter containing the `import`, `include` or `modulemeta` keywords (fail-closed lexical match), in addition to `-L`/`--library-path`.
   - **git operands:** refusing `--no-index` is not sufficient — `git diff` switches to no-index mode on its own when an operand lies outside the work tree or cwd is not inside a repository (confirmed: `git diff --stat /etc/hosts /dev/null` from the workspace root diffs `/etc/hosts`). Path-check every git positional operand (before and after `--`) lexically and canonically against cwd, except `git grep` patterns — `-e <pattern>` values and, when no `-e`/`-f` is given, the first non-option word — which are regexes, not paths; rev spellings (`HEAD~1`, `origin/develop`, `HEAD:path`) resolve to in-workspace names and pass, while absolute or `..`-escaping operands outside the allowed roots are refused. Also refuse or path-check git's file-reading options: `--no-index` (`diff`, `grep`), `git blame --contents`, `--ignore-revs-file`, `git grep -f`, `git ls-files -X`/`--exclude-from`.
   - Unquoted shell globs are already refused (above); the residual case is quoted patterns passed to a program that expands them against the filesystem (`find <root> -name '<p>'`, `rg --glob '<p>'`, `tree -P`, `git ls-files '<pathspec>'`). Such pattern values are not paths, but the root/search-path operands of the same command are path-checked; a pattern value that itself contains an absolute or `..`-escaping directory part (e.g. `rg --glob '/etc/*'`, `find . -path '../*'`) is refused fail-closed.
   - **Granted extra programs `(2820)`:** the daemon cannot know an arbitrary granted binary's operand grammar, so every non-option word and every `=`-attached option value of a parent-granted extra program is path-checked (relative words resolve against the validated cwd, so `cwd`-local invocations and non-path words keep working as non-existent in-workspace names); absolute or escaping words outside the allowed roots are refused. A short-option word with an attached value containing a path separator (`-I/etc`, `-f/abs/file`) has the part after the option letter path-checked too.
   - Pure-string programs (`echo`, `basename`, `dirname`, `pwd`, `which`) need no operand path check.
3. **Spawn-lock re-validation:** Ensure `hosted_launch.go` re-runs the same path-confinement check under the spawn approval lock against current grants so a revoked grant cannot slip through between pre-check and spawn. `acquireSpawnAuthority` (`hosted_launch.go#L122-L140`) re-checks only cwd and `requestedPrograms`, and a read-only shell launch keeps only the re-serialized line in `Argv`, so store the resolved canonical operands with their admission source (workspace, ReadRoot, cache artifact, `/dev/null`) in a new unexported `HostedLaunch` field beside `requestedPrograms`; re-check ReadRoot-admitted operands against `CurrentReach().Roots` (the cache-guard verdict is grant-independent and need not re-run).
4. **Clear, non-oracle denial diagnostics:** Return one uniform refusal string per denied operand that does not act as an existence oracle for blocked paths outside allowed roots (especially under `CacheRoot`).

#### Verification
- Unit tests in `internal/execjob` and `internal/mcp` covering `ws/exec.shell`, `ws/exec.run`, and local read-only `ws/exec.locked`:
  - Blocking `dashboard/localhost-secret`, `endpoint.json`, other projects' `~/.cache/ws@*`, `~/.ssh/...`, `../../` escapes, and symlinks pointing outside allowed roots.
  - Blocking indirect-file and link-following flags: at least one operand-confinement or flag-refusal case per `readOnlyPrograms` entry that takes a path, including `find -L`, `grep -R`, `grep -f`, `rg -f`, `file -f`, `jq --rawfile`, `jq -L`, and `git diff --no-index`.
  - jq module loading: a filter with `import "<n>" as $x {search: "<outside dir>"}`, `include`, or `modulemeta` is refused.
  - git implicit no-index: `git diff /etc/hosts /dev/null` (and a cache-root target) is refused; `git blame --contents <outside file>` is refused; `git diff HEAD~1 -- <in-workspace path>` still runs.
  - Granted extra program: an absolute outside-root argument is refused while a `cwd`-local invocation still runs.
  - `git grep '/api/v1'` and `git grep -e '../foo'` still run (pattern position exempt); quoted escaping patterns such as `rg --glob '/etc/*'` are refused.
  - Path normalization fixtures: a macOS `/var` ↔ `/private/var` (firmlink/symlink alias) spelling of an allowed root is admitted and of a blocked cache path is refused; on Windows (`GOOS=windows` test build), drive-letter case, `\\?\` prefixes and `/` vs `\` separators of a blocked path are refused.
  - Non-oracle: denying an existing and a non-existent blocked path (e.g. under `dashboard/`) yields identical refusal text.
  - Allowing workspace-relative/absolute files, active `agent.grant` ReadRoots, allowed `CacheRoot` artifacts (review findings / generated paths), `/dev/null`, and non-existent workspace-relative paths.
  - Revoked-grant race check at spawn lock.
  - Existing `readonly_policy_test.go` and `permission_exec_test.go` suites pass without weakening.
- Run `go vet ./...` (including cross-OS `GOOS=windows` / `GOOS=linux` vet checks where applicable) and `go test -race -count=1 -timeout 40m ./internal/execjob/... ./internal/mcp/...` (the full `internal/mcp` race run takes about 20 minutes).

### Result (3825f10076) - 2026-12-13

Landed on `impl/develop/caddy-sulk-stark`, `a0a4cad02a..3825f10076` (4 commits):
- `90755e3e82` spine: `execjob.Reach.Cache func(string) CacheVerdict` (`CacheOutside` / `CacheArtifact` / `CacheProtected`); `readOnlyOperands` + `confineOperands` wired into both `ReadOnlyShellLaunchReach` and `ReadOnlyArgvLaunchReach`; unexported `HostedLaunch.admittedPaths`.
- `b4c4de3618` `internal/execjob/readonly_operands.go`: table-driven getopt-style operand extraction for every `readOnlyPrograms` entry, with dedicated find/git/sed parsers. Refuses indirect-file, link-following and no-index flags, including GNU long-option abbreviations, and jq `import`/`include`/`modulemeta`. Path-checks git positional operands to close implicit no-index, with the `git grep` pattern exempt. Refuses escaping pattern values (`rg --glob '/etc/*'`, `find . -path '../*'`). Applies the word-by-word rule for granted programs `(2820)`.
- `4132eb9062` `internal/execjob/readonly_confine.go`: judges each operand in three spellings: lexical, physical (no Clean before resolving, a bounded 40-hop symlink walk, nearest existing ancestor for missing paths) and logical. A `CacheProtected` spelling is refused first; otherwise physical and logical must each lie in the workspace root, a ReadRoot or a cache artifact. Also: literal `/dev/null`; macOS `/System/Volumes/Data` firmlink stripping; refusal of rooted, prefixed and drive-relative Windows spellings; one uniform refusal string that reveals nothing about the path; the honest-boundary note in the file header. `hosted_launch.go` `acquireSpawnAuthority` re-checks ReadRoot-admitted operands against `CurrentReach().Roots` under the spawn lock.
- `3825f10076` `internal/mcp`: `fsCacheGuard.execVerdict` maps Outside to `CacheOutside`, Allow and File to `CacheArtifact`, and Deny, DenyImport and default to `CacheProtected`. It is injected as `reach.Cache` for local read-only `exec.run` / `exec.shell` / `exec.locked` through a lazy `sync.OnceValue(newFSCacheGuard(key))`, with the key resolved exactly as `ws/fs.*` does. `CurrentReach` keeps `Cache` nil, and remote and probe launches are unchanged `(2819)`. End-to-end tests are in `server_exec_readonly_confine_test.go`.

Verification:
- `go test -race -count=1 -timeout 40m ./internal/execjob/...`: ok (105.6s).
- `go test -race -count=1 -timeout 60m ./internal/mcp/...`: no data races, panics or timeouts; `internal/mcp/toolgen` ok. The `internal/mcp` failures are all unrelated to this change:
  - `TestListedToolSchemasFitByteCap` and `TestDevOnlyDiscovery`: the `exec.locked` schema is 1472 B against the 1450 B cap. The base already had this (`eee7388eaa`, an ancestor of `a0a4cad02a`), develop fixes it in `13bb44b565`, and this branch touches no schema source.
  - `TestProvisionWorktreeAdoptsLegacyIntoBuiltinsOnly`: a transient `git symbolic-ref` exit 66 in test setup at host load average ~30. The test is untouched and passes `-race -count=3` on its own.
  - The full non-race run fails only the two schema-cap tests.
- `go build ./...`, `go vet ./...` (native, `GOOS=windows`, `GOOS=linux`), and `GOOS=windows` / `GOOS=linux` `go test -c` for `internal/execjob` and `internal/mcp`: pass. `gofmt` is clean on every changed file.
- Focused runs pass: `go test ./internal/execjob -run 'ReadOnly|Operand|Confine|Reach|Alias'` and `go test ./internal/mcp -run 'ReadOnly|ExecReadOnlyConfine|ExecVerdictMapping|FSCacheGuard|DoImmutableReadOnlyExec|Werk'`. The existing `readonly_policy_test.go` and `permission_exec_test.go` are unchanged and pass. Mutation check: disabling the spawn-lock re-check fails `TestHostedLaunchRechecksOperandReachAfterRevoke`.
- The Windows-only `readonly_confine_windows_test.go` was compiled but not run (no Windows host).
- Review (lite): code-review-lite found 4 Minor issues and code-review-performance:medium found 3 Minor; no Critical or Important findings, and no repairs were needed.

Decisions:
- Flags whose meaning differs between BSD and GNU fail closed (`stat -f/-t`, the value letters of `ls` short options, `find -depth`). The GNU behaviour comes from the GNU documentation, since only BSD tools are installed on the dev host.
- BSD getopt stops at the first operand, so a separate option value after it is path-checked as well. rg, jq and git are exempt because they permute arguments.
- Refused long options match by abbreviation only after the program's exact table matches fail. This keeps `--files-with-matches` working, and `--exclude` stays distinct from `--exclude-from`.
- The deny-first check also asks the cache about the raw macOS spelling. A rooted Windows spelling of a workspace file is refused too (fail closed).
- `fsGuardFile` maps to `CacheArtifact` so exact-file, caller-bound grants such as the caller's own attachments stay readable.
- No manual or shipped document describes the read-only exec policy, so the boundary is documented in code comments and the refusal text, as the Constraints require.
- Minor review notes left as they are:
  - Treating the first grep/rg positional as the pattern relies on complete long-path tables, and no test pins that.
  - `Reach.Cache` is unset for remote and probe launches; those are refused wholesale, but no test pins it.
  - The spawn-lock refusal text differs from `operandRefusal`; it names no path.
  - Performance: an unresolved operand costs O(depth²) lstat calls; dedup of admitted spellings is O(N²); the guard is rebuilt for each launch that names a path, as `fs.*` does.
- Integration: `git merge-tree HEAD origin/develop` conflicts only in the import block of `internal/mcp/fs_cache_guard.go`, because develop's `8f0b979c60` removed the `wsclaudeimport` import. Resolve by keeping `execjob` and dropping `wsclaudeimport`.


## Resolution (2026-12-13)

Read-only exec.shell / exec.run / local exec.locked now confine every path operand and indirect-file/link-following flag to the worktree, granted read roots, ws workflow artifacts and /dev/null (deny-first on protected cache/state), with uniform non-oracle refusals and a spawn-lock re-check; landed a0a4cad02a..3825f10076.
