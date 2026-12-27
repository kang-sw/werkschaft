---
summary: Probed Codex CLI behavior - plugin refresh and plugin-managed MCP config
---

# Codex CLI Integration Reference

Probed 2026-04-27 against `codex exec` (WSL2/Linux). Sources: https://developers.openai.com/codex/hooks, https://developers.openai.com/codex/config-reference

## Plugin Operations

Standalone posture (2026-12-26): the standalone Codex and Claude Code `wsflow`
plugins are soft-deprecated. Existing installs keep working; the launcher writes
one stderr notice per standalone `serve --stdio` start (never on stdout, never in
hosted sessions, which set `WS_MCP_HOSTED_PACKAGE=1`). Werkschaft Desktop and its
dashboard, with hosted Codex over `codex app-server`, are the recommended path.
Marketplace entries and installers stay until a separate sunset decision.

Probed 2026-05-02, repo-local marketplace for `/Users/kang-sw/devenv`.

```bash
codex plugin marketplace add /Users/kang-sw/devenv
```
```toml
[marketplaces.kang-sw-devenv]
source_type = "local"
source = "/Users/kang-sw/devenv"
```

- Marketplace registration does NOT install the plugin; user must install it once from the Codex Plugins UI.
- No CLI plugin install/uninstall/update for local workflow. `codex plugin marketplace upgrade <name>` is Git-backed only; fails for `source_type = "local"`.
- Iterating on local plugin: UI uninstall/install, or fresh Codex session after editing the registered source.
- Skill invocation: `$<plugin-name>:<skill-name>`, here `$wsflow:<skill-name>` (e.g. `$wsflow:lead-ticket`, `$wsflow:lead-run`); the plugin name comes from `agents-plugin-wsflow/.codex-plugin/plugin.json`. History: the retired `ws` plugin used `$ws:` (verified after reinstall: `$ws:lead-write-ticket`, `$ws:lead-discuss`, renamed `$ws:lead-ticket` in the 2026-09-09 lead-surface collapse). `$ws:lead-skill-authoring` was probed until 2026-07-28, then moved to `ai-docs/manuals/skill-authoring.md`.

## Plugin-Managed MCP

Verified 2026-05-03 (official `openai/plugins` examples + local CLI).

Plugin manifest: `{"skills": "./skills/", "mcpServers": "./.mcp.json"}`. `.mcp.json`:

```json
{ "mcpServers": { "server-name": { "command": "some-command", "args": ["arg1"], "startup_timeout_sec": 30, "tool_timeout_sec": 600 } } }
```

- `startup_timeout_sec` overrides default 10 s startup timeout; `tool_timeout_sec` overrides default 60 s per-tool timeout. wsflow bundles both in `agents-plugin-wsflow/.mcp.json`. Hosted Werkschaft enables named-agent capabilities separately from standalone installs.
- Official examples: `openai/plugins/plugins/build-ios-apps` (stdio via `npx`), `.../cloudflare` (HTTP); both declare `"mcpServers": "./.mcp.json"`.
- Separate CLI surface: `codex mcp add <name> -- <command>...`, `codex mcp add <name> --url <url>`, `codex mcp list`, `codex mcp get <name>`.
- Changed plugin-managed MCP config is NOT known to refresh automatically. Treat UI uninstall/install or a fresh session as a required human-in-the-loop cache refresh; agents must ask the user to do it when verification depends on the plugin cache.
- Launcher/verification runbook: `ai-docs/manuals/ws-mcp.md`.

## App-Server Protocol (hosted backend)

Probed 2026-11-17, `codex-cli 0.160.0` (macOS). Hosted Codex lead drives a sustained `codex app-server` (stdio, newline-delimited JSON-RPC, `jsonrpc` member omitted). Exact contract: `codex app-server generate-json-schema` / `generate-ts` of the installed binary. Recorded transcripts: `agents-plugin-tool/internal/wsagent/testdata/codex-<version>-*.jsonl`, pinned by `codex_fixture_test.go`. Capability matrix, admission evidence, known gaps: ticket `261115-feat-ws-hosted-codex-adapter-contract` Phase 1 Result.

- `developerInstructions` on `thread/start` is additive and persists across `thread/resume` (unlike `model_instructions_file`, does not replace built-in instructions).
- HTTP MCP server injected per thread via `config.mcp_servers.<name>.{url, http_headers: {Authorization: "Bearer <token>"}, required}` on `codex-cli >= 0.177.1` (both sharded and dedicated launches, omitting `WS_MCP_SESSION_TOKEN` from the OS environment), falling back transparently to `{url, bearer_token_env_var: "WS_MCP_SESSION_TOKEN", required}` on `< 0.177.1` or unverifiable binaries. Token/URL are not written to the rollout -> re-pass on resume.
- `config.agents.enabled=false` removes native subagent tools; `features.multi_agent=false` only makes spawning fail.
- 0.170.0 (probed 2026-11-22): `thread/tokenUsage/updated` carries `tokenUsage.{total,last}` + `modelContextWindow` (unchanged since 0.160.0), arrives before `turn/completed`, followed by separate `account/rateLimits/updated`. A ws status event replaces the snapshot's whole usage, so the mapper re-publishes retained context with every limits event (and vice versa).
- `turn/interrupt` can leave a tool item open; its `item/completed` may arrive during a later turn, still naming the interrupted `turnId`.

## Invocation

```bash
# New session
codex exec --dangerously-bypass-approvals-and-sandbox --json [OPTIONS] PROMPT < /dev/null
# Resume
codex exec resume --dangerously-bypass-approvals-and-sandbox --json [OPTIONS] THREAD_ID PROMPT < /dev/null
```

`< /dev/null` is **required** non-interactively (else codex blocks on stdin). "Reading additional input from stdin..." on stderr is cosmetic.

## JSONL Output (`--json`)

Per turn: `thread.started{thread_id}`, `turn.started`, `item.started{item{id,type:"command_execution"}}`, `item.completed{item{type:"command_execution",aggregated_output,exit_code}}`, `item.completed{item{type:"agent_message",text}}`, `turn.completed{usage{input_tokens,cached_input_tokens,output_tokens,reasoning_output_tokens}}`.

Non-fatal stderr (ignore): `ERROR codex_core::session: failed to record rollout items: thread ... not found`.

| Value | Path |
|---|---|
| Thread ID | `thread.started` → `thread_id` |
| Agent response | last `item.completed` with `item.type == "agent_message"` → `item.text` |
| Token usage | `turn.completed` → `usage.input_tokens + cached_input_tokens + output_tokens` |

## Session File Format

`~/.codex/sessions/YYYY/MM/DD/rollout-<timestamp>-<thread_id>.jsonl`; **different** from `--json` stdout. Line: `{"timestamp":"<ISO>","type":"<event_type>","payload":{...}}`.

| `type` | `payload.type` | Meaning | Key field |
|---|---|---|---|
| `event_msg` | `task_started` | Turn begins | `turn_id` |
| `event_msg` | `task_complete` | Turn ends | `last_agent_message` |
| `event_msg` | `agent_message` | Assistant response | `payload.message` |
| `response_item` | `function_call` | Tool invocation | `payload.name`, `payload.arguments` |
| `response_item` | `function_call_output` | Tool result | `payload.output` |

Turn = `task_started` → `task_complete`; in-progress turn has no matching `task_complete`.

## Session Management

- Detect: `find ~/.codex/sessions -name "rollout-*-<thread_id>.jsonl"`.
- Codex assigns `thread_id` (UUID v7) on first call; read from `thread.started`. Resume keeps same id.
- Resume of nonexistent id: non-zero exit, `Error: thread/resume failed: no rollout found`.

## System Prompt Injection

- `-c model_instructions_file=<path>` **replaces** codex default instructions. Omit when system prompt empty.
- `developer_instructions` via `-c` did not reliably inject.
- `SessionStart` hook plain-text stdout also works (additive developer context); `model_instructions_file` is simpler.

## Hook Configuration

Official docs (checked 2026-07-08): hooks enabled by default; disable with `[features] hooks = false` in `config.toml` (admins via `requirements.toml`). `-c features.codex_hooks=true` was required on 0.128.0 (2026-05-04) and may be stale; re-verify against installed CLI.

Layers load together (higher precedence does not replace lower):
- User: `~/.codex/hooks.json` or inline `[hooks]` in `~/.codex/config.toml`
- Project: `<repo>/.codex/hooks.json` or `<repo>/.codex/config.toml`
- **Plugin-bundled**: `hooks/hooks.json` in plugin root (or manifest-named path)
- Managed (Enterprise): `requirements.toml` `[hooks]`

`SessionStart` fires at thread (main-session) scope; subagent init fires `SubagentStart` instead (mirrors Claude where `SessionStart` never reaches Task subagents).

0.128.0 (2026-05-04): inline `hooks.PostToolUse` fired in `codex exec --json`; `exit 2` injected feedback into the next model step rather than stopping the subprocess. **Superseded on 0.154.0 (below): PostToolUse no longer steers the model.**

### Injecting Hooks via `-c`

```bash
codex exec \
  -c 'features.codex_hooks=true' \
  -c 'hooks.PostToolUse=[{hooks=[{type="command",command="/abs/path/cmd",timeout=5}]}]'
```

- Use PascalCase event names (`PostToolUse`, `SessionStart`); lowercase is silently ignored.
- Dotted-path nesting (`hooks.PostToolUse.hooks=[...]`) fails ("expected a sequence"); the full event key must take an array directly.

### Hook Event Types

| Event | Fires | Use |
|---|---|---|
| `PostToolUse` | after each tool | side effects only on 0.154.0 |
| `SessionStart` | session start and resume | developer context injection |
| `PreToolUse` | before each tool | blocking commands |
| `Stop` | turn concludes | drain loop via `decision: "block"` |

### Exit Codes (0.128.0 findings; PostToolUse part superseded)

0 = continue. 2 + stderr on `PostToolUse` injected stderr as feedback (0.128.0 only). Plain stdout ignored; JSON stdout `decision:"block"` + `hookSpecificOutput.additionalContext` also reached the model (0.128.0). Hook metadata arrives as JSON on stdin; the ws adapter passes repo root and agent name in the hook command, not via a Claude-style `WS_AGENT_OUTBOX` env var.

### Re-probe 2026-09-13 (Codex CLI 0.154.0, macOS)

Isolated `codex exec` (`--ignore-user-config --ephemeral --skip-git-repo-check`, inline `-c` hooks, no plugin). Supersedes 0.128.0 notes:

- **Hook trust is gated.** Persisted hook trust required; ad-hoc/inline hooks need `--dangerously-bypass-hook-trust` for automation (real deployments persist trust instead).
- **`Stop` + `decision: block` steers the model (confirmed).** `{"decision":"block","reason":"<instruction>"}` re-invokes the model with `reason` as instruction, then concludes. Re-entry `Stop` has `stop_hook_active: true` (loop guard). Load-bearing turn-boundary wake/drain mechanism.
- **`PostToolUse` output never reaches the model.** Hook fires (observe/side effects) but neither `exit 2`+stderr, JSON `decision:block`+`reason`, nor `hookSpecificOutput.additionalContext` reaches the model (even passive exit-0 `additionalContext` failed). Codex `PostToolUse` is side-effect-only; mid-turn model-visible content must travel via a channel the model reads (e.g. MCP tool response).
- **No agent classifier in payload.** `Stop` stdin: `{session_id, turn_id, transcript_path, cwd, hook_event_name, model, permission_mode, stop_hook_active, last_assistant_message}`; `PostToolUse` adds `{tool_name, tool_input, tool_response, tool_use_id}`. No `agent_id`/`agent_type`, so main vs subagent turn is indistinguishable from payload; adapter must bake owner/main-turn context into hook command args. Payload on **stdin**, not argv.
- **Subagent spawn needs app-server daemon.** In `--ephemeral` `codex exec` spawn fails (`no thread with id ...`); `SubagentStart`/`SubagentStop` unobservable without the shared local app-server daemon (`codex agents`). Whether Codex subagents fire hooks is open (needs daemon-backed probe).
- Isolation flags: `-C/--cd`, `--ignore-user-config` (auth still uses `CODEX_HOME`), `--ephemeral`, `--skip-git-repo-check`.

### Plugin-Bundled `hooks.json` Schema (doc-sourced 2026-09-13)

From `developers.openai.com/codex/hooks`; NOT verified against a live plugin-cache install (lower confidence).

Manifest: `{ "hooks": "./hooks/hooks.json" }`. File:

```json
{ "description": "optional", "hooks": { "Stop": [ { "type": "command", "command": "<shell command string>", "timeout": 10 } ] } }
```

Handler fields: `type` (`"command"`|`"mcp_tool"`), `command` (single shell string; no `args` array), `commandWindows`, `timeout` (s), `statusMessage`, `additionalContextLimit`, `async`.

Hook commands reportedly get `PLUGIN_ROOT`/`PLUGIN_DATA` plus aliases `CLAUDE_PLUGIN_ROOT`/`CLAUDE_PLUGIN_DATA` (locate bundled scripts without `mcpServers`-only `cwd` normalization). The former ws mailbox-wake adapter used this; its Codex Stop hook retired with the ws distribution and is absent from wsflow's curated hook set. Pinned ws installs retain the daemon's `mailbox codex-stop-hook` command and queue-change watermark behavior; new wsflow installs do not register it.

**Hook trust persistence: no CLI/config mechanism found.** `codex hooks` is not a subcommand (`error: unexpected argument 'hooks' found`, 0.154.0); config reference documents `[hooks]`/`features.hooks` but no trust key. `--dangerously-bypass-hook-trust` confirmed (`codex exec --help`). Dogfood an interactive install/first-hook-fire to find a persistence path before documenting a deployment step.

## Model Flag

- Do NOT pass `--model codex` / `--model gemini` (backend shorthands, invalid model ids).
- Pass `--model` only for explicit names (`o3`, `gpt-4.1`, `gemini-2.0-flash`...); omit for CLI default.

## PATH Inheritance

Codex agents inherit the caller's PATH. Shared ws workflow uses MCP tools, not retired `ws-*` helper scripts.

## Compression Notes

No `--session-id` (cannot pre-assign UUID); thread IDs always codex-assigned. Compression handoff spawns a new codex session and captures `thread_id` from `thread.started`. Intent extraction (step a) uses claude haiku as backend-agnostic helper.
