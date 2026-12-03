# Ship: ws

Ships the `wsflow` plugin package as a cut-point release: a
`release/<version>` branch cut at the review frontier head carries the version
bump, `main` fast-forwards to it, and a `v<version>` tag on it triggers the
`ws-mcp release` GitHub Actions workflow (`.github/workflows/ws-mcp-release.yml`)
to build cross-platform `ws-mcp` assets plus signed macOS/Windows/Linux Electron packages and
publish them to the same GitHub release. `develop` keeps taking merges for the whole release; the release branch is merged back
into it afterwards, which keeps `main` an ancestor of `develop`.

Pending minor-bump/T3 work uses a dedicated `track/<minor>` branch so `develop`
stays patch-releasable; it remains distinct from the frozen `release/<version>`
shipping branch. Push `develop` and `track/*` immediately after landing commits
or merges.

## Version Strategy

For release `X.Y.Z`, source/build defaults and development examples advance
to `X.Y.(Z+1)-dev` (for example, `0.54.2-dev` for `0.54.1`). Strict SemVer
keeps post-release development daemons newer than the release. Runtime ranges
retain `X.Y.Z-dev` as their lower bound so the release also satisfies them.

The Pi retirement cut uses **0.52.0**, the approved T3 minor for the launcher
and tool boundary. The release lead applies that bump at the cut. For other
cuts, use the patch strategy below unless an approved T3 boundary specifies
the minor. A version counts as claimed once its `v<version>` tag exists on
origin. Read the version on the release branch after the Cut and Merge
release target steps, so a
merged `main` brings in the previous release's version: read
`agents-plugin-wsflow/runtime.json` `.plugin_version` and run
`git ls-remote --tags origin v<current>`:

- Non-empty (the previous ship tagged it): choose the version required for
  this cut, normally the next patch, and run
  `agents-plugin-tool/scripts/bump-ws-version.sh <next-version>`. Commit the
  script-generated version edits on the release
  branch before testing or tagging.
- Empty (an earlier bump reached the cut point but its tag was never pushed):
  reuse `<current>` as this ship's version. No bump script run, no new version
  commit.

Ordinary merges into `develop` do not bump the version. The tag is `.release_tag`
(`v<plugin_version>`). Ship refuses if `.release_tag != "v" + .plugin_version`
for `agents-plugin-wsflow/runtime.json`
(the workflow enforces the same contract).

## Release Branch

All release-branch work runs in a dedicated worktree, never in the main
checkout: parallel lead sessions share that checkout, and moving its HEAD would
land their commits on the release branch. Steps marked **(lead)** call
lead-only tools (`ws/worktree.*`, `ws/git.merge`) or hand work to
`ws:lead-delegate`, so they run in the lead session; the Execute delegate runs
the rest of Pre-flight in the worktree the lead hands it.

- Cut **(lead)**: first clear what an earlier attempt left, because a leftover
  lease or branch refuses the acquire and the later rename: release each
  `ws/worktree.list` worktree whose branch is `release/*`
  (`ws/worktree.release(path: <worktree>)`), then delete each local
  `release/*` branch (`git branch -D`), `release/pending-<short cut sha>`
  included. Then `ws/worktree.acquire(base: <cut>, target_branch:
  release/pending-<short cut sha>, profile: "full")`; run every
  release-branch command below in the returned worktree. Once Version
  Strategy has the version, rename the branch there with
  `git branch -m release/<version>`.
- Frozen branch: limit `release/pending-*` and its renamed release branch to
  the reviewed cut, prescribed release-target integration, and mechanical
  release edits: the version bump and the Pre-flight multilingual release-notes
  authoring commit. Route source fixes through `develop` and recut. Any new
  persistence, replay, or merge subsystem on the frozen branch requires an
  explicit owner decision on scope before implementation.
- Merge release target: when `git merge-base --is-ancestor main <cut>` fails
  (the cut predates the previous release's merge back), run `git merge --no-ff
  main` on the release branch before Version Strategy reads the version,
  resolving any conflict per Conflicts below.
- Promote (Publish): `git checkout main && git merge --ff-only
  <release-head>` in the release worktree.
- Merge back (Post-ship), when `git merge-base --is-ancestor <release-head>
  develop` fails (the release branch carries a bump commit or the merged
  `main`). Without it, `main` would stop being an ancestor of `develop` and
  the next release would need the Merge release target step.
  1. In the release worktree, `git checkout release/<version> && git merge
     --no-ff develop`, resolving any conflict per Conflicts below.
  2. **(lead)** When `git merge-base --is-ancestor develop release/<version>`
     fails (`develop` moved after step 1), repeat step 1, so this merge
     cannot conflict and leave an in-progress merge in the shared main
     checkout. Then, from the main checkout, `ws/git.merge(branch:
     "release/<version>", target: "develop")` and `git push origin develop`.
- Conflicts (Merge release target and Merge back) resolve in the release
  worktree. On a line `bump-ws-version.sh` writes, take the higher version.
  Hand other conflicts **(lead)** to `ws:lead-delegate` with the worktree path. Commit the merge, then rerun Pre-flight's release-contract check on
  the release branch head. A conflict is never a stop: a restart cuts at the
  same point and meets the same conflict.
- Stops **(lead)**: every stop after Cut releases the release worktree
  (`ws/worktree.release(path: <worktree>)`), which detaches its HEAD and frees
  the release branch for the restart's Cut. That covers a red Pre-flight
  test, a failed release-contract or marketplace check, a conflict
  `ws:lead-delegate` could not resolve, a declined final gate, a rejected
  push, and a red CI gate. A rejected `main` push also restores local `main`
  with `git branch -f main origin/main` once the worktree is released, and
  deletes the unpushed local tag (`git tag -d v<version>`), so the restart's
  ref check passes. A stop before the tag push restarts Pre-flight from the
  top, after a fix forward on `develop` through ordinary review when a check
  was red; the version's tag was never pushed, so Version Strategy derives
  the same version again. A Merge back stop keeps `release/<version>` for a
  later Merge back.

## Pre-flight

**Sync against origin FIRST — never ship from stale local refs.** This is the
recurring failure mode: a parallel session ships a patch, `origin/main` and the
`v<version>` tag advance, and a local ship that skipped `fetch` cuts from stale
refs (colliding on the version/tag). Every check below runs against freshly
fetched state.

- `git fetch origin --tags` — refresh remote-tracking refs and tags before any
  other check.
- Local refs are up to date: `git merge-base --is-ancestor origin/develop
  develop` (local `develop` contains all of `origin/develop`), and
  `git rev-parse main` equals `git rev-parse origin/main`. If either fails,
  **stop and reconcile first** (`git merge origin/develop` into `develop`;
  fast-forward local `main` to `origin/main`), then restart Pre-flight.
- **Release gate** **(lead)** (this project declares `release-boundary:
  present` in `AGENTS.md` `### Review Policy`): run `lead-ship`'s Release
  gate over `develop`. Check `review.marker(format: json)` `found` **first,
  before any rev-list call** — an empty `head` substituted into `git rev-list
  --count <frontier-head>..develop` resolves the empty side to `develop`'s own
  tip and silently reports `0`, which would wrongly read as clear. An override at any
  gate stop proceeds without stamping the marker (only `lead-review`'s own
  `review.stamp` step ever advances it).
- Resolve the cut point **(lead)**: `<cut>` is the head of the `pass` or
  `concern` stamp the gate's review wrote (the clean-prefix stamp's when it
  wrote one), or the frontier head when the gate ran no review. The
  `bootstrap` entry the review seeds on an empty ledger clears nothing: a
  review that wrote no `pass` or `concern` stamp stops for an explicit
  override. For an override, or the gate's own bootstrap choice, `<cut>` is
  `develop`'s tip at that decision. Proceed only when `git merge-base
  --is-ancestor <cut> main` fails; otherwise nothing is newly cleared and the
  ship stops.
- Long tests **(lead)**: ask once, before handing off Pre-flight (and thus
  before Publish's final gate), via a whiteboard ask: "long test 돌릴까요?"
  Record the choice for this ship and pass it to the delegate. Default **no**
  selects the regular group; explicit **yes** adds the long group locally and
  in CI. This choice covers only the long group; all other gates still apply.
- Release Branch: Cut **(lead)** at `<cut>` and hand the worktree to the
  delegate, which runs Merge release target when its guard fails and the
  steps below.
- Resolve this ship's version per Version Strategy on the release branch, bump
  and commit when the current version's tag is claimed, then rename the branch
  to `release/<version>`. A `release/<version>` an earlier attempt left is
  gone locally (Cut deleted it) and is replaced on origin by Publish's
  force-push: its bump never reached `develop`, so Version Strategy derives
  the same version again.
- Version tag unclaimed: `git ls-remote --tags origin v<version>` is empty for the
  bumped or reused version. A non-empty result means a concurrent release claimed the
  version; increment the patch again, commit the regenerated version edits,
  rename the branch, re-run tests, and restart the tag check.
- **Multilingual release notes:** Author
  `agents-plugin-tool/internal/wsdashboard/release_notes/v<version>.json` from
  the release-range highlights on `release/<version>`. Draft concise,
  user-facing English highlights with a `subtitle` and categorized `items`
  (`new`, `improved`, and `fixed`); keep the copy free of raw
  `/settings?section=...` URLs and internal developer disclaimers. Translate
  and review the entry across all 11 dashboard locales registered in
  `agents-plugin-tool/internal/wsi18n/`: `de`, `en`, `es`, `fr`, `it`, `ja`,
  `ko`, `pt-BR`, `ru`, `zh-Hans`, and `zh-Hant`.
  Verify locale parity and copy hygiene with
  `cd agents-plugin-tool && go test -count=1 -run TestReleaseNotes ./internal/wsdashboard`.
  Commit the embedded release-notes file on `release/<version>` as the
  prescribed release-branch edit alongside the version bump, before
  `generate-package-assets.py`, `ci-test-shard.sh all`, and `<release-head>`
  freeze; this makes both Pre-flight tests and Publish `ws-mcp CI` verify the
  exact final `<release-head>`. If the unclaimed-tag check bumps the patch
  version again after release-notes authoring, re-key/rename
  `agents-plugin-tool/internal/wsdashboard/release_notes/v<version>.json` and
  its `"version"` field to the final version, rerun
  `go test -count=1 -run TestReleaseNotes ./internal/wsdashboard`, and commit
  before running Pre-flight tests and recording `<release-head>`.
- `cd agents-plugin-tool && python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`
  on the release branch head so embedded workflow packages are populated before
  running tests in a fresh worktree.
- `cd agents-plugin-tool && bash scripts/ci-test-shard.sh all` on the release
  branch head. This runs the default group with the heavy tag. When the
  owner chose **yes**, also run `bash scripts/ci-test-shard.sh long` from
  `agents-plugin-tool` and require it to pass.
- **Targeted local Windows check (Pre-flight exception, 2026-11-27):** routine
  non-release `go test` still runs exclusively on `w5090` (to avoid Windows
  AhnLab V3 scan stalls), **except** during release `Pre-flight`: identify Go
  packages changed since the previous release tag via
  `git diff --name-only <prev-tag>..<cut-point> -- agents-plugin-tool/` (unique
  existing Go package dirs containing changes) and run targeted local Windows
  `go test -tags=heavy` on those changed packages wrapped in
  `D:/sys_lock.sh run <job> <min> -- ...`
  before dispatching `ws-mcp CI`.
- **Re-cut fast path (Windows test-only fixes):** when a release re-cut only
  fixes Windows test failures (`git diff --name-only <prior-cut>..<new-cut>`
  touches only `*_test.go` files — zero production code diff — and the prior
  cut already passed all non-Windows packages in `ci-test-shard.sh all` /
  `long`), do not duplicate a redundant ~15-minute full `w5090` all-package run.
  Verify only the affected changed Go packages on `w5090` and locally via
  `D:/sys_lock.sh run`, re-run `python3 scripts/generate-package-assets.py --check`
  if assets might be affected, and confirm the release/marketplace contracts
  before Publish (the `ws-mcp CI` gate still verifies the full Ubuntu + Windows
  matrix on `<release-head>`).
- Release contract on the release branch head: for
  `agents-plugin-wsflow/runtime.json`, assert
  `.release_tag == "v" + .plugin_version`.
- Marketplace sanity on the release branch head: `.plugins[].name` in both
  `.agents/plugins/marketplace.json` and `.claude-plugin/marketplace.json` is
  exactly `wsflow`.
- Record `git rev-parse HEAD` in the release worktree as `<release-head>`. The
  CI gate, the main promotion, and the tag in Publish all target this exact
  SHA. `develop` moving afterwards changes nothing that ships, so there is no
  tip re-check.

## Build

- No local build. The tagged push drives `ws-mcp release` on GitHub Actions,
  which requires a green `ws-mcp CI` run on the tagged commit (it does not
  re-run `go test`; Publish's CI gate is the release's only test run),
  validates the plugin release contract, builds release assets
  (`agents-plugin-tool/scripts/build-release-assets.sh`), and runs the Windows
  executable smoke.
- The `Electron desktop` jobs reuse fresh `ws-mcp-assets` on native macOS
  arm64, Windows x64 and Linux x64 runners. They assemble wsflow with
  `agents-plugin-tool/desktop/scripts/assemble-daemon-input.cjs`, validate
  daemon identity and run `desktop/scripts/package.cjs --release`. Every tag
  rebuilds the shell with its current daemon, including equal shell revisions.
- The combined `werkschaft-tauri-assets` artifact contains six payloads:
  `Werkschaft-darwin-arm64.app.tar.gz`, `Werkschaft-darwin-arm64.dmg`,
  `Werkschaft-win32-x64-setup.exe`, `Werkschaft-win32-x64.msi`,
  `Werkschaft-win32-x64-portable.zip`, and `Werkschaft-linux-x64.AppImage`.
  Their six `.sig` files, `werkschaft-tauri-update.json`, and
  `Werkschaft-SHA256SUMS` complete the strict 14-file inventory. The checksum
  file covers the DMG and every other payload, signature and feed.
- The feed keeps the legacy release version, platform keys and signatures,
  adding portable/AppImage keys and `shellRevision`. DMG serves first installs;
  macOS updates retain the `darwin-aarch64` app archive. Matching shell
  revisions fetch only the independent signed runtime. The companion
  `ws-mcp-runtime-assets` holds darwin-arm64/windows-amd64/linux-amd64 archives,
  `ws-mcp-runtime.json`, its signature, and `ws-mcp-runtime-SHA256SUMS`.
- Native CI launches the published portable ZIP, mounted DMG app and AppImage
  (xvfb/extract-and-run on Linux), checking bundled daemon startup and retained
  legacy profiles. It inspects VERSIONINFO in both Windows executables and
  verifies signatures and checksums before upload/publication.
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

## Tag

Format: `v<version>` (e.g. `v0.42.1`), read from `agents-plugin-wsflow/runtime.json`
`.release_tag`. Placed on `<release-head>` after Publish's CI gate passes and
main is promoted to it. Push: yes (covered by Publish's single final-gate
approval).

## Publish

Before the 0.52.0 publish gate, the owner verifies live OpenRouter, Sign in
with ChatGPT, and vLLM. Record those results with the gate evidence.

Order is deliberate: publish the release branch first, let `ws-mcp CI`
(`.github/workflows/ws-mcp-ci.yml`, Ubuntu lite and Ubuntu/Windows heavy
matrix, plus the long legs when requested) pass on `<release-head>`, and only then promote
`main` and push the tag. Neither `main`
nor the tag is published before the release commit is green across the full
GitHub Linux and Windows matrix, which Pre-flight alone (`w5090` Linux plus
targeted local Windows package runs) cannot fully vouch for. The final gate
precedes every push — all pushes below are reversible-only-before-they-run.

- Final gate: show version, tag, `<cut>`, `release/<version>` at
  `<release-head>`, and the publish sequence below; wait for explicit approval.
  This single approval covers the whole sequence (release branch push, CI
  wait, main + tag push): a green CI gate proceeds to the main and tag pushes
  without another prompt, and a failed one stops without further pushes.

1. `git push --force origin release/<version>`. This claims no version and
   publishes no release; `--force` replaces a `release/<version>` an earlier
   stopped attempt pushed.
2. **CI gate** on `<release-head>`. A branch push starts no `ws-mcp CI` run
   (the workflow runs only on pull requests and manual dispatch), so the gate
   dispatches one on the release branch.
   1. Reuse a run only when it already passed: `gh run list --workflow
      ws-mcp-ci.yml --commit <release-head> --json
      databaseId,headSha,event,status,conclusion`, and take the newest entry
      whose `conclusion` is `success` and whose jobs (`gh run view <run-id>
      --json jobs --jq '.jobs[] | [.name, .conclusion]'`) meet step 3 for this
      ship's long-test choice. Then continue with step 3 (`gh run watch`
      returns at once for a finished run).
   2. No such run: dispatch one with
      `gh workflow run ws-mcp-ci.yml --ref release/<version>` (append
      `-f long_tests=true` when the owner chose **yes**), then take the
      newest run from `gh run list --workflow ws-mcp-ci.yml --event
      workflow_dispatch --json databaseId,headSha,status,conclusion` and
      confirm its `headSha` equals `<release-head>`, the commit that gets
      tagged (`ws-mcp-release.yml` requires a green ws-mcp CI run on the tag's
      commit). A different `headSha` means `origin/release/<version>` moved
      after the push: stop.
   3. `gh run watch <run-id> --exit-status` (the Windows shards run in
      parallel), then `gh run view <run-id> --json jobs --jq '.jobs[] |
      [.name, .conclusion]'`. The Ubuntu lite job and all heavy matrix jobs
      must conclude `success`. With **yes**, both `go test (ubuntu-latest,
      long)` and `go test (windows-latest, long)` must also be present and
      conclude `success`. With **no**, only those two named long legs may
      conclude `skipped` (a successful long leg is also acceptable). Every
      other job must conclude `success`.

   **CI gate failure** (a failed, cancelled, timed-out, or otherwise
   nonconforming job): stop per Release Branch's Stops; `main` and the tag
   stay unpushed.
3. Once the CI gate passes: Release Branch's Promote (`main` `--ff-only` to
   `<release-head>`), `git tag v<version> <release-head>`, then
   `git push origin main` and `git push origin v<version>` — the tag push
   triggers the GitHub release workflow.

There is no "push develop first" step: develop pushes are ordinary and
independent of the release.

## Post-ship

- **Automatically** watch the `ws-mcp release` workflow run for `v<version>` to
  green (native build/publish, windows-smoke, all three Electron desktop
  builds and launch checks, and combined desktop/runtime asset
  verification/publish). This is an
  unprompted post-ship step: attach to the run without asking the user for
  approval, and report only the terminal result — green, or the failure with
  its failing job/step. Monitoring is read-only and pushes nothing, so it never
  needs a confirmation gate. (`gh run watch <run-id> --exit-status` attaches and
  exits non-zero on failure.)
- Release Branch's Merge back, in the release worktree, then from the main
  checkout.
- **(lead)** Release the release worktree
  (`ws/worktree.release(path: <worktree>)`).
- Delete the release branch: `git push origin --delete release/<version>` and
  `git branch -D release/<version>`. The next develop merge resumes normal
  development without a version bump; the next ship owns the next patch bump.

## Desktop canary procedure

This is a separate owner-operated prerelease path. It publishes a desktop test
build directly from `develop` without promoting `main` or merging a canary-only
version bump back into `develop`. Complete the manual install and return checks
below before treating a canary as accepted. Keep the stable procedure above as
the authority for stable publication.

### Primary path: 1-click `develop` canary workflow (`ws-canary.yml`)

Dispatch `.github/workflows/ws-canary.yml` directly from `develop` (zero `main`
merge, zero ephemeral `release/canary-*` branch, zero manual tag push):

- **`artifact` mode** (`mode=artifact`, default):
  - Runs on `develop` (or any dispatched branch) and builds `ws-mcp-assets`
    (all 6 native binaries, `.metadata.json`, and `SHA256SUMS`) plus
    `werkschaft-tauri-assets` (the 14-file desktop inventory above) and
    `ws-mcp-runtime-assets` (three runtime archives, signed feed and checksums)
    as GitHub Actions workflow artifacts without creating a GitHub Release or mutating `develop`/`main`.
  - Skips `ws-mcp-ci.yml` and review-watermark gates by default (pass
    `-f run_ci=true` and optionally `-f long_tests=true` to include CI).
  - Uses `<current-core>-canary.0` from `agents-plugin-wsflow/runtime.json` without
    bumping versions.
  - **Signing posture:** defaults to `signing=eval` (`WERKSCHAFT_EVALUATION=1`,
    signed with `WERKSCHAFT_EVAL_UPDATER_*` keys so the artifact is installable
    and runnable against an evaluation/loopback feed without exposing
    production keys). `signing=production` is strictly restricted to
    `refs/heads/develop` (non-`develop` branches fail fast in
    `resolve-canary-version.py` and never receive `TAURI_SIGNING_PRIVATE_KEY`).
- **`prerelease` mode** (`mode=prerelease`):
  - Enforces `github.ref == 'refs/heads/develop'` strictly (fails fast on any
    other ref).
  - Emits a **non-blocking** `::warning::` via
    `agents-plugin-tool/scripts/resolve-canary-version.py watermark` if
    `develop` is ahead of the review-watermark frontier
    (`ai-docs/.review-ledger.md`) or has a trailing `block` entry (advisory
    only; never blocks).
  - Automatically runs `.github/workflows/ws-mcp-ci.yml` via `workflow_call`
    (with optional `-f long_tests=true`) and requires it to pass before
    building.
  - Selects the canary core with `bump=patch|minor` (default `patch`;
    `resolve-canary-version.py --bump`). `patch` selects `X.Y.(Z+1)`
    from `agents-plugin-wsflow/runtime.json`. The owner-approved
    `bump=minor` flow selects `X.(Y+1).0` from the highest stable shipped
    or manifest major/minor. Existing canaries claim counters only; they do
    not advance that baseline. A minor canary raises the shared daemon floor;
    older plugin sessions require an update and restart, and `Back to stable`
    does not restore the daemon.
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
`ai-docs/manuals/release-compatibility.md` (T4 cannot ship; a T3 change must not
use this patch-core canary flow).

```sh
# Artifact build on develop (evaluation signing, skips CI):
gh workflow run ws-canary.yml --ref develop -f mode=artifact

# Full CI-gated prerelease directly from develop:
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
2. Select `<core>` using the primary path's `bump=patch|minor` rule above,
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
