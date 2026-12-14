---
title: CI 릴리즈 강제 퍼블리시 workflow_dispatch 경로 도입
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 176c9f9d5c83f992
sage-review-design-reviewed: 176c9f9d5c83f992
completed: 2026-12-14
---

# Add `workflow_dispatch` Force-Publish Path for Owner-Approved CI Gate Overrides

## Background

`ai-docs/ship/ws.md:181-221` defines a 2-run CI cap and a Run 2 disproof exception: if Run 2 fails exclusively due to pure test-code (`*_test.*`) or CI harness/script defects excluded from shipped production binaries, `ship-handler` runs an `xlarge explore` disproof investigation and escalates to Final Gate for explicit Owner approval.

However, `.github/workflows/ws-mcp-release.yml:96-114` enforces `Require green ws-mcp CI on the tagged commit` under `if: startsWith(github.ref, 'refs/tags/')` with no clean override path, and `.github/workflows/werkschaft-tauri-build.yml:77,276,358,388-431` couples checkout and release publication strictly to `github.ref == format('refs/tags/v{0}', inputs.version)` / `$GITHUB_REF_NAME` / `$GITHUB_SHA`. During `v0.55.7`, shipping an owner-approved exception (`(3817)=a`, `(3818)=a`) required committing a one-off tag exemption directly on `main` (`42a42e571a`) and reverting it during post-ship merge-back (`fd54280e18`).

This ticket introduces a clean, auditable `workflow_dispatch` force-publish path so owner-approved Run 2 disproof exceptions can publish existing or newly pushed tags without ever committing temporary workflow edits or reverts to `main`.

## Decisions

- **(2924)=a — Dispatch on `--ref main` with `tag`, `force_skip_ci_gate`, and `reason` inputs, plumbing `checkout_ref`/`publish_tag` across release workflows:**
  - Trigger force-publish via `gh workflow run ws-mcp-release.yml --ref main -f tag=vX.Y.Z -f force_skip_ci_gate=true -f reason="..."`.
  - Validate `tag`, resolve the target tag commit SHA (`tag_sha`), pass explicit `checkout_ref` (`refs/tags/<tag>`) to `actions/checkout@v5` in `build`, `windows-smoke`, and `werkschaft-tauri-build.yml` (`package`, `combine`), pass explicit `publish_tag` and `tag_sha` to `publish` and `werkschaft-tauri-build.yml` (`publish`), and key `concurrency.group` on the resolved target tag (`inputs.tag || github.ref`; exact expression refined by `(2945)`) so concurrent runs for the same tag serialize properly.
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

- **(2943)=auto (technical, auto-confirmed from review) — CI gate runs exactly when the publish target is a tag and the run is not forced, and checks the resolved `tag_sha`:**
  - Gate condition: `(github.event_name == 'push' && startsWith(github.ref, 'refs/tags/')) || (github.event_name == 'workflow_dispatch' && inputs.tag != '' && !inputs.force_skip_ci_gate)`; the gate queries `head_sha=<tag_sha>` instead of `${GITHUB_SHA}` (which is `main`'s head on a dispatch).
  - A non-forced dispatch with `tag` set is a CI-gated republish of that tag; plain dispatches (dev build) and `tauri_dry_run` dispatches keep running with no gate, as today.
  - *Rejected:* skipping the gate only when `dispatch && force && reason && tag` (would newly gate dry-run/dev dispatches against `main`'s head SHA and break the dry-run constraint); rejecting `tag` without `force_skip_ci_gate` (loses a cheap gated republish path for no safety gain).
- **(2944)=auto (technical, auto-confirmed from review) — Refresh the site download data after a forced stable publish via a runbook `pages.yml` dispatch, not a `pages.yml` filter change:**
  - `pages.yml` (search `github.event.workflow_run.event == 'push'`) rebuilds `site/release-data.js` only for `workflow_run` events from tag pushes; a dispatch on `--ref main` has `event == 'workflow_dispatch'` and `head_branch == 'main'`, and releases created with `GITHUB_TOKEN` emit no `release: published` event. `ai-docs/ship/ws.md` therefore instructs `gh workflow run pages.yml --ref main` after a forced stable run is green (tagless dispatch resolves GitHub Latest).
  - *Rejected:* widening the `pages.yml` `workflow_run` filter (`workflow_run` does not carry dispatch inputs, so `RELEASE_TAG` would resolve to `main`); also keeps `pages.yml` out of the `(2935)` file scope.
- **(2945)=auto (technical, auto-confirmed from review) — Concurrency group expression `ws-mcp-release-${{ inputs.tag && format('refs/tags/{0}', inputs.tag) || github.ref }}`:**
  - Produces the same group (`ws-mcp-release-refs/tags/vX.Y.Z`) as the tag-push run (including runs using older tags' YAML), so a forced dispatch and a tag-push run of the same tag serialize instead of racing `gh release upload`.
  - *Rejected:* `inputs.tag || github.ref` (yields `ws-mcp-release-vX.Y.Z`, a different group from the tag-push run).
- **(2946)=auto (technical, auto-confirmed from review) — `werkschaft-tauri-build.yml` `checkout_ref` defaults to empty (actions/checkout's event-SHA default), `publish_tag`/`tag_sha` default to empty and fall back to `github.ref_name`/`github.sha` inside the publish job:**
  - Keeps `ws-canary.yml` (calls on `refs/heads/develop`) checking out the exact event SHA rather than a moving `develop` branch name, and keeps tag-push callers byte-identical in behavior.
  - *Rejected:* defaulting `checkout_ref` to `github.ref` (checks out `develop` by name in canary runs; a mid-run push would build a newer commit than canary's build job).
- **(2947)=auto (technical, auto-confirmed from review) — `tag_sha` is the peeled commit SHA, and every tag checkout asserts `HEAD == tag_sha`:**
  - Resolve without a checkout via `gh api repos/$GITHUB_REPOSITORY/git/ref/tags/<tag>` (a 404 means the tag does not exist), peeling through `gh api repos/$GITHUB_REPOSITORY/git/tags/<sha>` when `object.type == "tag"` (ship creates lightweight tags via `git tag v<version> <release-head>`, which need no peel), and after each `actions/checkout` of `checkout_ref` in `build`, `windows-smoke`, `package`, and `combine`, fail when `git rev-parse HEAD` differs from `tag_sha` (catches a tag moved mid-run).
  - *Rejected:* using the unpeeled tag object SHA (wrong commit for annotated tags; the CI gate's `head_sha` query would never match).
- **(2948)=auto (technical, auto-confirmed from review) — Phase verification boundary is static: contract tests (including shell-script execution tests) plus workflow YAML parse; live dispatch is out of this phase's verification:**
  - First live exercises are the next ship's tag push (gated path, unchanged behavior) and the next owner-approved forced exception; the runbook entry from `(2944)`/Phase 1 step 3 is the operator check at that time.
  - *Rejected:* requiring a post-merge live `tauri_dry_run` rehearsal as a ticket acceptance gate (consumes signing/runner time for a path the contract tests already pin; still allowed ad hoc).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`): `lead-ship.md` and `ship-handler.md` must remain completely downstream-neutral; repo-specific `gh workflow run` instructions belong exclusively in `ai-docs/ship/ws.md`.
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`).
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`).
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`).
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`; applies only as the reason `lead-ship.md`/`ship-handler.md` stay untouched).
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`; applies only as the reason `lead-ship.md`/`ship-handler.md` stay untouched).
- Preserve all existing `push.tags: ["v*"]` exact-SHA green `ws-mcp-ci.yml` enforcement untouched (`force_skip_ci_gate` can only bypass the CI gate on `github.event_name == 'workflow_dispatch'` with explicit `inputs.force_skip_ci_gate == true`; the gate condition itself is `(2943)`, and preflight fails the run before any bypass unless `inputs.tag` is valid and `inputs.reason` is non-empty).
- Preserve existing `workflow_dispatch` `tauri_dry_run=true` + `version` dry-run behavior without regression.
- Keep `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` (`TestCIReleaseLongSkipGate`, `TestCIReleaseElectronVersion`, `TestCIReleasePublication`) aligned with any workflow expression updates.
- `.github/workflows/ws-canary.yml` (search `uses: ./.github/workflows/werkschaft-tauri-build.yml`) is a second `workflow_call` caller of `werkschaft-tauri-build.yml` on `refs/heads/develop`; its checkout and (non-)publication behavior must stay unchanged, and `TestCIRuntimeFeedContract` / `TestCIElectronCutoverContracts` must keep passing.

## Prior Decisions

- 42a42e571ad1 (2026-12-14, commit): "Owner decision (3818)=a relayed by Main Lead: one-line tag-scoped condition on the 'Require green ws-mcp CI on the tagged commit' step; no product code change." — bearing: supports
- 321cc11b8f68 (2026-12-14, commit): "Owner decisions (3823)=a and (3824) (2026-12-14 09:45 KST) following the v0.55.7 1,556-commit provenance regression audit." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | .github/workflows/ws-mcp-release.yml, .github/workflows/werkschaft-tauri-build.yml, agents-plugin-tool/internal/wsrsrc/ci_contract_test.go, ai-docs/ship/ws.md |
| scope.surface | internal | CI workflow and runbook only; T0 per (2935); workflow_call inputs are internal to the repo |
| scope.new_public_symbol | no | none; new workflow_dispatch/workflow_call inputs only |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | agents-plugin-tool/internal/wsrsrc/ci_contract_test.go#L909-L1190 (TestCIReleaseLongSkipGate, TestCIReleaseElectronVersion, TestCIReleasePublication) |
| complexity.reuse_points | confirmed | existing tag regex and publish steps in ws-mcp-release.yml:67-85,205 and werkschaft-tauri-build.yml:358-431 |
| complexity.side_effect_risk | high | changes release publication gating and ref resolution; cannot be exercised before a real tag publish |
| risk.correctness | high | GITHUB_REF/GITHUB_REF_NAME/GITHUB_SHA assumed throughout publish steps (ws-mcp-release.yml:143-144,225-232; werkschaft-tauri-build.yml:388-431) must be replaced consistently |
| risk.fit | moderate | must plumb new inputs through workflow_call without breaking tag-push and tauri_dry_run paths |
| risk.test | high | contract tests are string assertions; real dispatch behavior is unverifiable until a live run |
| risk.security_or_contract | high | introduces a CI-gate bypass on the release path; guarded only by write permission, reason, and tag validation |

## Phases

### Phase 1: Wire `workflow_dispatch` force-publish inputs across release workflows, contract tests, and ship runbook

Intended behavior: an owner-approved Run 2 disproof exception publishes an existing tag via `gh workflow run ws-mcp-release.yml --ref main -f tag=... -f force_skip_ci_gate=true -f reason=...` with no workflow edit on `main`; tag pushes, plain dispatches, `tauri_dry_run` dispatches, and `ws-canary.yml` behave exactly as before. Deferred: live dispatch rehearsal (`(2948)`), any `pages.yml` change (`(2944)`).

1. **Update `.github/workflows/ws-mcp-release.yml`:**
   - Extend `workflow_dispatch.inputs` with `tag` (string, default `""`), `force_skip_ci_gate` (boolean, default `false`), and `reason` (string, default `""`), while preserving `version` and `tauri_dry_run`.
   - Set `concurrency.group` per `(2945)` with `cancel-in-progress: false`.
   - Add a preflight validation & ref-resolution step in `build` (before checkout of the target source; it sets its own `working-directory: ${{ github.workspace }}` because the job default `agents-plugin-tool` does not exist before checkout, and uses only `gh api` per `(2947)`) that:
     - Rejects invalid combinations: `force_skip_ci_gate=true` with blank/whitespace `reason` or blank `tag`; a `tag` that fails the `(2936)` regex or does not exist on the remote; `tag` (forced or not) combined with `tauri_dry_run=true`.
     - Resolves `checkout_ref` (`refs/tags/<tag>` on tag dispatch; empty otherwise, so `actions/checkout` keeps its event-SHA default as in `(2946)`), `publish_tag` (`inputs.tag`, or `GITHUB_REF_NAME` on tag push, else empty), and `tag_sha` per `(2947)`, exposing them as `build` job outputs.
     - Writes a structured override audit record (`actor`, `tag`, `tag_sha`, `reason`, run URL) to `$GITHUB_STEP_SUMMARY` only when `force_skip_ci_gate == true` (never injected into public GitHub Release notes, per `(2936)`).
   - Check out `checkout_ref` in `build` and `windows-smoke` (`windows-smoke` reads it from `needs.build.outputs`) and assert `HEAD == tag_sha` whenever a tag is the target (`(2947)`).
   - Gate `Require green ws-mcp CI on the tagged commit` per `(2943)`, querying `head_sha=<tag_sha>`.
   - Route `Select the Electron build version`, `Build release assets`, `publish` (job `if:` and the `gh release` script), and `tauri-desktop` (`with:` inputs) to the resolved `publish_tag` / `checkout_ref` / `tag_sha` rather than assuming `github.ref` is `refs/tags/*`; shell scripts read them through new env vars (e.g. `PUBLISH_TAG`, `TAG_SHA`) so the existing script-execution tests can drive them.
2. **Update `.github/workflows/werkschaft-tauri-build.yml`:**
   - Accept optional `checkout_ref`, `publish_tag`, and `tag_sha` `workflow_call` inputs with the `(2946)` defaults.
   - Pass `ref: ${{ inputs.checkout_ref }}` to `actions/checkout@v5` in `package` and `combine` (search `uses: actions/checkout@v5`), asserting `HEAD == inputs.tag_sha` when `tag_sha` is set.
   - Update `publish` (search `format('refs/tags/v{0}', inputs.version)` and its `gh release` script) to allow publication when `!inputs.dry_run` and either `github.ref == format('refs/tags/v{0}', inputs.version)` or `inputs.publish_tag == format('v{0}', inputs.version)`, using the resolved tag name and commit SHA (`inputs.publish_tag || github.ref_name`, `inputs.tag_sha || github.sha`) for GitHub Release creation/upload. `ws-canary.yml`'s `develop` calls keep `publish` skipped.
3. **Update `ai-docs/ship/ws.md`:**
   - In `## Publish`, document the Owner-approved Run 2 disproof exception path: the tag-push run is expected to fail at the CI gate; after Final Gate approval run `gh workflow run ws-mcp-release.yml --ref main -f tag=v<version> -f force_skip_ci_gate=true -f reason="<owner approval & disproof summary>"`, wait for green, then (stable tags) `gh workflow run pages.yml --ref main` per `(2944)`. Explicitly forbid temporary workflow-edit/revert commits on `main`.
   - Add one caveat line: a dispatch runs `main`'s release YAML against the tag's source tree, so forcing an old tag works only while `main`'s release workflow still matches that tree's build scripts and layout.
   - Leave `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md` and `ship-handler.md` untouched.
4. **Update and expand contract tests (`agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`):**
   - Update existing `TestCIReleaseLongSkipGate`, `TestCIReleaseElectronVersion`, and `TestCIReleasePublication` assertions for the plumbed `publish_tag`/`checkout_ref`/`tag_sha` expressions; extend the script-execution harnesses in `TestCIReleaseElectronVersion` and `TestCIReleasePublication` (they drive scripts through `GITHUB_REF`/`GITHUB_REF_NAME`) with the new env vars rather than relying on string assertions alone.
   - Add contract tests verifying: tag push still runs the CI gate against `tag_sha`; non-forced tag dispatch runs the gate; plain and `tauri_dry_run` dispatches run no gate and publish nothing; forced dispatch requires non-empty `reason` and a valid, existing `tag`, and rejects `tauri_dry_run`; the audit record is written to `$GITHUB_STEP_SUMMARY` only and never to release notes; the `(2945)` concurrency expression; and `werkschaft-tauri-build.yml` wires `checkout_ref`/`publish_tag`/`tag_sha` with the `(2946)` defaults without loosening non-tag publication checks (`ws-canary.yml` callers unchanged).
   - Verify with `go test ./internal/wsrsrc/...` (targeted `ws/exec.shell` is enough for `wsrsrc`) plus a YAML parse of both workflows (`actionlint` when available).

### Result (6fcbb82767) - 2026-12-14

What landed (`bbb1d8c08a..6fcbb82767`):

- `d7703055e1` (workflows): `ws-mcp-release.yml` adds the `tag`, `force_skip_ci_gate` and `reason` dispatch inputs and uses the `(2945)` concurrency group.
  - A new first `build` step, `Resolve the release target` (id `target`, runs in the workspace before checkout, uses only `gh api` and `jq`), is the single decision point. It validates the inputs and emits `checkout_ref`, `publish_tag`, `tag_sha` (peeled per `(2947)`) and `ci_gate`. When forced, it writes the audit record to `$GITHUB_STEP_SUMMARY` only.
  - Downstream, `build`, `windows-smoke`, `publish` and `tauri-desktop` read only these outputs and never `GITHUB_REF`, `GITHUB_REF_NAME` or `GITHUB_SHA`. The Electron version selector, the build version and the native release create/upload use `publish_tag`.
  - Every checkout of the release source asserts `HEAD == tag_sha`. The CI gate queries `head_sha=<tag_sha>`.
  - `werkschaft-tauri-build.yml` takes `checkout_ref`, `publish_tag` and `tag_sha`, all defaulting to empty per `(2946)`. `package` and `combine` check out `checkout_ref` and assert `tag_sha`. `publish` also allows `inputs.publish_tag == v<version>`, and its script uses `PUBLISH_TAG`/`TAG_SHA`, falling back to `github.ref_name`/`github.sha`; runtime-canary `--target` uses `TAG_SHA`.
- `bb32a9def9` (tests, `ci_contract_test.go`): updates `TestCIReleaseElectronVersion` and `TestCIReleasePublication` to drive the scripts through `PUBLISH_TAG`, with `GITHUB_REF_NAME=main` set to prove it is ignored. Adds six tests that run the real scripts with a fixture-backed fake `gh` and real `jq`/`git`:
  - `TestCIReleaseTargetResolution` (43 cases)
  - `TestCIReleaseCIGateTagSHA`
  - `TestCIReleaseTagCheckout`
  - `TestCIReleaseOverrideAuditIsolation`
  - `TestCIReleaseDispatchInputsAndConcurrency`
  - `TestCIReleaseWerkschaftTagPublication`, which includes the check that the `ws-canary.yml` caller is unchanged.
- `3ddf2ec70e`, `6fcbb82767` (runbook): `ai-docs/ship/ws.md` `## Publish` documents the Run 2 disproof exception path:
  - the Final Gate scope covers the dispatch and the pages refresh;
  - the tag-push run is expected to fail at the gate;
  - the forced `gh workflow run ws-mcp-release.yml --ref main ...` dispatch, confirmed through the `gh run view` annotation;
  - `gh workflow run pages.yml --ref main` for stable tags;
  - no temporary workflow edit or revert commits on `main`;
  - the caveat that `main`'s YAML runs against the tag's source tree.
  `lead-ship.md` and `ship-handler.md` are untouched.

Decisions:

- **`(2943)` implemented through a computed `ci_gate`, not the literal expression.** The gate step uses `if: steps.target.outputs.ci_gate != 'false'` (fail-closed), and the resolve script computes `ci_gate = publish_tag != '' && !forced`. `forced` requires `workflow_dispatch` and `force_skip_ci_gate == true`. Publication now keys on `publish_tag`, so the literal `(2943)` expression would have let a `--ref vX.Y.Z` dispatch without `tag` publish ungated. Do not restore the literal expression. The code review confirmed this honors the `(2943)` rule and the Constraints.
- **Native `gh release create` adds `--verify-tag`.** On a `tag` dispatch, gh's default target is `main`'s head, and a missing tag must never be created there.
- **A dispatch `version` that conflicts with the published tag is rejected.** The tag decides the build version.
- **Intentional behavior change:** a `tauri_dry_run` dispatch run on a tag ref publishes nothing, so it no longer runs the CI gate. Tag pushes, plain dispatches, `tauri_dry_run` dispatches from branches, and `ws-canary.yml` are otherwise unchanged.
- **Non-conforming `v*` tag pushes still publish native assets and are gated.** No regex is applied on push, which preserves current behavior.

Verification:

- `actionlint` 1.7.12 with shellcheck: 0 errors on `ws-mcp-release.yml`, `werkschaft-tauri-build.yml` and `ws-canary.yml`. Ruby YAML parse OK.
- `go vet ./internal/wsrsrc/...`: OK.
- `go test ./internal/wsrsrc/... -count=1`: ok (170.9s).
- Each new test passes in isolation with `-run '^Name$'`.
- `python3 -m unittest discover -s scripts -p test_bump_ws_version.py` (Python 3.15.2): 5 OK. The system Python 3.9 hits an existing `write_text(newline=)` TypeError, which is unrelated to this change.
- `node --test scripts/release-version.test.cjs`: 2 pass.
- `code-review-lite` (large) over `bbb1d8c08a..3ddf2ec70e`: clean, with 2 Minor findings. Both are resolved: the runbook CLI check now uses the `gh run view` annotation (`6fcbb82767`), and the `(2943)` deviation is recorded above.

Deferred per `(2948)` and `(2944)`: no live dispatch rehearsal and no `pages.yml` change. The first live exercises are the next ship's tag push (gated path) and the next owner-approved forced exception. The new tests have run only on macOS; the first native Windows run will be the `ws-mcp CI` Windows leg.


## Resolution (2026-12-14)

workflow_dispatch tag/force_skip_ci_gate/reason force-publish path with fail-closed CI gate, tag_sha plumbing, contract tests and ship runbook entry
