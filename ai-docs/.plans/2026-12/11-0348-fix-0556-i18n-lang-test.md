# Delegate Brief: Fix TestSessionPageFollowsTheLanguageChoice failure from df0c1c4138

## Outcome
Diagnose and minimally fix the failing test `TestSessionPageFollowsTheLanguageChoice` in `agents-plugin-tool/internal/wsdashboard/i18n_test.go` (line 80, failing across all 5 language-choice subcases) on branch `impl/develop/fix-0556-i18n-lang-test`, so that `TestSessionPageFollowsTheLanguageChoice` and all `Lang|I18n` tests in `./internal/wsdashboard` pass cleanly and the commit cherry-picks cleanly onto `release/0.55.6`.

## Input Paths
- `agents-plugin-tool/internal/wsdashboard/i18n_test.go`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`
- Base commit to inspect: `git show df0c1c4138 -- agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`

## Authorized Actions
- Inspect `df0c1c4138` and `i18n_test.go` / `dashboard.tmpl` to determine whether `df0c1c4138` broke the rendered HTML `lang` attribute or invalidated a brittle assertion in `i18n_test.go:80`.
- Apply the minimal, accurate fix (do not mask a real template regression; fix the template if `<html lang=...>` is actually broken, or align the assertion in `i18n_test.go` if `df0c1c4138` legitimately changed the element markup while preserving valid `lang`).
- Keep changes strictly scoped to this failure (surgical, ready to cherry-pick onto `release/0.55.6`).
- Commit on `impl/develop/fix-0556-i18n-lang-test` with `## AI Context` explaining the root cause and fix. Do NOT push or merge.

## Settled Constraints
- Read `ai-docs/manuals/testing.md` before editing Go test code.
- Use `ws/exec.shell` or `ws/exec.run` for fast narrow checks (`go vet`, targeted `-run` tests). Remember `ws/exec.locked` has NO `lane` parameter.
- Do not touch unrelated files or other tests.

## Verification
- `go vet ./internal/wsdashboard/...` (pass)
- `go test -count=1 -run 'Lang|I18n|TestSessionPageFollowsTheLanguageChoice' ./internal/wsdashboard` (pass)
- `go test -race -count=1 -run 'TestSessionPageFollowsTheLanguageChoice' ./internal/wsdashboard` (pass)
- `git diff --check` and clean `git status` after commit.

## Return Boundary
Return `status: done`, the exact commit SHA, root cause explanation (template regression vs stale test assertion), changed files, and exact verification command outputs.
