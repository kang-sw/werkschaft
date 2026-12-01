---
title: "종료된 터미널 홀더 리핑 누수 수정 (Child A)"
parent: 261201-epic-ws-go-multiplexed-holder-consolidation
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 912ba15ff3c88491
sage-review-design-reviewed: 912ba15ff3c88491
completed: 2026-12-01
---

# Reap exited terminal holders (Child A)

## Background

Ship the independent terminal-holder leak hotfix immediately, before the Go
migration. An exited shell leaves its Python holder alive indefinitely while
the daemon stays attached. This is a source-grounded diagnosis, not a claim
that the reproduction has been executed.

All source citations below are under `agents-plugin-tool/internal/`, read on
2026-12-01 at base `16f133f0f`.

- `wsdashboard/terminals.go:371-380` marks exit and queues an exit frame;
  it does not stop the holder. `wsholder/holder.py:1854-1874` waits for child
  exit, drains output readers, records exit and resets idle time, but does
  not request holder shutdown.
- `wsholder/holder.py:1335-1345` requires no daemon attachment before idle
  exit; default timeout is 24 hours (`:222`). A connected daemon therefore
  excludes these exited holders from cleanup indefinitely.
- Viewer leave only removes the viewer (`wsdashboard/terminals.go:521-528`);
  the daemon-holder attachment survives. Browser disappearance is not an
  explicit terminal close and must keep a running shell recoverable.
- Terminal-tab close posts the close route before removing the tab
  (`wsdashboard/assets/terminal.js:896-905`).
- Explicit close already invokes Stop (`wsdashboard/terminals.go:273-287`);
  `wsholder/manager_stop.go:45-76` requests protocol stop, waits, cleans up,
  and falls back to a PID-identity-guarded kill. Test this path rather than
  asserting that every tab close leaks.
- Daemon restart intentionally detaches without killing holders
  (`wsholder/manager.go:266-281`). Scan reattaches live holders
  (`wsholder/manager_scan.go:101-146`), and terminal sync imports an exited
  child without reaping it (`wsdashboard/terminals.go:185-190`). Restart
  therefore recreates the attachment preventing idle exit.
- Today, stopping a holder removes its manager entry so `terminals.sync`
  calls `end()` (`wsdashboard/terminals.go:192-206,532-541`), pushing
  `{"t":"closed"}`, and `wsdashboard/assets/terminal.js:287-289,308-312`
  (`gone(c)`) immediately closes the card/tab without asking; `reconcile()`
  and `reconcileTabs()` (`:603,975`) likewise drop unlisted terminals.
  Shipped `261110-feat-ws-dashboard-terminal` commits to keeping an exited
  shell visible with its exit status and a close button until the user closes
  it (`terminal.js:295-307,529-530`). Reaping on exit therefore requires
  preserving that open-view UX explicitly rather than letting `"closed"`
  discard active cards/tabs.

Reproduction: open a dashboard terminal, record its holder PID/ID, issue shell
`exit`, observe exited state and the surviving holder. Repeat with the viewer
disconnected before and after exit, explicit terminal-tab close, browser-tab
close, and daemon restart before/after shell exit. Distinguish intentional
running-shell persistence from leaked exited holders. Capture actual PID and
directory evidence during implementation.

## Decisions

- **T0 transparent.** Correct terminal lifecycle using the existing stop and
  attach protocol, without changing protocol, descriptor or exit-file shape.
  Current Python writes descriptor protocol/session fields at
  `wsholder/holder.py:1400-1425`; Go reads them in
  `wsholder/holder.go:66-92` and accepts protocol 1 via `:55-64`
  (agents-plugin-tool/internal/wsholder/holder.go#L66-L92).
  Existing stop handling is `holder.py:1660-1661,1878-1903`; the daemon
  already calls it at `manager_stop.go:45-56`. Old daemons and holders
  continue reading/writing their existing shapes; reopening the new daemon
  scans and reaps exited legacy terminals through the same interface.
  No recovery of overwritten unknown data is needed because this hotfix
  introduces no storage rewrite or version boundary.
- Preserve running shells across viewer loss and daemon replacement.
  Reap completed terminal holders with bounded cleanup, preserving ordered
  final output and exit delivery. Cleanup must also cover an exit discovered
  during scan, including holders launched by a previous binary.
- Reject waiting for the Go migration, killing all holders on restart, or
  treating every viewer disconnect as permission to kill a running shell.
  This child does not migrate consumers or remove legacy compatibility.
- Keep `wsholder.Manager.Stop`'s existing `opMu` locking (`wsholder/manager_stop.go:21-25`)
  unchanged in this hotfix: run background terminal reap off the holder reader
  goroutine, single-flight per terminal, and measure any latency added to
  concurrent terminal create / holder launch. Rejected: refactoring `Manager.opMu`
  locking across `wsholder` in this hotfix.
- **(45)=b, owner 2026-12-01 (queue item (02)) — exited-terminal UX on reap:**
  reap the Python terminal holder immediately once final output and the `exit`
  frame are delivered, and preserve the shipped `261110-feat-ws-dashboard-terminal`
  exited-terminal UX in open browser views. An already-open terminal card or
  chat terminal tab that received its `exit` frame stays visible in memory with
  its xterm scrollback and exit banner until the user clicks Close.
  - Distinguish post-exit reap from explicit terminal close so an explicit close
    of a running shell still removes other viewers' cards/tabs promptly via
    `"closed"`, whereas a post-exit reap leaves open exited cards/tabs visible.
  - Suppress WebSocket reconnect retries (`ws.onclose` / `retry` and
    `visibilitychange`) and prevent `reconcile` / `reconcileTabs` from dropping
    open exited cards/tabs once reaped.
  - Clicking Close on an already-reaped exited card/tab removes it cleanly
    without a confirmation prompt (matching existing `unknown terminal`
    handling at `terminal.js:541,905` or local dismissal).
  - Page reload does not resurrect an already-reaped exited terminal (the
    holder is gone, and stale `localStorage` tab entries prune normally).
  - Remains **T0 transparent**: holder protocol, descriptor, and exit-file
    shapes are unchanged; any distinction on the daemon-to-page WebSocket
    `"closed"` frame (e.g., an optional additive field) stays inside the
    same-daemon dashboard WebSocket surface and introduces no cross-version
    holder or storage boundary.
  - Rejected: `(a)` auto-closing cards/tabs on shell exit (reverses `261110`
    and discards final output and the exit banner while a viewer is watching);
    `(c)` deferring reap until the last viewer leaves or a grace period (leaves
    Python holders alive indefinitely while browser tabs stay open and conflicts
    with zero-file-touch viewer detach).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Apply `ai-docs/manuals/performance.md`: cleanup state lives in memory;
  add no per-viewer file reads, persistence, polling loop or subprocess.
  Open exited cards/tabs retained after reap must not trigger WebSocket
  reconnect retries or periodic `reconcile` loops. Existing descriptor/exit
  records are Type 5 cross-process files; preserve their shape. Classify any
  proposed new persistence before adding it.
- Before implementation read the matching manuals: shipped-surface-boundary,
  release-compatibility, performance, and dashboard-style (required because
  `wsdashboard/assets/terminal.js` is in scope; preserve existing exited-banner
  visuals unless a layout/markup adjustment is strictly required).
- Holder event callbacks run on the reader goroutine
  (`wsdashboard/terminals.go:145-147`): stop requests must run off that reader
  goroutine (never blocking it awaiting their own reply) and stay single-flight
  per terminal. Note that `wsholder.Manager.Stop` holds `opMu`
  (`wsholder/manager_stop.go:21-25`) for up to `stopWait` and `waitGone`,
  serializing with concurrent `Launch` / terminal create. Make repeated exit,
  replay, close and scan cleanup idempotent, and avoid lock inversions.
- Permanent legacy reattach/drain support and its frozen regression coverage
  remain intact through Child D and later releases.

## Prior Decisions

- 261201-epic-ws-go-multiplexed-holder-consolidation (2026-12-01, Cross-Child Decisions): "(44)=a — sequence: A ships immediately as an independent T0 fix; then B (Core, separate namespace, race-free ensure, idle exit), C (pipe consumers), D (PTY consumers and end new Python spawning)." — bearing: supports
- 261110-feat-ws-dashboard-terminal (2026-11-11, Result (818879863)): "An exited shell shows its exit status and a close button; closing a running shell asks a browser confirm; an exited shell closes without the question." — bearing: constrains (preserved for open browser views under (45)=b; page reload after reap does not resurrect already-reaped exited terminals)
- 295a841 (2026-11-11, commit): "No daemon-side buffer: the holder's ring is the only store; a viewer takes exactly the record it needs next, and a late joiner or reconnecting page has the holder replay from the lowest sequence any viewer needs." — bearing: supports
- fb3d6ab (2026-11-10, commit): "Child exit is a sequenced ring record, so a client that reattaches from its last sequence learns the exit exactly once, the same way it learns output." — bearing: supports
- ee11eaa (2026-11-24, commit): "Compatibility tier: T0 transparent across both owner decisions — internal Go runtime behavior only; zero changes to MCP wire protocol, /mcp hello, on-disk schemas, or config manifest fields." — bearing: constrains
- 0d3348e (2026-11-24, commit): "Emits at-most-once async synthetic exit from wsholder.Manager.cleanup() for everAttached holders that die abruptly without deadlocking opMu/attachReady or firing during Manager.Close()." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/terminals.go, agents-plugin-tool/internal/wsdashboard/terminal_routes.go, agents-plugin-tool/internal/wsdashboard/assets/terminal.js, agents-plugin-tool/internal/wsholder/holder.py, agents-plugin-tool/internal/wsholder/manager_stop.go, and agents-plugin-tool/internal/wsholder/manager_scan.go |
| scope.surface | cross-module | dashboard terminal lifecycle calls wsholder.Manager.Stop and coordinates WebSocket/client reap retention in terminal.js; no planned exported signature change |
| scope.new_public_symbol | no | Phase 1 uses existing terminals, TerminalHost.Stop, Manager.Stop, and scan paths; no new exported symbol is named |
| scope.new_type_contract | no | Decisions preserve the existing holder protocol, descriptor, and exit-file shapes (agents-plugin-tool/internal/wsholder/holder.py#L1396-L1425; agents-plugin-tool/internal/wsholder/holder.go#L55-L92); any WebSocket closed-frame distinction is T0 additive |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/terminal_holder_lifecycle_test.go, agents-plugin-tool/internal/wsdashboard/terminal_routes_test.go, agents-plugin-tool/internal/wsdashboard/terminal_page_test.go, agents-plugin-tool/internal/wsdashboard/terminal_chat_tabs_test.go, agents-plugin-tool/internal/wsholder/manager_exit_test.go, agents-plugin-tool/internal/wsholder/scan_and_exit_test.go, and agents-plugin-tool/internal/wsholder/tests/test_holder.py |
| complexity.reuse_points | confirmed | existing TerminalHost.Stop -> Manager.Stop -> protocol Stop or guarded kill and cleanup; Manager.Scan/cleanup and terminal replay; terminal.js frame/ended/gone/reconcile/reconcileTabs/closing/closeTab handlers |
| complexity.side_effect_risk | high | the change reaps child-holder processes and removes holder directories across restart and reader-callback paths |
| risk.correctness | high | it must preserve final output/exit ordering, running-shell reconnect, idempotence, and non-blocking holder-reader callbacks |
| risk.fit | moderate | the phase spans dashboard terminal state, holder manager cleanup, Python holder lifecycle, and an existing protocol boundary |
| risk.test | high | the phase requires live, restart, replay, race, Windows ConPTY, and POSIX PTY coverage; focused existing tests cover the named packages |
| risk.security_or_contract | moderate | T0 requires unchanged protocol/descriptor/exit shapes and PID-identity checks before fallback kill (agents-plugin-tool/internal/wsholder/manager_stop.go#L16-L20, agents-plugin-tool/internal/wsholder/holder.go#L66-L91) |

## Phases

### Phase 1: Reap completed terminals across exit and recovery

Implement bounded, idempotent, single-flight reap of exited terminal holders
off the holder reader goroutine, including exits received live and exits
imported on restart. Deliver ordered final output and the `exit` frame to
connected viewers (including bounded completion for lagging viewers needing
replay) before stopping the holder and releasing resources, and preserve
running-shell reconnect. The exact internal scheduling mechanism is an
implementation choice.

Implement the `(45)=b` exited-terminal UX contract in `wsdashboard` and
`terminal.js` for both board terminal cards and chat terminal tabs:
- Distinguish post-exit reap from explicit terminal close so an explicit close
  of a running shell still removes other viewers' cards/tabs promptly via
  `"closed"`, while a post-exit reap leaves open cards/tabs that received their
  `exit` frame visible in memory with their xterm scrollback and exit banner
  until the user clicks Close.
- Suppress WebSocket reconnect retries (`ws.onclose` / `retry` and
  `visibilitychange`) and prevent `reconcile` / `reconcileTabs` from dropping
  already-exited open cards/tabs after reap.
- Clicking Close on an already-reaped exited card/tab removes it cleanly
  without confirmation; reloading the page does not resurrect an already-reaped
  exited terminal and prunes stale tab storage normally.

Verify with focused dashboard lifecycle, browser UI (`terminal_page_test.go` /
`terminal_chat_tabs_test.go`), and real Python-holder integration tests:
- Exit with open viewer(s) (card and chat-tab): final output and exit banner
  remain visible in the open view after holder PID disappearance and
  holder-directory cleanup; no WebSocket reconnect loop fires; clicking Close
  removes the card/tab cleanly without confirmation; reloading the page does not
  resurrect the reaped terminal.
- Exit without viewers (including a browser card/tab whose WebSocket is down
  or mid-reconnect at exit time, asserting it drops cleanly via `reconcile`
  without a reconnect loop), last viewer leave after exit, multiple viewers
  (including explicit close of a running shell closing other viewers' cards/tabs),
  explicit close racing exit/replay, browser disconnect, restart with running
  shell, restart with already-exited legacy shell, and restart followed by exit.
- Assert bounded PID disappearance and holder-directory cleanup for completed
  terminals; assert live-shell survival and successful reattach for
  disconnect/restart. Exercise failure/retry paths without blocking the holder
  reader. Include Windows ConPTY coverage and POSIX PTY coverage.

Run relevant Go packages (including race checks) and Python holder regressions.
Record actual commands/results, the cleanup bound, any `Manager.opMu` latency
a background reap adds to concurrent terminal create / holder launch, and
before/after file operations and visible latency per exit, viewer detach, close
and restart.
Use Windows with heavy AV as the performance baseline; label other platforms
as supporting evidence. No new periodic scans or file touches on viewer
detach are expected. Confirm unchanged protocol and descriptor compatibility
with a holder started by the prior binary.

### Result (3e8d9fd30) - 2026-12-01

Completed on `impl/develop/happy-kilt-other`, based on
`f7e020ff6da335f3302c6d37901eb379a8a46e8e`.

- `143363d37` / `fd5b5a7a3`: live and imported exits schedule memory-only,
  off-reader reap. Every connected viewer must successfully write its ordered
  exit before Stop; a stalled viewer has a two-second drain bound. Joins seal
  atomically with the drain decision. Close/reap share single-flight Stop;
  cleanup has three attempts with 100/200 ms backoff, and failed explicit close
  restores running-view usability. Existing manager Stop waits and admission
  through unchanged `opMu` still apply; the five-second healthy-fixture bound
  below is not a universal lock-admission guarantee.
- `685296af6` / `8ef2d0051`: cards and chat tabs retain received final output
  and the exit banner after additive `closed.reaped`, suppress reconnects,
  survive reconciliation, dismiss without confirmation, and prune on reload.
  xterm 5.5 leaves constructor-timeout/reset-rAF viewport callbacks unowned;
  per-viewer guards and tracked refresh cancellation prevent access to the
  disposed renderer without filtering page errors or modifying vendored xterm.
- `ec1b8feaf`: real-holder PID/directory, restart/replay, frozen legacy-holder,
  Windows mock, and repeatable scoped measurement coverage.
- `d90584e54`: await eventual stale-card removal as well as tab-storage
  pruning after reload; the reconciliation birth guard makes storage alone
  an insufficient barrier.
- `3e8d9fd30`: preserve the existing immediate selection-guard initialization
  contract, installing the viewport guard synchronously afterwards. This
  resolves the terminal subtest in `TestFreshSessionLoadClient` without
  weakening its expectation.

decisions:
- T0 retained: holder protocol, descriptor/exit-file formats, Manager locking,
  and canonical version 0.54.1 are unchanged. Existing Type 5 shared files
  remain; new cleanup state is ephemeral memory. No viewer-detach persistence,
  new periodic scan, or new subprocess path.
- Immediate-prior and current `holder.py` SHA256 both equal
  `0b2aab17120bdbda09adee579cae364c618c93515d27ef65aee681b750b309b5`.
  A real frozen `holder-pre-audit.py` process also survives shell completion
  and is imported/reaped by startup scan.

verification (commands from `agents-plugin-tool` unless noted):
- Final `WS_PLAYWRIGHT_MODULE=/tmp/ice-pw/node_modules/playwright go test -race
  ./internal/wsdashboard -run '^(TestTerminal|TestFreshSessionLoadClient)'
  -count=1 -timeout=5m`: PASS, 39.469 s; all terminal contracts, Node lifecycle
  contracts, real Chromium cards/tabs, zero page errors, and shared session-load
  contracts. Full output: `/tmp/ws-terminal-final-affected-race.log`.
- `node frontend/build.mjs --install`: six bundles built, 51 ms; full output
  `/tmp/ws-terminal-final-build.log`. Generated assets remain ignored.
- `WS_TERMINAL_MEASURE=after go test -race ./internal/wsdashboard
  -run 'TestTerminal(Real|Lifecycle)' -count=1 -v`: PASS, 14.696 s;
  `/tmp/ws-terminal-focused-final-race.log`. Includes all-viewer output/exit,
  no viewers, lost last viewer, last pending viewer leaving after exit,
  restart-running then exit, late replay, explicit-close races, and an
  already-exited real legacy holder. PID disappearance AND directory deletion
  observed in 243–335 ms, asserted within five seconds. Existing replay/gap
  and running-shell reconnect checks also pass in the final terminal suite.
- Full `wsholder` package under `-race`: PASS, 26.393 s, from the combined
  package command below.
- `GOOS=windows GOARCH=amd64 go vet ./...`: exit 0, no output;
  `/tmp/ws-terminal-final-windows-vet.log`.
- `/opt/homebrew/bin/python3 -m unittest discover -s internal/wsholder/tests`:
  73 tests, OK, 17.210 s, two live-Windows skips;
  `/tmp/ws-terminal-final-python-summary.log`. Portable ConPTY coverage
  verifies idempotent pseudoconsole close before final handle cleanup.
- `python3 scripts/measure-terminal-lifecycle.py --output-dir
  /tmp/ws-terminal-lifecycle-measure`: actual base/current Go overlays,
  three samples each, both commands passed. Postcommit `--count 1
  --output-dir /tmp/ws-terminal-lifecycle-postcommit` also passed and verifies
  the committed measurement harness remains present. Exact commands, source
  overlays, instrumented sites, metadata, and full logs are retained there.
- Independent `code-review-lite` of the full implementation
  `f7e020ff6..ec1b8feaf`: clean, zero Critical/Important findings.
  Artifact: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e23500bf/review-paths/6398555a-01-findings.md`.
  Subsequent tiny synchronization/initialization glue corrections passed the
  final complete affected suite; lite allocation permits no re-review.
- `git diff --check`: passed.

Supporting macOS measurements (three-sample medians, not browser paint timing):

| Action | Scoped direct-os attempts before → after | Daemon-observed ms before → after |
|---|---|---|
| Exit | 0 → 2 (one ReadFile, one RemoveAll) | 10.957 → 10.782 |
| Viewer detach | 0 → 0 | 11.048 → 10.295 |
| Explicit close | 2 → 2 | 206.830 → 206.588 |
| Restart/reattach | 5 → 5 (three ReadDir, two ReadFile) | 85.628 → 71.456 |

Before, the exited holder directory remained at the 361–362 ms observation;
after, it disappeared in 215–234 ms. Natural real reap under race checking
spent 241.857 ms in Stop; a create begun 10 ms after Stop entry took 298.731 ms,
without injected delay. A separate deliberate 100 ms OnExit hold under real
`opMu` caused approximately 101 ms of measured queue wait (isolated create
57–59 ms versus concurrent 159–162 ms in the original non-race samples).
These samples establish the inherited serialization cost, not a robust
speedup claim. Counters count attempted direct `os.*` calls in
`wsholder/*.go` and dashboard `terminal*.go`; they exclude Python I/O,
file-handle methods, runtime/library I/O, and internal syscalls. This is scoped
wrapper instrumentation, not an OS trace.

unresolved:
- The broad `go test -race ./internal/wsdashboard ./internal/wsholder -count=1
  -timeout=15m` (browser opt-ins off) did not pass: it reported the eleven
  names below and exhausted the aggregate dashboard deadline at 901.904 s.
  The stalled-viewer test had run only two seconds when the package deadline
  expired; its affected-suite run passes. Full log:
  `/tmp/ws-terminal-integrated-go-race.log`.
- Ten failures are in untouched attachment/frame/shell fixture paths. The lead
  explicitly confirmed them as pre-existing on develop, independently checked
  against `c4dbfdc98` in `261201-feat-ws-electron-055-cutover`.
  Diff checks confirmed those fixtures and their frame/shell sources were not
  changed here. The lead owns their ready-ticket follow-up at the merge point.
  The original eleven names are:
  `TestImageCapIsPerMessage`, `TestBoardFrameBands`,
  `TestBoardFramesMountLazily`, `TestBoardFrameHeightsBatch`,
  `TestBoardFramesMountPaced`, `TestBoardKeepsUnchangedEntryFrames`,
  `TestSearchKeyFromDocFrame`, `TestMockupFrameMountUnmountReuseAndSearch`,
  `TestRailKeyFromDocFrame`, `TestShellPostLayout`, and
  `TestFreshSessionLoadClient` (terminal initialization contract fixed here;
  final affected suite passes).
- A Go-only baseline overlay comparator had already completed when the lead
  directed no additional comparisons. It reproduced the eleven names but
  did not restore JavaScript inputs, so it is not used as evidence that the
  terminal JavaScript regression was inherited.

omitted:
- Live Windows ConPTY/heavy-AV measurements: host `w5090` offline. Cross-vet,
  Windows shell unit checks, and mocked ConPTY checks passed; macOS evidence
  is supporting only.
- OS file trace: macOS `fs_usage` requires root; explicitly scoped wrappers
  used as authorized.
- An initial full-dashboard run accidentally enabled 141 unrelated browser
  test files and was intentionally stopped without a result. Final Chromium
  verification covers all affected terminal tests.
- No linked approved visual reference required comparison. No version bump,
  root-worktree edit, merge, or push was performed.
