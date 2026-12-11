# Fix `scripts/dev.py` Python 3.9 compatibility and detached daemon spawn under `ws/exec.locked`

## Outcome
Fix two local-dev dogfood failures in `scripts/dev.py` (Owner Decision `(3042)=b`):
1. **Python 3.9 compatibility (`/usr/bin/python3` on macOS):** `scripts/dev.py` uses PEP 604 `X | Y` union type annotations (e.g. `str | None`), which raise `TypeError: unsupported operand type(s) for |: 'type' and 'NoneType'` under macOS system `/usr/bin/python3` (Python 3.9). Add `from __future__ import annotations` (and fix any runtime PEP 604/3.10+ constructs if present, e.g. `isinstance(..., A | B)` or `match/case`) so `scripts/dev.py` runs cleanly under both `/usr/bin/python3` (Python 3.9) and `/opt/homebrew/bin/python3` (Python 3.11+).
2. **Detached daemon spawn under `ws/exec.locked` process-group teardown:** When `scripts/dev.py rerun daemon --local` runs inside `ws/exec.locked`, the newly launched `ws-mcp` daemon stays in the caller's process group and gets terminated when `exec.locked` cleans up the job's process group on exit. Ensure the daemon child process spawned by `scripts/dev.py` is started in its own detached session/process group (`start_new_session=True` on POSIX; preserve Windows detachment flags like `CREATE_NEW_PROCESS_GROUP` / `DETACHED_PROCESS` if already present or applicable) so the daemon survives parent job teardown cleanly.

## Settled Constraints
- Scope: `scripts/dev.py` (plus any unit test file under `scripts/` if one exists or a focused narrow unit test if appropriate — inspect `scripts/` first; do NOT touch unrelated Go/frontend packages).
- Preserve all existing CLI flags, logging, readiness polling, and Windows/POSIX behavior of `scripts/dev.py`.
- Do NOT kill or restart the live local Mac daemon (`PID 94268` on `:29417`) or `Werkschaft.app` during verification! Verify Python 3.9 syntax/import/CLI parsing (`--help` or dry/unit check) and inspect/unit-test the spawn kwargs without killing the live daemon.

## Verification
- Run `/usr/bin/python3 -m py_compile scripts/dev.py` and `/usr/bin/python3 scripts/dev.py --help` (and `/opt/homebrew/bin/python3 scripts/dev.py --help` if present) to prove Python 3.9 + 3.11+ compatibility.
- Verify the detached-session spawn kwargs (e.g., unit test or targeted check mocking `subprocess.Popen` to confirm `start_new_session=True` on POSIX without starting/killing any live daemon).
- Commit cleanly on `impl/develop/fix-dev-py-daemon-detach-py39` (including this plan file).

## Return Boundary
- Do not merge or release the worktree (lead owns worktree release and merge). Report the commit SHA, modified files, and exact verification commands/outputs.
