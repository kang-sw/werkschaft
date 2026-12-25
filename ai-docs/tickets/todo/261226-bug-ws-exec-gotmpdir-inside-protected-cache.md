---
title: "ws exec의 작업별 GOTMPDIR이 보호된 데몬 캐시 안에 생겨 테스트가 실패하는 문제"
---

# ws exec per-job GOTMPDIR lands inside the protected daemon cache

## Background

Sweep S4 (range `9f70507466..ec0942a779`, review ledger commit `153fb9c563`)
ran the declared full-suite (`ai-docs/manuals/testing.md`) through ws exec.
The `internal/mcp` lite shards (5a/5b/5c) failed on the first run with
"protected location" errors in fs, attachment and Werk tests. Rerunning the
same shards at the same SHA with `GOTMPDIR` unset passed
(`TestFSBraceBasenameGlobs`: failed 2/2 with the injected `GOTMPDIR`, passed
2/2 with it under scratch).

Cause reported by the sweep's review-handler: ws exec injects a per-job
`GOTMPDIR` under `<cache>/dashboard/exec-exits/gotmp`
(`agents-plugin-tool/internal/execjob/dev_go_wsdev.go:144`, introduced before
the range in `431eb8fa5b`). That directory sits inside the daemon state
directory that the fs cache guard protects, and guarded fs operations in
those tests are refused when the go toolchain's temp/work paths fall under
it. The exact path by which the tests touch the `GOTMPDIR` subtree is not
yet grounded (Phase 1 grounds it).

Impact: every worker or sweep that runs Go tests through `ws/exec.locked` or
`ws/exec.shell` can hit spurious failures and must know to unset
`GOTMPDIR`, which is a hidden trap (recorded as dogfood #564 and as an
important review follow-up on `153fb9c563`).

## Decisions

- **(8145) Relocate per-job `GOTMPDIR` outside the guarded daemon state directory (`(7617)=ok`):** Confirmed by Owner. Place the per-job `GOTMPDIR` in a per-job directory under the OS temp or the job's scratch root, preserving removal on job exit. *Rejected:* exempting the `gotmp` subtree from the fs cache guard (the guard is a protection boundary for daemon state; widening it to keep a convenience path would weaken it).
- **(8146) Add a dedicated ws-exec `go test` guarded-fs regression test (`(7618)=ok`):** Confirmed by Owner. Add a regression test that runs a guarded fs write from a `go test` binary launched with the ws exec environment. *Rejected:* relying on the full-suite to catch it (the full-suite only caught this by chance through a specific shard path).

## Constraints

- Keep job-exit cleanup of the temporary directory; do not leak per-job
  build temp across runs.
- Cover Windows and remote (`wsl-build`) exec paths if they inject the same
  variable; confirm with grounding before implementation.

## Phases

### Phase 1: Relocate the per-job GOTMPDIR and add a regression test

Ground why `431eb8fa5b` placed `GOTMPDIR` under the daemon cache (rationale
query and commit AI Context), then apply the settled (8145) location with
unchanged cleanup semantics, and add the (8146) regression test. Verify the
`internal/mcp` fs/attachment/Werk tests pass when run through ws exec without
unsetting `GOTMPDIR`.
