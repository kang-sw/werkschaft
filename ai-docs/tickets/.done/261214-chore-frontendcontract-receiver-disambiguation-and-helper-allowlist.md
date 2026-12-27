---
title: "frontendcontract Set.add 오탐 수신자 구분 및 scroll-listener-read 내부 헬퍼 allowlist 마찰 개선"
related:
  261213-feat-frontend-single-scheduler-and-static-contract-gate: originating static contract checker implementation
  261213-epic-frontend-structural-perf-and-authoring-contract: parent frontend contract and verification effort
  261215-perf-composer-synchostmention-dom-traversal: landing-order coordination on dashboard-composer-selections.js allowlist rows and DebtCeiling
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 0ea91426cddc16c8
sage-review-design-reviewed: 0ea91426cddc16c8
promoted: 2026-12-26
completed: 2026-12-26
---

# Refine `frontendcontract` Receiver Classification and Helper-Extraction Allowlist Ergonomics

## Background

During dogfooding of `agents-plugin-tool/internal/frontendcontract/` after `261213-feat-frontend-single-scheduler-and-static-contract-gate`, two maintenance frictions surfaced on valid frontend code:

1. **Non-DOM `Set.add(...)` false positive in `wsReadPhase` (`(3801)`):**
   - `agents-plugin-tool/internal/frontendcontract/classification.go#L15-L22` lists `add`, `toggle`, and `replace` (L19, alongside DOM methods) in a receiver-agnostic `mutationMethods` set; the file header (L5-L6) states classification is intentionally receiver-conservative because browser objects are often untyped in classic fragments.
   - `model.effect` in `agents-plugin-tool/internal/frontendcontract/checker.go#L631-L633` emits `read-phase-write` whenever `phase == "read" && mutationMethods[prop]`, where `prop` is only the trailing property name from `m.prop` (L618), ignoring the receiver (`el.classList.add(...)` vs a JS `Set` instance calling `.add(...)`). `Set` in `safeBuiltins` (`classification.go#L44-L49`) only suppresses `read-phase-unresolved` (`checker.go#L643-L646`), not `read-phase-write`.
2. **`scroll-listener-read` allowlist dual failure on internal helper extraction (`(3802)`):**
   - `model.index` (`checker.go#L135`) builds dot-joined lexical symbol paths (e.g., `selectionMentions.copySelected2`, `RoomPane.constructor.this.timeline.onscroll`), and `model.emit` (`checker.go#L388-L404`) attributes every violation to the AST node's own enclosing symbol (`m.sites[n].symbol`) rather than an allowlisted ancestor/caller scope. `allowlist.go` keys allowances strictly by `Rule\tFile\tSymbol` (`Allowance.Key`, L16) and `Validate` reports every unused row as `stale allowlist row` (L79-L83).
   - Extracting a geometry read from an allowlisted debt site into a local internal helper without changing runtime semantics therefore causes dual test failure in `TestFrontendSourceContract` (`checker_test.go#L38-L92`): an unbaselined violation under the new helper symbol plus a `stale allowlist row` error for the original symbol. The original dogfooding example (`createConvoScroll.refs`) has since retired: `dashboard-convo-scroll.js` now carries only a `scroll-listener` adapter row for `createConvoScroll` (`testdata/allowlist.tsv:194`). The 36 current `scroll-listener-read` debt rows (`testdata/allowlist.tsv#L230-L265`, e.g., nested `selectionMentions.copySelected2` at L242) remain exposed to the same friction.

## Decisions

- **(3801)=a:** Refine `internal/frontendcontract` after `v0.55.8` so pure JS data-structure operations such as `Set.add(...)` during read-phase no longer trigger `read-phase-write` false positives while DOM mutation receivers (such as `el.classList.add(...)`) remain flagged.
- **(3802)=a:** Bundle `(3801)=a` and `(3802)=a` into one post-v0.55.8 `todo/` ticket to also eliminate the `scroll-listener-read` allowlist dual-failure friction when extracting internal helpers from existing allowlisted functions, without weakening detection of genuinely new `scroll-listener-read` violations.
- **(7674)=a (Owner, 2026-12-26):** Concrete mechanism choices are delegated to the implementer: receiver-kind tracking vs DOM-receiver disambiguation for `.add`/`.toggle`/`.replace`, and caller/lexical-ancestor attribution vs scoped helper matching for `scroll-listener-read` allowances. The chosen mechanisms must satisfy every fail-closed constraint below (never weaken DOM write detection, never raise `DebtCeiling`, no wildcard or broad masking) and be recorded in `### Result` with the rejected alternative and reason.
- **(8820) Verification drops `-race` (announced, auto-confirmed):** Phase verification runs `go test -count=1 ./internal/frontendcontract/...` without `-race`. Citation: policy `(7569)=a` (targeted `-race` only for concurrency/locks/shared mutable state); this ticket changes single-goroutine AST classification and allowlist validation only.
- **(8821) Manual sync on semantics change (technical, auto-confirmed):** If the chosen `scroll-listener-read` mechanism changes how an allowance row matches violation symbols (e.g., ancestor/caller attribution), update the **Static source contract** paragraph of `ai-docs/manuals/frontend-authoring.md#L242-L248` in the same phase over leaving the manual's "entries name their symbol" wording implicit - reason: that paragraph is the authoring contract readers rely on for allowlist scoping.
- **(8822) Compatibility Tier T0 (technical, auto-confirmed):** T0 transparent over a higher tier - reason: `internal/frontendcontract` is imported only by its own `_test.go` files and invoked via `frontend/package.json` `contract`/`verify` (`go test`); no MCP, hello, store, event, or manifest surface changes.
- **(8823) `(top)` rows never act as ancestors (technical, auto-confirmed):** Any ancestor/caller/scoped matching excludes every `(top)` allowance row (in-scope `scroll-listener-read` rows at `testdata/allowlist.tsv:238` and `:256`; `(top)` rows also exist for `raf`/`scroll-listener`) and requires a named, non-`(top)` ancestor, over letting `(top)` match helpers by scope walk - reason: a `(top)` ancestor match would be a file-wide exemption, forbidden by `ai-docs/manuals/frontend-authoring.md#L245-L246`; `join()` (`checker.go#L126-L129`) drops the `(top)` prefix, so the risk arises only through a scope walk. Back it with a fixture/unit case.
- **(8824) Attribution-aware de-duplication (technical, auto-confirmed):** If violations are attributed to a caller/ancestor, the `model.emit` de-duplication key (`m.emitted[n][rule]`, `checker.go#L389-L395`) must include the attributed symbol, over per-node-only de-duplication - reason: a helper reached from both an allowlisted and a new unlisted caller would otherwise report only the first traversal and silently pass the new violation.
- **(8825) Goal-2 tests feed allowances to `Validate` (technical, auto-confirmed):** Cover goal 2 with Go unit tests that pass a small in-test allowlist to `fc.Validate` (in the style of `TestFrontendSourceContractAllowlist`, `checker_test.go#L134`), over extending the `fixtures.json` schema - reason: `TestFrontendSourceContractFixtures` (`checker_test.go#L93-L133`) runs only `Analyze` and compares rules, so it cannot observe stale-row or unbaselined outcomes.
- **(8826) Landing-order coordination with `261215-perf-composer-synchostmention-dom-traversal` (technical, auto-confirmed):** No hard dependency; whichever ticket lands second rebases `testdata/allowlist.tsv` rows for `dashboard-composer-selections.js` (`:239-:242`) and `DebtCeiling`, over serializing the two tickets - reason: the overlap is allowlist bookkeeping only, not a behavioral contradiction.

## Constraints

- **No regression in DOM write detection:** Existing contract fixtures (including `wsReadPhase(() => {el.classList.add("x");});` at `agents-plugin-tool/internal/frontendcontract/testdata/fixtures.json#L96-L100`, fixture `mutation 4`) must continue emitting `read-phase-write`.
- **Strict debt ceiling:** Never raise `DebtCeiling` (`agents-plugin-tool/internal/frontendcontract/allowlist.go#L12`, currently `240`, equal to the 240 `debt` rows in `testdata/allowlist.tsv` because `Validate` requires exact equality at `allowlist.go#L69-L71`); if any debt rows are retired or consolidated, update `DebtCeiling` accurately downward.
- **No silent masking of new violations:** Helper-extraction handling must not open broad wildcards (`ReadAllowlist` rejects `*`/`?` at `allowlist.go#L35-L39`) or suppress unrelated new `scroll-listener-read` sites outside allowlisted scopes.
- **Test & authoring manuals:** Follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`), `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- **Mechanism choices delegated (`(7674)=a`):** The implementer selects the receiver-disambiguation and helper-attribution mechanisms within the fail-closed constraints above; no further owner round is required unless a mechanism would raise `DebtCeiling`, weaken DOM write detection, or change the six-column `allowlist.tsv` format.
- **Row renames expected:** Several `scroll-listener-read` rows already name helper functions rather than listeners (e.g., `endRect`, `dismiss`); a caller-attribution mechanism may rename or retire such rows. Record renames and any `DebtCeiling` decrease in `### Result`; the debt row count must never increase.
- **Out of scope:** Reverting existing source-side workarounds for the `.add()` false positive (e.g., read-path `Map(x->x)` sets noted in commit `458eb08c4c`) is not required; leave such cleanup to follow-up work.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 458eb08c4c (2026-12-13, commit): "frontendcontract checker treats any .add() in read-phase code as a DOM write (classList heuristic), so read-path sets are Map(x->x)." — bearing: supports
- 7a9bbe6272 (2026-12-17, commit): "the stream-range.js post-write-read site now sits inside rangeApply's `var promise = new Promise(...)`, so the analyzer names it rangeApply.promise; same adapter reason" — bearing: supports
- 2dc359d7b9 (2026-12-18, commit): "Allowlist repair: removed the three stale overview-agents.ts debt rows (scheduleFit raf; closePopover/positionPopover scroll-listener-read) and lowered DebtCeiling 246->243 in allowlist.go" — bearing: constrains
- ead05b3e3a (2026-12-13, commit): "the tracker-mount listen scroll-listener 'adapter' row went stale because the scroll registration now goes through lease.addListener. The row was removed. DebtCeiling is unchanged" — bearing: constrains
- a74dc02e47 (2026-12-13, commit): "The sole Go AST gate uses existing goja parser and esbuild type stripping/fixed ES2020 CommonJS fallback, preserving async and composed authored locations. Regex and Node scanning were rejected" — bearing: constrains
- 1ef77e4405 (2026-12-24, commit): "Removed production immediate-execution fallbacks for absent wsReadPhase/wsWritePhase per (7183) and frontend-authoring.md §3" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/frontendcontract/classification.go, checker.go, allowlist.go, testdata/fixtures.json, testdata/allowlist.tsv, *_test.go; conditional ai-docs/manuals/frontend-authoring.md per (8821) |
| scope.surface | internal | package imported only by its own _test.go files; invoked via frontend/package.json contract/verify (go test) |
| scope.new_public_symbol | unknown | mechanism delegated by (7674)=a; may stay within unexported model/classification helpers |
| scope.new_type_contract | unknown | mechanism delegated by (7674)=a; six-column allowlist.tsv format (allowlist.go#L32-L34) should stay unchanged per Constraints |
| scope.test_surface | existing | checker_test.go TestFrontendSourceContract and TestFrontendSourceContractFixtures, resolution_test.go TestFrontendSourceContractSymbolPaths, testdata/fixtures.json |
| complexity.reuse_points | confirmed | receiver() checker.go#L340, m.resolve/m.resolved checker.go#L263-L339, m.fn checker.go#L421, safeBuiltins classification.go#L44-L49, m.sites symbol index checker.go#L135 |
| complexity.side_effect_risk | moderate | analyzer scans all three frontend trees in the CI/npm verify gate; attribution changes can stale or rebind 240 debt rows under exact DebtCeiling equality |
| risk.correctness | moderate | static receiver disambiguation without types risks false negatives on DOM receivers (classification.go#L5-L6 receiver-conservative policy) |
| risk.fit | moderate | must fit existing single policy vocabulary tables and symbol-keyed allowlist without wildcards |
| risk.test | moderate | full-tree TestFrontendSourceContract must stay green with exact debt count; needs new positive and negative fixtures |
| risk.security_or_contract | moderate | fail-closed CI contract gate; weakening detection would silently admit read-phase writes or scroll-time geometry reads |

## Phases

### Phase 1: Refine `frontendcontract` receiver disambiguation and helper-extraction allowlist handling

- **Scope:** `agents-plugin-tool/internal/frontendcontract/` (`classification.go`, `checker.go`, `allowlist.go`, `testdata/fixtures.json`, `testdata/allowlist.tsv`, and unit tests in `checker_test.go`, `resolution_test.go`, `post_write_test.go`, `adapter_test.go`, `source_test.go`); `ai-docs/manuals/frontend-authoring.md` Static source contract paragraph only when `(8821)` applies.
- **Goals:**
  1. Distinguish non-DOM `Set` receivers calling `.add(...)` (and any sibling non-DOM `.toggle`/`.replace` cases the implementer confirms under `(7674)=a`) from DOM mutation receivers such as `classList.add(...)` in `wsReadPhase`, backed by positive and negative fixture cases.
  2. Support extracting internal helpers from allowlisted `scroll-listener-read` functions without triggering dual unbaselined + stale-row failures, while continuing to fail closed on genuinely new or out-of-scope `scroll-listener-read` violations (backed by fixture/unit cases for an extracted-helper pass and an out-of-scope new-site failure).
- **Verification:**
  - `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/frontendcontract/...` (no `-race` per `(8820)`)
  - `env -u WS_MCP_NAMESPACE go vet ./internal/frontendcontract/...` and `GOOS=windows go vet ./internal/frontendcontract/...`
  - `env -u WS_MCP_NAMESPACE go test -count=1 -short -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`
- **Exit criteria:**
  - Named positive/negative cases exist: `Set` `.add` in `wsReadPhase` not flagged; fixture `mutation 4` (`classList.add`) still flagged; extracted helper under an allowlisted symbol passes `Validate` without stale-row errors; an out-of-scope new site fails, including a helper shared between an allowlisted caller and a new unlisted caller (`(8824)`); a `(top)` row does not exempt helpers (`(8823)`).
  - Full-tree `TestFrontendSourceContract` passes with `DebtCeiling` equal to the debt row count and not above `240`.
  - `### Result` records the chosen mechanisms with the rejected alternatives and reasons (`(7674)=a`), the decision on sibling `.toggle`/`.replace` receivers (covered with cases or explicitly left receiver-conservative, with reason), plus any allowlist row renames/retirements. Do not pre-create `### Result` before implementation (its presence freezes the phase).

### Result (7c90fb8744) - 2026-12-26

**Landed** (`c9d1c6239e..7c90fb8744`; code `4146df48c8`, `fc17528d67`, `7c90fb8744`; manual `9bb71017ee`; gofmt `5a609991f3`):

- **Goal 1 (receiver disambiguation):** a new `receiver.go` holds a slot-based, fail-closed receiver-kind proof. `read-phase-write` is skipped only for a direct `recv.add(...)` whose receiver provably holds a `Set`/`WeakSet`, or a direct `recv.replace(...)` whose receiver provably holds a string.
  - A name proves a kind only when every write to its slot proves it. A write is either a declaration initializer or a plain `=`.
  - These all taint the slot:
    - params, including mentions in default values;
    - destructuring;
    - for-in/of, and `for (let ...)`;
    - catch;
    - compound and update writes;
    - function and class names;
    - nil initializers;
    - block-nested `let`/`const`;
    - `var` inside class static blocks;
    - class heritage and computed method keys;
    - `window`/`globalThis`/`self` dot or bracket writes. A dynamic key disables every global proof.
  - Root-scope and undeclared names share one global slot across all analyzed units.
  - `call`/`apply`/`bind`/alias redirects stay flagged. The `Set`/`String` constructors must be unshadowed globals.
  - Policy tables were added to `classification.go`.
- **Sibling receivers:**
  - `.replace` is covered for proven strings: literals, untagged templates, `String(...)`, `+` with a string operand, and string-method chains on proven strings.
  - `.toggle` stays receiver-conservative, because no ECMAScript builtin defines `toggle`.
  - Unknown receivers, including string params, stay `read-phase-write`.
- **Goal 2 (helper extraction):**
  - `scroll-listener-read` violations carry `Callers`: the named synchronous scroll-path frames from the same traversal. Consecutive anonymous frames collapse.
  - `Validate` tries the exact row first, then the **nearest** caller frame that has the same rule and file, a named symbol, and is not `(top)` (8823).
  - `emit` de-duplicates per node + rule + caller chain (8824).
  - Violation attribution stays lexical, so no allowlist rows were renamed or retired.
  - **DebtCeiling stays 234**, equal to the 234 debt rows.
  - A redundant outer row on the same chain reports stale, because only the nearest row is marked used.
- **Manual (8821):** the `frontend-authoring.md` Static source contract paragraph now states the helper coverage, the exact-site-only rule for `(top)` rows, and the provable-receiver exemption.

**Mechanisms vs rejected alternatives ((7674)=a):**

- Goal 1 chose receiver-kind proof. **Rejected:** DOM-receiver disambiguation, which flags only `classList`-like receivers. It fails open on params, `this.x` and aliases, which violates the receiver-conservative policy in `classification.go`.
- Goal 2 chose caller-chain fallback matching in `Validate`. **Rejected:**
  - Re-attributing violations to the listener symbol: this rebinds or renames rows and loses site precision.
  - Validate-time lexical-prefix matching: this misses sibling top-level helper extraction and exempts nested functions that are not on the allowlisted scroll path.

**Verification:**

- `go test -count=1 ./internal/frontendcontract/...` ok. Full-tree `TestFrontendSourceContract` PASS: 393 sites, 259 allowances, DebtCeiling 234.
- `go vet` and `GOOS=windows go vet ./internal/frontendcontract/...` ok.
- `go test -short -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil` ok.
- 10 `go test -overlay` mutants, one per fail-closed guard, were each killed by a named case.
- Analyze time, A/B with 3 runs each: base ~3.71s, head ~4.11s (+~10%, linear). Performance review accepted this; the gate has no declared budget.
- Named cases:
  - `fixtures.json` `receiver *` (35 cases), including `mutation 4` still flagged.
  - `caller_scope_test.go` `TestFrontendSourceContractScrollReadCallerScope`, which covers sibling, nested, iterator and outer-ancestor extraction passes, plus these fail-closed cases:
    - new unlisted listener;
    - shared helper with an unlisted caller (8824);
    - a `(top)` row that never covers helpers (8823);
    - a cross-file helper.

**Review:**

- Full, 4 lenses at large.
- R1: correctness found 1 Important (block-scoped shadow false negative), fixed in `fc17528d67`. Fit, test and performance were clean with Minors; those were addressed.
- R2 correctness was clean. Its static-block `var` Minor was fixed in `7c90fb8744`.
- Declined (intentional): an unbaselined site reached through N distinct chains prints N error lines, one per (8824) path.
