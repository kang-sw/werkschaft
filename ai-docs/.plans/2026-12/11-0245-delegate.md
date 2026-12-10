# Delegate Brief: Promote Official Companion Clip V2 Assets (v0.55.6)

## Outcome
Promote the two owner-approved 2026-12-10 Clip V2 revisions byte-for-byte from `/Users/kang-sw/.ws/companions/avatarsample_m2/clips-v2/` into the embedded official default pack under `agents-plugin-tool/internal/wsdashboard/assets/companion/default-pack/clips-v2/`, verify all companion asset/catalog/runtime tests, and commit cleanly on branch `impl/develop/promote-companion-clips-0556` (clean working tree, no push, no merge).

## Input Paths & Read Grant
You have a read-only grant for `/Users/kang-sw/.ws/companions/avatarsample_m2`.
- Source 1: `/Users/kang-sw/.ws/companions/avatarsample_m2/clips-v2/laptop_work.clip2.json` (expected 11,734 bytes)
- Source 2: `/Users/kang-sw/.ws/companions/avatarsample_m2/clips-v2/sleepy_deep.clip2.json` (expected 5,763 bytes)

## Target Paths (inside worktree `/Users/kang-sw/.ws-worktrees/devenv/blatancy-accurate-outclass`)
- `agents-plugin-tool/internal/wsdashboard/assets/companion/default-pack/clips-v2/laptop_work.clip2.json`
- `agents-plugin-tool/internal/wsdashboard/assets/companion/default-pack/clips-v2/sleepy_deep.clip2.json`

## Constraints & Scope
- Copy both files **byte-for-byte** (exact SHA-256 and byte-size parity with source files).
- Do **NOT** modify `state-machine.js`, `pack.json`, `catalog.json`, or any other files unless a test explicitly proves an invariant mismatch (if any mismatch occurs, stop and report as `blocked` rather than guessing).
- Compatibility tier: T0/T1 cosmetic companion Clip V2 body update (`policy.cosmetic-avatar-max-t1`, clip keys `laptop_work` dur 6 / `sleepy_deep` dur 6.9 unchanged).
- Remove the consumed plan file (`ai-docs/.plans/2026-12/11-0245-delegate.md`) before finishing, or do not commit it (keep working tree clean).

## Verification
Run from `agents-plugin-tool` (strip `WS_*`/`WERKSCHAFT_*` env vars on Go tests; use `ws/exec.shell` for fast narrow checks):
1. Verify byte counts and SHA-256 parity between source and destination for both files.
2. Verify valid JSON and expected clip metadata (`laptop_work` dur 6, `sleepy_deep` dur 6.9).
3. `go vet ./internal/wsdashboard/...`
4. `go test -count=1 -run 'Companion|DefaultPack|Clip' ./internal/wsdashboard/...`
5. `cd agents-plugin-tool/frontend && npm run verify` (if frontend tests cover default-pack/clip schemas; confirm pass).

## Commit & Return
- Commit ONLY the two promoted `.clip2.json` files on `impl/develop/promote-companion-clips-0556` using `ws/git.commit` with clear `## AI Context` citing the owner-approved `avatarsample_m2` promotion (T0/T1 cosmetic companion Clip V2 body update for `v0.55.6`).
- Delete the local plan file so `git status` is clean.
- Report the commit SHA, SHA-256/byte counts of both files, and exact verification output.
