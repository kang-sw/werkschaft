---
title: "종료된 터미널 홀더 리핑 누수 수정 (Child A)"
parent: 261201-epic-ws-go-multiplexed-holder-consolidation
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
  `wsholder/holder.go:66-85` and accepts protocol 1 via `:55-64`.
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

## Constraints

- Apply `ai-docs/manuals/performance.md`: cleanup state lives in memory;
  add no per-viewer file reads, persistence, polling loop or subprocess.
  Existing descriptor/exit records are Type 5 cross-process files; preserve
  their shape. Classify any proposed new persistence before adding it.
- Before implementation read the matching manuals: shipped-surface-boundary,
  release-compatibility and performance; dashboard-style only if assets change.
- Holder event callbacks run on the reader goroutine
  (`wsdashboard/terminals.go:145-147`): stop requests must not block that
  reader awaiting their own reply. Make repeated exit, replay, close and scan
  cleanup idempotent, and avoid lock inversions.
- Permanent legacy reattach/drain support and its frozen regression coverage
  remain intact through Child D and later releases.

## Phases

### Phase 1: Reap completed terminals across exit and recovery

Implement bounded, idempotent reap of exited terminal holders, including exits
received live and exits imported on restart. Preserve final output/exit
ordering before releasing resources, and preserve running-shell reconnect.
The exact internal scheduling mechanism is an implementation choice.

Verify with focused dashboard lifecycle and real Python-holder integration
tests: exit with viewers, exit without viewers, last viewer leave after exit,
multiple viewers, explicit close racing exit/replay, browser disconnect,
restart with running shell, restart with already-exited legacy shell, and
restart followed by exit. Assert bounded PID disappearance and holder-directory
cleanup for completed terminals; assert live-shell survival and successful
reattach for disconnect/restart. Exercise failure/retry paths without blocking
the holder reader. Include Windows ConPTY coverage and POSIX PTY coverage.

Run relevant Go packages (including race checks) and Python holder regressions.
Record actual commands/results, the cleanup bound, and before/after file
operations and visible latency per exit, viewer detach, close and restart.
Use Windows with heavy AV as the performance baseline; label other platforms
as supporting evidence. No new periodic scans or file touches on viewer
detach are expected. Confirm unchanged protocol and descriptor compatibility
with a holder started by the prior binary.
