---
title: "화이트보드 Mermaid 정적 린트 구문 검사 보강"
related:
  261203-feat-ws-view-schema-warnings-and-kv-block-layout: shares the advisory Outcome.Warnings diff scope and 16-warning cap this ticket extends
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8b74e2b49332e769
sage-review-completeness-reviewed: 8b74e2b49332e769
completed: 2026-12-07
---

# Whiteboard Mermaid: harden the static syntax lint on whiteboard.update

## Background

A lead writes Mermaid diagrams into whiteboard panels and topic bodies
(fenced ```` ```mermaid ```` blocks and `<v:mermaid>` views). At write time
`wswhiteboard.Apply` attaches advisory warnings for changed topic bodies and
new panel entries (`out.Warnings = changedViewWarnings(state, work)`,
`store.go:662`), and `whiteboard.update` prints them as `warning:` lines
(`internal/mcp/whiteboard_tools.go:287-289`).

The Mermaid part (`MermaidWarnings` / `lintMermaid`, `mermaid_lint.go:18-110`)
checks only the header, an empty body, sequence-diagram HTML entities and
semicolons, and *unbalanced* quotes/brackets in flowchart lines
(`unbalancedMermaidLine`, `:114-151`). Many syntax errors agents actually
write are balanced and pass silently, then fail in the browser, where the
lead never sees them unless the owner notices and leaves a note.

Probe of the vendored parser (Mermaid 11.17.2,
`assets/mermaid/mermaid.min.js`, `mermaid.parse` in Node with a stub DOM;
"grammar-pass" means the parser accepted the text and only the stubbed
DOMPurify step failed):

| source (after `flowchart TD`) | result |
|---|---|
| `A[f(x)]`, `A[foo (bar)]`, `A(foo (bar))`, `A{a[0]}`, `A[a[0]]`, `A[a{b}]`, `A(a[b])`, `A[O(n)]` | Parse error |
| `A>a (b)]`, `A[[a (b)]]`, `A((a (b)))`, `A[(a (b))]`, `A([a (b)])`, `A{{a (b)}}`, `subgraph S[f(x)]` | Parse error |
| `A -->\|f(x)\| B`, `A -->\|a [b]\| B`, `A -->\|a {b}\| B` | Parse error |
| `A[a "b" c]`, `A[a \| b]`, `A[user@example.com]`, `A(a@b)`, `A{a@b}` | Parse error |
| `C[/a]`, `C[\a]`, `C[/ a]` (label opens a slanted shape it never closes) | Lexical error |
| `A --> end`, `end[x]` (lowercase `end` as a node id) | Parse error |
| `A -> B`, `A->B`, `A => B`, `A -- B` | Parse / lexical error |
| `A -->`, `A -->\|x\|` (edge with no target) | Parse error |
| `subgraph S` without `end`; a stray `end` | Parse error |
| `C[3. 내측 창 밀도 / 연속성 필터]`, `C[a / b]`, `C[a/b]`, `C[a /]`, `C[a/]`, `C(a / b)`, `C{a / b}`, `A -->\|a / b\| B` | grammar-pass |
| `A[a;b]`, `A[a # b]`, `A[a < b]`, `A[a: b]`, `A[a, b]`, `A[a @ b]`, `A[end]`, `A[a 'b' c]`, `A[1. first]` | grammar-pass |
| `A["f(x) / y"]`, `A -->\|"f(x)"\| B`, `A -- f(x) --> B`, `A -- "f(x)" --> B` | grammar-pass |
| `A([s]) --> B[(db)] --> C((c)) --> D{{h}} --> E[[s]] --> F>f]`, `C[/a/]`, `C[\a\]`, `C[/a\]`, `A@{ shape: rect, label: "x" }`, `A --> endpoint`, `A --> End`, `A ==> B`, `A -.-> B`, `A --- B`, `A <--> B`, `A --o B`, `A --x B`, `A ~~~ B`, `A ---> B`, `A:::c --> B` | OK / grammar-pass |
| `A[a -> b] --> B`, `A -->\|x => y\| B` (arrow-like text inside a label or edge label) | grammar-pass |

| source (other kinds) | result |
|---|---|
| `sequenceDiagram` with `loop`/`opt` and no `end`; a stray `end` | Parse error |
| `sequenceDiagram` `A->B`, `A->>B hi` (message without `: text`), `A=>>B: x` | Parse error |
| `sequenceDiagram` `A->B: hi`, `alt/else/end`, `par/and/end`, `par_over A,B: x`/`end`, `rect/end`, `critical/option/end`, `break/end`, `A->>B: loop end x`, `Note over A: end of loop`, `alt A->B ok`/`end`, `loop retry->wait`/`end` | OK |
| `sequenceDiagram` `par_over A,B: x` with no `end` | Parse error |
| `stateDiagram-v2` `state X {` never closed; `erDiagram` `A {` never closed; `erDiagram` extra `}` | Parse error |
| `stateDiagram-v2` extra `}`; `classDiagram` `class A {` never closed or extra `}` after a class declaration | grammar-pass |
| `erDiagram` relationships `A \|\|--o{ B : has`, `B }\|..\|{ C : x`, `C }o--\|\| D : y`; `A {` ... `}` entity block followed by a relationship; `A \|\|--o{ B : "has {x}"` | OK |
| `stateDiagram-v2` `A --> B : {x}`; a `note right of A` ... `end note` body containing `a { b`; `state X {` ... `}` | grammar-pass |
| `%%{init: {'theme':'dark'}}%%` line before `flowchart TD` | OK |
| `classDiagram` with a standalone `}` and no class declaration | Lexical error |

In 11.17.2 an unsupported Markdown construct in a label (such as a `3. `
ordered-list prefix) is logged with `se.warn` and rendered raw, not thrown
(`mermaid.min.js`, `Unsupported markdown:` branch).

## Decisions

- **(2780)=b Static lint only** (owner, 2026-12-07; reversed from `a`).
  Strengthen the synchronous lint that `whiteboard.update` runs. No browser
  → daemon → lead nudge, no new `mermaid-init.js` error reporting, no nudge
  cooldowns. The existing passive browser feedback
  (`wswhiteboard/mermaid_feedback.go`, `wsdashboard/mermaid_feedback.go`,
  the `TakeMermaidErrors` drain) stays untouched. Owner's reason: a
  browser-triggered nudge fires only when someone opens the board, possibly
  hours after the write; a render failure the owner sees can go into a note.
  Rejected: (2780)=a hybrid static lint + browser nudge. Rejected: running
  the real parser server-side in Goja — 11.17.2 uses ES2022 syntax (`static`
  blocks, `||=`, `??`, `?.`) and DOM globals (lead's read-only audit,
  2026-12-07).
- **(2781)=a Lint stays advisory** (owner, 2026-12-07). New findings are
  `warning:` lines like the existing ones (`store.go:662`); the write is never
  refused. Rejected: refusing the write on a lint hit — a false positive
  would block a valid whiteboard update.
- **Compatibility tier T0 (transparent).** No persisted shape, MCP tool or
  argument, `/mcp` hello field, tracker event type, or manifest field
  changes. Read/write lines: `Apply` still returns `Outcome.Warnings`
  (`store.go:662`) and `whiteboard.update` still prints each as
  `warning: <text>` (`whiteboard_tools.go:287-289`); new rules only add
  lines in the existing `Mermaid diagram N: <issue>; check the source and
  update the panel.` form (`mermaid_lint.go:53`). Nothing is stored.
- **(2807) Line numbers count source lines.** Every `<kind> line N` in a
  Mermaid warning, existing and new, counts lines of the diagram source as
  written: line 1 is the first non-blank line of the extracted source
  (leading blank lines are trimmed, as `strings.TrimSpace` at
  `mermaid_lint.go:63` already does), and every later line counts, blank,
  `%%`, and `%%{init: ...}%%` lines included, so an init line before the
  header makes the header line 2. This replaces the current
  index into the blank- and comment-stripped list
  (`mermaid_lint.go:63-71`, reported as `i+2` at `:99,102,106`) — reason: the
  lead finds the line by counting its own source; skipping blanks and
  comments points at the wrong line. Rejected: keeping the stripped index.
  (Owner-approved, 2026-12-07.)
- **(2804)=a Narrow slash rule** (owner, 2026-12-07). Warn only on a
  `[`-label that opens a slanted shape (`[/` or `[\`) without the matching
  `/]` or `\]` close (`C[/a]`, `C[/ a]`, `C[\a]` are lexical errors). A `/`
  or `\` anywhere else in a label is valid in 11.17.2 and never warns,
  including the owner's example `C[3. 내측 창 밀도 / 연속성 필터]`, which
  parses; the original failure most likely had another cause in the same
  source that the other rules catch. Rejected: (b) any unquoted `/` or `\`
  in a label — warns on valid diagrams; (c) no slash rule.
- **(2805) Parser-confirmed rule set only** (owner, 2026-12-07). The Phase 1
  rules are exactly the traps the vendored parser rejects. Rejected
  (grammar-pass in the probe): unquoted `;`, `#`, `:`, `,`, `<`, spaced `@`,
  or single quotes inside labels; `stateDiagram` extra `}`; `classDiagram`
  brace balance.
- **(2806) Parser-oracle test** (owner, 2026-12-07). Commit
  `testdata/mermaid-lint-oracle.test.cjs` (run with `node --test` like
  `testdata/mermaid-init.test.cjs`). It loads the vendored `mermaid.min.js`
  with a stub DOM and checks the fixture JSON the Go table test also reads
  (one file under `testdata/`, each fixture `{source, expect: "warn" |
  "clean", line?}`). Under the stub DOM a grammar-accepted source still
  throws from the stubbed DOMPurify step (`ao.addHook is not a function`),
  so only a thrown `Parse error` / `Lexical error` counts as rejection: a
  "warn" fixture must throw one; a "clean" fixture must not (it may return
  or throw anything else). Reason: a later Mermaid upgrade that changes the
  grammar fails the oracle instead of silently turning the lint into a
  false-positive source; the run takes about 1-5 s. Rejected: a one-time
  manual probe.

## Constraints

- Advisory only (2781). Keep the existing caps — 8 warnings per source in
  `MermaidWarnings` (`mermaid_lint.go:54`), 16 per `Apply` in
  `changedWarnings` (`:176`) — the diff scope (changed topic bodies, new
  entries), and one issue per diagram (`lintMermaid` returns the first).
- Pure Go, in-memory, no files, subprocesses, or regexp backtracking blowups
  on the write path (performance.md; the existing comment at
  `mermaid_lint.go:16-17`).
- No false positive on any probe-table row marked OK or grammar-pass; every
  rule has at least one parser-confirmed failing fixture (2805, 2806).
- Every rule skips text the parser treats as quoted: `"..."` and
  ``"`...`"`` labels and edge texts, plus `%%` comment lines; and skips
  `classDef`, `class`, `style`, `linkStyle`, `click`, `direction`, and
  `accTitle`/`accDescr` lines.
- Warning text ships to agents: English, project-neutral
  (`ai-docs/manuals/shipped-surface-boundary.md`). Each names the line and
  the fix (usually "wrap the label in double quotes").
- Out of scope: browser feedback and delivery (2780); `<v:mermaid>`
  annotation extraction (`mermaid_lint.go:13-14,47-49`) beyond feeding the
  new rules and keeping line numbers (Phase 1); diagram kinds other than flowchart/graph, sequence, state, and
  ER; Mermaid version upgrades.

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Prior Decisions

- f02cf3b6a (2026-12-03, commit): "Add advisory lint at the existing Apply diff scope, preserving persistence and the shared 16-warning budget." — bearing: constrains
- 1d275cc73 (2026-12-01, commit): "warnings are response-only Outcome data, not board data." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/mermaid_lint.go, mermaid_lint_test.go, proposed mermaid_lint_flowchart.go and testdata/mermaid-lint-oracle.test.cjs plus shared JSON fixtures |
| scope.surface | cross-module | wswhiteboard.Apply warning output reaches internal/mcp/whiteboard_tools.go#L287-L289 |
| scope.new_public_symbol | no | Phase 1 extends existing lintMermaid and MermaidWarnings; no new exported symbol requested |
| scope.new_type_contract | no | Existing Outcome.Warnings string slice; no signature or persisted shape change |
| scope.test_surface | new-files | Proposed testdata/mermaid-lint-oracle.test.cjs and shared JSON; existing mermaid_lint_test.go |
| complexity.reuse_points | confirmed | Read lintMermaid, unbalancedMermaidLine, changedWarnings, Apply and MCP warning emission |
| complexity.side_effect_risk | moderate | More synchronous work in Apply; shared 16-warning budget can suppress schema diagnostics |
| risk.correctness | high | Partial grammar scanner must handle shapes, quoted text, comments, statement boundaries and block nesting without false positives |
| risk.fit | moderate | Rule set settled by (2804)/(2805); (2807) changes existing numbering, which removes blank/comment lines in mermaid_lint.go#L65-L71 |
| risk.test | high | Oracle (2806): stub DOM throws ao.addHook errors on grammar-accepted fixtures, requiring classification |
| risk.security_or_contract | moderate | Agent-visible advisory output changes; preserve write acceptance, warning bounds and zero-I/O write path |

## Phases

### Phase 1: Parser-confirmed lint rules and oracle

Extend `lintMermaid` (an unbalanced line keeps its current message).
Precedence for the one reported issue: per-line checks run line by line in
source order, and the lowest line with any issue wins; within one line the
existing checks (HTML entity, semicolon, unbalanced) run before the new
rules. Diagram-level checks that can only fail at the end (an unclosed
`subgraph`, sequence block, or `{`) run only when the line scan found
nothing, and report the line of the unmatched opener; a stray `end` or `}`
is a per-line issue at its own line. Multi-issue fixtures follow this
order.

Annotation stripping (`mermaid_lint.go:48`) replaces each
`<v:node>`/`<v:edge>`/`<v:scene>`/`<v:beat>` match with as many newlines as
the match contains instead of `""`, so a multi-line annotation does not
shift the line numbers after it (2807).

Flowchart rules may live in a new
`mermaid_lint_flowchart.go` to keep `mermaid_lint.go` small. The
single-line `graph TD; ...` form (`mermaid_lint.go:85-93`) runs the same
flowchart rules on its body, split into statements at `;` outside brackets
and quotes (`A[a;b]` is valid).

Rules (`flowchart`/`graph` unless stated; "label" means an unquoted node
label of any shape — `[ ]`, `( )`, `{ }`, `([ ])`, `[[ ]]`, `(( ))`,
`[( )]`, `{{ }}`, `> ]` — or a subgraph title):

1. A label containing a bracket character `( ) [ ] { }` beyond its own
   delimiters; also a `|...|` edge label containing one.
2. A label containing `"`, `|`, or an `@` directly after a non-space
   character.
3. A `[`-label that opens a slanted shape (`[/` or `[\`) and does not
   close with `/]` or `\]` (2804); no other `/` or `\` warns.
4. Lowercase `end` used as a node id (an edge endpoint or followed by a
   shape opener); `end` alone on a line stays the subgraph terminator.
5. An edge operator the grammar lacks: `->` not preceded by `-` or `.`,
   `=>` not preceded by `=`, and a bare `--` with no closing link
   (`A -- B`). Only text outside labels, `|...|` edge labels, and edge
   texts (`-- text -->`) is scanned (`A[a -> b]`, `A -->|x => y| B` stay
   clean).
6. A statement ending in an edge operator or an edge label (`A -->`,
   `A -->|x|`).
7. `subgraph` / `end` count mismatch across the diagram.
8. `sequenceDiagram`: block openers `loop`, `alt`, `opt`, `par`,
   `par_over`, `rect`, `critical`, `break`, `box` vs `end` lines
   mismatched; a message line (an arrow between two participants) without
   `: text`; the `=>>` arrow typo. A line whose first word is a keyword
   (a block opener, `else`, `and`, `option`, `end`, `Note`/`note`,
   `participant`, `actor`, `activate`, `deactivate`, `autonumber`,
   `title`, `create`, `destroy`, `link`, `links`) is never a message line,
   so `alt A->B ok` and `loop retry->wait` stay clean.
9. `stateDiagram`/`stateDiagram-v2`: a `{` block left open at the end;
   `erDiagram`: a `{` left open or an extra `}`. Only structural braces
   count: a `{` that ends an entity or composite-state header line
   (`NAME {`, `state X {`) and a `}` alone on its line. Relationship
   cardinality markers (`||--o{`, `}|..|{`, `}o--||`), quoted text,
   text after `:`, and `note ... end note` bodies are never counted.

Each message follows the existing `<kind> line N ...` form, with N per
(2807), for example
`flowchart line 3 has brackets inside an unquoted node label; wrap the label
in double quotes`.

Verification:
- Shared fixture file (2806): each `source` is raw Mermaid that the oracle
  feeds to `mermaid.parse` unchanged. It covers every rule with a "warn"
  fixture and every OK / grammar-pass row above with a "clean" fixture;
  single-line `graph TD; ...` sources are fixtures in their own right.
- `mermaid_lint_test.go`: table-driven over the shared fixture file. The Go
  test wraps each fixture in both a fenced ```` ```mermaid ```` block and a
  `<v:mermaid>` view and runs `MermaidWarnings` on each: every "warn"
  fixture yields exactly one warning naming the expected line; every
  "clean" fixture yields none. Go-only cases, kept out of the shared file
  because the parser cannot read them: `<v:mermaid>` sources with
  `v:node`/`v:edge` annotations (clean), including a multi-line annotation
  followed by a "warn" line whose reported number stays correct.
  `TestMermaidWarningsNeverRejectApply` gains a new-rule case that still
  commits.
- Oracle (2806): `node --test internal/wswhiteboard/testdata/mermaid-lint-oracle.test.cjs`
  passes locally (short, per the local-test policy) and on w5090.
- `go test -count=1 ./internal/wswhiteboard -run 'Test(Mermaid|ViewSchema)'`
  and `./internal/mcp -run Whiteboard` on w5090 per the worker verification
  policy.

### Result (4693e60a5) - 2026-12-07

Implemented in `4693e60a5`; independent-review corrections in `82d923f83`.

- Added the nine settled rule families using in-memory Go scanners, with
  compound/slanted shapes, quoted/Markdown labels, free edge texts, metadata,
  semicolon statements, sequence blocks/messages, and structural state/ER
  braces handled separately. Warning precedence now follows source lines,
  including blank/comment/init lines and newlines retained from annotations.
- Preserved advisory write acceptance, authored source, changed-topic/new-entry
  scope, one issue per diagram, the 8/source and shared 16/Apply caps, and the
  existing MCP warning format. Browser feedback and persisted data are unchanged.
- Added 164 raw shared fixtures, consumed through both fenced and view extraction
  in Go and unchanged by the vendored-parser Node oracle. Go-only cases cover
  annotations, same-line balance precedence, caps, and successful Apply commits.
- Decision: split block/sequence handling into `mermaid_lint_blocks.go` beside
  `mermaid_lint_flowchart.go`. Replaced the private balance helper after a
  delegated repo-wide caller/reader audit; no exported signatures changed.
  Compatibility remains T0. Added lint file operations/subprocesses: zero by
  source inspection; runtime state is entirely in memory.

Independent review: one fresh `code-review-lite` pass, artifact
`d5f3d416-01-findings.md` (review cache). No Critical or Minor findings; both
Important findings were fixed in `82d923f83`: completed circle/cross edges no
longer hide chained node labels, and excluded inline accessibility statements
are removed before balance/label checks. Added invalid/valid chained-label and
inline-directive regressions. No re-review, per the allocated lite procedure.

Verification (full outputs read; final remote job `exec_helpline-grumbly-cone`,
w5090 via `sys_lock.sh remote w5090 parallel-run`, exit 0):

- Local and w5090:
  `node --test internal/wswhiteboard/testdata/mermaid-lint-oracle.test.cjs`
  — 165/165 pass (164 fixtures plus grammar-access control), zero skips;
  remote TAP reports `# skipped 0`.
- w5090:
  `go test -count=1 -v ./internal/wswhiteboard -run 'Test(Mermaid|ViewSchema)'`
  — pass, no skips, including every shared fixture through both extractions.
- w5090: `go test -count=1 ./internal/mcp -run Whiteboard` — pass.
  The earlier verbose run (`exec_argue-tweet-grant`) identified six existing
  opt-in skips: `TestWhiteboardBrowserFixture`,
  `TestWhiteboardReopensOldRecreatedPages`, `TestWhiteboardUpdateMeasurement`,
  `TestWhiteboardPanelActionMeasurement`, `TestWhiteboardStoreMeasurement`,
  and `TestWhiteboardCheckpointResetMeasurement`. No new Go test skipped.
- w5090:
  `go test -count=1 -short -race ./internal/wswhiteboard -run 'Test(Mermaid|ViewSchema)'`
  — pass.
- w5090: `GOOS=windows go vet ./internal/wswhiteboard ./internal/mcp` — pass,
  no diagnostics.
- `gofmt` on edited Go files and `git diff --check` — pass.

Unresolved: none.
Omitted: repository-wide/release suites (verification is the ticket's scoped
Go/MCP/oracle gate plus race and vet); visual comparison (no linked reference);
browser feedback changes (out of scope); second review (lite allocation).
