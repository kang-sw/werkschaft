# Plan: Fix Review Sweep #123 F4 (exec-locked-setup.md sample_window_sec bounds)

## Goal
Fix Important finding F4 (`waggle-unveiled-mop`) from Review Sweep #123 (`225a97d36f..20e607cb2a`) introduced in `0a91a463f8`: align shipped documentation `agents-plugin-wsflow/rsrc/exec-locked-setup.md` with actual code behavior for `sample_window_sec`, update `agents-plugin-wsflow/rsrc-manifest.json`, and verify manifest/packaging tests pass.

## Finding to Fix
1. **F4 (`waggle-unveiled-mop`) — `agents-plugin-wsflow/rsrc/exec-locked-setup.md` (~lines 108, 119):**
   - Inspect commit `0a91a463f8` (`git show 0a91a463f8`) and the current `sample_window_sec` clamping/validation code in `agents-plugin-tool/`.
   - `agents-plugin-wsflow/rsrc/exec-locked-setup.md` currently still documents `sample_window_sec` bounds as `(0, 86400]`, whereas the code now raises/clamps any value below `1` (or `<= 0` / `< 1` — verify exact code semantics!) to `1` with a notice.
   - Update `agents-plugin-wsflow/rsrc/exec-locked-setup.md` so the bounds table and prose accurately reflect the code's exact clamping and notice behavior.
   - Check if any other sibling shipped doc or config manifest/tuning catalog mentions `(0, 86400]` for `sample_window_sec` and keep them consistent if within scope.
   - Update `agents-plugin-wsflow/rsrc-manifest.json` sha256 (and any embedded/mirror resource hashes per `ai-docs/manuals/wsflow-mirroring.md`).

## Constraints & Manuals
- Read `ai-docs/manuals/shipped-surface-boundary.md` and `ai-docs/manuals/wsflow-mirroring.md` before editing `agents-plugin-wsflow/`.
- Compatibility: T0 (documentation + manifest hash alignment).
- Follow post-elastic `ws/exec.locked` discipline: use `ws/exec.shell` / `ws/exec.run` for fast narrow checks (`pytest`, targeted `go test -run`).
- Do NOT commit this plan file (`ai-docs/.plans/2026-12/10-2309-fix-sweep123-exec-locked-doc.md`); stage only doc/manifest/test files in `ws/git.commit` and delete this plan file before returning.

## Verification
- Run wsflow manifest/packaging checks (e.g., `pytest` on `agents-plugin-wsflow/` tests and targeted Go resource-manifest/hash tests in `agents-plugin-tool/`, stripping `WS_*`/`WERKSCHAFT_*` env vars on Go tests).
- Commit on `impl/develop/fix-sweep123-exec-locked-doc` using `ws/git.commit` with `expected_branch: "impl/develop/fix-sweep123-exec-locked-doc"`, `ai_context`, and `resolves: ["waggle-unveiled-mop"]`.
- Return commit SHA, exact files changed, verification output, and any `dogfood_surprises:`.
