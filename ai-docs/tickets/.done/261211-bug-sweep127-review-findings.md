---
title: "리뷰 스윕 #127 Important 지적 5건(S127-I1~I5) 수정"
completed: 2026-12-11
---

# Fix Review Sweep #127 Important Findings (S127-I1..I5)

## Background

Review Sweep #127 (`1f28ad9786f6f62ce6ab2c98bd68adfe38269920..88ca1040a3731e3237cb9dd1c5582b3bb8a481fc`, findings `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc/review-paths/d0670225-01-findings.md`) reported 5 bounded Important findings (0 Critical) across `internal/wsagent`, `internal/wsdashboard`, and `internal/mcp`:

- **S127-I1**: `snapshot_downgrade_test.go:198` places `t.Fatalf` inside `c.do(func() { ... })`, tripping `TestDoCallbacksNeverExitTheLoopGoroutine`.
- **S127-I2**: `i18n_test.go:79` `lang="<choice>"` substring check also matches `data-lang="<choice>"`.
- **S127-I3**: `whiteboard_read_referenced.go:107` cleans `./`-prefixed board-cited paths before verifying citation, refusing valid `./docs/...` reads.
- **S127-I4**: `whiteboard_read_referenced.go:169` calls `Query` instead of `QueryWithHolds` and duplicates the 18-field query option list.
- **S127-I5**: `whiteboard_explorer.go` keeps an unbounded `boardExplorer` session-key cache that never shrinks on session close/prune (violating `performance.md` Rule 1).

## Constraints

- Preserve T0 compatibility across all touched MCP and dashboard surfaces.
- Keep all edits bounded to the 5 findings and their regression tests.

## Phases

### Phase 1: Fix S127-I1 through S127-I5 and re-verify

Fix all 5 Important findings on `develop`, add focused regression tests for S127-I3, S127-I4, and S127-I5, run `-race` verification across `./internal/wsagent`, `./internal/wsdashboard`, and `./internal/mcp`, and re-run Review Sweep #127 retry to clear the range.


## Resolution (2026-12-11)

All 5 Important findings (S127-I1..I5) fixed in 6381e13f09 and merged into develop at 6352264793; Sweep #127 retry queued.
