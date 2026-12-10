# Reconcile `impl/develop/thud-pound-carat` with `develop` (`16f3fcde077a2208bb538f7d98e4c3787e6215ae`)

## Assignment
- Branch: `impl/develop/thud-pound-carat` (current head `ec5588c4f7815775cbff4a074bb0f31aa8130656`)
- Assigned target: `develop` at exact OID `16f3fcde077a2208bb538f7d98e4c3787e6215ae`
- Known conflict path (from `ws/git.merge_plan`): `agents-plugin-tool/internal/wsdashboard/i18n_test.go` (1 file only — `develop` updated `TestSessionPageFollowsTheLanguageChoice` / regex in `6352264793` after `thud-pound-carat` was reconciled against `88ca1040a3`).

## Steps
1. Verify `git rev-parse develop` equals `16f3fcde077a2208bb538f7d98e4c3787e6215ae`. If `develop` moved, stop and report the observed OID.
2. Merge `16f3fcde077a2208bb538f7d98e4c3787e6215ae` into `impl/develop/thud-pound-carat` (`git merge --no-ff 16f3fcde077a2208bb538f7d98e4c3787e6215ae`) and resolve `agents-plugin-tool/internal/wsdashboard/i18n_test.go` (and any other conflict if any) preserving BOTH `develop`'s `i18n_test.go` fix AND all `thud-pound-carat` changes.
3. Also verify zero regression on `plot-duh-yarn`'s overlapping `wsagent` files if any (`go vet ./...`).
4. Run targeted tests inside `agents-plugin-tool`:
   - `go test -race -run 'TestI18n|TestSessionPageFollows|TestPreview|TestRegionCapture|TestAssetSource' ./internal/wsdashboard`
   - `go vet ./...`
5. Delete this plan file, ensure `git status` is clean, and report the repaired tip OID, observed `develop` OID, and test outputs. Do NOT push or merge into `develop`.
