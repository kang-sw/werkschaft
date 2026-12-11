# Plan: Restore Python 3.9 compatibility in `agents-plugin-wsflow/bin/ws-mcp-launcher.py`

## Outcome
Make `agents-plugin-wsflow/bin/ws-mcp-launcher.py` importable and runnable under macOS system Python 3.9 (`/usr/bin/python3`) as well as Python 3.10+ (T0 transparent bug fix):
1. Add `from __future__ import annotations` at the top of `agents-plugin-wsflow/bin/ws-mcp-launcher.py` (immediately after the module docstring/shebang) so PEP 604 `X | Y` type annotations (`Path | None`, etc.) do not fail at import time on Python 3.9.
2. Audit `agents-plugin-wsflow/bin/ws-mcp-launcher.py` for any other runtime Python 3.10+ constructs (e.g., `match`/`case`, `isinstance(x, A | B)`, `dict | dict` if any) and ensure none remain.
3. Add a focused regression test verifying `ws-mcp-launcher.py` compiles and imports cleanly without error under the active Python interpreter (and test explicitly with `/usr/bin/python3` 3.9 when present on macOS). Do NOT start, stop, or probe any live ws-mcp daemon or Werkschaft.app.

## Constraints & Manuals
- Read `ai-docs/manuals/wsflow-mirroring.md` and `ai-docs/manuals/shipped-surface-boundary.md` before editing.
- Check whether modifying `agents-plugin-wsflow/bin/ws-mcp-launcher.py` requires regenerating any embedded assets or manifest hashes (e.g. `scripts/generate-package-assets.py` / `agents-plugin-tool/internal/wspackage/`). If so, regenerate and verify them cleanly!
- Keep changes minimal and strictly scoped to Python 3.9 compatibility + regression test (+ required asset regeneration if `ws-mcp-launcher.py` is embedded/hashed).

## Target Files
- `agents-plugin-wsflow/bin/ws-mcp-launcher.py`
- Existing launcher test suite under `agents-plugin-wsflow/tests/` (add a focused Python 3.9 / import-time annotation test)
- Generated/embedded package assets if required by `wsflow-mirroring.md`

## Verification
- Run `/usr/bin/python3 -m py_compile agents-plugin-wsflow/bin/ws-mcp-launcher.py` and an import check under `/usr/bin/python3` (Python 3.9).
- Run the relevant launcher pytest/unittest suite under `agents-plugin-wsflow/tests/` (and `go test ./internal/wspackage/...` if embedded/hashed assets are checked by Go).
- Never touch live daemon or Werkschaft.app.
- Commit cleanly on `impl/develop/fix-ws-mcp-launcher-py39` (including this plan file unchanged) and report commit SHA, changed files, verification output, and any `dogfood_surprises:`.
