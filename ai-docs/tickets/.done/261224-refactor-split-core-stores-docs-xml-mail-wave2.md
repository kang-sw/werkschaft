---
title: "internal/wsmeta·wsxmlcmd·wsdoc·wsrationale·wsmailbox 대형 Go 파일 5종 30KiB 이하 기계적 분할"
related:
  261127-refactor-split-oversized-multi-responsibility-files: "Wave 2 Batch 2A parallel lane (core stores/docs/xml/rationale/mail Go)"
  261224-refactor-split-wsdoc-wstracker-wschat-wave2-batch1: "disjoint sibling files (wsdoc/tickets.go vs wsdoc/tickets_mutate.go)"
  261224-refactor-split-wsext-wsmeta-holderhub-wsledger-wave2: "disjoint sibling files (wsmeta/store.go vs wsmeta/holder_quarantine.go and wsext/cache.go)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d6f2baec715b5a6c
sage-review-completeness-reviewed: d6f2baec715b5a6c
completed: 2026-12-24
---

# Split Wave 2 Oversized Core Store/Doc/XML/Rationale/Mailbox Go Files (`wsmeta/store.go`, `wsxmlcmd/wsxmlcmd.go`, `wsdoc/tickets.go`, `wsrationale/rationale.go`, `wsmailbox/memstore.go`) `<= 30 KiB`

## Background

Five clean production Go source files across `internal/wsmeta`, `internal/wsxmlcmd`, `internal/wsdoc`, `internal/wsrationale`, and `internal/wsmailbox` exceed the repository's `35 KiB` Wave 2 split threshold (`agents-plugin-tool/internal/mcp/git_merge_size.go` soft ceiling `40 KiB`, target `<= 30 KiB`) on `develop @ d593496c5a29` (all verified LF-only):

- `agents-plugin-tool/internal/wsmeta/store.go` (`46,924 B`, `1,227` lines)
- `agents-plugin-tool/internal/wsxmlcmd/wsxmlcmd.go` (`39,864 B`, `1,259` lines)
- `agents-plugin-tool/internal/wsdoc/tickets.go` (`39,288 B`, `1,080` lines)
- `agents-plugin-tool/internal/wsrationale/rationale.go` (`36,102 B`, `1,144` lines)
- `agents-plugin-tool/internal/wsmailbox/memstore.go` (`35,962 B`, `1,166` lines)

Under Owner decisions `(6927)=a` and `(6928)=a` (umbrella `261127-refactor-split-oversized-multi-responsibility-files`), this ticket splits all 5 files mechanically into 10 cohesive same-package Go files, each `<= 30 KiB` (`<= 30,720 B`), with zero behavior, wire, SQLite schema, parser, or ticket-handling changes.

## Decisions

- **Pure mechanical zero-behavior-change same-package split (`T0 transparent`):** Preserve all exported and unexported types, functions, methods, SQLite schema definitions, XML command parsing, ticket parsing, rationale assembly, mailbox store semantics, and package initialization order verbatim.
- **Exact 10-file cohesive split layout** (baseline line ranges, raw slice byte counts, and original `package`+`import` header upper bounds verified on `develop @ d593496c5a29`; removing unused imports manually or via `goimports` before `gofmt` reduces each new file further):
  1. `agents-plugin-tool/internal/wsmeta/store.go` (`46,924 B`, `1,227 L`, orig header `L20–36` = `179 B`; pkg-only `L20–21` = `16 B`) -> 2 files `<= 30,720 B`:
     - `store.go` (`L1–258` `8,989 B` + `L965–1227` `7,647 B` = `16,636 B`): store open/close, migrations runner, and query helpers.
     - `store_schema.go` (`L259–964`, `30,288 B` raw + `16 B` `package wsmeta\n\n` = `30,304 B`, or `30,467 B` with full orig header; `416 B` margin after zero-import trim): starts at `// schema is the complete store layout...` (`L259`) + `var schema = []string{...}` (`L262`) through `L964` (verified zero imported symbols inside `L259–964`). If formatting ever leaves `store_schema.go` tight against `30,720 B`, splitting `var schema` (`[]string` of DDL statements referencing `generatedPathGrants*` constants) into two same-package `[]string` `var` slices concatenated into `schema` (both files `<= 30,720 B`) is an authorized fallback preserving exact element order and SQL bytes.
  2. `agents-plugin-tool/internal/wsxmlcmd/wsxmlcmd.go` (`39,864 B`, `1,259 L`, orig header `L49–58` = `83 B`) -> 2 files `<= 30,720 B`:
     - `wsxmlcmd.go` (`L1–604`, `20,223 B` with existing header): public command parser API, AST types, and dispatch/validation.
     - `tokenizer.go` (`L605–1259`, `19,641 B` raw + `83 B` orig header = `19,724 B` upper bound): starts at `// tokenizer reads a command string...` (`L605`), `type tokenizer` (`L606`), and lexer methods through `L1259`.
  3. `agents-plugin-tool/internal/wsdoc/tickets.go` (`39,288 B`, `1,080 L`, orig header `L1–12` = `96 B`) -> 2 files `<= 30,720 B`:
     - `tickets.go` (`L1–546`, `21,443 B` with existing header): ticket types, status/query helpers, and board operations.
     - `tickets_parse.go` (`L547–1080`, `17,845 B` raw + `96 B` orig header = `17,941 B` upper bound): starts at `func ticketStatuses` (`L547`), `EffectiveTicketStatuses` (doc comment `L551–561`, func `L562`), and `TicketAt`/frontmatter/body parsers through `L1080`.
  4. `agents-plugin-tool/internal/wsrationale/rationale.go` (`36,102 B`, `1,144 L`, orig header `L9–24` = `209 B`) -> 2 files `<= 30,720 B`:
     - `rationale.go` (`L1–590`, `20,202 B` with existing header): query types, git execution, and entry point.
     - `rationale_assemble.go` (`L591–1144`, `15,900 B` raw + `209 B` orig header = `16,109 B` upper bound): starts at `// Site and pickaxe paths are projections...` (`L591`), `assembleProjected` (`L594`), and projection/assembly helpers through `L1144`.
  5. `agents-plugin-tool/internal/wsmailbox/memstore.go` (`35,962 B`, `1,166 L`, orig header `L1–19` = `231 B`) -> 2 files `<= 30,720 B`:
     - `memstore.go` (`L1–585`, `18,070 B` with existing header): store types, lock/lookup, and mailbox API methods.
     - `memstore_instance.go` (`L586–1166`, `17,892 B` raw + `231 B` orig header = `18,123 B` upper bound): starts at `// --- instance ---` (`L586`), `type instance` (`L589`), and per-instance delivery/queue methods through `L1166`.
- **Pin and scanner audit (zero edits required):**
  - All five packages lie outside `harness_name_scan_test.go` `scanRoots` (`L266–271`, comment `L264–265`, entries `L267–270`), have zero `.gitattributes` overrides, and have zero live filename assertions (historical testdata manifests in `cmd/ws-mcp/testdata/tenant_history/manifest.json`, `internal/wslive/testdata/historical-summary/wsagent.json`, and `internal/wswhiteboard/testdata/panel-v050/manifest.json:307-308` are frozen snapshots, not live file checks).
- **Rejected alternatives:**
  - Including `internal/wslive/ring_store.go` (`46,681 B`) in this ticket was deferred because `internal/wsdashboard/insights_watermark_test.go:85` pins `"wslive/ring_store.go"` verbatim.

## Constraints

- `T0 transparent`: zero behavior, SQLite schema, parser, API, or wire/store changes.
- Every resulting Go file (`wsmeta/store.go`, `wsmeta/store_schema.go`, `wsxmlcmd/wsxmlcmd.go`, `wsxmlcmd/tokenizer.go`, `wsdoc/tickets.go`, `wsdoc/tickets_parse.go`, `wsrationale/rationale.go`, `wsrationale/rationale_assemble.go`, `wsmailbox/memstore.go`, `wsmailbox/memstore_instance.go`) must measure `<= 30,720 B` (`30 KiB`, including `package` and `import` headers) after `gofmt` and remain LF-only (zero `\r`).
- Zero `.gitattributes`, `allowlist.tsv`, or `testdata/` edits.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a and (6928)=a expand Bucket A production-first mechanical splits to 35-60 KiB in disjoint 3-5 file parallel child tickets targeting <= 30 KiB with T0 transparent parity" — bearing: supports
- 0ddd73ad1f (2026-12-23, commit): "mechanical mailbox simplification over wsmailbox/{memstore,reply_expiry,replyid,queue_holds,undelivered,snapshot}.go" — bearing: constrains
- 1d432db063 (2026-12-23, commit): "retain corpus once over owned snapshot, exact raw-date since filter in wsrationale (261223-refactor-mcp-fs-regexp-and-rationale-bm25-churn, T0 public API unchanged)" — bearing: constrains
- 261203-feat-wsmeta-sqlite-session-index-cold-start (2026-12-03, Result): "wsmeta SQLite schema and session_index verified with LF-only and <40,960 B repository guardrails" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 5 source files edited and 5 new same-package Go files created across internal/wsmeta, internal/wsxmlcmd, internal/wsdoc, internal/wsrationale, and internal/wsmailbox (10 resulting files) |
| scope.surface | internal | purely intra-package declaration relocation within each of the 5 internal packages; zero exported signature, SQLite schema, parser, or wire changes |
| scope.new_public_symbol | no | verbatim relocation of existing symbols only; zero new exported types, functions, vars, or consts |
| scope.new_type_contract | no | zero new or modified struct tags, SQLite schema DDL, XML command AST, ticket parser, or mailbox store contracts |
| scope.test_surface | existing | covered by 139 existing *_test.go files across all 5 packages (wsmeta 54, wsxmlcmd 9, wsdoc 28, wsrationale 23, wsmailbox 25) plus TestCommonCodeHasNoHarnessNameBranch |
| complexity.reuse_points | not-applicable | pure verbatim code split with no new abstractions or helper extractions |
| complexity.side_effect_risk | low | verified zero func init() and zero cross-seam package-var init dependencies across all 5 files; wsmeta/store_schema.go L259-964 has zero imported symbols (30,304 B with 16 B package header) |
| risk.correctness | low | pure same-package Go relocation preserving all declarations, doc comments, and exact SQLite schema string; verified by gofmt, LF-only check, and full test suites across all 5 packages |
| risk.fit | low | follows Wave 1/2 261127 mechanical split pattern; zero filename collisions; all 10 resulting upper bounds <= 30,304 B (<= 30,720 B) with authorized 2-slice schema fallback if ever tight |
| risk.test | low | 139 existing test files across the 5 packages cover all moved code; zero test edits needed |
| risk.security_or_contract | low | T0 transparent move-only refactor; zero SQLite schema, XML parser, ticket frontmatter, rationale query, or mailbox delivery contract changes |

## Phases

### Phase 1: Mechanical split of `wsmeta/store.go`, `wsxmlcmd/wsxmlcmd.go`, `wsdoc/tickets.go`, `wsrationale/rationale.go`, and `wsmailbox/memstore.go`

1. Split each of the 5 files along the exact cohesive seams in `## Decisions`, moving each declaration with its leading doc comment intact, removing unused imports (manually or via `goimports`), and formatting with `gofmt`.
2. Verify from `agents-plugin-tool/`:
   - `gofmt -l internal/wsmeta/store.go internal/wsmeta/store_schema.go internal/wsxmlcmd/wsxmlcmd.go internal/wsxmlcmd/tokenizer.go internal/wsdoc/tickets.go internal/wsdoc/tickets_parse.go internal/wsrationale/rationale.go internal/wsrationale/rationale_assemble.go internal/wsmailbox/memstore.go internal/wsmailbox/memstore_instance.go` is empty.
   - All 10 resulting files measure `<= 30,720 B` (`wc -c internal/wsmeta/store.go internal/wsmeta/store_schema.go internal/wsxmlcmd/wsxmlcmd.go internal/wsxmlcmd/tokenizer.go internal/wsdoc/tickets.go internal/wsdoc/tickets_parse.go internal/wsrationale/rationale.go internal/wsrationale/rationale_assemble.go internal/wsmailbox/memstore.go internal/wsmailbox/memstore_instance.go`) and contain zero CR (`\r`) bytes (`python3 -c "import sys; bad=[p for p in sys.argv[1:] if b'\\r' in open(p,'rb').read()]; assert not bad, bad" internal/wsmeta/store.go internal/wsmeta/store_schema.go internal/wsxmlcmd/wsxmlcmd.go internal/wsxmlcmd/tokenizer.go internal/wsdoc/tickets.go internal/wsdoc/tickets_parse.go internal/wsrationale/rationale.go internal/wsrationale/rationale_assemble.go internal/wsmailbox/memstore.go internal/wsmailbox/memstore_instance.go`).
   - `go test ./internal/wsmeta/... ./internal/wsxmlcmd/... ./internal/wsdoc/... ./internal/wsrationale/... ./internal/wsmailbox/...` passes.
   - `go test -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent` passes.

### Result (040dda624f) - 2026-12-24

Completed pure mechanical T0 zero-behavior-change same-package split of all 5 target Go files into 10 files (each `<= 30,720 B`, LF-only, zero CR bytes), with unused imports pruned and `gofmt` applied:

- `agents-plugin-tool/internal/wsmeta/store.go`: `16,636 B` (`CR=0`) + `store_schema.go`: `30,303 B` (`CR=0`, zero imports, `417 B` headroom below `30,720 B`)
- `agents-plugin-tool/internal/wsxmlcmd/wsxmlcmd.go`: `20,195 B` (`CR=0`, pruned `strconv`, `unicode/utf8`) + `tokenizer.go`: `19,716 B` (`CR=0`)
- `agents-plugin-tool/internal/wsdoc/tickets.go`: `21,442 B` (`CR=0`) + `tickets_parse.go`: `17,913 B` (`CR=0`)
- `agents-plugin-tool/internal/wsrationale/rationale.go`: `20,168 B` (`CR=0`, pruned `path`, `path/filepath`, `sort`) + `rationale_assemble.go`: `16,040 B` (`CR=0`)
- `agents-plugin-tool/internal/wsmailbox/memstore.go`: `18,050 B` (`CR=0`, pruned `sort`, `strings`) + `memstore_instance.go`: `18,047 B` (`CR=0`)

Verification on `040dda624f5565fb392d124f5437ba20c6e2b187` (`7382581732dd1875909c32cecacc42db0a99444b..040dda624f5565fb392d124f5437ba20c6e2b187`, `10 files changed, 3077 insertions(+), 3041 deletions(-)`):
- `gofmt -l` on all 10 files: clean
- Byte-size (`<= 30,720 B`) & LF-only (`CR=0`) checks: all 10 pass
- Verbatim body comparison vs `HEAD` (base `7382581732dd1875909c32cecacc42db0a99444b`, trimming seam trailing blank lines): all 5 OK
- `env -u WS_MCP_NAMESPACE go vet ./internal/wsmeta/... ./internal/wsxmlcmd/... ./internal/wsdoc/... ./internal/wsrationale/... ./internal/wsmailbox/...`: exit 0
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./internal/wsmeta/... ./internal/wsxmlcmd/... ./internal/wsdoc/... ./internal/wsrationale/... ./internal/wsmailbox/...`: exit 0
- `env -u WS_MCP_NAMESPACE go test -count=1 -run '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent`: PASS (`3.253s`)
- `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsmeta/... ./internal/wsxmlcmd/... ./internal/wsdoc/... ./internal/wsrationale/... ./internal/wsmailbox/...` (non-exclusive `ws/exec.locked`): PASS (`wsmeta` `19.166s`, `wsxmlcmd` `38.634s`, `wsdoc` `22.476s`, `wsrationale` `32.477s`, `wsmailbox` `36.386s`; `wsdoc/wsdoctest` has no test files)

Independent `full` review (`correctness`, `fit`, `test`, `performance`; clamped from `:large` to `:medium` due to parent worker tier `medium`, zero `escalation:` signals emitted) cleared across `7382581732dd1875909c32cecacc42db0a99444b..040dda624f5565fb392d124f5437ba20c6e2b187` with 4 read-only receipts:
- `code-review-correctness`: `smoldermagnesiumpuritandeceiving` (`clean`, `826f9d14-01-findings.md`)
- `code-review-fit`: `amiablesubsystemthreefoldpurifier` (`clean`, `4d5cc058-01-findings.md`; 1 minor pre-existing comment preserved verbatim: `agents-plugin-tool/internal/wsmeta/store.go:7`)
- `code-review-test`: `densityjailercommentsmokiness` (`clean`, `65425e86-01-findings.md`)
- `code-review-performance`: `favoreduncappedpremisescaucasian` (`clean`, `6efcc3f9-01-findings.md`)

Decisions:
- Kept `wsmeta/store.go:7` pre-existing overview comment verbatim to preserve T0 mechanical move-only parity (noted as minor by `fit` reviewer for a future doc refresh).
- Did not use the authorized 2-slice `store_schema.go` fallback because `store_schema.go` measures `30,303 B` (`417 B` under `30,720 B`) with zero imports.
