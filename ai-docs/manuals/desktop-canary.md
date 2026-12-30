---
summary: Desktop dry runs, canary publication, signing, native acceptance, return to stable
---

# Desktop dry runs and canaries

Stable releases: [Ship ws](../ship/ws.md). Payload inventories, feeds, native acceptance: [Desktop release packaging](../../agents-plugin-tool/desktop/RELEASE.md).

- Updater signing uses the configured updater keys. Apple Developer ID signing and notarization remain deferred, and Windows Authenticode signing stays off for canary and dry-run builds (explicitly opt-in on stable releases only once SignPath approval is granted). Gatekeeper or SmartScreen may prompt during native acceptance.
- Wait for all `Electron desktop` package, combine and publish jobs. Existing Tauri and Electron installs update via the retained feed and installer identities. Send/save drafts before updating (unsent drafts and browser-local UI state do not transfer). Runtime, daemon, session and ticket data remain; Tauri browser profiles stay untouched for rollback. Follow native acceptance checks in the desktop release guide.
- Canary publication also updates the runtime manifest and signature on the moving `runtime-canary` prerelease unless it already serves a newer version. Keep the historical workflow filename, `werkschaft-tauri-assets` artifact and `werkschaft-tauri-update.json` feed names for upgrade continuity.

### Desktop dry run before shipping

After workflow changes are on `develop`, the lead can build all three platforms without publishing. From a checkout of that candidate, use its explicit numeric version (or that version with `-canary.N`):

```sh
core=$(jq -r '.plugin_version' agents-plugin-wsflow/runtime.json)
gh workflow run ws-mcp-release.yml --ref develop -f tauri_dry_run=true -f version="$core"
gh run list --workflow ws-mcp-release.yml --branch develop --event workflow_dispatch
gh run watch <run-id> --exit-status
gh run download <run-id> -n werkschaft-tauri-assets -D tauri-dry-run
export WERKSCHAFT_UPDATER_PUBLIC_KEY="$(gh variable get WERKSCHAFT_EVAL_UPDATER_PUBLIC_KEY --repo kang-sw/werkschaft --json value --jq .value)"
node agents-plugin-tool/desktop/scripts/release.cjs --verify --input tauri-dry-run --version "$core"
```

- Confirm the run's head SHA is the intended `develop` commit. Native build and Windows executable smoke also run.
- `tauri_dry_run=true` vetoes native and Electron publication even on a tag. Default development version is rejected.
- Canary dry run: `version="$core-canary.1"`, verify with the same version.
- Configure the evaluation keys; follow [desktop release packaging](../../agents-plugin-tool/desktop/RELEASE.md) for the two-channel feed and native acceptance. Run this verification before the tag push; follow the Publish CI gate and packaged-app acceptance procedures.

## Desktop canary procedure

Separate owner-operated prerelease path: publishes a desktop test build directly from `develop` without promoting `main` or merging a canary-only version bump into `develop`. Complete the install and return checks below before treating a canary as accepted. [Stable release orchestration](../ship/ws.md) stays authoritative for stable publication.

### Primary path: 1-click `develop` canary workflow (`ws-canary.yml`)

Dispatch `.github/workflows/ws-canary.yml` from `develop` (no `main` merge, no ephemeral `release/canary-*` branch, no manual tag push).

**`artifact` mode** (`mode=artifact`; dry-run only, not default):
- Runs on `develop` (or any dispatched branch); builds as Actions artifacts (no GitHub Release, no `develop`/`main` mutation): `ws-mcp-assets` (6 native binaries, `.metadata.json`, `SHA256SUMS`), `werkschaft-tauri-assets` (14-file desktop inventory per packaging guide), `ws-mcp-runtime-assets` (three runtime archives, signed feed, checksums).
- Skips `ws-mcp-ci.yml` and review-watermark gates by default (`-f run_ci=true`, optionally `-f long_tests=true`, to include CI).
- Version `<current-core>-canary.0` from `agents-plugin-wsflow/runtime.json`; no bump.
- **Signing:** default `signing=eval` (`WERKSCHAFT_EVALUATION=1`, `WERKSCHAFT_EVAL_UPDATER_*` keys; installable against an evaluation/loopback feed without production keys). `signing=production` is restricted to `refs/heads/develop` (other branches fail fast in `resolve-canary-version.py` and never receive `TAURI_SIGNING_PRIVATE_KEY`).

**`prerelease` mode** (`mode=prerelease`, default):
- Enforces `github.ref == 'refs/heads/develop'` (fails fast otherwise).
- Emits a **non-blocking** `::warning::` via `agents-plugin-tool/scripts/resolve-canary-version.py watermark` if `develop` is ahead of the review-watermark frontier (`ai-docs/.review-ledger.md`) or has a trailing `block` entry (advisory only).
- Builds, packages, signs on `develop`, publishes immediately on success. `ws-mcp-ci.yml` matrix **skipped by default** (`run_ci=false`); `-f run_ci=true` (optionally `-f long_tests=true`) opts in, and then CI must pass (CI failure blocks `publish`; skipped CI does not). `plan`, `build`, `windows-smoke`, and desktop package/sign jobs are strict publish gates either way.
- Core selection: `bump=current|patch|minor` (default `current`; `resolve-canary-version.py --bump`).
  - `current`: same core from `agents-plugin-wsflow/runtime.json` (`0.56.0` -> `0.56.0-canary.1`); the same-core stable compares greater (`0.56.0 > 0.56.0-canary.1`) and is offered by the background stable checker; users can switch between canary and stable. Use only before that core's stable exists: once stable `v<core>` exists the resolver refuses further same-core canaries. This is publication policy, not an updater limitation (the checker would still offer `v<core>` over `<core>-canary.N`).
  - `patch`: `X.Y.(Z+1)` from `runtime.json`. `minor` (owner-approved): `X.(Y+1).0` from the highest stable shipped or manifest major/minor. Use `patch`/`minor` after that core's stable shipped. Existing canaries claim counters only; they do not advance the baseline.
  - A minor canary raises the shared daemon floor; older plugin sessions need update and restart, and `Back to stable` does not restore the daemon.
- Verifies `v<core>` does not exist on origin; picks `N = max(claimed, 0) + 1` (`N >= 1`) for `v<core>-canary.<N>` across remote tags (`git ls-remote --tags origin`) and GitHub Releases, **including orphaned draft releases** from failed publishes. Drafts are invisible to `contents: read` tokens, so a checkout-free `release-scan` job (`contents: write`, develop prerelease only) lists release tags and passes them to the read-only `plan` job via `--release-tags`; a failed scan fails the plan closed.
- Ephemerally runs `agents-plugin-tool/scripts/bump-ws-version.sh <core>` inside `build`, `windows-smoke`, and `werkschaft-tauri-build.yml` `package` checkout jobs (no commit/push to `develop`/`main`), so package inventories, binary metadata, `agents-plugin-wsflow/runtime.json`, `package.cjs`, `release.cjs`, and `werkschaft-tauri-update.json` all agree on `<core>-canary.<N>`.
- Signs with production `TAURI_SIGNING_PRIVATE_KEY` and `WERKSCHAFT_UPDATER_PUBLIC_KEY` (`WERKSCHAFT_EVALUATION` unset); verifies `SHA256SUMS`, `Werkschaft-SHA256SUMS`, the signed three-platform runtime feed, and `release.cjs --verify`; publishes an **atomic draft-then-undraft** prerelease targeting `GITHUB_SHA`: `gh release create --draft --prerelease --latest=false` with all native, desktop and runtime assets -> verify every asset `uploaded` -> `gh release edit --draft=false --prerelease --latest=false` (draft cleaned up on failure), so the in-app canary updater (`electron/update-feed.cjs`) never sees a half-uploaded release.

Before dispatching `prerelease`, grade the payload under [release compatibility](release-compatibility.md). T4 cannot ship. T3 requires explicit owner approval and `bump=minor`; never `bump=current` or `bump=patch`.

```sh
# Artifact build on develop (evaluation signing, skips CI):
gh workflow run ws-canary.yml --ref develop -f mode=artifact

# Prerelease directly from develop (mode/bump default prerelease/current; CI skipped unless run_ci=true):
gh workflow run ws-canary.yml --ref develop -f mode=prerelease
gh run list --workflow ws-canary.yml --branch develop --event workflow_dispatch
gh run watch <run-id> --exit-status
```

Verify a downloaded `prerelease` payload with the production public key:

```sh
mkdir -p tauri-canary
gh release download "v<core>-canary.<N>" -p 'Werkschaft-*' -p werkschaft-tauri-update.json -D tauri-canary
export WERKSCHAFT_UPDATER_PUBLIC_KEY="$(gh variable get WERKSCHAFT_UPDATER_PUBLIC_KEY --repo kang-sw/werkschaft --json value --jq .value)"
node agents-plugin-tool/desktop/scripts/release.cjs --verify --input tauri-canary --version "<core>-canary.<N>"
```

(For `werkschaft-tauri-assets` from an `artifact` run with `signing=eval`, use `WERKSCHAFT_EVAL_UPDATER_PUBLIC_KEY`.)

### Acceptance and `Back to stable` daemon check

On a test machine: use the explicit `Canary 빌드로 업데이트` action to install the canary, restart, confirm the desktop reports the suffixed version and connects to its bundled daemon. Exercise `Back to stable`; confirm the selected `/releases/latest` stable desktop installs and reports its stable version; inspect the shared daemon version and source.

- App SemVer puts a same-core canary below stable; daemon retention keeps a healthy equal-core daemon regardless of suffix.
- `Back to stable` changes app bytes only; it never drains or downgrades the shared daemon.
- To replace equal-core canary daemon bytes: explicit `Replace daemon (same core)` action, or shut down the daemon and reconnect with the stable app.
- A lower-core stable app attaches to a healthy higher-core daemon; shut that daemon down explicitly before reconnecting if stable daemon bytes are required.

### Fallback: tag-based canary (`ws-mcp-release.yml`)

For an isolated branch/tag cut (e.g. pinned pre-bump commit, reproducing a tagged release path), the legacy tag-driven path remains:

1. Fetch origin and tags; confirm local `develop` contains `origin/develop`; cut ephemeral `release/canary-<core>` in its own worktree.
2. Select `<core>` by the primary path's `bump=current|patch|minor` rule; run `agents-plugin-tool/scripts/bump-ws-version.sh <core>` on that branch, commit, verify `plugin_version=<core>` and `release_tag=v<core>`.
3. Push the branch, dispatch `ws-mcp CI` for that exact SHA, wait for green Linux and Windows legs.
4. Refresh remote tags, pick the lowest unclaimed `v<core>-canary.N`, push only the tag (`ws-mcp-release.yml` creates the `--prerelease --latest=false` release and uploads native, desktop and runtime assets).
5. Clean up the ephemeral worktree and branch after verification; never merge the canary-only bump into `develop`, never promote `main`.
