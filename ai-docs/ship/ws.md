# Ship: ws

Stable releases cut a frozen `release/<version>` from `lead-ship`'s eligible
review cut. `main` fast-forwards to the tested release head; its `v<version>`
tag triggers [ws-mcp release](../../.github/workflows/ws-mcp-release.yml).
`develop` may keep accepting merges throughout; merge the release back afterwards.
Optional Desktop builds and prereleases follow [Desktop canary](../manuals/desktop-canary.md).

## Version Strategy

Ordinary develop merges do not bump versions. Pending approved T3 work stays on
`track/<minor>`, distinct from the frozen shipping branch, until owner-approved
minor integration. Otherwise use a patch release.
After integrating `main` into the cut when needed, read `.plugin_version` from
`agents-plugin-wsflow/runtime.json` and query
`git ls-remote --tags origin v<current>`.
If claimed, run `agents-plugin-tool/scripts/bump-ws-version.sh <next-version>`
and commit the generated edits; if unclaimed, reuse the current version.
Require `.release_tag == "v" + .plugin_version`.
The bump script advances source/build defaults to the next patch `-dev`;
runtime lower bounds retain the release core's `-dev` version.

## Release Branch

All release work runs in a dedicated worktree: parallel leads share the main
checkout. The lead acquires/releases worktrees and performs shared-checkout
merges; the Execute delegate performs Pre-flight in the supplied worktree.

- Cut: clean up only a confirmed abandoned attempt's worktree and local branch.
  Identify its path, branch and ownership before releasing/deleting it; other
  local `release/*` branches and active leases remain untouched.
  Acquire `ws/worktree.acquire(base: <cut>, target_branch:
  release/pending-<short-cut-sha>, profile: "full")`.
  Rename there to `release/<version>` once Version Strategy resolves it.
- If `git merge-base --is-ancestor main <cut>` fails, merge `main` with
  `git merge --no-ff main` in this worktree before resolving the version.
- Frozen scope: the reviewed cut, prescribed main integration, version edits,
  and multilingual release notes. Once cut, never re-cut or merge new features
  onto `release/<version>`. Fix release-blocking CI failures on `develop`
  first; cherry-pick only independently reviewed minimal CI-fix commits onto
  the frozen branch. Never merge moving `develop` to repair a gate failure.
- After a surgical fix, rerun affected Pre-flight checks, record a new
  `<release-head>`, and obtain a new Final Gate approval for that exact SHA.
- Resolve integration conflicts in the release worktree: take the higher
  version on lines written by `bump-ws-version.sh`; delegate other conflicts.
  Commit and recheck the release contract. Resolvable conflicts need no recut.
- On an unresolved failure, declined gate or rejected push, stop publication
  and release the attempt's worktree. Retain its branch for repair or scoped
  restart cleanup. Restart Pre-flight after repair; never reuse old SHA approval.
  On a rejected main push, release the worktree, restore local main with
  `git branch -f main origin/main`, and delete the unpushed local tag.
  After tag publication, retain the branch until Post-ship completes.

## Pre-flight

1. **First**, `git fetch origin --tags`. Require local `main == origin/main`
   and `git merge-base --is-ancestor origin/develop develop`.
   If either fails, reconcile (merge origin/develop, fast-forward main) and
   restart against freshly fetched state.
2. **Lead:** use `lead-ship`'s Release gate and its eligible `<cut>` output.
   The playbook owns review-frontier mechanics and explicit overrides.
   Stop if `git merge-base --is-ancestor <cut> main` succeeds: nothing new ships.
3. Record the owner's long-test choice once before delegation/Final Gate:
   default **no**; **yes** requires both CI long legs. Other gates always apply.
4. **Before cutting**, run the local Go/frontend/package-asset sanity gate
   on the eligible cut: build and verify frontend, generate package assets,
   then check them and run Go suites in the CI-parity environment documented
   in [ws-mcp](../manuals/ws-mcp.md#development-verification), without Playwright.
   Per `pref.local-and-thinkpad-verify-before-ci`, require `CI=1` pre-verification
   on Mac, ThinkPad Windows and OrbStack Linux before freezing the branch;
   repair baseline drift on `develop` and revalidate the cut first.
   Then cut the isolated release branch, integrate main if needed, resolve/bump
   the version and rename per Release Branch and Version Strategy.
5. Require `git ls-remote --tags origin v<version>` to be empty.
   If concurrently claimed, increment the patch, commit regenerated edits,
   rename the branch, and repeat checks for the final version.
6. Author and commit
   `agents-plugin-tool/internal/wsdashboard/release_notes/v<version>.json`
   before tests and head freeze. Provide concise user-facing `subtitle` and
   categorized `items` (`new`, `improved`, `fixed`), without raw settings
   URLs or internal disclaimers. Translate and review all 11 registered locales:
   de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant.
   If the version changes, rename/re-key the file and its `"version"` field,
   commit, and repeat verification before freezing.
7. In `agents-plugin-tool`, populate fresh-worktree embedded assets with
   `python3 scripts/generate-package-assets.py`, then require
   `python3 scripts/generate-package-assets.py --check`.
8. Identify existing Go packages changed since the previous stable tag using
   `git diff --name-only <prev-tag>..HEAD -- agents-plugin-tool/`.
   Run targeted `go test -tags=heavy` for those packages (include affected
   consumers when shared inputs change), plus `GOOS=windows go vet ./...`
   from `agents-plugin-tool`. Full local shard execution is optional;
   exact-SHA CI below is the authoritative full Ubuntu + Windows gate.
9. From `agents-plugin-tool`, require
   `go test -count=1 -run TestReleaseNotes ./internal/wsdashboard`
   for 11-locale parity and copy hygiene.
10. Check the release contract in `agents-plugin-wsflow/runtime.json`:
    `.release_tag == "v" + .plugin_version`. In both
    `.agents/plugins/marketplace.json` and `.claude-plugin/marketplace.json`,
    `.plugins[].name` must be exactly `wsflow`.
11. Record `git rev-parse HEAD` in the release worktree as `<release-head>`.
    CI, main promotion and tagging must all use this exact SHA.
    Later develop merges do not change the release scope.

## Build

No local release build. Watch required release jobs after tagging: native
build, windows-smoke on the built artifact, all three Electron package/launch
checks, and the applicable publisher. A stable tag with a desktop release
publishes through combined desktop/runtime verification/publication and
skips `publish`; native-only and canary tags publish through `publish`.
[Workflow](../../.github/workflows/ws-mcp-release.yml) owns payload inventory;
[Desktop packaging](../../agents-plugin-tool/desktop/RELEASE.md) owns feed and
installer compatibility and native acceptance.
[Desktop canary](../manuals/desktop-canary.md) covers optional dry runs.

## Tag

Use runtime.json's `v<version>` on `<release-head>`, only after the CI Gate
passes and main is promoted. Publish's single Final Gate covers the tag push.

## Publish

**Final Gate:** show version, tag, cut, branch, exact `<release-head>` and this
publish sequence; wait for explicit approval. That approval covers the branch
push, CI wait, main and tag pushes. A failed gate stops further publication.

1. `git push --force-with-lease origin release/<version>`.
   To replace a confirmed abandoned attempt, first fetch its remote branch and
   inspect the old SHA; retry with an explicit expected-SHA lease if needed.
   If that lease fails, reconcile ownership/state; never fall back to blind force.
2. **CI Gate:** use [ws-mcp CI](../../.github/workflows/ws-mcp-ci.yml).
   Reuse only a successful run for exact `<release-head>` whose jobs meet the
   recorded long-test choice. Otherwise dispatch
   `gh workflow run ws-mcp-ci.yml --ref release/<version>`
   (add `-f long_tests=true` for **yes**, and optionally
   `-f run_desktop_tests=true` to force desktop legs manually when there is no
   desktop or CI workflow diff against `origin/main`).
   Find the dispatched run and confirm `headSha == <release-head>`; stop on
   mismatch. Watch with `gh run watch <run-id> --exit-status` and inspect jobs.
   The `ws-mcp CI verdict` job must be `success`; it already enforces the full
   matrix, desktop-change, and long-test rules.
   With **yes**, also confirm both named Ubuntu/Windows long legs exist and
   succeeded: the verdict requires them only when `long_tests=true` was
   dispatched, so a reused run must have been dispatched with long tests.
   Failed, cancelled, timed-out, or missing verdict stops publication.
3. After exact-SHA green CI, promote main in the release worktree with
   `git checkout main && git merge --ff-only <release-head>`.
   Run `git tag v<version> <release-head>`, `git push origin main`, then
   `git push origin v<version>`. The tag starts the release workflow.

## Post-ship

Automatically watch `ws-mcp release` for this tag to terminal green; report a
failure with its job/step. Monitoring needs no further approval.
Merge back in the release worktree: checkout `release/<version>`, merge
`develop --no-ff`, resolve conflicts there and recheck the release contract.
Repeat if develop moved, until develop is an ancestor of the release branch.
Then the lead merges that branch into develop from the shared checkout and
pushes `origin develop`. This carries cherry-picked fixes and release edits
back and keeps main an ancestor of develop.
Release the worktree, delete only this remote `release/<version>` branch and
its local branch. A Post-ship failure retains the branch for retry.
Normal development resumes without a version bump; the next ship owns it.
