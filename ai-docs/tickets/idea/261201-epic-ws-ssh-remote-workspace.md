---
title: "Werkschaft SSH Remote — 무설치 SSH 다중화 기반 원격 물리 워크스페이스"
related:
  261201-epic-ws-companion-remote: separate Companion Remote track per (134)=a
---

# Werkschaft SSH Remote — Zero-Install Multiplexed SSH Remote Physical Workspaces

## Scope

Allow local Werkschaft dashboard daemons, hosted/external leads, spawned subagents, MCP tools, and the Dashboard UI to operate against physical Git repositories and workspaces located on remote SSH hosts — with **zero** remote Werkschaft helper binary deployment (`sshd`-only requirement on the remote machine), per owner decisions `(133)=a` and `(134)=a` (2026-12-01):

- Go `golang.org/x/crypto/ssh` multiplexed single-connection transport per remote host carrying **SFTP**, **SSH exec**, and **SSH PTY**.
- Unified `WorkspaceTransport` abstraction across MCP workspace tools (`ws/fs.*`, `ws/exec.*`, `ws/git.*`) and Dashboard UI surfaces (File Explorer & Web Terminals).
- Mechanical and policy enforcement preventing agents working in a remote workspace from bypassing `WorkspaceTransport` via harness-native local filesystem/shell tools.

## Non-Scope

- Mobile PWA remote conversation bridge and relay infrastructure (owned by `261201-epic-ws-companion-remote` per `(134)=a`).
- Deploying, bootstrapping, or version-managing a remote `ws-mcp` / helper binary on SSH targets (`sshd` + standard remote CLI tools like `git`/`rg` only).
- Mirroring whole remote repositories onto the local Windows host disk (violates Windows AV file-touch budget and zero-install posture).

## Child Tickets

- Planned: `WorkspaceTransport` interface & SSH connection manager/multiplexer (`golang.org/x/crypto/ssh` host pool, keepalive, host-key / SSH agent / keyfile authentication, reconnect/backoff semantics).
- Planned: Remote MCP workspace bindings (`ws/fs.*`, `ws/exec.*`, `ws/git.*`) plus harness native local-tool restriction matrix (Claude / Codex / AgY / Werk).
- Planned: Dashboard File Explorer (`files.js`, `file_route.go`, `files_route.go`, `fs_routes.go`) and Web Terminal (`terminals.go`, `terminal_routes.go`, `terminal_shell.go`, `internal/wsholder`) remote-workspace integration.
- Planned: Remote workspace enrollment UI, remote worktree/branch ergonomics, and latency / round-trip / Windows host file-touch profiling.

## Cross-Child Decisions

- **Zero-install multiplexed SSH architecture (`(133)=a`, `(134)=a`, 2026-12-01):**
  - Use Go `golang.org/x/crypto/ssh` over one multiplexed SSH connection per remote host to drive:
    1. **SFTP** for file read, write, edit, directory listing, and previews,
    2. **SSH exec** for `ws/exec.*` jobs and fast remote-side commands (`rg`, `git`),
    3. **SSH PTY** for interactive Dashboard web terminals.
  - Require only standard `sshd` on the remote host; avoid remote helper binaries or daemon/plugin skew across machines.
- **Unified `WorkspaceTransport` abstraction:**
  - Span MCP workspace tools behind one transport contract:
    - `ws/fs.read`, `ws/fs.grep`, `ws/fs.list` (`agents-plugin-tool/internal/mcp/server_fs.go`),
    - `ws/fs.edit`, `ws/fs.write` (`agents-plugin-tool/internal/mcp/server_fs_write.go`, `agents-plugin-tool/internal/wsfs/`),
    - `ws/exec.*` (`agents-plugin-tool/internal/mcp/server_exec_cutover.go`, `agents-plugin-tool/internal/execjob/`),
    - `ws/git.*` (`agents-plugin-tool/internal/wsgit/`).
  - Span Dashboard workspace UI over the same transport/workspace identity:
    - File Explorer (`agents-plugin-tool/internal/wsdashboard/assets/files.js`, `file_route.go`, `files_route.go`, `fs_routes.go`),
    - Web Terminals (`agents-plugin-tool/internal/wsdashboard/terminals.go`, `terminal_routes.go`, `terminal_shell.go`, `agents-plugin-tool/internal/wsholder/`).
- **Harness native local-tool restriction matrix (code-verified baseline):**
  - `Werk`: `NoNativeTools: true` (`agents-plugin-tool/internal/wsagent/werk.go:92`, `exec_cutover.go:42`) — already 100% mechanically MCP-only.
  - `Claude`: `--disallowedTools` / `--tools` (`agents-plugin-tool/internal/wsagent/claude.go:207,351,370`) can strip native `Read`, `Edit`, `Write`, `Glob`, `Grep` in addition to current `ExecCutover` shell blocks.
  - `Codex`: `features.shell_tool: false` (`agents-plugin-tool/internal/wsagent/codex.go:57-61,419,455`) already disables native shell; non-shell file/patch tool controls require follow-up verification plus prompt/guard alignment.
  - `AgY`: `agy 1.5.14` has no CLI flag that strips native tools (`agents-plugin-tool/internal/wsagent/agy.go:100-108`); enforce via daemon `RejectTools` (`agy.go:107`, `exec_cutover.go:48-51,417`) and prompt instructions.
- **Performance & compatibility discipline:**
  - Respect `ai-docs/manuals/performance.md`: keep remote workspace state, SFTP reads, and directory views off unnecessary local host disk writes (especially on Windows AV hosts).
  - Keep persisted remote-host / workspace configuration and record fields **T0 additive** under `ai-docs/manuals/release-compatibility.md` so local workspaces behave identically when no remote target is enrolled.

## Completion Criteria

- Done: Child tickets for `WorkspaceTransport` SSH multiplexer, remote MCP (`ws/fs.*`, `ws/exec.*`, `ws/git.*`) + harness tool restriction guards, Dashboard File Explorer/Web Terminal integration, and enrollment/profiling are completed and closed in `.done/`.
- Dropped: Owner retires built-in SSH remote workspace support in favor of external host mounts or local-only workspaces.
- Deferred: Optional remote helper binary acceleration (only reconsidered if SSH multiplexing cannot meet concrete latency/throughput needs on large repositories).
