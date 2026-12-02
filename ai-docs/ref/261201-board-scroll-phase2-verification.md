# Board scroll controller Phase 2 verification — 2026-12-02

Ticket: 261201-feat-ws-board-single-scroll-controller.
Branch: impl/develop/stuck-brick-grape.
Implementation base: 0a70c87d124e05d9f4fd4b4b4d0035a89a48935a.
Implementation commit: 65a2af0f51b153a9684848cf291eb256029701f7.
Initial settings-fixture repair: e632a98a52c0f771a0120460ead17528c69ef8af.

## Baseline and preparation

Read both phase plans, the Phase 1 Result and verification receipt, and the
six applicable dashboard-style, performance, testing, release-compatibility,
shipped-surface-boundary and frontend-typescript manuals before editing.
The root AGENTS.md and latest 50-commit graph were read; repo notes are absent.

From agents-plugin-tool/:

- `node frontend/build.mjs --install` — exit 0; seven generated bundles.
- `python3 scripts/generate-package-assets.py` — exit 0.
- `env -u WS_PLAYWRIGHT_MODULE node --test internal/wsdashboard/*.test.js` —
  baseline: 852 tests, 851 passed, one inherited fixture failure, zero skips.
- `env -u WS_PLAYWRIGHT_MODULE node --test internal/wsdashboard/testdata/*.test.cjs`
  — baseline: 1,358 tests, 1,339 passed, one inherited fixture failure, 18 skips.

Both failures were missing `Element.matches` in settings fake DOMs used by
the existing transfer draft listener. Commit `e632a98a52` repairs the browser
API in those fixtures with unchanged assertions; the oversized settings test
shrinks by renaming its existing selector implementation. The two targeted
suites passed 39/39, no skips. These repairs preceded scroll source edits.

The full initial dashboard Go run also exposed stale extracted-source fixtures:
missing conversation-frame adapters, DOM `querySelector`, a viewKit handle
`end()` method, and an attachment-cap message still expecting "images".
The fixtures now supply those dependencies explicitly and assert the current
"9 attachments" response. The board behavior assertions remain intact.
Targeted reruns passed before the final complete run.

## Per-action baseline

Command (root):
`env -u WS_PLAYWRIGHT_MODULE node --test agents-plugin-tool/internal/wsdashboard/testdata/board-anchor.test.cjs agents-plugin-tool/internal/wsdashboard/testdata/session-swap-layout.test.cjs`
— 41/41 passed, zero skips, before Phase 2 source edits.

The shipped-function fixture has 40 topics and three widgets, current T20.

| Action | Outer rect / top reads | Other / current rect reads | Keep / render inspections | DOM operations |
| --- | --- | --- | --- | --- |
| Non-current topic update | 0 / 0 | 0 / 0 | 1 / 1 | 13 |
| Three frame heights, above and below | 0 / 0 | 0 / 0 | 0 / 0 | 3 |
| Current topic update (staged) | 1 / 0 | 0 / 2 | 1 / 3 | 3 |
| Current topic frame height | 0 / 0 | 0 / 0 | 1 / 1 | 0 |

The frame-height batch schedules one rAF. Cold/warm boot uses one forced
layout flush with contiguous reads. Ordinary scrolling samples outer top
once and reads zero synchronous card heights. No idle frame loop.

Baseline Go checks also passed (without short mode):

- `env -u WS_PLAYWRIGHT_MODULE go test -count=1 ./internal/wswhiteboard/... ./internal/wstestutil/...`
  — exit 0, whiteboard 206.241 s; wstestutil 2.762 s, including the AST timer ratchet.
- `GOOS=windows go vet ./...` — exit 0.
- `WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules/playwright node --test internal/wsdashboard/testdata/board-scroll-stability.browser.cjs`
  — baseline six passed, zero skips; Chromium 148.0.7778.96.

## Final verification

All checks below passed against the final implementation. Commands run from `agents-plugin-tool/`
unless marked root; no short mode was used.

| Command | Final result |
| --- | --- |
| `env -u WS_PLAYWRIGHT_MODULE node --test internal/wsdashboard/*.test.js` | 852 passed, 0 failed, 0 skipped |
| `env -u WS_PLAYWRIGHT_MODULE node --test internal/wsdashboard/testdata/*.test.cjs` | 1,409 total: 1,391 passed, 0 failed, 18 existing opt-in skips |
| `env -u WS_PLAYWRIGHT_MODULE go test -count=1 -timeout=20m ./internal/wsdashboard/...` | PASS: 493.075 s |
| `env -u WS_PLAYWRIGHT_MODULE go test -count=1 ./internal/wswhiteboard/... ./internal/wstestutil/...` | PASS: whiteboard 372.317 s; wstestutil 4.788 s |
| Targeted board/script/generated Go command below | PASS: 28.110 s |
| `go test -count=1 ./internal/wstestutil/...` | PASS: 2.344 s, including the Go AST timer ratchet |
| `GOOS=windows go vet ./...` | PASS |

```sh
env -u WS_PLAYWRIGHT_MODULE go test ./internal/wsdashboard -run 'TestBoard|TestAssembleDashboardScripts|TestGeneratedAsset' -count=1
```

Logs: `/tmp/board-phase2-final-{js,cjs,dashboard-go,whiteboard-go,target-go,ast,vet}.log`.
The 18 Node skips are existing opt-in cases with the browser-module variable
unset; the dedicated acceptance runners below execute every browser assertion.

The new offline suite passes 51/51 with zero skips and is registered as
`TestBoardScrollUpdateBoundaryContracts`. Phase 1's
`TestBoardScrollControllerContracts` registration remains. It exercises actual
swap/morph, history, boot/layout, frame and RO sources, including widget-only
`.bcard[data-card]` fallback, neighboring offsets, independent inner restores,
reset/suspend/navigation invalidation, and synchronous RO completion.

## Real Chromium matrix

Playwright 1.60.0; Chromium 148.0.7778.96, headless. Exact command:

```sh
WS_PLAYWRIGHT_MODULE=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules/playwright go test -v ./internal/wsdashboard -run '^TestBoardScroll(Stability|UpdateBoundary)Browser$' -count=1
```

Both Go runners passed: new matrix 28/28, existing stability suite 6/6;
zero failures, cancellations or skips. Package result: 48.083 s.
Full output: `/tmp/board-phase2-final-browser.log` (6,017 B).
The original stability fixture and its assertions remain unchanged.

Each matrix column uses production CSS and asserts the actual grid-column
count. Sources include shipped board/history/frame/layout/boot code and the
real bundled Mermaid library plus initializer. Inputs include real wheel
movement, frame messages, native RO, mutation and image decode.

| New acceptance case | Mobile 390×844, 1 column | Desktop 1440×900, 2 columns |
| --- | --- | --- |
| Pre-morph capture, nested history/order, sequential one-correction batch | PASS | PASS |
| Pre-TTL iframe/doc/mockup height messages and duplicate RO | PASS | PASS |
| Post-TTL (>1500 ms) iframe/doc/mockup messages and duplicate RO | PASS | PASS |
| Pre-TTL Mermaid/image growth, synchronous RO, balanced paint | PASS | PASS |
| Post-TTL Mermaid/image growth, synchronous RO, balanced paint | PASS | PASS |
| Exact/keyed replacement, scoped hidden matches, topic/neighbor fallback | PASS | PASS |
| Full update and visible replacement during no-scrollend momentum | PASS | PASS |
| Keyed update and visible replacement during no-scrollend momentum | PASS | PASS |
| Fresh fallback with distant evicted survivors, widget-only and empty | PASS | PASS |
| Widget-only distant survivors during wheel, then independent late growth | PASS | PASS |
| Hide/show and reset invalidate old session tokens | PASS | PASS |
| Real movement between begin/commit rebases retained reading intent | PASS | PASS |
| Resize during smooth jump and newer queued navigation reject stale plans | PASS | PASS |
| Dock/undock, maximize/restore, Overview and inner isolation with resizing | PASS | PASS |
| **New suite total** | **14/14** | **14/14** |

Docked reading restores assert the exact 60 px prepend compensation, <=1 px
reading-offset error and unchanged outer scroll. The original suite separately
passes resize/reveal, wheel pauses without scrollend, native scrollend,
production dock/sheet/Overview/drag/inner matrices at both viewports, and mobile
hidden cold boot followed by a real wheel and warm swap. Page and RO errors,
missing/duplicate cards, mounted-window bounds and setter logs are checked.

## Cost and independent audit

The final root cost command is the same as the baseline above: 41/41 passed,
zero skips. Every entry in the per-action table is unchanged. Cold/warm boot
retains one forced-layout flush and contiguous reads; scroll samples outer top
once with zero synchronous card-height reads, and idle frames stay at zero.

The full-controller regression additionally counts card visits on 40-card and
1,000-card boards: **133 on each**. Both keep hydration bounded to at most 17,
zero final-write geometry reads, and no repeated correction after duplicate RO.
Topics and widgets finish with the unparked set exactly equal to the selected
window, including preparation-only departures and shrinking-card expansion.

Independent reviewer `phase2-independent-audit` approved the final source diff
with **zero Critical and zero Important findings** after rechecking every prior
finding. Fixes and regressions cover:

- Intent/generation validation and callback ownership/liveness across RO,
  suspend/reveal and replacement navigation.
- Neighbor adoption and projected durable baselines after all fallbacks.
- Eligible scoped matches, CSS-hidden ancestors and closed disclosures.
- Gesture-time visible positioning, accepted content and complete user movement.
- Pre-write eviction snapshots and history initialization, including new shells
  and shrinking cards that expand the bounded window before RO delivery.
- Deferred runway shrink completion, bounded height-event work and prepared
  departure cleanup for topics and widgets.

The reviewer read the diff independently without editing. Final acceptance
output is supplied by the separately executed commands above.

## Compatibility and storage boundary

T0: dashboard and shared viewKit behavior changes ship as embedded assets.
Old binaries continue serving their original bundles (`pages.go:32` embeds
the assets and `pages.go:470` assembles the compiled script list); no old
caller needs a new wire argument.
The existing board stream envelope, topic hashes, frame source/doc-key checks,
and frame height message fields retain their formats. No MCP tool/argument,
hello, route, store/schema, config/manifest or tracker-event shape changes.

Controller handles, generations, references, attribution and observer state
are memory only. `ANCHOR_STORE` (`dashboard-board-virtual.js:10`,
`dashboard-board-stub.js:40`, `dashboard-board-anchor.js:237`) still writes
and reads the same card-key string. Existing height-cache key/value
semantics remain unchanged. Downgrade/reopen has no new data to recover.
Scroll/update/resize paths add zero file operations and zero process spawns.
The ticket and this receipt are Type 5 Git-tracked files.

## File guards

All changed tooling paths below are relative to `agents-plugin-tool/`. Sizes
are bytes; deltas compare implementation base `0a70c87d124e`. Every new or
modified source is below 40,960 B except the inherited oversized settings
fixture, which shrank 16 B. `cards-toolbar.js` also shrank 244 B.

| Tooling file | Final bytes | Delta |
| --- | ---: | ---: |
| `internal/wsdashboard/assets/cards-sheet.js` | 14663 | +793 |
| `internal/wsdashboard/assets/cards-toolbar.js` | 39628 | -244 |
| `internal/wsdashboard/assets/dashboard-board-anchor.js` | 37331 | +7666 |
| `internal/wsdashboard/assets/dashboard-board-free-canvas.js` | 31385 | +1127 |
| `internal/wsdashboard/assets/dashboard-board-gesture.js` | 32838 | +14433 |
| `internal/wsdashboard/assets/dashboard-board-reveal.js` | 4662 | +170 |
| `internal/wsdashboard/assets/dashboard-board-scroll.js` | 22485 | +381 |
| `internal/wsdashboard/assets/dashboard-board-staging.js` | 30100 | +520 |
| `internal/wsdashboard/assets/dashboard-board-virtual.js` | 37565 | +275 |
| `internal/wsdashboard/assets/dashboard-board.js` | 29027 | +237 |
| `internal/wsdashboard/assets/dashboard-frames.js` | 40183 | +303 |
| `internal/wsdashboard/attachments_test.go` | 23067 | +5 |
| `internal/wsdashboard/board_frame_fixture_helpers_test.go` | 395 | +395 |
| `internal/wsdashboard/board_frame_lazy_test.go` | 30909 | +131 |
| `internal/wsdashboard/board_keep_test.go` | 5504 | +241 |
| `internal/wsdashboard/board_scroll_update_boundary_browser_test.go` | 210 | +210 |
| `internal/wsdashboard/board_scroll_update_boundary_test.go` | 172 | +172 |
| `internal/wsdashboard/conversation_navigation_test.go` | 15312 | +39 |
| `internal/wsdashboard/frame_search_key_test.go` | 2757 | +29 |
| `internal/wsdashboard/frontend-settings.test.js` | 137245 | -16 |
| `internal/wsdashboard/rail_hotkey_test.go` | 3786 | +29 |
| `internal/wsdashboard/testdata/board-home-ack.test.cjs` | 11487 | +21 |
| `internal/wsdashboard/testdata/board-scroll-update-boundary-fixture.cjs` | 16979 | +16979 |
| `internal/wsdashboard/testdata/board-scroll-update-boundary.browser.cjs` | 28533 | +28533 |
| `internal/wsdashboard/testdata/board-scroll-update-boundary.test.cjs` | 31746 | +31746 |
| `internal/wsdashboard/testdata/board-scroll-update-harness.cjs` | 17994 | +17994 |
| `internal/wsdashboard/testdata/session-reentry-burst.test.cjs` | 21488 | +10 |
| `internal/wsdashboard/testdata/settings-multiline-row.test.cjs` | 13101 | +225 |
| `internal/wsdashboard/whiteboard_bridge_test.go` | 22097 | +29 |
| `internal/wswhiteboard/assets/stream-view.js` | 38462 | -386 |

Documentation sizes, including the completed ticket, are listed below. Every listed
file is LF-only with zero CR bytes. `git diff --check` passes. No CSS file
changed, so there are zero added `:has(` selectors. No raw Go `time.Sleep`
was added; the separate AST ratchet passed. The diff adds no production Go
path, protocol, route, store/schema or manifest changes.

Audit commands from the root:

```sh
git diff --check
git diff --name-only 0a70c87d124e05d9f4fd4b4b4d0035a89a48935a -- '*.css' '*config*' '*manifest*' '*routes.go'
python3 /tmp/board-phase2-audit.py
```

The byte audit enumerates the base diff plus untracked files, maps `.done/`
back to `ready/` for the original ticket, checks LF and strict size limits
(with nonpositive growth for inherited oversized files), and verifies that
removing only the closure date leaves the complete original ticket as an
unchanged byte prefix. Both phase plans and the Phase 1 Result are preserved.
The final ticket receives only the Phase 2 Result and tool-managed closure.

## Ticket closure

`ws/tickets.verify` passed on the ready ticket before closing, with no findings,
warnings or advisories. `ws/tickets.close` moved the same stem to `.done/` with
`status: "done"` and resolution "Phase 2 complete; all verification and audit
passed." Verification then passed again on the completed ticket.

The final ticket is 40,862 B: +344 B over the original 40,518 B, leaving 98 B
below the exclusive 40,960 B ceiling. The appended Phase 2 Result is 239 B;
the tool-managed completion date and resolution add 105 B. Both phase plans
and Phase 1 Result remain byte-for-byte unchanged. Staged and unstaged
`git diff --check` passed; the full byte audit returned no errors.

The independent reviewer also confirmed final acceptance after reading the
complete Node, Go, Chromium, AST, vet and budget evidence: zero Critical or
Important findings. No release, push, merge or worktree release was performed.

| Documentation file (repository-relative) | Final bytes | Delta |
| --- | ---: | ---: |
| `ai-docs/tickets/.done/261201-feat-ws-board-single-scroll-controller.md` | 40862 | +344 |
| `ai-docs/ref/261201-board-scroll-phase2-verification.md` | 15416 | +15416 |
