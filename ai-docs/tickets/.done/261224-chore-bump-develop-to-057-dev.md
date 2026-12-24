---
title: develop 브랜치 0.57.0-dev 마이너 버전 범프 및 0.57 플로어 회귀 테스트 추가
related:
  261224-feat-at-rest-secret-envelope-encryption: unblocks 0.57 T3 secret encryption work on develop
  261224-feat-ws-curl-domain-auth-store-and-secret-modal: unblocks 0.57 T3 ws/curl auth store on develop
  261224-feat-forge-github-gitlab-builtin-extension: unblocks 0.57 Forge extension work on develop
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6cbe51164c5bd3ce
sage-review-completeness-reviewed: 6cbe51164c5bd3ce
completed: 2026-12-24
---

# Bump develop branch to 0.57.0-dev and add 0.57 minor-floor regression tests

## Background

Stable release `v0.56.2` is live (`origin/main == v0.56.2 == c2be2aeadce99caf212a999ccdc2740cb3688ac9`) and its post-ship merge-back has landed on `origin/develop` (`7e20701f91eddec2688de4600c29dc3cd58cc690`). Currently on `develop`, active version surfaces remain on the `0.56` minor line (`agents-plugin-wsflow/runtime.json` at `0.56.2` / `>=0.56.2-dev <0.57.0`, both plugin manifests at `0.56.2`, `agents-plugin-tool/cmd/ws-mcp/main.go` at `0.56.3-dev`, `AGENTS.md` at `wsflow@0.56.2`, and `ai-docs/manuals/ws-mcp.md` examples at `v0.56.2` / `0.56.3-dev`).

To unblock `0.57.0` T3 features (`261224-feat-at-rest-secret-envelope-encryption`, `261224-feat-ws-curl-domain-auth-store-and-secret-modal`, `261224-feat-forge-github-gitlab-builtin-extension`) directly on `develop` per Owner decision `(7288)=a`, this ticket advances active `develop` version contracts, current docs, and minor-floor regression coverage to `0.57.0-dev`, following the exact `0.56.0-dev` precedent (`1c3807854b`, `d808ec1a86`, `246c06e8a2`, `be190eaa18`, `ae15e3bcab`).

## Decisions

- **(7288)=a (Owner confirmed 2026-12-24 16:47 KST):** Do not open a separate `track/0.57` branch. Keep `develop` on `0.56.2` until `v0.56.2` ships and merges back, then bump `develop` directly to `0.57.0-dev` to unlock `0.57` T3 work.
- **Compatibility Tier — T3 (Owner-approved minor boundary per `(7288)=a`):** Advancing `runtime.json` (`plugin_version: "0.57.0"`, `release_tag: "v0.57.0"`, `required_mcp` and all `tools`/`commands` ranges `">=0.57.0-dev <0.58.0"`), both plugin manifests (`"0.57.0"`), and `cmd/ws-mcp/main.go` (`version = "0.57.0-dev"`) establishes the `0.57` minor lockout boundary against `0.56.x` plugins and daemons (forward-only; `0.56.x` sessions/binaries are refused once a `0.57` floor is recorded). Covered generically by existing Rows 4 and 4a of `ai-docs/manuals/release-compatibility.md`; no new scenario-sheet row is required for this metadata-only minor advancement (concrete `0.57` T3 store/protocol changes add their own rows when they land).
- **Exact `0.57.0-dev` source default:** Set `cmd/ws-mcp/main.go` default `version` to `"0.57.0-dev"` directly (matching the `0.56.0-dev` precedent in `1c3807854b`).
  - *Rejected:* Invoking `agents-plugin-tool/scripts/bump-ws-version.sh 0.57.0` verbatim without adjusting `main.go`, because the release helper computes `patch+1-dev` (`0.57.1-dev`) rather than `0.57.0-dev`, and modifying the helper script is out of scope.
- **(7410) No `v0.57.0.json` release notes in this ticket (technical, auto-confirmed at promotion review):** `agents-plugin-tool/internal/wsdashboard/release_notes/v0.57.0.json` is authored at the `v0.57.0` release cut, not at the dev bump, matching the `0.56.0` precedent (dev bump `246c06e8a2` / `ae15e3bcab` on 2026-12-15, notes `d88c8e41ee` on 2026-12-22). If `TestReleaseNotes*` (`release_notes_test.go#L19`, `#L104`, `#L123`, `#L245`) unexpectedly requires a current-minor note, stop and report it to the lead instead of adding one.
  - *Rejected:* Adding a stub `v0.57.0.json` during this bump, because the notes ship as release content and the precedent did not add them at dev bump time.
- **0.57 minor-floor regression tests:** Extend `agents-plugin-tool/internal/wsdashboard/minor_floor_test.go` and `agents-plugin-tool/desktop/test/lkg.test.cjs` to prove a `0.57` floor admits `0.57.0-dev` / `0.57.0` and refuses `0.56.x` (mirroring the `0.56.0-dev` floor advancement and `0.55.x` refusal coverage added in `ae15e3bcab`), while keeping all existing historical `0.56.0` fixtures intact.

## Constraints

- **Exact file scope (8 tracked files only):**
  1. `agents-plugin-wsflow/runtime.json`: set `"plugin_version": "0.57.0"`, `"release_tag": "v0.57.0"`, `"required_mcp": ">=0.57.0-dev <0.58.0"`, and every entry under both `"tools"` and `"commands"` to `">=0.57.0-dev <0.58.0"` (do not leave any entry at `>=0.56.2-dev`).
  2. `agents-plugin-wsflow/.claude-plugin/plugin.json`: set `"version": "0.57.0"`.
  3. `agents-plugin-wsflow/.codex-plugin/plugin.json`: set `"version": "0.57.0"`.
  4. `agents-plugin-tool/cmd/ws-mcp/main.go`: set default `var version = "0.57.0-dev"`.
  5. `AGENTS.md`: update `## Project Orientation` package label from `wsflow@0.56.2` to `wsflow@0.57.0`.
  6. `ai-docs/manuals/ws-mcp.md`: update active current release-tag example (`v0.56.2` -> `v0.57.0`) and current development / Level-2 build example (`0.56.3-dev` -> `0.57.0-dev`), leaving historical `0.56.x` / `0.55.x` narratives untouched.
  7. `agents-plugin-tool/internal/wsdashboard/minor_floor_test.go`: add `0.57` floor advancement and `0.56.x` refusal cases alongside existing `0.56.0` cases.
  8. `agents-plugin-tool/desktop/test/lkg.test.cjs`: add `0.57` floor admission and `0.56.x` refusal cases alongside existing `0.56.0` cases.
- **Explicitly untouched surfaces:**
  - Do NOT edit `.agents/plugins/marketplace.json`, `.claude-plugin/marketplace.json`, `agents-plugin-tool/scripts/bump-ws-version.sh`, `agents-plugin-tool/scripts/generate-package-assets.py`, or `ai-docs/manuals/release-compatibility.md` (Row 80 is reserved by in-flight `261224-feat-bundle-caller-and-lead-tier-routing`).
  - Do NOT alter historical `0.56.x` fixtures or release notes (`agents-plugin-tool/desktop/test/i18n.test.cjs`, `agents-plugin-tool/cmd/ws-mcp/dashboard_heavy_test.go` same-minor fixture, `agents-plugin-tool/internal/wsdashboard/release_notes/v0.56.*.json`).
  - Do NOT stage or commit gitignored generated assets under `agents-plugin-tool/internal/wspackage/generated/`; run `generate-package-assets.py` and `--check` as verification only.
- **Operational guardrails:**
  - Never touch, signal, or restart the live local daemon, and never modify multiplexer configuration toggles (`codex.app_server_multiplexer`, `agy.acp_multiplexer`).
  - **(7411)** No verification step may start a real `0.57.0-dev` daemon against the real Werkschaft data directory, because that would record a `0.57` `daemon-minor-floor` and lock out the live `0.56.x` sessions (Rows 4/4a). Go floor tests must keep using per-test temp dirs (`writeTestMinorFloor` / `t.TempDir()`, `fixture_env_test.go` strips inherited `WS_*` / `WERKSCHAFT_*` env), and Desktop tests use fixture dashboards under temp dirs.
  - Follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` unified wait criteria (no raw sleeps or per-test timeout literals).
- **Convention manuals:** `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/wsflow-mirroring.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/testing.md`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

## Prior Decisions

- 341aa422a7 (2026-12-02, commit): "Do not use 0.55.0-dev because crossing the minor would trigger the DaemonNewerMinor lockout for installed 0.54.x sessions and raise daemon-minor-floor." — bearing: constrains
- d808ec1a86 (2026-12-15, commit): "Generated runtime.json via agents-plugin-tool/scripts/bump-ws-version.sh 0.56.0 inside a disposable repo-shaped temporary directory and copied only runtime.json back so main.go (already 0.56.0-dev) wa…" — bearing: supports
- 1279880402 (2026-11-23, commit): "Rejected -ldflags override in scripts/dev.py because no test pins main.go == plugin.json + "-dev" and launcher same-minor compatibility (allow_same_minor=True) already accepts 0.51.2-dev" — bearing: supports
- 1b8568b627 (2026-12-24, commit): "Add the missing additive T0 curl runtime capability with the current package range instead of changing versions or exact-set matching." — bearing: constrains
- d3eafaf59c (2026-12-24, commit): "Version bump for v0.56.2 on frozen release/0.56.2 cut at 852ae0a140f22fff9813af4b6f3fca98ec2ab7b0." — bearing: supports
- 261223-bug-v056-cutover-deadend-trap-elimination (2026-12-23, commit 6428c9ef50): "fixture_env_test.go TestMain installed no wsproctree backend, so production Census/ForceStop returned ErrGoTestGuard (wsproctree/cutover.go) surfaced as census_incomplete, masking real assertions" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 8 files: agents-plugin-wsflow/runtime.json, agents-plugin-wsflow/.claude-plugin/plugin.json, agents-plugin-wsflow/.codex-plugin/plugin.json, agents-plugin-tool/cmd/ws-mcp/main.go#L18, AGENTS.md#L327, ai-docs/manuals/ws-mcp.md#L3505 #L3564 #L4073, agents-plugin-tool/internal/wsdashboard/minor_floor_test.go, agents-plugin-tool/desktop/test/lkg.test.cjs |
| scope.surface | public-interface | runtime.json plugin_version/required_mcp plus 142 tools and 18 commands ranges all >=0.56.2-dev <0.57.0; plugin manifests version 0.56.2; main.go var version 0.56.3-dev — cross-version plugin/daemon contract |
| scope.new_public_symbol | no | version values only; no new tool, command, or exported Go symbol |
| scope.new_type_contract | no | no schema or struct change; runtime.json keys unchanged (plugin, plugin_version, required_mcp, mcp_protocol, release_repository, release_tag, runtime_capabilities, tools, commands) |
| scope.test_surface | existing | extends TestMinorFloor056DevAdvancementAnd055Lockout area in agents-plugin-tool/internal/wsdashboard/minor_floor_test.go#L522-L700 and the 0.56 floor test at agents-plugin-tool/desktop/test/lkg.test.cjs#L174-L246 |
| complexity.reuse_points | confirmed | precedent commits ae15e3bcab (minor_floor_test.go +173, lkg.test.cjs +76), d808ec1a86, 246c06e8a2, be190eaa18, 1c3807854b; helpers writeTestMinorFloor/readTestMinorFloor minor_floor_test.go#L21-L30, ensureOpts daemon_test.go#L372, wstestutil.WaitContext minor_floor_test.go#L598 |
| complexity.side_effect_risk | moderate | a 0.57.0-dev daemon records daemon-minor-floor 0.57 and refuses 0.56.x sessions/binaries on any machine where it starts (Row 4/4a); live daemon must not be touched per Constraints |
| risk.correctness | low | uniform single range string across all 160 runtime.json entries; test_*version.py and runtime tests derive bounds from plugin_version per d808ec1a86 |
| risk.fit | low | exact 0.56.0-dev precedent chain listed in Background; bump-ws-version.sh#L43-L44 computes patch+1-dev so main.go is set directly per Decisions |
| risk.test | low | new cases mirror existing 0.56 cases that already use wstestutil.WaitContext; no raw sleeps or timeout literals in minor_floor_test.go or lkg.test.cjs |
| risk.security_or_contract | high | T3 minor lockout boundary against 0.56.x plugins and daemons, Owner-approved (7288)=a; covered by release-compatibility.md Rows 4 and 4a |

## Phases

### Phase 1: Advance active develop version contract, docs, and 0.57 minor-floor regression tests

Update the 6 active version/doc files and 2 minor-floor test files listed under `## Constraints`, regenerate gitignored embedded package assets in the worktree for test parity, and run full contract and floor verification:

1. **Mechanical contract and stale-reference check:**
   - Assert `agents-plugin-wsflow/runtime.json` has `plugin_version == "0.57.0"`, `release_tag == "v0.57.0"`, `required_mcp == ">=0.57.0-dev <0.58.0"`, and every entry under `tools` and `commands` equals `">=0.57.0-dev <0.58.0"`.
   - Assert both `agents-plugin-wsflow/.claude-plugin/plugin.json` and `agents-plugin-wsflow/.codex-plugin/plugin.json` have `version == "0.57.0"`.
   - Assert `agents-plugin-tool/cmd/ws-mcp/main.go` sets default `var version = "0.57.0-dev"`.
   - Confirm zero remaining `0.56.2`, `0.56.3-dev`, or `v0.56.2` hits across the 6 active files (`AGENTS.md`, `ai-docs/manuals/ws-mcp.md` active example lines, `runtime.json`, both `plugin.json` files, `main.go`).
2. **Package assets & Python contract/script tests:**
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py && python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
   - `python3 -m unittest discover -s agents-plugin-wsflow/tests -v`
   - `(cd agents-plugin-tool && python3 -m unittest discover -s scripts -p 'test_*version.py' -v)`
3. **Go & Desktop tests:**
   - `(cd agents-plugin-tool && go test -count=1 ./internal/wsdashboard -run 'TestMinorFloor|TestReleaseNotes')`
   - `(cd agents-plugin-tool && go test -count=1 ./internal/mcp ./internal/wspackage -run 'TestRuntime|TestPackage|TestToolCatalog|TestWsflow')`
   - `(cd agents-plugin-tool && go test -count=1 ./cmd/ws-mcp -run 'TestDaemon|TestCutover')`
   - `(cd agents-plugin-tool/desktop && node --test test/lkg.test.cjs test/i18n.test.cjs)`
4. **Hygiene:**
   - `git diff --check` and confirm only the 8 scoped files (plus ticket status move on `.done/` closure) are modified.

### Result (126abc7b89) - 2026-12-24

- Landed: `runtime.json` (`plugin_version` 0.57.0, `release_tag` v0.57.0, `required_mcp` and all 142 tools / 18 commands at `>=0.57.0-dev <0.58.0`), both plugin manifests at 0.57.0, `cmd/ws-mcp/main.go` `var version = "0.57.0-dev"` (set directly, not via `bump-ws-version.sh`), `AGENTS.md` `wsflow@0.57.0`, and the three active `ai-docs/manuals/ws-mcp.md` examples (`v0.57.0`, `0.57.0-dev` x2).
- Tests: the 0.56 floor coverage was refactored into table-driven helpers (`runMinorFloorDevAdvancementAndPriorLockout` in `minor_floor_test.go`, `assertMinorFloorBoundary` in `lkg.test.cjs`) with the 0.56 test/subtest names and fixtures unchanged. New `TestMinorFloor057DevAdvancementAnd056Lockout` and Desktop `0.57 daemon-minor-floor ...` cases prove a 0.57 floor admits 0.57.0-dev/0.57.0 and refuses 0.56.0/0.56.2/0.56.3-dev, including an Ensure upgrade from a live 0.56.3-dev.
- Verification: `generate-package-assets.py` + `--check` pass (generated assets not committed); `agents-plugin-wsflow/tests` 273 OK (5 skipped); scripts `test_*version.py` 37 OK; `go test ./internal/wsdashboard -run 'TestMinorFloor|TestReleaseNotes'` ok (TestReleaseNotes* passes without `v0.57.0.json`, per (7410)); `go test ./internal/mcp ./internal/wspackage -run 'TestRuntime|TestPackage|TestToolCatalog|TestWsflow'` ok; `go test ./cmd/ws-mcp -run 'TestDaemon|TestCutover'` ok; `go build ./cmd/ws-mcp` ok; `node --test test/lkg.test.cjs test/i18n.test.cjs` 28/28; `git diff --check` clean; only the 8 scoped files changed. No real 0.57.0-dev daemon was started against a real data directory (7411).
- Review: full (correctness, fit, test, performance at large) over `4021b1f0ff..126abc7b89`, all clean; one optional Minor naming nit (fit) was not applied.
- Follow-up: `agents-plugin-tool/desktop/electron/daemon-connect.cjs:26` `CUTOVER_HOLDERS_ACTIVE` still names 0.55.x -> 0.56.0; it was out of scope here and needs a separate ticket.
