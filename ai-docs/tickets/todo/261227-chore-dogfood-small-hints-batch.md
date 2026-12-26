---
title: "개밥 보고 소소한 수선 7건 묶음: 안내 문구 6건과 테스트 1건"
---

# Small fixes from old dogfood reports

## Background

Seven dogfood reports from mid-December 2026 were still open on the Home Main whiteboard. A read-only check on 2026-12-27 against develop `baac5711fa` found all seven still real. Each needs a few lines.

1. `agents-plugin-tool/scripts/ci-test-shard.sh:1089`: the `verify` command prints an OK line that reads as if tests had passed. It only checks the shard partition.
2. `agents-plugin-tool/internal/execjob/reach_paths.go:45`: an exec call with a cwd in a worktree the caller has leased is refused. The text suggests a respawn or a grant and never mentions the `worker_key` that `ws/worktree.acquire` returned.
3. `agents-plugin-wsflow/rsrc/delegate-implementer.md:76`: a test leaf once checked out old source in a shared worktree to get a baseline, which can break parallel leaves. `rsrc/code-reviewer.md:13` forbids that; the implementer text forbids only a raw `git worktree add`.
4. `agents-plugin-tool/internal/mcp/mini_assistant_test.go:331-340`: the zero-file-I/O check compares the global `file_io_total` while a macOS directory watcher may still run. The original report passed 30 of 30 runs once the watcher was closed and awaited.
5. `agents-plugin-tool/scripts/dev_lib/build.py:213-214`: `rerun daemon --staged` refuses a raw `go build` output without naming the command that writes the missing metadata.
6. Pooled worktrees have no gitignored `ai-docs/manuals/*.local.md`, and nothing tells a worker where to find them.
7. `agents-plugin-tool/internal/mcp/server_exec_hosted.go:374`: a long `exec.locked` step turns into an async job. Runners were surprised by it, although it is the designed behavior.

## Constraints

- Items 3 and 7 change shipped playbook text. It must make sense in any project and must not name this repository's rules (`ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`).
- Item 6 must not copy the local manuals: they hold machine details.
- The size split for large branch reviews is not part of this ticket; see `261227-feat-review-handler-branch-size-split`.

## Open Decision Queue

Last ID: (8602)

- (8598) [open] [technical] One ticket for the seven fixes over seven tickets - each is a few lines and none depends on another.
- (8599) [open] [technical] Item 2 changes only the refusal text over admitting the caller's own key into leased worktrees - wider admission is an authority change and needs its own review.
- (8600) [open] [technical] Item 4 closes the watcher and waits for it before sampling over subtracting watcher reads - the first has already been shown to work and hides nothing.
- (8601) [open] [technical] Item 6 adds one line to `AGENTS.md` that says to read local manuals from the main checkout by absolute path over copying them into each worktree - copies would spread machine details and go stale.
- (8602) [open] [announced] Item 7 keeps the behavior and adds one line to `ops-runner.md`: the async conversion was a deliberate change in `65751dee0c`.

## Phases

### Phase 1: Apply the seven fixes

Acceptance:

- `ci-test-shard.sh verify` says that it checked the partition only and ran no tests; its Python test is adjusted if it depends on the line.
- The exec refusal for a leased worktree names the `worker_key` route.
- The implementer playbook says to read a baseline with `git show` or in a separately acquired checkout, never by checking out old source in a shared worktree.
- The zero-file-I/O test closes the watcher and waits for it before sampling, without a sleep.
- The staged-binary error names the metadata command with the path it needs.
- `AGENTS.md` says where local manuals are found from a pooled worktree.
- `ops-runner.md` says that a long locked step may continue as an async job and how to follow it.
