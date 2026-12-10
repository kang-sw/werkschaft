# Plan: Eliminate Go 1.23 Windows `syscall.SyscallN` allocations in `wsostelemetry`

## Problem
On GitHub Actions `windows-latest` (`go version go1.23.0 windows/amd64`, matching `agents-plugin-tool/go.mod`), `TestSelfCollectorWindowsReadAllocs` failed even with `befa270ae6` present:
```
self_windows_test.go:25: steady-state Read: 2 allocs/run, want 0
```
Root cause: `agents-plugin-tool/internal/wsostelemetry/self_windows.go` makes two variadic `syscall.SyscallN(...)` calls (`GetProcessIoCounters` at lines 66-73 and `K32GetProcessMemoryInfo` at lines 74-81). On Go 1.23.0, `syscall.SyscallN` is a variadic external declaration without the Go 1.24+ noescape wrapper optimization, so each `SyscallN` call allocates a heap-escaping `[]uintptr` backing array (2 calls = 2 allocs/run).

## Scope & Actions
1. Read `ai-docs/manuals/performance.md` and `ai-docs/manuals/testing.md` before editing.
2. Inspect `agents-plugin-tool/internal/wsostelemetry/self_windows.go` and `self_windows_test.go` (plus `host_windows.go`).
3. Replace the two variadic `syscall.SyscallN(...)` calls in `self_windows.go` (`GetProcessIoCounters` — 2 args, and `K32GetProcessMemoryInfo` — 3 args) with fixed-arity zero-allocation `syscall.Syscall(...)` calls (e.g. `syscall.Syscall(addr, 2, a1, a2, 0)` and `syscall.Syscall(addr, 3, a1, a2, a3)`), OR check if `golang.org/x/sys/windows` v0.30.0 already provides zero-alloc fixed-arity wrappers (`windows.GetProcessMemoryInfo`? Check its implementation and escape analysis first!). Prefer whichever has **0 heap escapes in `Read()`** under `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -gcflags='-m -m' ./internal/wsostelemetry` AND works identically on Go 1.23.0 through Go 1.26+.
4. Add a concise code comment at the call site explaining the Go 1.23 variadic `syscall.SyscallN` escape trap so nobody "cleans it up" back to `SyscallN` while `go.mod` targets Go 1.23.
5. Check `self_windows.go` (and `host_windows.go` if relevant) for any other `SyscallN` / `LazyProc.Call` calls on the steady-state `Read()` path.

## Verification
- `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -gcflags='-m -m' ./internal/wsostelemetry` — confirm ZERO heap escapes inside `(*selfCollector).Read` (note any local Go version vs Go 1.23 behavior explicitly).
- `GOOS=windows CGO_ENABLED=0 go vet ./internal/wsostelemetry/...` — exit 0, no warnings.
- `GOOS=windows CGO_ENABLED=0 go test -c ./internal/wsostelemetry` — exit 0, then delete `wsostelemetry.test.exe`.
- `go test -race -count=1 ./internal/wsostelemetry/...` (on macOS) — PASS.
- `git diff --check` — clean.

## Commit
- Commit cleanly on `impl/develop/fix-0556-wsostelemetry-go123-syscall-allocs` via `ws/git.commit`.
- Delete this plan file before returning; ensure working tree is clean. Do NOT merge or push.
