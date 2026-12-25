---
title: "코드 인덱스: 벤더 wsruntime 로더 후처리 우회 P0 수정 (8개 Core98 언어)"
related:
  261225-epic-optimistic-layered-treesitter-symbol-grep: parent epic context (intentionally not set as parent: so this urgent P0 fix lands independently of epic edits)
  261225-feat-code-index-core-and-symbol-grep: landed Slice 1 that introduced the vendored wsruntime and wscodeindex
  261225-feat-fs-grep-hybrid-usage-and-lexical-kinds: Slice 2
  261225-feat-code-index-cpp-rust-3tier-extractor: Slice 3
  261225-feat-code-index-warm-refresh-and-win-v3-verify: Slice 4
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6f3359840d06e113
sage-review-completeness-reviewed: 6f3359840d06e113
completed: 2026-12-25
---

# Code index: route vendored wsruntime grammar loading through the post-decode repairs (8 Core98 languages)

## Background

The code index (`agents-plugin-tool/internal/wscodeindex`) loads grammar blobs
through the vendored runtime module `third_party/gotreesitter-runtime`
(module `github.com/odvcencio/gotreesitter/grammars/wsruntime`). Its
`LoadLanguage` skips upstream's post-decode repair pipeline, so several
Core98 grammars decode into a subtly broken `Language` and parse ordinary
source with ERROR nodes.

Empirical evidence:

- **Office PC Rust benchmark (`p31`)**: Rust Repo 1 (3,322 `.rs` files) shows a
  92.69% parse error rate (3,079/3,322 files), 46,723 ERROR nodes and a ~10x
  slowdown (104.85s parse, +89.1ms for a 1-file edit). This also explains the
  Repo C mystery (83.2s cold, 71% error rate). Rust Repo 2 (24 `.rs` files):
  87.50% error rate (21/24). The result is OS-independent (LF == CRLF).
- **Home Mac live field-diff**: `rust.bin` (113,341 B, SHA256
  `1f00617f5a6cb9106bb3739d6ab8c592772b87b20d232adff9faf1552fa396fd`) is
  byte-identical to the blob in upstream `gotreesitter@v0.59.0`
  (`grammars/grammar_blobs/rust.bin`; re-verified in this worktree's module
  cache). Upstream `grammars.RustLanguage()` passes all 8/8 comment cases with
  `has_error=false`, while `wsruntime.LoadLanguage("rust", data)` fails 7/7
  comment cases (`has_error=true`). The only differences are
  `LexModes[3818..3824]` (no-lookahead `END_OF_NON_TERMINAL_EXTRA` sentinels
  left at `0`) and `ReduceChainHints` (nil vs len 1).

### Root cause (verified against source in this worktree)

- `third_party/gotreesitter-runtime/embedded_loader.go:227` `LoadLanguage(name
  string, data []byte)` calls `gotreesitter.LoadLanguage(data)`, then only
  `AttachLanguageSupport` and `attachBuiltinLanguageRuntimeProfile`.
- Upstream's embedded path (`loadEmbeddedLanguageBase`, `:270`, via
  `decodeEmbeddedLanguage` `:626`) goes through `decodeLanguageBlobData`
  (`:667`), which additionally runs `compactDecodedLanguage`,
  `repairNoLookaheadLexModes` (`:933`), `attachReservedWordsForBlob` (`:696`),
  `repairJavaScriptTypeScriptOptionalChainTokenSymbol` (`:805`),
  `repairDartCollapsedLeafTokenSymbols` (`:832`), `repairDhallUnicodeAnonymousSymbolNames`
  (`:710`) and `attachReduceChainHints` (`:862`). None of these run for
  `LoadLanguage`.
- The only production caller is `internal/wscodeindex/grammar.go:580`
  (`loadGrammarLanguage`, `grammarruntime.LoadLanguage(name, data)`), reached
  from `loadBlob` (`:512`).
- Byte format (verified): `rust.bin` starts with `1f 8b 08` — a
  **gzip-compressed** gob blob (optionally version-enveloped). Both
  `gotreesitter.LoadLanguage` (`load_language.go:21`, gzip + `gob`) and
  `decodeLanguageBlobData(blobName, data)` take the **same compressed `.bin`
  bytes**; neither wants raw/uncompressed data. `grammar.go` reads the file
  verbatim (`readGrammarBlob`, `:545`) and checks its SHA-256 before decoding,
  so the same `data` slice can be passed to either function unchanged.
- The runtime already exports the full pipeline:
  `DecodeAndCertifyLanguageBlob(name, data)` (`embedded_loader.go:656`) runs
  `decodeLanguageBlobData`, sets `lang.Name = name`, then
  `attachExternalScannerForLanguage` and `attachRegisteredExternalLexStates`.
  Its doc comment says tools that load blobs directly should use it so a
  decode-time repair cannot drift from production behavior.
- `javascript_reserved_words_gen.go`, `php_reserved_words_gen.go` and
  `python_reserved_words_gen.go` are all present in the vendored module, so the
  reserved-word sidecar attachment has data to attach for those three.

### Blast radius (8 Core98 languages)

| Language | Repair skipped |
|---|---|
| Rust | `repairNoLookaheadLexModes` + `attachReduceChainHints` |
| Scala | `repairNoLookaheadLexModes` |
| JavaScript | optional-chain repair + reserved-word sidecar |
| TypeScript, TSX | optional-chain repair |
| Python | `attachReduceChainHints` + reserved-word sidecar |
| PHP | reserved-word sidecar |
| Dart | collapsed-leaf repair (`nullable_type`/`?`, `null_literal`/`null`) |

No `.bin` rebuild and no grammar-pack release is needed: the blobs are
correct, only the post-decode step is missing.

### Runtime-profile exposure (verified)

- `builtinLanguageRuntimeProfiles` (`runtime_profiles.go:93-885`) keys a
  profile by language name plus exact blob SHA-256. Comparing it against
  `internal/wscodeindex/SHA256SUMS` (98 `.bin` digests): **37 Core98 blobs
  match a profile by SHA**, including **all 8 affected languages** (rust
  `nativeResultCompatibility`, `:460` = the rust.bin SHA above; scala, javascript,
  typescript, tsx, python, php, dart each carry recovery/GSS/compat flags).
  The other 29: ada, agda, apex, asm, awk, bash, c, c_sharp, cpp, cue, d,
  elixir, enforce, erlang, go, gomod, haskell, html, java, kotlin, markdown,
  objc, perl, powershell, r, ruby, scss, sql, swift.
- The profile is attached only by the unexported
  `attachBuiltinLanguageRuntimeProfile` (`runtime_profiles.go:900`), called
  from `LoadLanguage` (`embedded_loader.go:233`, no repairs) and the embedded
  cache path `loadEmbeddedLanguageBase` (`:270-288`, repairs + scanner +
  profile). `DecodeAndCertifyLanguageBlob` (`:656-664`) does **not** attach
  it, and `AttachLanguageSupport` (`:240`) says profiles "require the
  original blob identity and are attached by LoadLanguage or the embedded
  loader". Switching `loadGrammarLanguage` to `DecodeAndCertifyLanguageBlob`
  alone would therefore drop the profile for those 37 languages, which
  currently receive it.
- The only exported route to repairs **and** profile on caller-supplied
  bytes is the embedded cache: `RegisterBlob` / `RegisterCatalog`
  (`blob_source.go:22`, `:31`; no caller outside `third_party/` today) then
  `Language(name)` (`blob_source.go:64`). That path panics on decode failure
  and keeps the failed `sync.Once` entry until `UnloadEmbeddedLanguage`
  (`embedded_loader.go:409`). Its cache is process-global, keyed by
  `<name>.bin`, and unbounded by default (`embeddedLanguageLimit = -1`, `:159`).
  `loadEmbeddedLanguage` checks a `GOTREESITTER_GRAMMARGEN_BLOB_DIR` override
  first (`:211-218`, `grammargen_blob_override.go:35`).
- Adding an exported helper inside the vendored module is ruled out by the
  guard under Decisions (file count `wantRuntimeGoFiles` plus byte identity,
  `scripts/grammarpack/runtime_test.go:16`, `:69-118`).

## Decisions

- **(67)=a (Owner)**: dedicated urgent P0 bugfix ticket, fast-tracked to
  `ready/` for top-of-queue execution; pure-Go fix, zero `.bin` rebuild;
  multi-language regression tests; cache invalidation so already-corrupted
  blobs re-extract.
- **Do not edit `embedded_loader.go`** (verified, not an owner policy item).
  `scripts/grammarpack/runtime_test.go:69` `TestGrammarRuntimeModuleCommitted`
  requires every copied Go file to be byte-identical to upstream
  (`:87`, `:99`), and `PROVENANCE` pins `embedded_loader.go` at SHA-256
  `0b82252a82c394449bf4582c45b19ee7792194351edea4b35b741584fe81ff7f` (its
  "Transformation" section allows only the four `//go:build` comment wraps).
  `PROVENANCE` is generator output ("DO NOT EDIT"), and its Upgrading step 3
  says to resolve generator stops by explicit decision, "never by editing the
  copies". A local patch would therefore fail that guard and be erased by the
  next `grammarpack -runtime` run. No PROVENANCE patch note is needed because
  the vendored copy stays unmodified.
- **Fix at the call site**: change `loadGrammarLanguage`
  (`internal/wscodeindex/grammar.go:573-587`) so the loaded `Language`
  receives the post-decode repairs **and** keeps its certified runtime
  profile, retaining its panic-to-error recovery and nil-language check.
  The mechanism is (73).
- **(73)=a (Owner)**: load through the exported embedded path. Register the
  SHA-256-verified bytes, then call `grammarruntime.Language(name)` inside
  the existing `recover()`. `third_party/gotreesitter-runtime` stays
  byte-identical. Rejected: `DecodeAndCertifyLanguageBlob` alone, because it
  drops the runtime profile for 37 Core98 grammars. Rejected: landing that
  first and upstreaming a combined loader later, because the regression would
  stay live until upstream lands. Refinements:
  1. **Serialized, immediately unloaded loads.** A package-level mutex in
     `wscodeindex` wraps three steps: register, `Language(name)` inside
     `recover`, and immediate `UnloadEmbeddedLanguage(name+".bin")` for every
     non-SQL language. The embedded cache is keyed `<name>.bin`
     (`embedded_loader.go:270-290`). Unloading leaves returned languages and
     parsers valid (`embedded_loader.go:407-418`). The wscodeindex LRU
     (`grammarKey{name, localDir, cacheDir}`, 16 entries / 32 MiB,
     `grammar.go:64-65`, `:269-276`, `:452-460`) stays the only residency
     owner. Concurrent loaders with different `localDir`/`cacheDir`, as under
     `t.Parallel()`, therefore cannot observe each other's blob.
  2. **Registration retains no bytes.** `RegisterBlob` has no unregister
     API, and its reader map holds one closure per name for the life of the
     process (`blob_source.go:13-27`). Use a `RegisterCatalog` reader
     installed once (`blob_source.go:31-36`; it takes precedence over
     `RegisterBlob`, `:53-56`, and nothing else registers one). It serves
     only the bytes of the load in flight, plus the live SQL bytes below,
     and returns "not registered" for every other name. Blob bytes then never
     outlive their users. Pass a nil `canonical`. `canonicalLanguageName`
     (`embedded_loader.go:254-268`) feeds the runtime-profile lookup
     (`runtime_profiles.go:904`) and scanner lookup, so nil keeps today's
     lowercased names, and any other mapping could silently drop profiles.
     The reader runs synchronously inside `Language(name)` while the load
     mutex is held (`blob_source.go:49-56`). It also runs from scan-time
     `SqlLanguage()`, where no mutex is held. Its state therefore uses its
     own lock or an atomic, never the load mutex, because `sync.Mutex` is not
     reentrant.
  3. **SQL exception.** `SqlExternalScanner.Scan` is the only vendored
     scanner that re-fetches its language during a scan, via `SqlLanguage()`
     -> `loadEmbeddedLanguage("sql.bin")` (`sql_scanner.go:177-182`,
     `blob_source.go:73-75`). `grammarLoader.language` hands out `*Language`
     with no user tracking (`grammar.go:422-426`), and parse workers run
     outside `l.mu` (`indexer.go:306-332`). Unloading on eviction alone would
     therefore make a parse that is still running miss the cache. The
     runtime would then cache a failed `sync.Once` entry
     (`embedded_loader.go:272-285`), and every later SQL scan and
     `Language("sql")` would panic. That last panic becomes `errGrammarDecode`
     → `grammarPartial` with no refetch (`grammar.go:492-496`, `:535-539`).
     So SQL residency is package-level, because the catalog and embedded
     cache are process-global and tests build several loaders via
     `newGrammarLoaderWith`. Keep the verified `sql.bin` entry and its bytes
     registered while any SQL `Language` is in use: a live `sql` key in any
     loader, or a caller still holding a handed-out SQL `Language`. Take the
     lease or refcount inside `grammarLoader.language` (`grammar.go:401`)
     under `l.mu`, in the same step as the LRU hit or `remember`, not at
     parse time. A refresh looks the language up once and caches it in
     `r.langs` for the whole run (`indexer.go:122-131`). The producer then
     copies it into every `parseJob`, and a worker parses it later
     (`indexer.go:393`, `:472`, `:558-567`). The holder releases the lease
     when it drops the `Language`: for a refresh, when the run ends,
     including the cancel and error paths. `refresher.language`
     (`indexer.go:127`) is today the only non-test caller of
     `loader.language`. Any future caller that receives `sql` must release
     it the same way. Call
     `UnloadEmbeddedLanguage("sql.bin")` and drop the served SQL bytes only
     when that count reaches zero, and immediately on decode failure. Two
     live `sql` keys with different bytes must not share the cached
     `sql.bin` entry: serialize them, for example by refusing a second
     distinct SQL blob while one is in use and retrying after release.
     Either way, no scan may ever see a different blob's `Language`.
  4. **Env override fails closed.** `loadEmbeddedLanguage` prefers
     `$GOTREESITTER_GRAMMARGEN_BLOB_DIR/<name>.bin` over registered bytes
     (`embedded_loader.go:211-218`, `grammargen_blob_override.go:74-80`).
     When `strings.TrimSpace` of that variable is non-empty, matching the
     runtime's own check (`grammargen_blob_override.go:75`),
     `grammarLoader.language` returns a distinct error that names the
     variable. It does so before `resolve`/`loadBlob`, so no `startFetch`
     pack download is triggered (`grammar.go:492-501`, backoff `:61-62`), and
     it never calls `Language(name)`. The early return carries a non-empty
     status, so the per-refresh summary still writes the error into notes
     (`snapshot.go:303-311`). A whitespace-only value is ignored. An
     unverified file therefore cannot bypass the Core98 SHA-256 check. Blast
     radius: while the variable is set, all 98 grammars degrade to Tier 3.
     The error must reach `index_status` and notes on both the LocalDir and
     cache paths with its own message, not the "verified grammar failed to
     load" `errGrammarDecode` text (`grammar.go:466-475`, `:492-496`).
  5. **Supersedes** epic (24)=b in part ("never the panicking
     `grammars.XLanguage()` / poisoned `sync.Once`"). `recover()` contains
     the panic, and `UnloadEmbeddedLanguage` clears the failed `sync.Once`
     entry. The errors-as-values contract of `loadGrammarLanguage` is
     unchanged.
- **Compatibility tier**: `wscodeindex` / `code-index.sqlite` is unreleased
  (`0.57.0-dev`; absent from official `v0.56.2`), so this is T0-transparent.
  Bumping `extractorVersion` is also T0-transparent (`release-compatibility.md`
  Row 88, cited by row number): `storeSchemaVersion = 1`
  (`store.go:24`) is unchanged and rows with another parser version are
  garbage-collected by `gc.go:163`.
- **Cache invalidation**: bump `extractorVersion` from `extractor-v1` to
  `extractor-v2` (`store.go:28`). `parserVersionPrefix` (`store.go:32`) embeds
  it, so every previously stored row for every language no longer matches the
  current prefix, is re-extracted on next refresh and is GC'd afterwards.
  `store_test.go:156-160` references the constant, not a literal, so no literal
  needs changing there; the stale-version fixtures `extractor-v0` in
  `gc_test.go:115`, `integrity_test.go:226` and `query_test.go:353` stay valid.

## Constraints

- Follow the `AGENTS.md` Implementation Conventions manuals:
  `ai-docs/manuals/shipped-surface-boundary.md`,
  `release-compatibility.md`, `performance.md` and `testing.md`.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Zero `.bin` regeneration; no vendored-module edits (guard above).
- `CGO_ENABLED=0` cross-builds must pass for `darwin/arm64`, `linux/amd64` and
  `windows/amd64`.
- No new resident processes.
- New or modified tests use the unified wait criteria (`testing.md`); no new
  sleeps or raw timers.
- Static guards stay green: `TestSelfSpawnGuard`, `TestThreeProcessLiveGuard`,
  `TestWindowsTestStaticGuards`, `TestTestwaitRatchet`, plus
  `TestGrammarRuntimeModuleCommitted`.

## Prior Decisions

- 261225-epic-optimistic-layered-treesitter-symbol-grep (2026-12-25, Decisions (24)=b): "Runtime loads verified blobs via errors-as-values grammarruntime.LoadLanguage(name, data) (never the panicking grammars.XLanguage() / poisoned sync.Once)" — bearing: constrains
- 261225-feat-code-index-core-and-symbol-grep (2026-12-25, Decisions (24)=b): "errors-as-values grammarruntime.LoadLanguage(name, data) ... Rejected: ... panicking grammars.XLanguage()" — bearing: constrains
- 261203-research-ws-code-review-graph-go-port-and-roi (2026-12-25, Runtime trap): "Use the errors-as-values grammarruntime.LoadLanguage(name, data) (:227) or RegisterCatalog after verifying the local SHA-256" — bearing: supports
- fd86c7ac80 (2026-12-25, commit): "Cache key = (name, cleaned LocalDir, cache dir) rather than per-resolved-file: a hit needs no stat on the hot path, and duplicate decode only happens across differing configs, still bounded by the 16-" — bearing: constrains
- 0df583147e (2026-12-25, commit): "parserVersion = gotreesitter@<ver>+extractor-v1+<lang>, so identical bytes at .ts/.js paths get separate blob rows." — bearing: supports
- 779827b483 (2026-12-25, commit): "Files that build without tags are byte-identical copies." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wscodeindex/grammar.go, store.go, extract_test.go, grammar_test.go or grammar_guard_test.go |
| scope.surface | internal | loadGrammarLanguage and extractorVersion are unexported in internal/wscodeindex; (73) adds process-global grammarruntime RegisterCatalog and embedded-cache use |
| scope.new_public_symbol | no | fix is at the unexported call site; no exported wscodeindex symbol planned |
| scope.new_type_contract | no | no new types; storeSchemaVersion = 1 unchanged at store.go:24 |
| scope.test_surface | existing | extract_test.go:298 TestExtractParseErrorsDegradeToCandidates, grammar_test.go:51 reads real blobs from the gotreesitter v0.59.0 module cache, store_test.go:160 |
| complexity.reuse_points | confirmed | exported DecodeAndCertifyLanguageBlob embedded_loader.go:656, Language blob_source.go:64, RegisterCatalog blob_source.go:31, UnloadEmbeddedLanguage embedded_loader.go:409 |
| complexity.side_effect_risk | high | loader change affects all 98 grammars and 37 SHA-matched runtime profiles; process-global catalog and embedded cache; extractor-v2 forces re-extraction of every stored row |
| risk.correctness | high | repairs plus profile parity across 98 grammars; SQL scan-time self-lookup must survive LRU eviction |
| risk.fit | moderate | (73) partially supersedes epic (24)=b; process-global name-keyed cache vs grammarKey name localDir cacheDir at grammar.go:269-276 needs the serializing mutex |
| risk.test | moderate | needs upstream comparison per language using module-cache blobs; Office PC benchmark is post-landing and manual |
| risk.security_or_contract | moderate | code-index.sqlite is unreleased so T0 per release-compatibility.md Row 88; GOTREESITTER_GRAMMARGEN_BLOB_DIR must fail closed so it cannot bypass SHA verification at grammargen_blob_override.go:74-80 |

## Phases

### Phase 1: Route wsruntime.LoadLanguage through post-decode repairs, add 8-language regression tests, and invalidate stale cache

**Goals**

1. `loadGrammarLanguage` produces a `Language` equivalent to upstream's
   embedded-path result for all 98 grammars, with post-decode repairs,
   scanner and lex-state attachment, and the certified runtime profile, using
   the (73)=a mechanism.
2. Rust, Scala, JavaScript, TypeScript, TSX, Python, PHP and Dart parse with
   the repairs applied, and their runtime profiles stay attached.
3. Stale rows written under `extractor-v1` are re-extracted.
4. Global grammarruntime state stays isolated and bounded. Non-SQL entries
   are unloaded immediately. `sql.bin` stays resident only while an SQL
   lease or refcount is held, per (73)-3. Only verified bytes are served,
   and the env override fails closed.

**Files**

- `agents-plugin-tool/internal/wscodeindex/grammar.go` (`loadGrammarLanguage`,
  `:573-587`; the package-level load mutex and `RegisterCatalog` reader;
  `grammarLoader.language` `:401` for the SQL lease handout and the env guard
  ahead of `resolve`; SQL unload hooks in `remember`/LRU eviction `:452-460`
  and on key switch)
- `agents-plugin-tool/internal/wscodeindex/indexer.go` (`refresher.language`
  `:122-131` and the refresh teardown release the SQL lease taken at
  handout, including the cancel and error paths; parse workers `:306-332`)
- `agents-plugin-tool/internal/wscodeindex/store.go` (`extractorVersion`,
  `:28`)
- `agents-plugin-tool/internal/wscodeindex/extract_test.go` (Rust/Scala/JS/TS/
  TSX/Python/PHP/Dart regression tests; add near
  `TestExtractParseErrorsDegradeToCandidates`, `:298`)
- `agents-plugin-tool/internal/wscodeindex/grammar_guard_test.go` or
  `grammar_test.go` (post-decode field assertions)
- `agents-plugin-tool/internal/wscodeindex/store_test.go` only if a literal
  turns out to depend on `extractor-v1`
- `ai-docs/manuals/release-compatibility.md` Row 88 (cite by row number):
  record the loader-path change and `extractor-v2` as T0. Refresh only the
  `wscodeindex/grammar.go` anchors this change shifts.

**Verification**

- Rust 8-case comment suite — `//`, `///`, `//!`, `/* */`, `/** */`, trailing
  `//`, comment inside `{ /* */ }`, mid-file `//` — each yields 0 ERROR
  nodes (`has_error=false`), and `fn`/method symbols are still extracted from
  the same source. The test fails against the pre-fix `LoadLanguage` (7/7 of
  the cases error without the fix).
- Scala: a non-terminal-extra case parses without ERROR. Use a Scala 3
  `//> using ...` directive inside a comment, i.e. `using_directive` inside
  `comment`, per the `repairNoLookaheadLexModes` heuristic note at
  `third_party/gotreesitter-runtime/embedded_loader.go:920-932`.
- JavaScript, TypeScript and TSX: `a?.b` / `a?.[0]` / `a?.()` parse cleanly
  and the synthetic `?.` symbol exists once.
- Python, JavaScript and PHP: reserved-word sidecar attached (keyword-named
  identifiers in reserved-word contexts parse without ERROR); Python
  `ReduceChainHints` has len 1 and a Python source ending a statement at
  `_newline` parses cleanly.
- Dart: `nullable_type` / `null_literal` sources parse cleanly and the
  collapsed-leaf symbols `?` and `null` exist.
- Post-decode field assertions on the loaded `Language`: Rust `LexModes[3820]`
  holds the no-lookahead sentinel (non-zero value, was `0`) and
  `len(ReduceChainHints) == 1`; compare against upstream
  `grammars.RustLanguage()` for `LexModes[3818..3824]` and `ReduceChainHints`.
- Runtime-profile parity for all 37 profiled Core98 grammars (list under
  Runtime-profile exposure). For each one, the profile-written fields of the
  loaded `Language` equal those of `grammarruntime.LoadLanguage(name, data)`,
  which attaches the profile. Compare scalar and policy fields such as
  `NativeResultCompatibility`, `ConflictPolicies`, the `*Certified` flags,
  `ExternalScannerFullParseRetryPolicy`, `FullParseAcceptedErrorRetryProfile`,
  and `SmallSourceReuseShadowArtifact`. The repair-written fields
  (`LexModes`, `ReduceChainHints`, `ReservedWords`, `SymbolNames`) equal those
  of `DecodeAndCertifyLanguageBlob(name, data)`, except a field the profile
  itself rewrites, which must equal the `LoadLanguage` value instead. For the
  other 61 grammars,
  every compared field equals the `DecodeAndCertifyLanguageBlob` result.
- Isolation and residency: after each non-SQL load, the loaded count from
  `EmbeddedLanguageCacheStats()` does not grow (only `sql.bin` may remain), and
  the catalog reader serves nothing once the load returns. Parallel loads
  (`t.Parallel()`) of the same name from two different `localDir` blobs
  each return the `Language` decoded from their own bytes.
- A decode failure under the new path returns an error, not a panic. The
  failed entry is unloaded, and a later load with valid bytes succeeds.
- SQL: parsing a `.sql` source that drives `SqlExternalScanner.Scan`
  (dollar-quoted body) succeeds without panic. Evicting `sql` from the LRU
  in two windows causes no panic and leaves `sql.bin` usable: (i) after
  `loader.language` hands out SQL but before a worker starts parsing, and
  (ii) while another goroutine is parsing a dollar-quoted `.sql` file. Once the last
  SQL user releases, `sql.bin` is unloaded and no SQL bytes remain served.
  A re-load followed by a parse then succeeds. Two loaders with distinct
  `sql` keys never parse against each other's blob.
- Env guard: with `GOTREESITTER_GRAMMARGEN_BLOB_DIR` set (`t.Setenv`, no
  `t.Parallel`) to a directory holding a different `rust.bin`, loading
  `rust` returns the distinct env-guard error, not `errGrammarDecode`. It
  never yields the override language, and no grammar fetch starts. A whitespace-only value does not
  trigger the guard.
- Example sources for the Python, JavaScript, PHP and Dart checks are the
  implementer's choice. Each is accepted only if it errors under the
  pre-fix `LoadLanguage` path and parses cleanly under the new path.
- `store_test.go` passes with `extractor-v2`; a fixture row stored under
  `extractor-v1` is not matched by `parserVersionPrefix` and is re-extracted.
- `go test -race ./internal/wscodeindex/...` and
  `go test ./scripts/grammarpack` pass (the latter proves the vendored module
  is still byte-identical), `go vet` clean, `CGO_ENABLED=0` `go build` for
  `darwin/arm64`, `linux/amd64`, `windows/amd64`, and the static guards listed
  under Constraints pass.
- Post-landing follow-up, not a Phase 1 completion gate: re-run the Office PC Rust benchmark and confirm the Repo 1
  parse error rate drops from 92.69% to ~0% and the 104.85s parse time
  returns to the Go-comparable range.

### Result (19ebbe2f9c) - 2026-12-25

**Landed** (range `cdb516b296..19ebbe2f9c`):
- `649e3a4985`: new `wscodeindex/grammar_runtime.go`. It implements (73)=a:
  - A `RegisterCatalog` reader (nil `canonical`) serves only the in-flight blob plus the resident SQL bytes. It reads atomics only.
  - Every non-SQL load runs register, then `Language(name)` inside `recover`, then `UnloadEmbeddedLanguage`, all under one package mutex.
  - SQL keeps a refcounted residency: one lease per LRU entry and one per handout. The last release unloads `sql.bin` and drops its bytes. A different SQL blob is refused while one is resident (`errGrammarSQLBusy`); no miss is recorded and no fetch starts.
  - `grammarLoader.language` became `lease`, which also returns `release`. The 3-return wrapper is test-only. The refresher releases its leases in a `defer` placed after the pipeline joins its workers.
  - A non-blank `GOTREESITTER_GRAMMARGEN_BLOB_DIR` fails closed (`errGrammarBlobDirOverride`, status partial) before any resolve or fetch, LRU hits included.
  - `extractor-v1` became `extractor-v2`.
  - The vendored module is untouched.
- `7a6541998b`: Row 88 records the embedded-path load and `extractor-v2` as T0.
- `b0db72e602` and `94353883f4` (test leaves): regression tests, a profile-parity test across 98 grammars (37 detected as profiled), residency, SQL-window, refresh-lease and env-guard tests, and the extractor-v1 staleness test.
- `19ebbe2f9c` (review Minor repairs): adds the `grammarLoadRefused` helper and corrects the lease-status and residency comments.

**Verification**:
- `go test -count=1 ./internal/wscodeindex/...`: ok, 39s.
- `go test -race -run '^(TestGrammar|TestSnapshot|TestManager|TestIntegration)'`: ok, 159s, no DATA RACE.
- After the repair commit: `go vet` is clean and the focused run `^(TestGrammar|TestExtract|TestStore)` is ok.
- `go test ./scripts/grammarpack`: ok, so the vendored copy is still byte-identical.
- `CGO_ENABLED=0 go build ./...` for darwin/arm64, linux/amd64 and windows/amd64: ok.
- `TestSelfSpawnGuard`, `TestThreeProcessLiveGuard`, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`: ok.
- Rust: all 8 comment cases are clean after the fix and all 8 error before it. `LexModes[3818..3824]` are repaired and `ReduceChainHints` has length 1.
- The residency tests were mutation-checked: 6 injected faults, each caught.

**Decisions and deviations**:
- Upstream reference: the tests compare against `DecodeAndCertifyLanguageBlob`, the byte-identical copy of the vendored pipeline, instead of `grammars.RustLanguage()`. Importing the aggregate package would embed every blob and break the lean-import guard.
- Python, PHP, Dart and TypeScript: no source errors before the fix and parses cleanly after it, because these repairs add C-parity tables and symbols. The tests pin the repaired tables and the reserved-word C-parity cases instead.
- Remaining upstream divergence: TS/TSX `x ?.5 : 1;` still errors.
- Dart `null` was already present in the blob.
- Stale expectations updated: the python and javascript cases in `TestExtractParseErrorsDegradeToCandidates`.
- Review: full scope (correctness, fit, test and performance, all at large) over `cdb516b296..94353883f4`. All four were clean, with 0 Critical, 0 Important and no escalation.

**Follow-ups (not fixed here)**:
- JS unclosed-brace extraction regression. A source such as `function open() {\n  if (x) {\n...` now recovers through MISSING nodes into `program > expression_statement > function_expression`. No ERROR node remains, so `extract` yields 0 symbols, where it used to yield t2 candidates. This needs extractor handling of MISSING-node recovery (Slice 2/3 territory).
- Deferred review Minors:
  - The parity test's 37-count assertion breaks when a single subtest is selected with `-run`; it also does not pin the profile names or `Language.Name`.
  - Window (ii) overlap is best-effort.
  - Some secondary SQL handouts are released inline instead of through `t.Cleanup`.
  - The cancel-path test cannot detect a release that happens before the workers join.
  - The residency tests duplicate the flat-write helper, and one `lease` call drops its `release`.
  - The env guard runs before the `closed` check.
  - The process-global intern-pool heap delta is unmeasured (capped upstream).
  - Non-SQL decodes are serialized across clones and the wait ignores ctx.
- Post-landing: re-run the Office PC Rust benchmark (from the Verification section above).
