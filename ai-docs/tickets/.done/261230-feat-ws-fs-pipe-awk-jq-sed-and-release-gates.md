---
title: "읽기 전용 텍스트 파이프라인 도구 (ws/fs.pipe) 2부 — awk·jq·읽기 전용 sed 확장 및 릴리스·사이즈 게이트"
blocked-by:
  - 261230-feat-ws-fs-pipe-core-engine-and-mcp-tool
related:
  261230-feat-ws-fs-pipe-core-engine-and-mcp-tool: Part 1 core engine, virtual FS, budget, and ExtensionBuiltin hook prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: acb9ab8256aa99d1
sage-review-design-reviewed: acb9ab8256aa99d1
promoted: 2026-12-30
completed: 2026-12-31
---

# Sandboxed Read-Only Text & File Pipeline Tool (ws/fs.pipe) Part 2 — awk, jq, Read-Only sed, and Release Gates

## Background

Part 1 (`261230-feat-ws-fs-pipe-core-engine-and-mcp-tool`; pending implementation) delivers the pure-Go `ws/fs.pipe` engine, AST/virtual-FS guards, 16 core builtins, and the shared `ExtensionBuiltin` hook. Real-world exploration one-liners also heavily rely on `awk` (column extraction/aggregation), `jq` (JSON filtering/projection), and `sed` (line range/regex slicing).

The Go 1.23.12 PoC spike (Owner `(10718)=a`, `(10726)=a`, panel `p810`) validated `goawk@v1.34.0`, `gojq@v0.12.17`, and a custom cancellable read-only `sed` (rejecting `rwtodd/Go.Sed`) with zero OS spawns and bounded cross-target `ws-mcp` binary deltas (`+1.94..+2.17 MiB` combined with Part 1 across all 6 OS/arch targets). This Part 2 ticket registers those three extensions on Part 1's hook, updates `THIRD_PARTY_NOTICES.md`, and verifies cross-target binary size and security gates.

## Decisions

- **Compatibility — T0 transparent against `v0.57.1` (row #158).** Interpreter registration uses the existing opt-in `fs.pipe.enabled` gate, which defaults to `false`. No new tool, argument, config field or persistent data format is introduced.
- **(10738)=a — Pragmatic stock-interpreter budget contract (no upstream forks):** Use stock `goawk@v1.34.0` and `gojq@v0.12.17` without upstream forks; enforce bounded input/output/open-file/context-cancellation/heap-watchdog budgets through Part 1's shared hook and explicitly document that stock `goawk`/`gojq` do not expose per-VM step/memory quotas. *Rejected:* forking `goawk`/`gojq` for per-VM allocation/step instrumentation.
- **(10768)=a — Complete the 19-builtin PoC target set (`awk`, `jq`, custom read-only `sed`):** Add `awk`, `jq`, and custom cancellable read-only `sed` (rejecting `rwtodd/Go.Sed`) via Part 1's extension hook; keep tool description concise and defer playbook prompt rewrites until after dogfooding. *Rejected:* omitting `awk`/`jq`; adopting `rwtodd/Go.Sed`.
- **(10776)=ok — Shared cross-engine resource limits & Part 1 -> Part 2 extension-hook contract:** Shared with Part 1: Part 2 `awk`/`jq`/`sed` must plug into Part 1's `ExtensionBuiltin(ctx, vfs, stdin, stdout, stderr, budget, argv, env)` contract so virtual read-only FS, `fsProtection`, open-file cap (`64`), input (`16 MiB`) / output (`64 KiB`) caps, sanitized env, deadline cancellation, and heap watchdog apply identically across all 19 builtins. *Rejected:* ad-hoc per-builtin wiring. Clarified by Owner (10797)=a: add explicit argv and sanitized env alongside the original shared service inputs.
- **(10777)=ok — Part 2 interpreter semantics (goawk, gojq, custom sed):** Configure `goawk@v1.34.0` with `FileSystem` bound to the shared virtual read-only FS, `NoExec: true`, `NoFileWrites: true`, `RawNewlineMode` for cross-OS LF parity, and a visible bounded sanitized `getline`-denial diagnostic preserving `getline` return semantics; run `gojq@v0.12.17` with context cancellation and bounded JSON input/output; implement custom cancellable read-only `sed` with `4 MiB` line/pattern cap, `100,000` instruction/branch limit, and explicit rejection of write (`w`/`W`), execute (`e`), file-read (`r`/`R`), and hold-space (`h`/`H`/`g`/`G`/`x`) commands with clear unsupported-subset diagnostics. *Rejected:* permissive `goawk` defaults or `rwtodd/Go.Sed`.
- **(10779)=ok — 2-ticket implementation split & dependency order:** Shared with Part 1: Part 2 depends on Part 1 (`blocked-by: [261230-feat-ws-fs-pipe-core-engine-and-mcp-tool]`) on branch `docs/ws-fs-pipe-tickets-261230` — cites `ticket-conventions`, `### Risk Rubric`, and active parallel worktree mode. *Rejected:* promoting before Part 1 or inferring unresolved queue items.

- **(10798) — Per-ticket dependency notice ownership:** Part 1 imports/regenerates/checks mvdan.cc/sh/v3 and its new transitive dependencies before landing; this ticket owns newly added goawk/gojq/transitives and retains prior coverage. Both stages update checked-in notice metadata, root notices and the generated Dashboard gzip. Auto-confirmed announced reviewer correction; cites 65afd9e88a and .github/workflows/ws-mcp-ci.yml#L253-L258. *Rejected:* using Part 2 to repair a red Part 1 notice gate.
- **(10800) — Visible cap failures and bounded denial diagnostics:** Stop on sed line/pattern/instruction or jq input caps with a visible bounded failure using Part 1's confirmed (10795)/(10796) failure mapping; never silently truncate input or claim malformed partial JSON as success. Deduplicate repeated denied-path AWK diagnostics and report a bounded occurrence count within the shared 64 KiB combined output limit. Document legitimate over-cap inputs/scripts as rejected cases. Auto-confirmed technical reviewer clarification. *Rejected:* silent cap failures or one diagnostic per iteration in a tight denied-getline loop.
- **(10801) — Separate stock interpreter errors from file-getline values:** Verify NoExec/NoFileWrites interpreter errors independently from VFS-denied file getline, whose AWK -1 value must remain observable alongside a sanitized diagnostic; do not require command-pipe NoExec failures to behave like ordinary denied file getline. Auto-confirmed technical reviewer clarification; validate against the pinned stock implementation when dependencies land. *Rejected:* tests that demand -1 for every NoExec denial or a fork to force that result.
- **(10802) — Combined release-size baseline:** Measure the approximate +2.5 MiB ceiling for the combined Part 1 plus Part 2 feature against an equivalent pre-Part-1 build for each of the six targets, using the same toolchain and stripping/linker settings. Historical PoC numbers remain provenance, not replacement measurements. Auto-confirmed technical reviewer clarification. *Rejected:* treating +2.5 MiB as an additional Part 2-only allowance.

- **(10795)=a — Shared admission/runtime failure matrix:** Pre-execution invalid schema/args, invalid or split-base cwd, AST/fd rejection, authority/config-resolution refusal and pre-open/admission handle-verification failure return MCP isError and throw in ws/do. Started-pipeline reach/fsProtection/opened-handle denials, sed/jq input/line/pattern/instruction cap failures, timeout and GC-confirmed heap cancellation return normal JSON with non-zero exit_code, bounded output and structured diagnostics. *Rejected:* values for all operational failures with throws limited to malformed schema.
- **(10796)=ok — Shared structured diagnostics:** Carry Stage 1 (10761)/(10790)=a keyed separate diagnostic blocks and independent ws/do multi-call aggregation through all extensions, distinct from interpreter stderr and optional warnings[], following (10795).
- **(10797)=a — Additive hook clarification under (10776):** Receive explicit argv and sanitized env alongside ctx/vfs/stdin/stdout/stderr/budget. *Rejected:* replacing the inputs with a single Invocation/request struct.

## Constraints

- Compatibility tier: T0 transparent (behind Part 1's opt-in `fs.pipe.enabled` default `false`).
- Zero OS process spawns (`goawk` `NoExec: true`, `NoFileWrites: true`; no `system()` or command-pipe `getline` execution; no `sed` `e`/`w`/`W`/`r`/`R`).
- Regenerate and verify `THIRD_PARTY_NOTICES.md` via `agents-plugin-tool/scripts/generate-third-party-notices.py` for Go modules newly added by Part 2 (`goawk`, `gojq`, and their new transitive licenses), retaining Part 1's already-landed `mvdan.cc/sh/v3` coverage, matching CI checks in `.github/workflows/ws-mcp-ci.yml`.
- Verify cross-target binary size deltas remain bounded within the PoC budget (~`+2.5 MiB` combined Part 1 + Part 2 ceiling against the equivalent pre-Part-1 baseline across Linux/Darwin/Windows amd64/arm64) via `agents-plugin-tool/scripts/build-release-assets.sh` / cross-compile check.
- Matching manuals (read before editing matching paths):
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/third-party-notices.md.gz)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/third-party-notices.md.gz)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/third-party-notices.md.gz)

## Implementation Evidence

- Relations: Part 1 `261230-feat-ws-fs-pipe-core-engine-and-mcp-tool` is an unimplemented member of this promotion batch with no Phase 1 Result. Its shared `ExtensionBuiltin`, virtual FS and budget contract is specified by (10776) and Phase 1 (see `261230-feat-ws-fs-pipe-core-engine-and-mcp-tool`, Phase 1) (pending 261230-feat-ws-fs-pipe-core-engine-and-mcp-tool).
- The proposed engine package and interpreter dependencies are absent from this checkout: `rg --files agents-plugin-tool/internal | rg '/wsfspipe/'` returned no matches; `rg -n 'wsfspipe|fs_pipe|fs[.]pipe|mvdan.cc/sh|goawk|gojq' agents-plugin-tool/go.mod agents-plugin-tool/internal/mcp agents-plugin-tool/internal/wsdo` returned no matches on 2026-12-30. The pinned versions and size figures are historical Go 1.23.12 PoC evidence under (10718)=a / (10726)=a, baseline HEAD 317dd450d3, whiteboard panels p810/p814; see Part 1 Implementation Evidence for all six deltas. They are not a landed implementation or post-implementation release result.
- Notice generation reads checked-in metadata (`agents-plugin-tool/scripts/generate-third-party-notices.py#L1-L12`, `#L454-L457`, `#L1071-L1083`); missing dependency metadata is an error. Local cache import is the generator's explicit `--import` mode; CI uses `--check` (`.github/workflows/ws-mcp-ci.yml#L253-L257`). The notice metadata directory is `agents-plugin-tool/third_party/notices/`.
- The release script is `agents-plugin-tool/scripts/build-release-assets.sh`, not a root `scripts/` file. It checks notices at line 74, builds with `CGO_ENABLED=0`, `-trimpath` and release linker flags at lines 90-103, and enumerates Darwin/Linux/Windows amd64/arm64 at lines 106-111. No release build or size measurement was run for this ticket.
- Stage 1 is the transitive read-confinement prerequisite through Part 1. Its structured diagnostic and failure/omission contracts remain defined in `261230-feat-fs-read-confinement-for-subagents` Decisions (10784)-(10790) and Phase 1; Part 2 receives those services through the Part 1 hook.
- The retired umbrella idea is `ai-docs/tickets/.dropped/261230-feat-ws-fs-pipe-sandboxed-text-pipeline.md`, closed by `6f0cf0f4e65d0da4b5560413cb591bb356b30b31`.

## Prior Decisions

- 261230-feat-ws-fs-pipe-core-engine-and-mcp-tool (2026-12-30, Decisions): "Shared cross-engine resource limits & Part 1 -> Part 2 extension-hook contract" — bearing: constrains
- 6f0cf0f4e6 (2026-12-30, commit): "261230-feat-ws-fs-pipe-sandboxed-text-pipeline: moved idea -> .dropped" — bearing: supports
- 261225-feat-oss-third-party-notices-and-about-ui (2026-12-25, commit 65afd9e88a): "CI and release only run --check; regeneration reads checked-in metadata" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 adds three builtin implementations/tests and changes Go module metadata, agents-plugin-tool/third_party/notices/ and THIRD_PARTY_NOTICES.md. |
| scope.surface | cross-module | Part 1 ExtensionBuiltin hooks connect new engines to shared VFS/budgets and existing MCP/Code Mode invocation; release/licensing scripts cover packaged binaries. |
| scope.new_public_symbol | no | Phase 1 extends the same ws/fs.pipe and ws.fs_pipe entrypoints; no additional MCP tool or config key is specified. |
| scope.new_type_contract | no | Phase 1 consumes Part 1's ExtensionBuiltin and result contracts rather than declaring another exported interface or wire shape. |
| scope.test_surface | new-files | New awk/jq/sed and mixed pipeline security/cancellation tests are specified by Verification; no engine package or feature tests exist yet. |
| complexity.reuse_points | unconfirmed | ExtensionBuiltin and virtual FS reuse is specified by Part 1 (10776), but the prerequisite engine/hook has not landed; notice generator and six-target release script exist. |
| complexity.side_effect_risk | high | New interpreters execute in the daemon process under the shared watchdog and cooperative cancellation; Phase 1 Verification includes recursive/infinite jq and awk cancellation. |
| risk.correctness | high | AWK getline return behavior, sanitized diagnostics, jq context iteration and custom sed addressing/substitution/caps must compose under a common budget; (10777) and Verification. |
| risk.fit | moderate | The three engines must conform to the pending Part 1 hook and settled stock-interpreter limits; (10738), (10776), (10777). |
| risk.test | high | New engine/subset/cancellation and mixed-pipeline confinement coverage plus six-target binary-size and notice parity measurements are required; no new measurements are present. |
| risk.security_or_contract | high | File/command execution denials and shared confinement must survive language-specific access paths; Phase 1 and (10777) require NoExec, NoFileWrites and explicit sed denials. |

## Phases

### Phase 1: Register awk, jq, and custom cancellable read-only sed + third-party notices & release gates

Implement and register the three remaining builtins on Part 1's `ExtensionBuiltin(ctx, vfs, stdin, stdout, stderr, budget, argv, env)` hook, with explicit argv and sanitized env per (10776)/(10797):
- **`awk` (`goawk@v1.34.0`):** Wire `FileSystem` to Part 1's virtual read-only FS, enforce `NoExec: true`, `NoFileWrites: true`, `RawNewlineMode`, context cancellation, capped stdin/stdout/stderr, and sanitized bounded `getline`-denial diagnostic (never leaking raw protected host paths while preserving AWK `getline` return value semantics).
- **`jq` (`gojq@v0.12.17`):** Run via `gojq.Parse` / `Compile` / `RunWithContext` over bounded JSON input streams (`16 MiB` cap) and capped output (`64 KiB`), with zero host env/file access (disable any module loader outside virtual FS).
- **`sed` (custom cancellable read-only implementation):** Support common read-only editing/filtering (`-n`, `-e`, `-E`/`-r`, address ranges, `p`, `d`, `q`, `s///[gipN]`, `y///`, `=`, `n`, `!` negation, `/regex/`), enforce `4 MiB` line/pattern cap and `100,000` instruction/branch cap, check `ctx.Err()` cooperatively, and fail cleanly with explicit unsupported-subset diagnostics on `w`/`W`/`e`/`r`/`R` and hold-space (`h`/`H`/`g`/`G`/`x`) commands.
- **Historical bypass vector 7:** The rejected `rwtodd/Go.Sed@v0.0.0-20250326002959-ba712dc84b62` performed direct host file I/O; custom sed replaces that implementation entirely. Its historical >2.8-second rows, non-cancellable branch loops and goroutine leaks are the provenance for the settled replacement and owned sed caps, not acceptable behavior for this implementation. Verify no Go.Sed dependency or direct host I/O fallback remains; mixed pipelines inherit the other seven Part 1 bypass regressions.
- **Release & license hygiene:** For goawk/gojq and newly added transitive dependencies, run `python3 agents-plugin-tool/scripts/generate-third-party-notices.py --import` from local dependency caches, update `agents-plugin-tool/third_party/notices/`, `THIRD_PARTY_NOTICES.md` and `agents-plugin-tool/internal/wsdashboard/assets/third-party-notices.md.gz`, then verify generator `--check` and CI build checks. Retain Part 1's mvdan/sh coverage. Record six-target combined feature deltas against equivalent pre-Part-1 builds under (10802) in the phase `### Result`.
- **Cap/denial signals:** Apply (10800) to fail visibly on sed/jq input or execution caps; a valid over-cap minified line or long sed script is rejected by the stated limit. Deduplicate tight-loop AWK denied-path messages and retain bounded counts under the shared output budget. Final transport/aggregation follows Part 1 (10795)/(10796).
- The Part 2 extensions are settled on Part 1's shared `ExtensionBuiltin` hook; promote only after Part 1 is ready and retain the declared `goawk`, `gojq`, and read-only `sed` subset and resource gates.

All extensions use (10795)/(10796): before-execution validation/admission failures throw; started-pipeline VFS/handle denials, sed/jq caps, timeout and GC-confirmed heap cancellation return normal JSON with non-zero exit_code and bounded output. Use the shared keyed separate structured diagnostic block and independent ws/do multi-call aggregation, not stderr or warnings[] as a substitute. Consume Part 1's always-enforced hosted-child reach regardless of the Stage 1 mode; leads/full retain the upstream exemption outside unconditional fsProtection.

#### Verification

- Verify explicit argv/sanitized-env delivery and the shared pre-execution isError versus started-pipeline non-zero-exit matrix, including mid-pipeline protected/out-of-reach/opened-handle failures and each sed/jq cap. Assert separate structured diagnostics and independent multi-call ws/do aggregation under response budgets across mixed-language pipelines. Cross upstream off/warn/enforce with always-confined hosted children and exempt leads/full, retaining fsProtection throughout.
- Unit + `-race` tests covering:
  - `awk`: field/regex/aggregation pipelines, `RawNewlineMode` CRLF/LF parity, `system()` / `> file` / command-pipe `getline` / protected-path file `getline` denials (assert interpreter errors for NoExec/NoFileWrites paths separately from VFS-denied file `getline`, which returns -1 plus a bounded sanitized diagnostic), context timeout cancellation.
  - `jq`: nested JSON queries, streaming inputs, malformed JSON errors, infinite-loop / recursive-expression timeout cancellation, output truncation cap.
  - `sed`: `-n` range printing, `s///` substitutions, `-E` extended regex, `4 MiB` line cap, `100,000` instruction cap, explicit rejection of `w`/`W`/`e`/`r`/`R` and hold-space commands, context cancellation.
  - End-to-end mixed pipelines (`find | xargs grep | awk | sort | uniq -c`, `cat *.json | jq | sed -n`) exercising Stage 1 read confinement and `fsProtection` end-to-end.
  - License/notice metadata plus both generated outputs (`generate-third-party-notices.py --check` parity) and combined Part 1 + Part 2 cross-target `ws-mcp` binary size deltas against equivalent pre-Part-1 builds.
  - Visible sed/jq cap failures, legitimate over-cap input rejection and bounded deduplication/counts for repeated denied AWK file getline; the shared throw/result/diagnostic mapping follows (10795)/(10796).

### Result (cc756c363f) - 2026-12-31

Part 1 landed at `0895855572fc` before this phase. The earlier evidence describes the design snapshot. Part 2 registers three interpreter extensions on the same admitted MCP and Code Mode path as the 16 core commands. Both entry points keep default-off discovery, launch restrictions, mandatory protection, hosted-child reach, keyed diagnostic aggregation and the admission/runtime distinction. The engine and adapter share Windows drive handling and stable reason-code validation. Compatibility row #158 records T0 against `v0.57.1`.

- Stock GoAWK v1.34.0 receives sanitized environment pairs and the virtual filesystem, with execution and writes disabled and raw LF output. File `getline` can observe -1 and report one bounded occurrence summary before a guard denial fails the pipeline. The command-local guard hides protected paths from diagnostic text. Stock GoAWK normalizes some relative file operands before the VFS sees them. The VFS checks the effective path and the opened handle.
- Stock gojq v0.12.17 has no module, environment or input-function loaders. Host timezone operations are refused, including `strptime`. Input and output are bounded. Neither stock VM offers its own step or allocation quota. Both rely on cooperative cancellation and the shared resource limits and process-wide heap watchdog.
- The read-only sed subset checks context and rejects side effects, hold space and unsupported control flow. A record or pattern may occupy up to 4 MiB excluding its framing LF. Command visits and substitution matches share a 100,000-instruction limit across operands. Regex programs and matcher work are also bounded. Valid over-cap data fails visibly. The jq decoder also rejects streams exceeding 16 MiB.
- The notice importer added goawk v1.34.0, gojq v0.12.17 and timefmt-go v0.1.6, keeping mvdan.cc/sh/v3 v3.12.0 and all previous metadata. The Dashboard gzip expands to the checked-in Markdown.

#### Verification

- Go 1.23.12 on Linux ran `go test -race -short -count=1` with `^Test(Pipe|GrepWholeLineOverridesWord)` in `./internal/wsfspipe` (161 passed) and `^Test(FSPipe|FSReadDiagnostic)` in `./internal/mcp` (62 passed, Windows-only cwd test skipped). Mixed pipelines covered all three interpreters, admission throws, runtime values, protected and unverified handles, denied AWK reads, cap failures, cancellation and multi-call response pressure. Three workload fixtures select the supported maximum invocation timeout so race instrumentation can reach the same cap assertions. Production deadlines are unchanged.
- Native Windows/amd64 Go 1.26.2 with CGO off passed 63 targeted tests including cwd, drive spelling, extension and VFS cases at `5b4b5cf4eae5`. The archive commit and generated package assets were verified. The two later repairs touched only platform-independent jq and sed code and tests, so the lead waived a second native run. Raw JSON capture preserved Unicode test names after a host shell decoding failure.
- `TestWindowsTestStaticGuards`, `TestTestwaitRatchet`, `TestCommonCodeHasNoHarnessNameBranch` and six launch/configuration tests passed. `CGO_ENABLED=0 go vet ./...` passed on Linux/amd64, Darwin/arm64 and Windows/amd64. Direct engine imports exclude `os/exec`. Upstream interpreters contain transitive process support, disabled on this path. The binary has no Go.Sed dependency.
- Both package-assets and third-party-notices generators passed `--check`, with 47 Python tests and four Dashboard and packaging Go tests passing. `git diff --check` passed. The checks emitted no compiler or test warnings. There were 135 infrastructure warnings across the runs, including 113 ignored archive metadata entries and 22 SSH key-exchange warnings.
- Full review covered correctness, fit, tests and performance over `0895855572fc..5b4b5cf4eae5`. Two Important findings were repaired. `173cda476f` lets a successful jq `halt` stop input iteration and continue the shell, preserving sanitized nonzero failures. `cc756c363f` uses metered 32 KiB buffers for sed `q`. A 4 MiB counting fixture verifies 128 reads and no access to later operands. Fresh correctness and performance reviews cleared `5b4b5cf4eae5..cc756c363f38` with no remaining Critical or Important findings.

#### Combined release size (10802)

The comparison uses exact pre-Part-1 `c8576799dcdab310053824ddf31d8f6f38f73cba` and candidate `cc756c363f38fc96de344805c3def35ce49413fa`, checked Git archives, identical frontend bundles and regenerated package assets. Each build used Go 1.23.12, `CGO_ENABLED=0`, `-trimpath`, `-s -w`, version `0.57.2-dev` and the matching 12-character source commit. Sizes are stripped binary bytes before distribution stamping. All six combined deltas are below 2,621,440 bytes (2.5 MiB).

| Target | Baseline bytes | Candidate bytes | Added bytes | Added MiB |
|---|---:|---:|---:|---:|
| darwin/amd64 | 139241872 | 141733728 | 2491856 | 2.376 |
| darwin/arm64 | 134265378 | 136673506 | 2408128 | 2.297 |
| linux/amd64 | 137150616 | 139583640 | 2433024 | 2.320 |
| linux/arm64 | 131268760 | 133496984 | 2228224 | 2.125 |
| windows/amd64 | 139133440 | 141626880 | 2493440 | 2.378 |
| windows/arm64 | 132251136 | 134592000 | 2340864 | 2.232 |
