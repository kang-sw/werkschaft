# Plan: Make `scripts/dev.py` stdout/stderr line-buffered when redirected

## Outcome
Ensure `scripts/dev.py` flushes progress output immediately even when stdout/stderr are redirected to a log file or pipe (such as detached `python3 scripts/dev.py rerun daemon --local > /tmp/swap.log 2>&1`), so callers can observe build, swap, and health-window milestones in real time instead of waiting up to 300s (`HEALTH_WINDOW_SECONDS`) for Python's block buffer to flush on process exit.

## Scope & Files
- `scripts/dev.py`
- `scripts/test_dev.py`

## Requirements
1. Configure line buffering (or immediate flush) on `sys.stdout` and `sys.stderr` at entry in `scripts/dev.py` (using `reconfigure(line_buffering=True)` when available, keeping Python 3.9+ compatibility and safe handling for streams that lack `reconfigure`, plus `flush=True` where appropriate if needed).
2. Add a targeted unit test in `scripts/test_dev.py` verifying that redirected non-TTY output from `scripts/dev.py` flushes immediately (or that `configure_line_buffering` / entry setup configures line buffering safely including streams without `reconfigure`).
3. Keep the change surgical and T0/behavior-preserving for interactive TTY use.

## Verification
- Run `python3 -m unittest scripts/test_dev.py` (and Python 3.9 syntax check if `/usr/bin/python3` is 3.9).
- Commit on branch `impl/develop/fix-dev-py-line-buffered-stdout` with `## AI Context` and return report.
