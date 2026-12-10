# Delegate Brief: Add Read-Only `shasum`/`sha256sum` and `git tag -l`/`--list` to Read-Only Exec Allowlist

## Outcome
Per owner decision `(3015)=a` (`develop` only, not in `v0.55.6`), extend the `read-only` exec command allowlist in `agents-plugin-tool/internal/...` to permit strictly read-only invocations of:
1. `shasum` and `sha256sum` (hashing files within permitted read paths; ensure any path-fence / outside-worktree / protected-path checks that apply to read commands like `cat`/`stat`/`head` also apply to `shasum`/`sha256sum`, and reject any unknown or write-capable flags if applicable).
2. `git tag` ONLY in strictly read-only list mode (e.g., `git tag -l`, `git tag --list`, optionally combined with read-only filter/format flags such as `--sort=...`, `-n`, `--points-at`, `--contains`, `--no-contains`, `--merged`, `--no-merged`, `--format=...`, and optional list pattern arguments when `-l`/`--list` is explicitly present).
   - **CRITICAL SECURITY BOUNDARY:** Bare `git tag` with positional args (`git tag v1.0`) CREATES a tag and MUST remain REJECTED! Any mutating/creating/deleting/signing flags (`-a`, `--annotate`, `-s`, `--sign`, `-u`, `-d`, `--delete`, `-f`, `--force`, `-m`, `-F`, `--file`, `-v`? wait: `-v`/`--verify` invokes gpg, keep rejected) MUST remain REJECTED. Only allow `git tag` with zero non-flag args OR when `-l`/`--list` is explicitly passed alongside safe read-only flags.

## Constraints & Manuals
- Follow `ai-docs/manuals/testing.md` and `AGENTS.md` rules.
- Keep the change small, surgical, and pattern-following (match the existing read-only allowlist structure and path-checking helpers).
- If `go` is not on default `PATH`, prepend `export PATH="/opt/homebrew/bin:/usr/local/bin:$PATH"`.
- Use `ws/exec.shell` for fast narrow `go vet` / targeted `-run` tests, and `ws/exec.locked` (NO `lane` parameter) for full-package `go test -race`.

## Required Verification
1. Add unit tests covering:
   - Allowed: `shasum <file>`, `shasum -a 256 <file>`, `sha256sum <file>`, `git tag -l`, `git tag --list`, `git tag -l 'v0.55.*'`, `git tag --list --sort=-creatordate 'v*'`.
   - Rejected: `git tag v1.0`, `git tag -d v1.0`, `git tag -a v1.0 -m msg`, `git tag -f v1.0`, `git tag -l -d v1.0`, `shasum` targeting a protected/outside-root path when ungranted.
2. Run `go vet` and `go test -race -count=1` on the affected package(s) -> PASS.
3. Commit cleanly on `impl/develop/readonly-exec-allowlist-shasum-gittag` with `## AI Context` citing `(3015)=a` and the read-only safety boundary.

## Return Boundary
- Do NOT push or merge to `develop`.
- Report changed files, commit SHA, and exact verification output.
