---
summary: Optional Desktop dry runs, canary publication, signing, native acceptance, and return to stable
---

# Desktop dry runs and canaries

Stable releases follow [Ship ws](../ship/ws.md). Payload inventories, feeds, and
native acceptance are defined in [Desktop release packaging](../../agents-plugin-tool/desktop/RELEASE.md).

- Updater signing uses the configured updater keys. Apple Developer ID signing
  and notarization and Windows Authenticode signing remain deferred.
  Gatekeeper or SmartScreen may prompt during native acceptance.
- Wait for all `Electron desktop` package, combine and publish jobs. Existing
  Tauri and Electron installs update through the retained feed and installer
  identities. Send or save drafts before updating: unsent drafts and browser-local
  UI state do not transfer. Runtime, daemon, session and ticket data remain;
  Tauri browser profiles stay untouched for rollback. Follow the native
  acceptance checks in the desktop release guide.
- Canary publication also updates the runtime manifest and signature on the
  moving `runtime-canary` prerelease unless it already serves a newer version.
  Keep the historical workflow filename, `werkschaft-tauri-assets` artifact
  and `werkschaft-tauri-update.json` feed names for upgrade continuity.


### Desktop dry run before shipping

After the workflow changes are on `develop`, the lead can build all three platforms
without publishing. From a checkout of that candidate, use its explicit
numeric version (or that version with `-canary.N`):

```sh
core=$(jq -r '.plugin_version' agents-plugin-wsflow/runtime.json)
gh workflow run ws-mcp-release.yml --ref develop -f tauri_dry_run=true -f version="$core"
gh run list --workflow ws-mcp-release.yml --branch develop --event workflow_dispatch
gh run watch <run-id> --exit-status
gh run download <run-id> -n werkschaft-tauri-assets -D tauri-dry-run
export WERKSCHAFT_UPDATER_PUBLIC_KEY="$(gh variable get WERKSCHAFT_EVAL_UPDATER_PUBLIC_KEY --repo kang-sw/werkschaft --json value --jq .value)"
node agents-plugin-tool/desktop/scripts/release.cjs --verify --input tauri-dry-run --version "$core"
```

Confirm the selected run's head SHA is the intended `develop` commit. The
native build and Windows executable smoke also run. `tauri_dry_run=true`
vetoes native and Electron publication even on a tag. The default development
version is rejected. For a canary dry run, pass `version="$core-canary.1"`
and verify with that same version. Configure the evaluation keys and follow
[desktop release packaging](../../agents-plugin-tool/desktop/RELEASE.md)
for the two-channel feed and native acceptance checks. Keep this verification
before the tag push and follow the Publish CI gate and packaged-app
acceptance procedures.

## Desktop canary procedure

This is a separate owner-operated prerelease path. It publishes a desktop test
build directly from `develop` without promoting `main` or merging a canary-only
version bump back into `develop`. Complete the manual install and return checks
below before treating a canary as accepted. Keep [stable release orchestration](../ship/ws.md) as the authority for stable publication.

### Primary path: 1-click `develop` canary workflow (`ws-canary.yml`)

Dispatch `.github/workflows/ws-canary.yml` directly from `develop` (zero `main`
merge, zero ephemeral `release/canary-*` branch, zero manual tag push):

- **`artifact` mode** (`mode=artifact`, dry-run only; not the default):
  - Runs on `develop` (or any dispatched branch) and builds `ws-mcp-assets`
    (all 6 native binaries, `.metadata.json`, and `SHA256SUMS`) plus
    `werkschaft-tauri-assets` (the 14-file desktop inventory in the packaging guide) and
    `ws-mcp-runtime-assets` (three runtime archives, signed feed and checksums)
    as GitHub Actions workflow artifacts without creating a GitHub Release or mutating `develop`/`main`.
  - Skips `ws-mcp-ci.yml` and review-watermark gates by default (pass
    `-f run_ci=true` and optionally `-f long_tests=true` to include CI;
    see the `prerelease` mode CI opt-in below).
  - Uses `<current-core>-canary.0` from `agents-plugin-wsflow/runtime.json` without
    bumping versions.
  - **Signing posture:** defaults to `signing=eval` (`WERKSCHAFT_EVALUATION=1`,
    signed with `WERKSCHAFT_EVAL_UPDATER_*` keys so the artifact is installable
    and runnable against an evaluation/loopback feed without exposing
    production keys). `signing=production` is strictly restricted to
    `refs/heads/develop` (non-`develop` branches fail fast in
    `resolve-canary-version.py` and never receive `TAURI_SIGNING_PRIVATE_KEY`).
- **`prerelease` mode** (`mode=prerelease`, default):
  - Enforces `github.ref == 'refs/heads/develop'` strictly (fails fast on any
    other ref).
  - Emits a **non-blocking** `::warning::` via
    `agents-plugin-tool/scripts/resolve-canary-version.py watermark` if
    `develop` is ahead of the review-watermark frontier
    (`ai-docs/.review-ledger.md`) or has a trailing `block` entry (advisory
    only; never blocks).
  - Builds, packages and signs on `develop`, then publishes immediately on
    build/package/sign success. The `ws-mcp-ci.yml` matrix is **skipped by
    default** (`run_ci=false`); pass `-f run_ci=true` (and optionally
    `-f long_tests=true`) to opt in, in which case CI must pass before
    publishing (a CI failure blocks `publish`; a skipped CI does not).
    `plan`, `build`, `windows-smoke`, and the desktop package/sign jobs
    remain strict publish gates in both cases.
  - Selects the canary core with `bump=current|patch|minor` (default
    `current`; `resolve-canary-version.py --bump`). `current` keeps the
    same core from `agents-plugin-wsflow/runtime.json` (for example
    `0.56.0` -> `0.56.0-canary.1`), so the upcoming same-core stable
    release compares greater (`0.56.0 > 0.56.0-canary.1`) and is offered
    automatically by the background stable checker, while users can still
    switch back and forth between canary and stable. Use `current` before
    that core's stable release exists; once stable `v<core>` exists the
    resolver refuses further same-core canaries. That refusal is
    publication policy, not an updater limitation (the stable checker
    would still offer `v<core>` over `<core>-canary.N`): after the stable
    ships, use `patch`/`minor` for later canaries instead of emitting more
    `<core>-canary.N` builds. Use
    `patch`/`minor` after that core's stable has shipped: `patch` selects
    `X.Y.(Z+1)` from `agents-plugin-wsflow/runtime.json`, and the
    owner-approved `bump=minor` flow selects `X.(Y+1).0` from the highest
    stable shipped or manifest major/minor. Existing canaries claim
    counters only; they do not advance that baseline. A minor canary raises
    the shared daemon floor; older plugin sessions require an update and
    restart, and `Back to stable` does not restore the daemon.
  - Verifies `v<core>` does not already exist on origin and picks the next
    monotonic integer `N = max(claimed, 0) + 1` (`N >= 1`) for
    `v<core>-canary.<N>` across remote tags (`git ls-remote --tags origin`)
    and GitHub Releases, **including orphaned draft releases** left by a
    failed publish. Drafts are invisible to `contents: read` tokens, so a
    checkout-free `release-scan` job (`contents: write`, develop prerelease
    only) lists release tags and hands them to the read-only `plan` job via
    `--release-tags`; a failed scan fails the plan closed.
  - Ephemerally runs `agents-plugin-tool/scripts/bump-ws-version.sh <core>`
    inside the `build`, `windows-smoke`, and `werkschaft-tauri-build.yml`
    `package` checkout jobs without committing or pushing to `develop`/`main`,
    so embedded package inventories, binary metadata,
    `agents-plugin-wsflow/runtime.json`, `package.cjs`, `release.cjs`, and
    `werkschaft-tauri-update.json` all agree on `<core>-canary.<N>`.
  - Signs with production `TAURI_SIGNING_PRIVATE_KEY` and
    `WERKSCHAFT_UPDATER_PUBLIC_KEY` (`WERKSCHAFT_EVALUATION` unset), verifies
    `SHA256SUMS`, `Werkschaft-SHA256SUMS`, the signed three-platform runtime
    feed, and `release.cjs --verify`, and publishes an **atomic
    draft-then-undraft** prerelease targeting `GITHUB_SHA` (`gh release create
    --draft --prerelease --latest=false` with all native, desktop and runtime assets ->
    verify every asset is `uploaded` -> `gh release edit --draft=false
    --prerelease --latest=false`, cleaning up the draft on failure), so the
    in-app canary updater (`electron/update-feed.cjs`) never observes a half-uploaded release.

Before dispatching `prerelease` mode, grade the payload under
[release compatibility](release-compatibility.md). T4 cannot ship. A T3 change
requires explicit owner approval and `bump=minor`; it cannot use
`bump=current` or `bump=patch`.

```sh
# Artifact build on develop (evaluation signing, skips CI):
gh workflow run ws-canary.yml --ref develop -f mode=artifact

# Build-only prerelease directly from develop (mode/bump default to
# prerelease/current; CI skipped unless run_ci=true):
gh workflow run ws-canary.yml --ref develop -f mode=prerelease
gh run list --workflow ws-canary.yml --branch develop --event workflow_dispatch
gh run watch <run-id> --exit-status
```

Verify a downloaded `prerelease` payload locally with the production public key:

```sh
mkdir -p tauri-canary
gh release download "v<core>-canary.<N>" -p 'Werkschaft-*' -p werkschaft-tauri-update.json -D tauri-canary
export WERKSCHAFT_UPDATER_PUBLIC_KEY="$(gh variable get WERKSCHAFT_UPDATER_PUBLIC_KEY --repo kang-sw/werkschaft --json value --jq .value)"
node agents-plugin-tool/desktop/scripts/release.cjs --verify --input tauri-canary --version "<core>-canary.<N>"
```

(Or verify `werkschaft-tauri-assets` downloaded from an `artifact` run with
`WERKSCHAFT_EVAL_UPDATER_PUBLIC_KEY` when `signing=eval`.)

### Acceptance and `Back to stable` daemon check

On a test machine, use the explicit `Canary 빌드로 업데이트` action to install
the canary, restart, and confirm the desktop reports the suffixed version and
connects to its bundled daemon. Exercise `Back to stable`, confirm the selected
`/releases/latest` stable desktop installs and reports its stable version, then
inspect the shared daemon version and source. App SemVer puts a same-core canary
below stable, while daemon retention keeps a healthy equal-core daemon
regardless of suffix. `Back to stable` changes app bytes; it never drains or
downgrades the shared daemon. If equal-core canary daemon bytes must be replaced,
use the explicit `Replace daemon (same core)` action or shut down the daemon and
reconnect with the stable app. A lower-core stable app attaches to a healthy
higher-core daemon; shut that daemon down explicitly before reconnecting if
stable daemon bytes are required.

### Fallback: tag-based canary (`ws-mcp-release.yml`)

When an isolated branch/tag cut is explicitly needed (for example testing a
pinned pre-bump commit or reproducing a tagged release path), the legacy
tag-driven path remains intact:

1. Fetch origin and tags, confirm local `develop` contains `origin/develop`, and
   cut an ephemeral `release/canary-<core>` branch in its own worktree.
2. Select `<core>` using the primary path's `bump=current|patch|minor` rule above,
   then run `agents-plugin-tool/scripts/bump-ws-version.sh <core>` on that
   branch, commit, and verify `plugin_version=<core>`
   and `release_tag=v<core>`.
3. Push the ephemeral branch, dispatch `ws-mcp CI` for that exact SHA, and wait
   for green Linux and Windows legs.
4. Refresh remote tags, pick the lowest unclaimed `v<core>-canary.N` tag, and
   push only the tag (`ws-mcp-release.yml` creates the `--prerelease
   --latest=false` release and uploads native, desktop and runtime assets).
5. Clean up the ephemeral worktree and branch after verification; never merge
   the canary-only bump into `develop` and never promote `main`.
