# Ship: ws

Stable releases cut a frozen `release/<version>` from `lead-ship`'s eligible
review cut. `main` fast-forwards to the tested release head; its `v<version>`
tag triggers [ws-mcp release](../../.github/workflows/ws-mcp-release.yml).
`develop` may keep accepting merges throughout; merge the release back afterwards.
Optional Desktop builds and prereleases follow [Desktop canary](../manuals/desktop-canary.md).

- The release sublead is `ship-handler`, launched by a Lead via `lead-ship`.
  It owns the release checkout, verification, delegation, publication and cleanup.
- The launching Lead owns Release Gate eligibility, post-cut delta review and
  obtaining/relaying Owner Final Gate approval on the same sublead handle.
- Home Mac Main Lead is the sole `develop` integration owner, preventing
  concurrent peer-lead and multi-host integrations from contending on `develop`.
  It also owns shared-checkout reconciliation. When another Lead launches the
  sublead, that Lead forwards packets, confirmations and approvals between
  the sublead and Main Lead; the sublead never merges into `develop` itself.

Execute in this order: Lead-owned Pre-flight steps 2–3 before launch; Release
Branch acquisition; remaining Pre-flight steps (sanity before freezing, then
main integration, version and prose); Pre-Final-Gate CI; Publish's Final Gate;
main promotion, tag and pushes; Build's release watch; Post-ship. Version
Strategy and Tag define those steps, not separate earlier actions.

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

All release work runs in a dedicated pooled worktree; parallel leads share
the main checkout. The sublead acquires, owns and releases its worktree with
`ws/worktree.acquire` / `ws/worktree.release`, using the returned key there.

- **Cut:** clean up only a confirmed abandoned attempt's worktree and local
  branch. Identify its path, branch and ownership before releasing/deleting
  it; other local `release/*` branches and active leases remain untouched.
  If cleanup needs another owner's authority, return `blocked` to the launching
  Lead for that cleanup. Acquire `ws/worktree.acquire(base: <cut>, target_branch:
  release/pending-<short-cut-sha>, profile: "full")`. Run pre-cut sanity there
  before freezing the branch. Rename there to `release/<version>` once
  Version Strategy resolves it.
- **Merge release target:** after sanity passes, if
  `git merge-base --is-ancestor origin/main <cut>` fails, run
  `git merge --no-ff origin/main` in this worktree before resolving the version.
- **Immediate branch cut & scoped cherry-picks (Owner 2026-12-28 policy):** cut `release/<version>` immediately at the shipping decision point so `develop` is never frozen for next-version merges; merge `release/<version>` back to `develop` post-ship. Frozen scope is the reviewed cut, prescribed main integration, version edits, multilingual release notes, plus only independently reviewed commits that have already landed on `develop` and fall into one of three narrow categories: (1) minimal release-blocking production fixes (Branch B below), (2) explicit Owner-approved release additions, or (3) explicit Owner-approved CI-unblocking test/shard stabilization fixes when the Owner elects to clear CI rather than ship under Branch A's `force_skip_ci_gate=true` exception. Every cherry-pick records a new `<release-head>`, re-verifies exact-SHA CI, passes Lead delta review, and requires fresh Owner Final Gate approval. Never merge moving `develop` into `release/<version>` or pick unapproved next-version work.
- After a surgical fix, rerun affected Pre-flight checks, record a new
  `<release-head>`, re-verify CI, and obtain Final Gate approval for that SHA.
- Resolve integration conflicts in the release worktree: take the higher
  version on lines written by `bump-ws-version.sh`; delegate other conflicts.
  Commit and recheck the release contract. Resolvable conflicts need no recut.
- Keep the release checkout at Final Gate and cross-owner handoff stops.
  An unresolved failure or declined gate ends the attempt: release its
  worktree and retain its branch for repair or scoped restart cleanup.
  Restart Pre-flight after repair; never reuse old SHA approval.
  A publish failure or rejected push first returns `blocked`, listing pushes
  already made and recovery; perform recovery on the launching Lead's resume.
  Release the attempt's worktree and retain the branch; on a rejected main
  push, delete only its unpushed local tag and request Lead recovery below.
  After tag publication, retain the branch until Post-ship completes.
- **Lead:** rejected-main-push recovery: Main Lead restores local main in the
  shared checkout with `git branch -f main origin/main` after a fresh fetch
  and release of the release worktree. Confirm recovery on the same handle;
  restart checks before another publication attempt.

## Pre-flight

1. In the freshly acquired worktree, first `git fetch origin --tags`.
   Check local `main == origin/main`,
   `git merge-base --is-ancestor origin/develop develop`, and
   `git merge-base --is-ancestor <cut> origin/develop`.
   Drift that needs reconciliation → return `blocked` with the refs to the
   launching Lead for Main Lead to reconcile and confirm; fetch and recheck.
   The sublead never merges or fast-forwards local `develop`/`main` in the
   shared checkout. Stop if
   `git merge-base --is-ancestor <cut> origin/main` succeeds: nothing new ships.
2. **Lead:** use `lead-ship`'s Release gate and eligible `<cut>` output.
   Its `Cut point:` task-block input completes this step; the launching Lead
   owns review-frontier mechanics and explicit overrides.
3. **Lead:** record the Owner's long-test choice before launch and pass it as
   a `Lead results:` entry: default **no**; **yes** requires both CI long legs.
   Other gates always apply.
4. Before freezing, run the local Go/frontend/package-asset sanity gate on
   the eligible cut in the freshly acquired worktree: build and verify
   frontend, generate package assets, then check them and run Go suites in
   the CI-parity environment documented in
   [ws-mcp](../manuals/ws-mcp.md#development-verification), without Playwright.
   Per `pref.local-and-thinkpad-verify-before-ci`, require targeted `CI=1`
   3-OS preflight on changed/touched packages and OS-sensitive seams across
   Mac, ThinkPad Windows, and OrbStack Linux before freezing the branch,
   including `WS_SHARD_LOG_DIR` isolation in
   [testing](../manuals/testing.md#tiered-2-vcpu-contention-stress) and
   [Host and environment isolation](../manuals/testing.md#host-and-environment-isolation),
   rather than duplicating the entire full 3-OS CI matrix locally; GHA CI
   remains the authoritative full 3-OS matrix.
   Baseline drift needing a code fix uses Fix handoff; Main Lead lands it on
   `develop`, then the launching Lead revalidates the eligible cut. If the cut
   changes before freezing, release the provisional checkout and reacquire
   at that cut; repeat sanity. Then freeze the isolated release branch,
   integrate main if needed, resolve/bump the version and rename per
   Release Branch and Version Strategy.
5. Require `git ls-remote --tags origin v<version>` to be empty.
   If concurrently claimed, increment the patch, commit regenerated edits,
   rename the branch, and repeat checks for the final version.
6. Delegate release prose to `prose-writer`: author and commit
   `agents-plugin-tool/internal/wsdashboard/release_notes/v<version>.json`
   before tests and head freeze. Require concise user-facing `subtitle` and
   categorized `items` (`new`, `improved`, `fixed`), without raw settings
   URLs or internal disclaimers. Translate and review all 11 registered locales:
   de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant.
   If the version changes, rename/re-key the file and its `"version"` field,
   commit, and repeat verification before freezing the head.
7. In `agents-plugin-tool`, populate fresh-worktree embedded assets with
   `python3 scripts/generate-package-assets.py`, then require
   `python3 scripts/generate-package-assets.py --check`.
8. Identify existing Go packages changed since the previous stable tag using
   `git diff --name-only <prev-tag>..HEAD -- agents-plugin-tool/`.
   Run targeted `go test -tags=heavy` for those packages (include affected
   consumers when shared inputs change), plus `GOOS=windows go vet ./...`
   from `agents-plugin-tool`. Complete the
   [release-preflight](../manuals/testing.md#tiered-2-vcpu-contention-stress)
   verification before triggering production CI; exact-SHA CI below remains the
   authoritative full Ubuntu + Windows gate.
9. From `agents-plugin-tool`, require
   `go test -count=1 -run TestReleaseNotes ./internal/wsdashboard`
   for 11-locale parity and copy hygiene.
10. Check the release contract in `agents-plugin-wsflow/runtime.json`:
    `.release_tag == "v" + .plugin_version`. In both
    `.agents/plugins/marketplace.json` and `.claude-plugin/marketplace.json`,
    `.plugins[].name` must be exactly `wsflow`.
11. Record `git rev-parse HEAD` in the release worktree as `<release-head>`.
    CI, main promotion and tagging must all use this exact SHA.
    List post-cut commits for the launching Lead's delta review.
    Later develop merges do not change the release scope.

## Fix handoff

For a pre-flight failure needing a fix, a post-cut CI failure admitted by
Branch B below, or an explicit Owner-approved release addition or CI-unblocking
test/shard stabilization fix:

1. Acquire a separate pooled fix worktree on `impl/develop/<fix>` based on
   freshly fetched `origin/develop`. Delegate implementation to
   `delegate-implementer`, then obtain independent `code-review-lite` CLEAR.
   Children never push, tag, promote or publish. Release the fix worktree,
   retaining its branch and review report for the handoff. When Main Lead
   works from another clone, push `impl/develop/<fix>` (a non-target branch)
   so it can fetch the branch.
2. Return `blocked` with a concise Ready-to-Merge packet: `branch`, `base/head
   SHA`, `review report path`, `verification summary`. The launching Lead
   lands it if Main Lead, otherwise forwards it to Main Lead and relays the
   confirmation on this same sublead handle. Keep the release checkout.
3. Once Main Lead confirms the approved fix or addition landed on `develop`,
   fetch and cherry-pick only the confirmed, independently reviewed commits in
   that approved scope onto `release/<version>`. Record the new
   `<release-head>`, rerun affected Pre-flight checks, push the release branch
   and re-verify exact-SHA CI. Before freezing, instead revalidate the cut and
   repeat Pre-flight step 4. Any previous Final Gate approval is void. Never
   merge into `develop` yourself or merge moving `develop` into the frozen
   release.

## Pre-Final-Gate CI

Run after Pre-flight and before Final Gate. Before approval, only two
non-target branch destinations are authorized for pushing: the
`release/<version>` staging push below and the cross-clone
`impl/develop/<fix>` push in Fix handoff step 1. `main` and every tag push wait
for Final Gate approval.

**Test/Fixture Isolation First — Shipping Strictly Prioritized Over CI Reruns:**
Never treat a CI failure as a default trigger for another full CI rerun. On
**EVERY CI failure, starting from Run 1**, the **mandatory first gate** is an
`explore:xlarge` investigation of whether all failures are isolated to test
code (`*_test.*`, fixtures/helpers/clocks/timeouts), CI shard/watchdog budgets,
or CI scripts/workflows excluded from shipped production binaries.
`ship-handler` is **strictly forbidden** from bypassing this gate with phrases
like 'no disproof exception claimed' or proposing test-fix reruns on
`release/<version>`. Below `xlarge` tier, it MUST immediately stop with
`blocked(needs_xlarge_disproof)`, listing every failing job, test name,
source/log path and shard artifact path, so the Lead runs `explore:xlarge`
FIRST and resumes the same handler with the report.

**Per-CI-Run Wall-Clock Budget (30 minutes):** Keep each CI run cycle within
**30 minutes** wall-clock, **excluding code editing and independent review
time** (i.e., targeted preflight verification + push + GHA CI run execution
<= 30 minutes per CI run). Enforce this by:
- Keeping local pre-push checks strictly targeted to changed packages and seams
  (never duplicating the full 3-OS matrix locally).
- Keeping `long_tests=no` unless explicitly requested by the Owner.
- Flagging and investigating immediately if a CI run or preflight verification
  approaches or exceeds the 30-minute per-run budget (e.g., hung shard, bloated
  preflight, or excessive test duration).
- Carrying the cycle's absolute deadline into CI. CI retries failed tests
  automatically ([CI automatic test retries](../manuals/testing.md#ci-automatic-test-retries)),
  and those retries share the remaining cycle budget, so preflight and push
  time must count.
  When targeted preflight verification starts, compute the epoch-seconds cutoff
  once and record it with `<release-head>`; shell state does not survive
  between commands, so a plain variable is lost:

  ```bash
  # Run once when targeted preflight starts; record the printed value.
  retry_deadline=$(( $(date +%s) + 1800 ))
  echo "retry_deadline=$retry_deadline"
  ```

  Each CI run cycle records its own value; never reuse one from an earlier
  cycle. The workflow takes the earliest of this input, the originating run
  start plus 30 minutes, and each job's own limit, so a supplied value can only
  shorten the retry window and never extends it. Editing and independent review
  stay outside the cycle, as above.

1. `git push --force-with-lease origin release/<version>`.
   To replace a confirmed abandoned attempt, first fetch its remote branch and
   inspect the old SHA; retry with an explicit expected-SHA lease if needed.
   If that lease fails, reconcile ownership/state; never fall back to blind force.
2. **CI Gate:** use [ws-mcp CI](../../.github/workflows/ws-mcp-ci.yml).
   Reuse only a successful run for exact `<release-head>` whose jobs meet the
   recorded long-test choice. Otherwise dispatch
   `gh workflow run ws-mcp-ci.yml --ref release/<version> -f retry_deadline=<recorded-epoch>`
   (add `-f long_tests=true` for **yes**, and optionally
   `-f run_desktop_tests=true` to force desktop legs manually when there is no
   desktop or CI workflow diff against `origin/main`). Before running the
   example, substitute the recorded epoch and the release branch for the two
   placeholders; it checks the epoch in a fresh shell:

   ```bash
   release_branch="release/<version>"   # replace with the real release branch
   retry_deadline="<recorded-epoch>"   # replace with the recorded digits
   case "$retry_deadline" in ''|*[!0-9]*) echo "retry_deadline must be epoch seconds" >&2; exit 2;; esac
   [ "$(date +%s)" -lt "$retry_deadline" ] ||
     echo "warning: the 30-minute cycle is already spent; investigate before dispatching" >&2
   gh workflow run ws-mcp-ci.yml --ref "$release_branch" -f retry_deadline="$retry_deadline"
   ```

   Without a deadline, retries would restart from the dispatched run's own
   start and ignore the time preflight and push already used. A passed deadline
   disables further retries but not first attempts, so flag it as a budget
   overrun rather than waiting for a red run. Reuse of a successful exact-SHA
   run, the exact-SHA check, and full-run reruns are unchanged: the automatic
   retries stay inside one run, and a red verdict still takes the mandatory
   two-branch gate below.
   Find the dispatched run and confirm `headSha == <release-head>`; stop on
   mismatch. Watch with `gh run watch <run-id> --exit-status` and inspect jobs.
   The `ws-mcp CI verdict` job must be `success`; it already enforces the full
   matrix, desktop-change, and long-test rules.
   With **yes**, also confirm both named Ubuntu/Windows long legs exist and
   succeeded: the verdict requires them only when `long_tests=true` was
   dispatched, so a reused run must have been dispatched with long tests.
   A failed, cancelled, timed-out, or missing verdict stops publication:
   - **Every CI Failure (Mandatory Two-Branch Gate — Test-Only Shipping First):**
     Run `explore:xlarge` FIRST, using the escalation rule above.
     - **Eligible shipping-exception scope:** test-only defects (`*_test.*`,
       fixtures, helpers, fake clocks, undersized test HTTP/process timeouts,
       harness cleanup), CI shard/watchdog time-budget exhaustion, and CI
       harness/workflow scripts excluded from shipped production binaries.
     - **Practical engineering disproof bar (NOT unattainable philosophical
       proof):** require source-backed evidence that the failure arises in
       test/fixture/CI-harness code, with **no affirmative evidence of a shipped
       production binary, runtime, or behavioral defect**. Never reject Branch A
       solely because a test-only client timeout aborted before an unlogged
       (`io.Discard`) test server recorded completion, or because a subsequent
       run cannot retroactively observe an earlier aborted request.
     - **Branch A — Test-only / Fixture-only / CI-harness-only (DEFAULT PRIORITY
       PATH): STOP IMMEDIATELY. Do NOT autonomously cherry-pick test fixes onto
       `release/<version>` and do NOT launch another CI rerun.** Escalate
       straight to Final Gate with the `explore:xlarge` report attached for
       explicit Owner approval to ship via `force_skip_ci_gate=true`
       (NEVER auto-bypass Final Gate). A CI-unblocking test/shard stabilization
       fix may be cherry-picked onto `release/<version>` only on explicit Owner
       instruction, after it lands on `develop` and receives independent review;
       routine test/fixture/budget hygiene stays strictly on `develop`; they
       never hold the release hostage.
     - **Branch B — Confirmed Production Defect ONLY:** only when
       `explore:xlarge` identifies a genuine shipped production binary/runtime
       defect (or an unexplained crash/panic/assertion failure in non-test
       production code) may the release enter Fix handoff -> minimal production
       fix on `develop` -> independent review -> cherry-pick onto
       `release/<version>` -> targeted preflight -> push -> CI rerun. Never
       chain reruns for test/fixture/budget failures. If neither branch can be
       established, return `blocked` with the unresolved evidence; uncertainty
       alone never authorizes a fix-and-rerun loop.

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

Format: runtime.json's `v<version>` on `<release-head>`. Push: yes, in Publish
only after CI Gate clearance (exact-SHA CI GREEN, or Owner-approved
test-only/CI-harness disproof exception), Final Gate approval and main promotion.

## Publish

**Final Gate:** strictly after GHA CI GREEN on exact `<release-head>`—or under
the test-only/CI-harness disproof exception with the full `explore:xlarge`
disproof report attached alongside the failed CI run link—return `ask-user`
to the launching Lead
showing version, tag, cut, branch, exact `<release-head>`, CI run (plus any
test-only/CI-harness disproof report), and remaining sequence: main ff-only
promotion,
`git tag v<version> <release-head>`, `git push origin main`,
`git push origin v<version>`, release watch, merge-back handoff and scoped cleanup.
Under the test-only/CI-harness disproof exception, the remaining sequence
(and Owner's approval scope) also lists the force-publish dispatch and, for a stable tag,
the `pages.yml` refresh below.
The launching Lead reviews the post-cut delta and relays Owner's explicit
approval: `Approved: <release-head SHA>; scope: <publish sequence>` matching
that sequence. Main Lead relays it when it launched the sublead; otherwise
the launching peer Lead forwards it, matching the packet route.
Even when `explore:xlarge` establishes the test-only/CI-harness disproof
exception (from Run 1 onward), NEVER auto-bypass Final Gate: explicit Owner
approval is required to publish; otherwise halt the release. Test hygiene
remains separate on `develop`.
Any change to `<release-head>` before the last publish push voids approval;
rerun affected checks and CI, and return for fresh approval of the new head.

1. Re-check that HEAD, `release/<version>` and the fetched remote release
   branch tip equal the approved SHA, and approval scope matches the sequence.
   A mismatch stops for the launching Lead's delta review and fresh approval.
   No main promotion, main push or tag push precedes that approval.
2. **Promote:** in the release worktree run
   `git checkout main && git merge --ff-only <release-head>`.
   If another worktree holds main, return `blocked` for Main Lead to free it;
   never force checkout or mutate that shared checkout yourself.
   Run `git tag v<version> <release-head>`, `git push origin main`, then
   `git push origin v<version>`. The tag starts the release workflow.
3. Watch `ws-mcp release` for this tag to terminal green, checking all required
   Build jobs/publishers. Report a failure with its job/step and pushes already
   made; follow Release Branch recovery. Monitoring needs no further approval.

**test-only/CI-harness disproof exception:** never commit temporary workflow
edits or reverts on `main` (e.g., tag exemptions in `ws-mcp-release.yml`) for this exception;
this dispatch is the only override path.

1. After Promote pushes the tag, the tag-push `ws-mcp release` run is expected
   to fail at `Require green ws-mcp CI on the tagged commit`; that failure is
   the expected signal, not a release failure.
2. Run `gh workflow run ws-mcp-release.yml --ref main -f tag=v<version> -f force_skip_ci_gate=true -f reason="<owner approval & disproof summary>"`.
   `reason` is mandatory (recorded in the Actions job summary only, never in
   release notes); the run fails fast without it or a valid existing tag.
3. Find the run (`gh run list --workflow ws-mcp-release.yml --branch main --event workflow_dispatch`),
   confirm `gh run view <run-id>` shows the build annotation
   `force_skip_ci_gate: CI gate skipped for v<version> (<release-head>)`
   (stop on mismatch; the web UI's job summary holds the full
   `ws-mcp CI gate override` record with the reason), and watch it to terminal
   green like step 3, checking the same required jobs.
4. For a stable tag only, once green, run `gh workflow run pages.yml --ref main`
   to refresh site download data (a dispatch skips `pages.yml`'s `workflow_run`
   refresh, and a tagless dispatch resolves GitHub Latest; canary tags skip).

Caveat: a dispatch runs `main`'s release YAML against the tag's source tree, so
forcing an old tag works only while `main`'s release workflow still matches that
tree's build scripts and layout.

## Post-ship

1. **Merge back:** in the release worktree checkout `release/<version>`,
   fetch and merge current develop with `git merge --no-ff origin/develop`.
   Resolve conflicts there and recheck the release contract. Repeat if develop
   moved, until fetched `origin/develop` is an ancestor of the release branch.
   These post-publication merge commits do not change the shipped head or tag.
2. Push `release/<version>` with the merge-back commits, then return
   `blocked` with a merge-back packet (branch, base/head SHA, conflict
   resolutions and verification summary) for the launching Lead to land or
   forward to Main Lead. Main Lead merges it into `develop` from the shared
   checkout and pushes `origin develop`, confirming the landed SHA. If develop
   moved before landing, repeat preparation and handoff. This carries
   cherry-picked fixes and release edits back and keeps main an ancestor of
   develop. Keep the release worktree until confirmation.
3. After Main Lead confirms merge-back landed, release the worktree with
   `ws/worktree.release` and delete only this remote/local `release/<version>`
   branch. A Post-ship failure retains the branch for retry.
   Normal development resumes without a version bump; the next ship owns it.
