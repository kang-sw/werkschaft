# Plan: Fix Sweep #136 S136-T1 — Guard POSIX `start_new_session` assertions in `scripts/test_dev.py` on Windows

## Source Finding
- Findings artifact: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc/review-paths/cb6dfe3a-01-findings.md`
- Finding ID: `S136-T1` (`scripts/test_dev.py:36`, `:199`)
- Followup ID (for lead merge resolution): `tug-crafty-dawn`

## Problem Summary
`setUpModule` forces `_needs_windows_out_of_job_launch` to `False`, and `scripts/dev.py:350 _daemon_start_process_kwargs` returns `{}` when `os.name != "posix"`. The two assertions added at `scripts/test_dev.py:36` and `:199` index `kwargs["start_new_session"]` unconditionally, causing deterministic `KeyError` on native Windows.

## Requirements
1. In `scripts/test_dev.py` (around lines 36 and 199, plus check any other `start_new_session` assertions in `scripts/test_dev*.py`):
   - Gate the assertion on `os.name == "posix"` (assert `kwargs["start_new_session"] is True` on POSIX, and `"start_new_session" not in kwargs` on non-POSIX/Windows), AND/OR add an explicit unit test patching `os.name` for both `"posix"` and `"nt"` so both branches are exercised deterministically on every OS (including Ubuntu CI and macOS)!
2. Keep Python 3.9+ compatibility (`scripts/dev.py` unchanged unless needed — check first).

## Target Files
- `scripts/test_dev.py`

## Verification
- Run `python3 -m unittest discover -s scripts -p 'test_dev*.py'` (verify both POSIX and mocked-Windows assertions pass).
- Verify Python 3.9 syntax compilation with `/usr/bin/python3 -m py_compile scripts/test_dev.py` if available.
- Commit on `impl/develop/fix-s136-t1-test-dev-win` with `## AI Context` and return report.
