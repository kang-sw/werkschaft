---
title: "frontendcontract Set.add 오탐 수신자 구분 및 scroll-listener-read 내부 헬퍼 allowlist 마찰 개선"
related:
  261213-feat-frontend-single-scheduler-and-static-contract-gate: originating static contract checker implementation
  261213-epic-frontend-structural-perf-and-authoring-contract: parent frontend contract and verification effort
---

# Refine `frontendcontract` Receiver Classification and Helper-Extraction Allowlist Ergonomics

## Background

During dogfooding of `agents-plugin-tool/internal/frontendcontract/` after `261213-feat-frontend-single-scheduler-and-static-contract-gate`, two maintenance frictions surfaced on valid frontend code:

1. **Non-DOM `Set.add(...)` false positive in `wsReadPhase` (`(3801)`):**
   - `agents-plugin-tool/internal/frontendcontract/classification.go` lists `"add"` (alongside `"toggle"`, `"replace"`, and DOM methods) in a receiver-agnostic `mutationMethods` set.
   - `model.effect` in `agents-plugin-tool/internal/frontendcontract/checker.go` triggers `read-phase-write` whenever `phase == "read" && mutationMethods[prop]` using only the trailing property name (`m.prop`), ignoring the receiver (`el.classList.add(...)` vs a JS `Set` instance calling `.add(...)`). `Set` in `safeBuiltins` only suppresses `read-phase-unresolved`, not `read-phase-write`.
2. **`scroll-listener-read` allowlist dual failure on internal helper extraction (`(3802)`):**
   - `model.index` builds dot-joined lexical symbol paths (e.g., `createConvoScroll.refs`), and `model.emit` attributes every violation to the AST node's own enclosing symbol rather than an allowlisted ancestor/caller scope, while `allowlist.go` keys allowances strictly by `Rule\tFile\tSymbol` and rejects unused rows as stale.
   - Extracting a geometry read from an allowlisted debt site (such as `createConvoScroll.refs` in `testdata/allowlist.tsv`) into a local internal helper without changing runtime semantics causes dual test failure: an unbaselined violation under the new helper symbol plus a `stale allowlist row` error for the original symbol.

## Decisions

- **(3801)=a:** Refine `internal/frontendcontract` after `v0.55.8` so pure JS data-structure operations such as `Set.add(...)` during read-phase no longer trigger `read-phase-write` false positives while DOM mutation receivers (such as `el.classList.add(...)`) remain flagged.
- **(3802)=a:** Bundle `(3801)=a` and `(3802)=a` into one post-v0.55.8 `todo/` ticket to also eliminate the `scroll-listener-read` allowlist dual-failure friction when extracting internal helpers from existing allowlisted functions, without weakening detection of genuinely new `scroll-listener-read` violations.

## Constraints

- **No regression in DOM write detection:** Existing contract fixtures (including `wsReadPhase(() => {el.classList.add("x");});` in `agents-plugin-tool/internal/frontendcontract/testdata/fixtures.json`) must continue emitting `read-phase-write`.
- **Strict debt ceiling:** Never raise `DebtCeiling` (`agents-plugin-tool/internal/frontendcontract/allowlist.go`, currently `287`); if any debt rows are retired or consolidated, update `DebtCeiling` accurately downward.
- **No silent masking of new violations:** Helper-extraction handling must not open broad wildcards or suppress unrelated new `scroll-listener-read` sites outside allowlisted scopes.
- **Test & authoring manuals:** Follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`), `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- **Mechanism choices deferred to `ready/` promotion:** Concrete implementation choices (e.g., receiver-kind tracking vs DOM-receiver disambiguation for `.add`/`.toggle`/`.replace`, and caller/lexical-ancestor attribution vs scoped helper matching for `scroll-listener-read` allowances) will be settled with the owner before promoting this ticket to `ready/`.

## Phases

### Phase 1: Refine `frontendcontract` receiver disambiguation and helper-extraction allowlist handling

- **Scope:** `agents-plugin-tool/internal/frontendcontract/` (`classification.go`, `checker.go`, `allowlist.go`, `testdata/fixtures.json`, `testdata/allowlist.tsv`, and unit tests in `checker_test.go`, `resolution_test.go`, `post_write_test.go`, `adapter_test.go`, `source_test.go`).
- **Goals:**
  1. Distinguish non-DOM `Set` receivers calling `.add(...)` (and any confirmed sibling non-DOM methods settled at promotion) from DOM mutation receivers such as `classList.add(...)` in `wsReadPhase`, backed by positive and negative fixture cases.
  2. Support extracting internal helpers from allowlisted `scroll-listener-read` functions without triggering dual unbaselined + stale-row failures, while continuing to fail closed on genuinely new or out-of-scope `scroll-listener-read` violations.
- **Verification:**
  - `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/frontendcontract/...`
  - `env -u WS_MCP_NAMESPACE go vet ./internal/frontendcontract/...` and `GOOS=windows go vet ./internal/frontendcontract/...`
  - `env -u WS_MCP_NAMESPACE go test -count=1 -short -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`
