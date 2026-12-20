---
title: "카나리 배포 채널 영구 단순화 (develop 빌드 성공 시 CI 생략 즉시 배포 및 current core 지원)"
related:
  261120-feat-desktop-canary-release-channel: origin - established Desktop canary channel; direct-develop workflow/resolver added later in 4f97384650 (2026-11-28)
  261214-feat-ci-release-force-publish-workflow-dispatch: related - introduced CI-gate override pattern on ws-mcp-release.yml
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 624a8152f28df7f8
sage-review-completeness-reviewed: 624a8152f28df7f8
completed: 2026-12-20
---

# Simplify Canary Release Channel to Direct-from-Develop Build-Only Publish with Current-Core Version Support

## Background

Owner audit on 2026-12-20 of the canary distribution channel (`.github/workflows/ws-canary.yml`, `agents-plugin-tool/scripts/resolve-canary-version.py`, and `ai-docs/manuals/desktop-canary.md`) identified three gaps that prevent simple, repeatable canary publishing from `develop` and break same-core stable-upgrade testing:

1. **No one-click build-only publish path from `develop`:** Today `.github/workflows/ws-canary.yml` splits `mode` into `artifact` (skips `ws-mcp-ci` unless `run_ci=true`, `:186-195`, but never publishes to GitHub Releases, `:405-408`) and `prerelease` (publishes an atomic prerelease + `runtime-canary` pointer, but unconditionally forces the full Linux+Windows `ws-mcp-ci` matrix in `plan`, `:186-202`, and gates `publish` on `needs.ci.result == 'success'`, `:408`). The owner audit reported five failed historical runs on 2026-12-01–02, including `46769368417` in the mandatory `ws-mcp-ci` job; that hosted run history and its cause were not independently verified during source-only fact population.
2. **Version-naming trap breaks automatic stable-upgrade offer on same-core releases:** `agents-plugin-tool/scripts/resolve-canary-version.py:211-249` only supports `bump=patch` (resolving `0.56.0` on `develop` to `0.56.1-canary.1`) and `bump=minor` (resolving to `0.57.0-canary.1`). The Desktop updater's background stable checker (`agents-plugin-tool/desktop/electron/shell-updater.cjs:18-19,144-151`, `update-feed.cjs:81-82,109`) only offers `/releases/latest` automatically when `non-prerelease && SemVer > current`. Shipping `0.56.1-canary.1` causes the upcoming `0.56.0` stable release to compare lower (`0.56.0 < 0.56.1-canary.1`), silently suppressing the stable-upgrade notification. Same-core `0.56.0-canary.1` is required so both bidirectional `canary <-> stable` switching (`0.55.12 <-> 0.56.0-canary.1`) and the automatic `0.56.0` stable upgrade offer (`0.56.0 > 0.56.0-canary.1`) work as expected.
3. **Stale workflow notes:** `.github/workflows/ws-canary.yml:489` still carries outdated Electron-0.55 wording in generated canary release notes, and `ai-docs/manuals/desktop-canary.md` documents the old mandatory-CI prerelease posture.

## Decisions

- **Permanently simplify `ws-canary.yml` before shipping the `0.56` canary (`(6197)=b`):** Update `.github/workflows/ws-canary.yml`, `agents-plugin-tool/scripts/resolve-canary-version.py`, its unit tests, and `ai-docs/manuals/desktop-canary.md` on `develop` first, rather than routing today's canary through a one-off `ws-mcp-release.yml` tag dispatch.
  - *Rejected:* `(a)` One-off `ws-mcp-release.yml` tag dispatch before fixing `ws-canary.yml`; `(c)` deferring `ws-canary.yml` simplification until after `0.56.0` stable ships.
- **Direct-from-`develop` build-only publish by default (`(6197)=b` & Owner 2026-12-20 directive):**
  - Change `workflow_dispatch` defaults in `.github/workflows/ws-canary.yml` so dispatching on `develop` publishes a canary prerelease immediately on build/package/sign success without requiring the CI test matrix:
    - `mode`: default `prerelease` (keep `artifact` dry-run option intact).
    - `bump`: add `current` and make it the default (keep `patch` and `minor` options intact).
    - `run_ci`: default `false` for **both** `prerelease` and `artifact`; `plan` (`:186-190`) must no longer force `run_ci=true` when `mode == "prerelease"`. The `ci` job (`ws-mcp-ci.yml`) runs only when explicitly opted in via `run_ci=true`.
    - `signing`: keep `production` enforced for `mode=prerelease` (default `production` or preserve existing `prerelease` production-signing override while keeping `eval` available for `artifact` dry runs).
  - Relax `publish` job's `if:` gate (`.github/workflows/ws-canary.yml:408`) from requiring `needs.ci.result == 'success'` to `(needs.ci.result == 'success' || needs.ci.result == 'skipped')` (mirroring `build` and `windows-smoke` at `:207, 282`), while keeping `plan`, `build`, `windows-smoke`, and `tauri-desktop` (build, packaging, Minisign signing, and desktop verification) as strict publish gates.
  - Keep all safety invariants for published prereleases: `develop`-only branch enforcement, remote release-scan collision check (`:85-103`), atomic draft-then-undraft `--prerelease --latest=false` with exact 33-asset validation (`:457-510`), and monotonic `runtime-canary` pointer updates (`:515-531`).
- **Same-core `bump=current` version resolution:**
  - Extend `agents-plugin-tool/scripts/resolve-canary-version.py` (`:211-249`) to accept `--bump current` (in addition to `patch` and `minor`):
    - Resolve `target_core = current_core` (read from `agents-plugin-wsflow/runtime.json`, e.g., `0.56.0`).
    - Enforce the existing stable-release guard (`:234-237`): refuse if stable release/tag `v<target_core>` already exists (so `bump=current` can never emit a canary behind an already-published same-core stable).
    - Compute the next canary ordinal across existing `v<target_core>-canary.N` tags/releases (yielding `0.56.0-canary.1`, `0.56.0-canary.2`, etc.).
  - Keep `patch` (`next_patch_core`, resolver #L211) and `minor` (inline stable-baseline selection, resolver #L223-L232) behavior unchanged, and keep `mode=artifact` (`<current>-canary.0`) behavior unchanged.
- **Compatibility tier: T0 transparent:** Modifies only GitHub Actions workflow YAML, the CI Python version-resolution helper/tests, the canary-specific existing Go release-note contract assertion, and the operator manual. Published GitHub prerelease assets, `werkschaft-tauri-update.json` + Minisign `.sig` layout, `--prerelease --latest=false` flags, and `runtime-canary` tag semantics remain identical to what shipped Desktop updaters (`update-feed.cjs`, `shell-updater.cjs`) already consume. No MCP tool, daemon persistence, plugin manifest, or `/mcp` hello surface is altered.

- **(6200) Technical, auto-confirmed — Deterministic ordinal verification:** Use an isolated current-core fixture with no remote claims to prove `0.56.0-canary.1`; a live inventory check must accept the next unclaimed ordinal or the existing stable-core refusal. Rejected: requiring a live `.1` result regardless of remote inventory, which would contradict collision avoidance. The implementation phase stops at local verification; the separately authorized post-merge publication is operated by the lead.

- **(6201) Technical, auto-confirmed from autonomous design review — Align the existing release-note contract:** Update only the canary expectation in `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (`TestCIElectronCutoverContracts`) to verify version-agnostic notes, preserving the stable/reusable-workflow cutover expectations. Include the test file in scope and run the targeted Go check. Rejected: retaining the obsolete canary warning to satisfy the existing test, which contradicts confirmed Phase 1 wording.

## Constraints

- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/` — compatibility impact verified as T0)
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Preserved release & channel invariants:**
  - `mode=prerelease` remains restricted to `develop` (`resolve-canary-version.py:205-209`) and always uses production Minisign signing (`ws-canary.yml:401-403`).
  - Published canaries must always use `--prerelease --latest=false` so `/releases/latest` (stable) is never overwritten.
  - `build`, `windows-smoke`, and `tauri-desktop` must still pass before `publish` runs; only the full `ws-mcp-ci` test matrix is skipped by default unless `run_ci=true`.
  - Do not modify `.github/workflows/ws-mcp-release.yml` stable release gating or `.github/workflows/pages.yml` (Pages continues excluding canaries).
  - Keep `ai-docs/manuals/desktop-canary.md` host-neutral and remove stale Electron-0.55 release-note text in `.github/workflows/ws-canary.yml:489`.

## Prior Decisions

- dde927b4b3 (2026-11-29, commit): "Direct-from-develop canary workflow (ws-canary.yml + werkschaft-tauri-build.yml + resolve-canary-version.py) approved" — bearing: supports
- 261214-feat-ci-release-force-publish-workflow-dispatch (2026-12-14, Decisions): "Support both stable (vX.Y.Z) and canary (vX.Y.Z-canary.N) tags, and log force-publish reason in Actions Job Summary only" — bearing: constrains
- 4f97384650 (2026-11-28, commit): "Added dedicated .github/workflows/ws-canary.yml for 1-click develop-direct canary builds in artifact and prerelease modes" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | .github/workflows/ws-canary.yml; agents-plugin-tool/scripts/resolve-canary-version.py; agents-plugin-tool/scripts/test_resolve_canary_version.py; agents-plugin-tool/internal/wsrsrc/ci_contract_test.go; ai-docs/manuals/desktop-canary.md |
| scope.surface | public-interface | workflow_dispatch mode, bump, run_ci inputs are operator-visible |
| scope.new_public_symbol | no | Existing workflow inputs and resolver function are extended |
| scope.new_type_contract | no | Existing boolean and choice inputs; existing resolver output shape |
| scope.test_surface | existing | agents-plugin-tool/scripts/test_resolve_canary_version.py#L50-L333; agents-plugin-tool/internal/wsrsrc/ci_contract_test.go#L1500-L1516 (TestCIElectronCutoverContracts) |
| complexity.reuse_points | confirmed | resolve_canary_plan stable guard and counter selection at agents-plugin-tool/scripts/resolve-canary-version.py#L234-L248 |
| complexity.side_effect_risk | high | Successful dispatch publishes signed release assets and moves runtime-canary |
| risk.correctness | high | Wrong core or skipped-job condition can block publication or select a colliding version |
| risk.fit | moderate | Existing resolver and workflow retain two modes with changed defaults |
| risk.test | moderate | Local resolver tests do not exercise hosted signing and Actions dependency scheduling |
| risk.security_or_contract | high | CI bypass changes publication admission while production signing and develop restriction must hold |

## Phases

### Phase 1: Simplify `ws-canary.yml`, add `bump=current` resolver support, and update `desktop-canary.md`

1. **Same-core `bump=current` support (`agents-plugin-tool/scripts/resolve-canary-version.py` & `test_resolve_canary_version.py`):**
   - Add `current` to accepted `--bump` values in `resolve-canary-version.py`.
   - When `mode == "prerelease"` and `bump == "current"`, set `target_core = current_core`, keep the existing refusal when stable `v<target_core>` already exists in the release/tag scan, and increment the canary ordinal from existing `v<target_core>-canary.N` entries (starting at `1`).
   - Verify `bump-ws-version.sh` compatibility with `0.56.0` / `0.56.0-canary.1` in an isolated disposable checkout when target core equals the current `runtime.json` version. Same-core bumping may stamp the ephemeral `main.go` development version; record expected changes rather than assume an identity transformation, and verify the existing explicit `BUILD_VERSION` inputs retain the suffixed published identity.
   - Add unit tests in `agents-plugin-tool/scripts/test_resolve_canary_version.py` covering:
     - `0.56.0` with no `0.56*` tags/releases → `0.56.0-canary.1` (`v0.56.0-canary.1`).
     - `0.56.0` with existing `v0.56.0-canary.1` → `0.56.0-canary.2`.
     - `0.56.0` with existing stable `v0.56.0` → fail-closed refusal.
     - Existing `patch`, `minor`, and `artifact` test cases remain green.
2. **Direct-from-`develop` build-only publish workflow (`.github/workflows/ws-canary.yml`):**
   - Replacement scope (HEAD evidence): retire the forced-prerelease-CI branch at `.github/workflows/ws-canary.yml#L186-L190`, success-only CI publish clause at #L408, artifact/patch defaults and mandatory-CI input descriptions at #L28-L48, and mandatory-CI/next-patch header wording at #L11-L18; replace the corresponding default/mandatory-CI clauses in `ai-docs/manuals/desktop-canary.md#L63-L91` and #L130-L131. The artifact option, optional CI job, patch/minor choices, and stable-release workflow remain as specified above.
   - Update `workflow_dispatch` inputs (`:21-61`):
     - `mode`: default `prerelease` (`prerelease`, `artifact`).
     - `bump`: add `current` option and set default `current` (`current`, `patch`, `minor`).
     - `run_ci`: default `false` (explicit opt-in to run `ws-mcp-ci.yml`).
     - `signing`: ensure `prerelease` works out of the box with production signing while preserving `eval` for `artifact` dry runs.
   - In `plan` (`:186-190`), stop forcing `run_ci=true` for `mode == "prerelease"`; pass through the requested `run_ci` boolean directly so `ci` job (`:192-195`) is skipped by default and runs only when `run_ci=true`.
   - In `publish` (`:405-408`), update the `if:` condition so `needs.ci.result == 'success' || needs.ci.result == 'skipped'` is accepted while `plan`, `build`, `windows-smoke`, and `tauri-desktop` remain mandatory `success` prerequisites (and `ci` failure still blocks publish when `run_ci=true` was explicitly requested!).
   - Clean up the workflow header comments (`:3-20`) and replace the stale Electron-0.55 wording in the generated canary release notes (`:489`) with accurate version-agnostic canary release notes. Align the canary-specific expectation in `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (`TestCIElectronCutoverContracts`, #L1500-L1516) with the new notes while preserving the existing stable/reusable-workflow cutover expectations and other assertions.
3. **Operator manual update (`ai-docs/manuals/desktop-canary.md`):**
   - Update workflow dispatch usage, defaults (`mode=prerelease`, `bump=current`, `run_ci=false`), and CI opt-in semantics (`:69-70, 87-91, 130-131`).
   - Document when to use `bump=current` (pre-stable same-core canary such as `0.56.0-canary.1` so the upcoming `0.56.0` stable release triggers the automatic stable-upgrade offer) vs `patch`/`minor` (after a core version's stable release already exists).
4. **Verification:**
   - Run `python3 -m unittest agents-plugin-tool/scripts/test_resolve_canary_version.py` (all tests pass, including new `bump=current` and stable-exists refusal cases).
   - Validate `.github/workflows/ws-canary.yml` syntax (Python `yaml.safe_load` check). Dry-run `resolve-canary-version.py` in an isolated fixture containing current `agents-plugin-wsflow/runtime.json` (`0.56.0`) with `resolve --repo <fixture> --mode prerelease --bump current --ref refs/heads/develop --skip-remote`, confirming `0.56.0-canary.1` / `v0.56.0-canary.1`. Do not equate this offline result with the live next ordinal; any live check must use the remote tag and draft-inclusive release inventory and preserve the stable-core refusal.
   - From `agents-plugin-tool`, run `go test ./internal/wsrsrc -run '^TestCIElectronCutoverContracts$' -count=1` to verify the canary note and retained stable/reusable-workflow expectations.
   - Verify no unintended diffs outside the canary workflow, resolver script/tests, canary-specific release-note assertions in `internal/wsrsrc/ci_contract_test.go`, and `desktop-canary.md`.

### Result (6eaffb611a) - 2026-12-20

Phase 1 landed on `impl/develop/scam-watch-both` (range `991ec53831..6eaffb611a`, commits `bc5bc82526` + `6eaffb611a`):

- **Resolver (`resolve-canary-version.py`):** `--bump`/`resolve_canary_plan(bump=...)` accept `current` alongside `patch`/`minor`. `bump=current` sets `target_core = current_core`, keeps the existing stable-tag guard (refuses once `v<core>` exists in the remote-tag/release scan), fetches remote tags scoped to the current core (`v<core>` + `v<core>-canary.*`), and takes the next monotonic ordinal. `patch`/`minor`/`artifact` behavior unchanged. Python API/CLI omitted-`--bump` default intentionally stays `patch` (backward compatibility; `test_patch_explicit_matches_default` and the CLI release-tags test remain aligned) — the workflow always passes an explicit bump and its `inputs.bump || 'current'` fallback matches the new dispatch default.
- **Workflow (`ws-canary.yml`):** dispatch defaults `mode=prerelease`, `bump=current` (options `current|patch|minor`), `run_ci=false`; header/input wording updated. `plan` passes `run_ci` through for both modes (prerelease CI no longer forced); `publish` accepts `needs.ci.result == 'success' || 'skipped'` while `plan`/`build`/`windows-smoke`/`tauri-desktop` remain strict gates (explicit CI failure/cancellation still blocks). Production signing for prerelease preserved via the resolver's hardcoded `eval_signing=false` (tauri-desktop secret selection unchanged; `signing=eval` default remains artifact-only). Generated canary notes are version-agnostic (`Canary prerelease: ...`), retiring the stale Electron-0.55 wording in this workflow only.
- **Go contract (`ci_contract_test.go`):** only the canary expectation in `TestCIElectronCutoverContracts` changed — `ws-canary.yml` must carry the version-agnostic warning and must not carry `Electron 0.55 upgrade:`; stable/reusable cutover expectations preserved.
- **Manual (`desktop-canary.md`):** defaults/CI opt-in/bump guidance updated (use `current` before the core's stable ships so the same-core stable is offered automatically; `patch`/`minor` afterwards; T3 still requires `bump=minor`). The stable-exists refusal is described as publication policy, not an updater limitation (Round 1 correctness/fit Minor: `update-feed.cjs` would offer `v<core>` over `<core>-canary.N` regardless of publication time).
- **Verification (local only, no live Actions dispatched/pushed):** `python3 -m unittest agents-plugin-tool/scripts/test_resolve_canary_version.py` — 32 OK (new `current` ordinal/stable-refusal/remote-fetch/CLI cases, artifact-unchanged case, and a workflow-contract case pinning dispatch defaults, run_ci pass-through, and the publish success-or-skipped gate); `test_bump_ws_version.py` — 5 OK; `go test ./internal/wsrsrc -run '^TestCIElectronCutoverContracts$' -count=1` — PASS (at implementation head and re-run at final head; full `go test ./internal/wsrsrc/... -count=1` via non-exclusive `ws/exec.locked` — PASS 40.6s at `bc5bc82526`, Go-relevant inputs unchanged by the docs/test-only repair); YAML parsed (Ruby `yaml` — local `python3` has no `yaml` module) confirming defaults and publish condition; isolated fixture (`--bump current --skip-remote`, runtime `0.56.0`) → `0.56.0-canary.1`/`v0.56.0-canary.1` (offline result only, not a live ordinal claim); isolated same-core `bump-ws-version.sh 0.56.0` is identity for `runtime.json`/manifests but stamps ephemeral `main.go` to `0.56.1-dev`, while explicit `BUILD_VERSION=${plan.version}` in build/windows-smoke retains the suffixed published identity; `git diff --check` clean; diff limited to the five scoped files (+178/-35).
- **Review:** `full` (lead-approved review-scope, 4-lens large: correctness/fit/test/performance over `991ec53831..bc5bc82526`) — no Critical/Important; two Minors (manual publication-policy wording; missing executable workflow-defaults/gate coverage) fixed in `6eaffb611a`; Round 2 closure reviews (fresh large correctness + test over `bc5bc82526..6eaffb611a`) clean. No `escalation:` signals in any reviewer artifact. `dogfood_surprises:` performance reviewer reported its caller explorer's unrestricted `rg` hit generated bundles (~4.3 MB, exceeded retained output) and narrowed to tracked-source grep with no gap; no other surprises.
