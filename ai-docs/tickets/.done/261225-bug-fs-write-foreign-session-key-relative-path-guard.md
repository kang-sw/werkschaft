---
title: 이종 session_key로 상대경로 fs.write·fs.edit 호출 시 리드 cwd 오기록을 막는 사전 거부 가드 확장 (#364)
related:
  261221-feat-spawn-cwd-mismatch-warnings-and-diagnostics: extends the Row 67 split-base absolute-path guard
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 69f9097c5ca765f8
sage-review-completeness-reviewed: 69f9097c5ca765f8
completed: 2026-12-25
---

# Extend pre-handler split-base refusal guard to block relative fs.write and fs.edit under a foreign session_key whose root differs from the connection write base (#364)

## Background

Dogfood incident `#364`: calling `ws.fs_write` (or `fs.edit`, direct or inside `ws/do`) with a relative path and a foreign pooled-worktree `session_key` (whose own `entry.root == entry.cwd`) silently wrote into the lead connection's root worktree (`s.fileWrites.Cwd`) instead of the pooled worktree named by the key.

Root cause (search anchors; line numbers are claim evidence at drafting time):

- `callFS` (`server_fs.go:70-91`) resolves reads under `entry.root` via `resolveToolRootEntry` (`server_sessions.go:310-320`), so a foreign key on a read lands in the keyed worktree.
- `callFSWrite` (`server_fs_write.go:59`, `:99-108`) instead builds `wsfs.Files` from the connection's `s.fileWrites.Root` / `s.fileWrites.Cwd`. Only Rig Studio overrides `Root`/`Cwd` to `entry.root` (`:64-78`, `:93-108`, `:187-189`).
- `splitBaseRoots` (`split_base.go:282-314`) compares only `entry.root` against `entry.cwd` for a non-matching known caller (pinned by `split_base_test.go:164-166,195-210`). It never compares `entry.root` against the connection's effective write base (`s.fileWrites.Cwd`, falling back to `s.fileWrites.Root`, matching `wsfs.Files.ResolvePath` at `wsfs/files.go:87-99`). A foreign key with `entry.root == entry.cwd` therefore passes the guard and the relative write resolves against the lead connection.
- Shipped tool documentation already specifies: "Use an absolute path when cwd differs from the session root; otherwise relative paths use cwd" (`toolsot/02_execution.d.ts:506,547`, `tools_generated.go:295,298`).

## Decisions

Decision band `7710-7719`, Last ID: 7717. No Open Decision Queue: every item is an auto-confirmed technical bug-fix decision inside the already-agreed Row 67 split-base contract (`pref.drain-first-and-dogfood-batch-triage` autonomous bug-fix scope).

- `(7710)` [auto-confirmed technical] Narrow pre-handler refusal for foreign-key relative `fs.write` / `fs.edit` (Shape A over rebasing).
  - Extend the pre-dispatch split-base guard (`split_base.go`, and the `ws/do` static preflight at `do_tool.go:409-456,527-541`) for `fs.write` and `fs.edit` when the path is non-empty and relative AND a known foreign `session_key` resolves to a canonical `entry.root` that differs from the connection's effective write base (`s.fileWrites.Cwd`, falling back to `s.fileWrites.Root`). The former second clause ("or when `s.fileWrites.Root` differs from `entry.root`") is dropped per `(7716)`.
  - Refuse pre-handler: before sublead rewrite, registration, approval, and `callFSWrite`. This preserves the zero-side-effect ordering at `server_dispatch.go:342-365` and `do_tool.go:432-443,475-495`, and verbatim refusal propagation in `ws/do`.
  - The diagnostic names both the resolved session root (`entry.root`) and the connection's effective write cwd/base, and gives deterministic one-turn recovery: `"Retry with an explicit absolute path."`
- `(7711)` [auto-confirmed technical] Narrow scope and explicit exemptions.
  - Absolute paths stay completely unchanged and accepted (preserves `split_base_compat_test.go:16-25,93-191`).
  - Same-key `cwd == root` and foreign-key same-root relative writes stay transparent: `canonical(entry.root) == canonical(effectiveWriteBase)` is the sole pass condition for the new clause (`(7716)`).
  - Rig Studio writes are exempt from the new foreign-root clause only (see `(7714)`). Today no Rig Studio write exemption exists: `splitBaseRigStudioExcluded` (`split_base.go:316-331`) is consulted only for `fs.read`/`list`/`grep`/`glob` (`split_base.go:342-348`), so a Rig Studio session with `entry.root != entry.cwd` already has relative `fs.write`/`fs.edit` refused by the Row 67 guard; that existing refusal stays unchanged. `callFSWrite` already confines Rig Studio `Files.Root`/`Files.Cwd` to `entry.root` (`server_fs_write.go:64-78,93-108,187-189`; `fsResolveRigStudioPath` at `server_fs.go:238-267`), so the foreign-root mismatch cannot misdirect a Rig Studio write.
  - Preserve the `schemaOnly` discovery bypass (`server_dispatch.go:359-363`, plus the `schemaOnly` sites near `:433-440`; `split_base_test.go:324-347`).
  - The pinned precedence test (`split_base_test.go:164-166,195-210`) asserts only `fs.read` (`relRead`), and its `matching` server has no `FileWrites` binding (`split_base_test.go:197-201`). Keep those `fs.read` assertions unchanged and add `fs.write`/`fs.edit` foreign-root-mismatch cases on a `FileWrites`-bound fixture (pattern: `bound` at `split_base_test.go:184-187`). Non-write read tools (`fs.read`/`list`/`grep`/`glob`) stay unchanged, since `callFS` already resolves reads under `entry.root`.
- `(7712)` [auto-confirmed technical] Bundled schema/doc alignment. Check `toolsot/02_execution.d.ts:506-547` (`fs.write`, `fs.edit`) and `tools_generated.go:295,298`. The wording already says "Use an absolute path when cwd differs from the session root"; keep it, or minimally clarify the foreign worktree key phrasing, and regenerate `tools_generated.go` if the source is touched.
- `(7713)` [auto-confirmed technical] Compatibility tier **T0 transparent (narrow LLM-facing MCP input refusal)**, following the `ai-docs/manuals/release-compatibility.md` Row 67 pattern and its 8 mandatory guardrails:
  1. LLM-only MCP input-shape boundary.
  2. Zero side effects pre-handler and before `ws/do` line 1.
  3. Same-minor patch-safe without schema growth.
  4. Bidirectional: retrying with an explicit absolute path works identically on old and new daemons.
  5. Bundled docs/schema kept in sync.
  6. Deterministic callers audited: only the ambiguous foreign-key + relative-write shape is refused.
  7. Concrete `entry.root` + connection cwd guidance pinned by unit and `ws/do` static/dynamic tests.
  8. The common same-root/same-key default and absolute paths are untouched.

  Add a new Scenario Sheet row in `ai-docs/manuals/release-compatibility.md` at the next free row number at implementation time (re-check then; expect `>= Row 85`, do not hardcode). Rows 83-84 land from other branches, so expect and resolve a merge collision in the Scenario Sheet at integration.
- `(7714)` [auto-confirmed technical] Rig Studio exemption covers the new foreign-root clause only, over also lifting the existing Row 67 `root != cwd` refusal for Rig Studio writes - lifting it would change shipped Row 67 behavior outside this bug's scope, and verification requires Rig Studio writes to stay unaffected. Reuse `splitBaseRigStudioExcluded` (which also covers a hosted Rig Studio connection, `split_base.go:327-330`, matching `sessionEntryForArgs` at `server_exec_cutover.go:105-119`).
- `(7715)` [auto-confirmed technical] Compare bases with the `splitBaseIsSplit` pattern (`split_base.go:248-257`: lexical `filepath.Clean` + `pathsEqual` short-circuit, then `splitBaseCanon` EvalSymlinks fallback) over lexical-only comparison - lexical-only would falsely refuse symlink-spelled same roots (e.g. macOS `/var` vs `/private/var`); filesystem access happens only for candidate relative `fs.write`/`fs.edit` calls whose lexical bases differ.
- `(7716)` [auto-confirmed technical, design review autonomous] Refuse only on `canonical(entry.root) != canonical(effectiveWriteBase)`, over also refusing when `s.fileWrites.Root != entry.root` - when the effective base (`Cwd`) already equals `entry.root`, a relative write lands in the keyed worktree (`wsfs/files.go:87-99`), so the extra clause would only over-refuse; any genuine `Cwd` mismatch is already caught by the first clause. Pin the `Cwd == entry.root`, `Root != entry.root` case with a pass test.
- `(7717)` [auto-confirmed technical, design review autonomous] Fail-open and refusal-text rules for the new clause:
  - Fail open when there is no effective write base (`s.fileWrites == nil`, or both `Root` and `Cwd` empty) and when an explicit key does not resolve (unchanged `splitBaseRoots` behavior, `split_base.go:292-294`).
  - The connection's own (matching) key is excluded from the new clause; it keeps the existing `splitBaseRoots` connection-cwd path (`split_base.go:287-289`), so the new code must not bypass or duplicate that check.
  - Run the existing Row 67 `root != cwd` check first and unchanged; the new clause applies only when that check passes.
  - The refusal text names the new mismatch distinctly (not "the session root and cwd differ"): it names the `session_key` root (`entry.root`) and the connection's effective write base, and ends with `Retry with an explicit absolute path.` Exact wording is an implementation choice pinned by tests.
  - Pin with a test that a nonexistent-but-lexically-equal base does not refuse (lexical short-circuit precedes `splitBaseCanon`'s `Clean` fallback).

### Rejected alternatives

- Silently rebasing relative `fs.write`/`fs.edit` onto `entry.root` (Shape B): changes the target semantics of an accepted relative call, creates silent behavioral divergence against older daemons, and risks duplicating or bypassing `admitFileWrite` / `leasedWriteRoot` boundaries (`server_fs_write.go:247-340`, `server_fs_write_lease.go:16-28`).
- Broadening the refusal to read tools (`fs.read`/`grep`/`list`/`glob`): reads already resolve under `entry.root` (`server_fs.go:70-91`), so refusing them would regress valid foreign-key reads.

## Constraints

- Read and follow the matching `AGENTS.md` `### Implementation Conventions` manuals: `ai-docs/manuals/shipped-surface-boundary.md` (refusal text and schema strings ship downstream), `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`.
- Unified wait criteria (`testing.md`): new or modified tests use `wstestutil.Wait*`; no new sleeps or raw timers. `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass with no new baseline rows.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Minimal extra file I/O on the hot path (`performance.md`): the check uses already-resolved entry/binding values; per `(7715)`, lexically equal bases short-circuit with no I/O, and `splitBaseCanon` (`filepath.EvalSymlinks`) runs only for candidate relative `fs.write`/`fs.edit` calls whose lexical bases differ. Non-candidate shapes (absolute paths, read tools, non-fs tools) add no work.
- `ws/do` with a dynamic (non-literal) `session_key`: static preflight cannot see the key (a `doUnknown` sentinel marshals through `doRequest` as a non-string, so dispatch falls back to the hosted key at `server_dispatch.go:319,325-327`), so only the runtime guard on the actual inner call can refuse that shape. A literal foreign `session_key` is visible to static preflight (`doArguments` injects the outer key only when blank, `do_tool.go:113-120`).

## Prior Decisions

- 261221-feat-spawn-cwd-mismatch-warnings-and-diagnostics (2026-12-21, Decisions): "Preserve existing path-resolution defaults and security boundaries; fix visibility, diagnostics, and docs (Owner (5579)=a, (5582)=a). - Keep session key root binding immutable at A for cwd" — bearing: supports
- 261221-feat-spawn-cwd-mismatch-warnings-and-diagnostics (2026-12-21, Decisions): "Phase 2 guarded vs. excluded surface ((6489)=ok). - Guarded when split == true: - fs.read, fs.list, fs.grep: refuse when path is relative" — bearing: constrains
- 849ea14d33 (2026-12-22, commit): "Resolution authority: root always from the real caller entry; FileWriteSession Cwd then /mcp hello Cwd (new ServerOptions.ConnectionCwd plumbed from ProxyHello.Cwd in cmd/ws-mcp proxy mcpOptions) appl" — bearing: constrains
- d8d6bd3628 (2026-12-22, commit): "Documented pre-handler split-session refusals for relative fs.read/list/grep/write/edit paths, relative or omitted fs.glob path values, and omitted or relative working directories on local exec.run/sh" — bearing: supports
- f65cd3c6b2 (2026-12-22, commit): "Preserved: non-string required fs paths keep handler errors, malformed profile/mode prove no remote exclusion, legit remote and Rig Studio pack exemptions, same-root and unknown-cwd fail-open, and the" — bearing: constrains
- f26fe4cba5 (2026-12-24, commit): "Reuse leasedWriteRoot only on the non-Studio outside-target fallback, preserving lexical and canonical in-boundary fast paths, hard denials, and original outside/split-base diagnostics." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/split_base.go plus split_base_test.go, do_split_base_test.go, split_base_integration_test.go, split_base_compat_test.go, ai-docs/manuals/release-compatibility.md; toolsot/02_execution.d.ts and tools_generated.go only if wording changes |
| scope.surface | public-interface | LLM-facing MCP refusal of fs.write/fs.edit input shape (shipped refusal text, Row 67 T0 narrow input refusal) |
| scope.new_public_symbol | no | refusal extends splitBaseRefusalText (split_base.go:337-361); no new tool, argument, or exported symbol |
| scope.new_type_contract | no | no schema growth per (7713); refusal reuses splitBaseRefusalResponse marker (split_base.go:366-370) |
| scope.test_surface | existing | split_base_test.go, do_split_base_test.go, split_base_integration_test.go, split_base_compat_test.go, split_base_direct_test.go all exist; Rig Studio split fixtures at split_base_integration_test.go:664 and split_base_direct_test.go:132 |
| complexity.reuse_points | confirmed | splitBaseIsSplit and splitBaseCanon (split_base.go:248-264), splitBaseRigStudioExcluded (:316-331), splitBaseRefusalResponse (:366-370), splitGuardView (server_dispatch.go:59), dispatch guard sites server_dispatch.go:359-363,422-426 |
| complexity.side_effect_risk | moderate | new refusal can block relative writes that previously succeeded; misjudged same-root or Rig Studio cases would regress valid writes |
| risk.correctness | moderate | must distinguish foreign-key root vs connection write base (s.fileWrites.Cwd then Root, wsfs/files.go:87-99) across direct, ws/do static, and ws/do runtime paths without touching read tools |
| risk.fit | moderate | extends a pinned guard whose non-matching-caller precedence (split_base.go:282-314, split_base_test.go:195-210) intentionally ignores connection sources |
| risk.test | moderate | matrix spans direct, ws/do literal and dynamic session_key, Rig Studio, same-root, absolute retry, and zero-write proof |
| risk.security_or_contract | moderate | shipped refusal text and Row 67 guardrails; refusal-only narrowing with no widening of write reach |

## Phases

### Phase 1: Foreign-key relative write guard, Rig Studio exemption, compatibility row, and tests

Implement the foreign-key write-base mismatch check in `split_base.go` (and in the `do_tool.go` static preflight only if wiring needs to change), per `(7710)`-`(7712)`. Preserve the Rig Studio write exemption and the `schemaOnly` bypass. Verify deterministic callers are unaffected. Update or add tests in `split_base_test.go`, `do_split_base_test.go`, `split_base_integration_test.go`, `split_base_compat_test.go`, and a Rig Studio write/edit test. Add the T0 Scenario Sheet row in `release-compatibility.md` per `(7713)`.

Deferred: any change to read-tool behavior, rebasing semantics, or schema growth.

Verification:

- `go test -race` on `agents-plugin-tool/internal/mcp` (via `exec.locked`).
- `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass with no new baseline rows.
- Scenarios:
  - Direct and `ws/do` (static literal and dynamic variable) relative `fs.write`/`fs.edit` with a foreign pooled-worktree `session_key` are refused pre-handler, with zero writes to the lead cwd and exact `entry.root` + connection cwd guidance.
  - Retrying with an explicit absolute path succeeds under the unchanged write admission (the target must still be in-boundary, a caller-leased pooled worktree via `leasedWriteRoot` at `server_fs_write.go:140-158`, or granted/approved; this ticket does not widen write reach).
  - Rig Studio relative `fs.write`/`fs.edit` (same-root passes, the existing Row 67 `root != cwd` refusal unchanged per `(7714)`), same-root relative writes, and foreign-key relative `fs.read` remain unaffected.

### Result (e76f1b4a17) - 2026-12-25

- **Landed.** `64c0672695` adds `splitBaseWriteBase` and `splitBaseForeignWriteText` to `agents-plugin-tool/internal/mcp/split_base.go`. The new clause runs only after the existing `root != cwd` check passes. It applies to a relative `fs.write`/`fs.edit` under a found `session_key` that is not `connectionSessionKey()`. The call is refused pre-handler when `splitBaseIsSplit(entry.root, fileWrites.Cwd || fileWrites.Root)` reports a mismatch. The refusal text is `<tool>: refused for a foreign session_key (a relative path resolves against this connection's write base, not the session root)`, followed by `session root:`, `write base:`, and `Retry with an explicit absolute path.` The clause fails open for an unknown key, a nil binding, an empty base, and Rig Studio. Absolute paths, read tools, and `schemaOnly` are unchanged. `do_tool.go` needed no wiring change: static literal preflight and the runtime dynamic-key path both reach `splitBaseRefusalText`. Bundled `fs.write`/`fs.edit` docs were already correct and were not touched (`(7712)`).
- **Tests (`72f32d5801`).**
  - `TestSplitBaseForeignWriteRefusalMatrix`
  - `TestSplitBaseForeignWriteExclusionsAndPrecedence`
  - `TestSplitBaseForeignWriteDispatchNoEffectsAndAbsoluteRetry` (zero writes and zero admission records, then an admitted absolute retry)
  - `TestDoSplitBaseForeignKeyRelativeWriteRefused` (static literal key and dynamic key)
  - `TestSplitBaseCompatAbsoluteWriteUnderForeignKeyUnchanged`
- **Compat (`e76f1b4a17`).** Adds Scenario Sheet Row 86 (T0 transparent narrow refusal extending Row 67). Row 85 is reserved for the parallel #375 branch.
- **Verification.**
  - `go vet ./internal/mcp`: ok
  - focused `go test -race -run 'SplitBase|DoSplitBase|ForeignWrite|ForeignKey|FSWrite|FsWrite|FileWrite|RigStudio|Testwait|WindowsTestStaticGuards'`: ok (162s; includes `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`, no new baseline rows)
  - `scripts/ci-test-shard.sh lite mcp 0 2`: PASS
  - `scripts/ci-test-shard.sh lite mcp 1 2`: PASS
  - The unfiltered `go test -race ./internal/mcp` hit the 10m and 30m timeouts without hanging (the test running at the cutoff was 1s old). The lead accepted shard coverage in its place.
- **Review.** Full review (correctness, fit, test, performance, all at large) over `29068b82e0..e76f1b4a17`. All four lenses came back clean with no escalation; only Minor findings remain, deferred as followups:
  - The own-key exclusion is not falsified by any test.
  - The `schemaOnly` sub-check sends no `path`.
  - `ws/do` coverage and dispatch-level Rig Studio coverage are `fs.write`-only.
  - The hosted Rig Studio fallback in `splitBaseRigStudioExcluded` can over-exempt a non-Rig foreign key. This is unreachable today, because Rig Studio connections bind no `fileWrites`.
  - Test comments cite matrix numbers that appear nowhere else, and production comments cite the "Row 67" row number.
