---
title: "ws/do 공존 읽기 전용 텍스트 파이프라인 도구 (ws/fs.pipe) 아이디어 보관"
related:
  261230-feat-fs-read-confinement-for-subagents: stage-1 read-confinement layer this idea would plug into
dropped: 2026-12-30
---

# Sandboxed Read-Only Text & File Pipeline Tool (ws/fs.pipe) — Parked Idea

## Background

This note preserves a possible sandboxed read-only text and file pipeline
under the `ws/fs.*` surface. It is intentionally parked while the primary
accidental-read protection is handled by the Stage 1 ticket
`261230-feat-fs-read-confinement-for-subagents`.

## Why Parked

Per `(10754)=a` and `(10758)=a`, `read-only` subagents already have `ws/do`
(ES6+ JS + `fs.*` + `code.symbols` + `git.*`), with 0 added binary size, a 128
MiB heap watchdog, and a 2s CPU slice. That covers roughly 90–95% of
read-only text exploration. Stage 1 captures the primary accidental-read
protection goal directly in `fs.*`, so a new interpreter is not the current
focus.

## Preserved PoC Evidence (2026-12-30)

The Option B PoC used Go 1.23.12: `mvdan.cc/sh/v3@v3.12.0`,
`goawk@v1.34.0` (`FileSystem`, `NoExec:true`, `NoFileWrites:true`),
`gojq@v0.12.17`, and custom cancellable read-only `sed` (`rwtodd/Go.Sed`
rejected). It made zero OS process spawns. Marginal `ws-mcp` deltas were:

- +2.09 MiB Darwin arm64
- +2.17 MiB Darwin amd64
- +2.12 MiB Linux amd64
- +1.94 MiB Linux arm64
- +2.17 MiB Windows amd64
- +2.04 MiB Windows arm64

The PoC had 19 builtins: `cat`, `head`, `tail`, `wc`, `sort`, `uniq`, `cut`,
`tr`, `grep`, `find`, `ls`, `stat`, `basename`, `dirname`, `diff`, `sed`,
`awk`, `jq`, `xargs`.

Known findings were 8 bypasses, an `fd>2` pipeline panic, and no per-VM
memory/step/EPIPE hooks in stock interpreters. The pragmatic Option A was
therefore `(10738)=a`: AST + virtual read-only FS + I/O/timeout caps + heap
watchdog without upstream forks.

## Plug-in Naming & Coexistence Design

Place the future tool under `ws/fs.*`: `ws/fs.pipe` is preferred (#1), and
`ws/fs.sh` is #2. Avoid top-level `ws/bash` and `ws/fs.cmd` to prevent
build/exec confusion. The tool plugs onto Stage 1's `fs.*` read-confinement
boundary and coexists automatically inside `ws/do` as `ws.fs_pipe(...)`.

## Future Tool-Surface Consolidation Trade-Offs

The Owner note on `(10755)` observes that replacing `fs.read`, `fs.grep`,
`fs.list`, and `fs.glob` with one pipe tool could shrink the direct schema
surface, but four hard constraints remain:

1. `fs.read` has multimodal image returns.
2. `ws/do` and `fs.edit` need typed JSON, line+byte cursor paging, and
   SHA-256 pairing.
3. `grep`/`glob` need native `.gitignore`-aware caps.
4. Removing shipped MCP tools is T3 breaking compatibility; hiding them from
   direct `tools/list` while retaining `ws/do` primitives is the T0/T1-safe
   route.

## Re-Entry Triggers

Revisit this idea only if there is measurable demand from `mcp.code_mode=off`
sessions, a proven turn/token reduction over `ws/do`, or Windows zero-spawn
read-only pipeline friction.


## Resolution (2026-12-30)

Superseded by actionable 2-part ws/fs.pipe tickets 261230-feat-ws-fs-pipe-core-engine-and-mcp-tool and 261230-feat-ws-fs-pipe-awk-jq-sed-and-release-gates per (10779)=ok and (10780)=a.
