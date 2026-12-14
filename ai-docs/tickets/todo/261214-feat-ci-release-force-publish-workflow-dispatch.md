---
title: CI 릴리즈 강제 퍼블리시 workflow_dispatch 경로 도입
---

# Add `workflow_dispatch` Force-Publish Path for Owner-Approved CI Gate Overrides

## Background

`ai-docs/ship/ws.md:181-221` defines a 2-run CI cap and a Run 2 disproof exception: if Run 2 fails exclusively due to pure test-code (`*_test.*`) or CI harness/script defects excluded from shipped production binaries, `ship-handler` runs an `xlarge explore` disproof investigation and escalates to Final Gate for explicit Owner approval.

However, `.github/workflows/ws-mcp-release.yml:96-114` enforces `Require green ws-mcp CI on the tagged commit` under `if: startsWith(github.ref, 'refs/tags/')` with no clean override path, and `.github/workflows/werkschaft-tauri-build.yml:77,276,358,388-431` couples checkout and release publication strictly to `github.ref == format('refs/tags/v{0}', inputs.version)` / `$GITHUB_REF_NAME` / `$GITHUB_SHA`. During `v0.55.7`, shipping an owner-approved exception (`(3817)=a`, `(3818)=a`) required committing a one-off tag exemption directly on `main` (`42a42e571a`) and reverting it during post-ship merge-back (`fd54280e18`).

This ticket introduces a clean, auditable `workflow_dispatch` force-publish path so owner-approved Run 2 disproof exceptions can publish existing or newly pushed tags without ever committing temporary workflow edits or reverts to `main`.

## Decisions

- **(2924)=a — Dispatch on `--ref main` with `tag`, `force_skip_ci_gate`, and `reason` inputs, plumbing `checkout_ref`/`publish_tag` across release workflows:**
  - Trigger force-publish via `gh workflow run ws-mcp-release.yml --ref main -f tag=vX.Y.Z -f force_skip_ci_gate=true -f reason="..."`.
  - Validate `tag`, resolve the target tag commit SHA (`tag_sha`), pass explicit `checkout_ref` (`refs/tags/<tag>`) to `actions/checkout@v5` in `build`, `windows-smoke`, and `werkschaft-tauri-build.yml` (`package`, `combine`), pass explicit `publish_tag` and `tag_sha` to `publish` and `werkschaft-tauri-build.yml` (`publish`), and key `concurrency.group` on the resolved target tag (`inputs.tag || github.ref`) so concurrent runs for the same tag serialize properly.
  - Keeps `main` permanently free of temporary override/revert commits and supports overriding already-pushed tags whose commit predates the workflow change.
  - *Rejected:* Option B (`--ref vX.Y.Z` tag-ref dispatch — cannot override already-pushed tags whose YAML predates the new inputs and requires manual ref selection away from `main` in GitHub Actions UI).
- **(2925)=a — Enforce authorization via repository `write` permission, mandatory `reason` fail-fast, Actions Job Summary audit record, and `ai-docs/ship/ws.md` Final Gate approval (no GitHub Environment gate):**
  - Require repository `write` permission (inherent to `workflow_dispatch`), fail fast when `force_skip_ci_gate == true` lacks a non-empty `reason` or valid `tag`, write a clear override audit block (`actor`, `tag`, `tag_sha`, `reason`, workflow run URL) to `$GITHUB_STEP_SUMMARY`, and document that force-publish is invoked only after explicit Owner Final Gate approval in `ai-docs/ship/ws.md`.
  - *Rejected:* Option C (adding a dedicated GitHub Environment such as `production-override` with required reviewers — adds extra GitHub UI clicks and repository-to-environment secret migration friction on a single-maintainer repository that already gates publish on `ship/ws.md` Final Gate).
- **(2935)=ok — Compatibility Tier T0, standalone `feat` ticket placement, and downstream-neutral playbook boundary:**
  - Compatibility Tier **T0 (transparent)** per `ai-docs/manuals/release-compatibility.md`: edits are confined to `.github/workflows/ws-mcp-release.yml`, `.github/workflows/werkschaft-tauri-build.yml`, `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`, and `ai-docs/ship/ws.md`, touching zero cross-version MCP, wire, or store surfaces.
  - Standalone `feat` ticket `261214-feat-ci-release-force-publish-workflow-dispatch`; repo-specific `gh workflow run` force-publish commands live exclusively in `ai-docs/ship/ws.md`, leaving shipped `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md` and `ship-handler.md` downstream-neutral and untouched per `ai-docs/manuals/shipped-surface-boundary.md:20-38`.
- **(2936)=ok — Support both stable (`vX.Y.Z`) and canary (`vX.Y.Z-canary.N`) tags, and log force-publish `reason` in Actions Job Summary only:**
  - Validate `tag` against both stable (`vX.Y.Z`) and canary (`vX.Y.Z-canary.N`) tag patterns (`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-canary\.(0|[1-9][0-9]*))?$`), matching `.github/workflows/ws-mcp-release.yml:67-85,205`.
  - Record the force-publish `reason` strictly in `$GITHUB_STEP_SUMMARY` (Actions Job Summary) and never inject internal CI-override rationales into public user-facing GitHub Release notes.
  - *Rejected:* Supporting stable tags only, or echoing internal CI-override reasons into public GitHub Release notes.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`): `lead-ship.md` and `ship-handler.md` must remain completely downstream-neutral; repo-specific `gh workflow run` instructions belong exclusively in `ai-docs/ship/ws.md`.
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`).
- Preserve all existing `push.tags: ["v*"]` exact-SHA green `ws-mcp-ci.yml` enforcement untouched (`force_skip_ci_gate` can only bypass the CI gate on `github.event_name == 'workflow_dispatch'` with explicit `inputs.force_skip_ci_gate == true`, valid `inputs.tag`, and non-empty `inputs.reason`).
- Preserve existing `workflow_dispatch` `tauri_dry_run=true` + `version` dry-run behavior without regression.
- Keep `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (`TestCIReleaseLongSkipGate`, `TestCIReleaseElectronVersion`, `TestCIReleasePublication`) aligned with any workflow expression updates.

## Phases

### Phase 1: Wire `workflow_dispatch` force-publish inputs across release workflows, contract tests, and ship runbook

1. **Update `.github/workflows/ws-mcp-release.yml`:**
   - Extend `workflow_dispatch.inputs` with `tag` (string, default `""`), `force_skip_ci_gate` (boolean, default `false`), and `reason` (string, default `""`), while preserving `version` and `tauri_dry_run`.
   - Update `concurrency.group` to key on the resolved tag/ref (`inputs.tag || github.ref`) with `cancel-in-progress: false`.
   - Add a preflight validation & ref-resolution step in `build` that:
     - Rejects invalid combinations (e.g., `force_skip_ci_gate=true` with blank/whitespace `reason`, missing/invalid `tag`, non-existent remote tag, or combining `force_skip_ci_gate=true` with `tauri_dry_run=true`).
     - Resolves `checkout_ref`, `publish_tag`, and `tag_sha` for both stable (`vX.Y.Z`) and canary (`vX.Y.Z-canary.N`) tags per `(2936)`.
     - Writes a structured override audit record (`actor`, `tag`, `tag_sha`, `reason`) to `$GITHUB_STEP_SUMMARY` only when `force_skip_ci_gate == true` (never injected into public GitHub Release notes, per `(2936)`).
   - Pass explicit `checkout_ref` to `actions/checkout@v5` in `build` and `windows-smoke`; skip `Require green ws-mcp CI on the tagged commit` only when `github.event_name == 'workflow_dispatch' && inputs.force_skip_ci_gate && inputs.reason != '' && inputs.tag != ''` (normal `push.tags` and non-forced dispatches remain gated).
   - Route `Select the Electron build version`, `Build release assets`, `publish`, and `tauri-desktop` to use resolved `publish_tag` / `checkout_ref` / `tag_sha` rather than assuming `github.ref` is `refs/tags/*`.
2. **Update `.github/workflows/werkschaft-tauri-build.yml`:**
   - Accept optional `checkout_ref` and `publish_tag` (and `tag_sha`) `workflow_call` inputs defaulting cleanly to the caller's `github.ref` / `github.ref_name` / `github.sha` for backwards compatibility with tag-push runs.
   - Pass `ref: ${{ inputs.checkout_ref }}` to `actions/checkout@v5` in `package` (`:77`) and `combine` (`:276`).
   - Update `publish` (`:358,388-431`) to allow publication when `!inputs.dry_run` and either `github.ref == format('refs/tags/v{0}', inputs.version)` or `inputs.publish_tag == format('v{0}', inputs.version)`, using the resolved tag name and commit SHA for GitHub Release creation/upload.
3. **Update `ai-docs/ship/ws.md`:**
   - Document the exact `gh workflow run ws-mcp-release.yml --ref main -f tag=v<version> -f force_skip_ci_gate=true -f reason="<owner approval & disproof summary>"` command in `## Publish` for Owner-approved Run 2 disproof exceptions, explicitly forbidding temporary workflow-edit/revert commits on `main`.
   - Leave `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md` and `ship-handler.md` untouched.
4. **Update and expand contract tests (`agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`):**
   - Update existing `TestCIReleaseLongSkipGate`, `TestCIReleaseElectronVersion`, and `TestCIReleasePublication` assertions for the plumbed `publish_tag`/`checkout_ref` expressions.
   - Add contract tests verifying: normal tag push still requires green CI; `workflow_dispatch` with `force_skip_ci_gate=true` requires non-empty `reason` and valid `tag`; `tauri_dry_run=true` continues working without publishing; and `werkschaft-tauri-build.yml` wires `checkout_ref`/`publish_tag` without loosening non-tag security checks.
   - Verify with `go test ./internal/wsrsrc/...` (via `ws/exec.locked` or targeted `ws/exec.shell` for `wsrsrc`) and YAML syntax check.
