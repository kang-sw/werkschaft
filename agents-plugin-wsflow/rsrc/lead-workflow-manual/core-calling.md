## Calling {{.McpNamespace}}/prepare

Most `{{.McpNamespace}}/*` tools start locked and run inside `{{.McpNamespace}}/do`. `{{.McpNamespace}}/prepare` is a **direct** tool that unlocks tools, delivers verbatim workflow rules, and loads repo/clone/worktree notes (only machine notes are pre-loaded).

1. **Before acting** (once a session key exists)—at task start, before any domain/phase switch, or before a locked tool—call `{{.McpNamespace}}/prepare` directly with a **concise English `intent` (1–2 sentences)** naming the action, target domain or artifact, and tool family needed (set `step` when a workflow step applies). Never pass vague intents like "continue" or non-English-only text.
2. **Read responses `<=4 KiB` inline.** Larger responses return a `payload_path` manifest with empty inline arrays. Before acting on a manifest, read every page via `{{.McpNamespace}}/do` `ws.fs_read` using the literal absolute path from `situational_note`, `format:"json"`, and `max_bytes:4096`. Read one page per call and pass `next_offset` as `offset` and `next_byte_offset` as `byte_offset`, defaulting missing values to `0`, until the page's `truncated` flag is false. Obey all `rules_verbatim` and `notes`, then invoke unlocked tools through `{{.McpNamespace}}/do` using the `schemas_verbatim` signatures. Signatures marked `direct` (such as `native-auto` `exec.*`) require a direct top-level call after `prepare` unlock, and other unlocked tools execute via `{{.McpNamespace}}/do`.
3. **On `BLOCK` or `REDIRECT`,** no tools unlock, so obey `situational_note`. On a locked-tool refusal, call `prepare` for that action, and never work around it with raw shell, git, or native subagent tools. After compaction (or in a host-native child sharing a key), set `force_redeliver: true` when prior rules are missing from context.

## When to Query {{.McpNamespace}}/prepare

Call `prepare` before starting any of these domains so the authoritative procedure and tools load first:

- **Core flows:** discussion and asking conventions (`discussion`); ticket drafting, ODQ settlement, promotion, or close (`ticket`); bounded delegation (`delegate`); ticket execution and parallel worktree runs (`run`); branch, range, or `review_watermark_sweep` review (`review`); release gate and ship (`ship`); UI mockups (`lead-mockup`); workflow tuning (`lead-tune`).
- **Helpers and lookups:** spawning `explore`, `ops-runner`, `file-editor`, `prose-writer`, or `delegate-implementer` with tier sizing; checking `wsflow-guide` before claiming any workflow/setup capability is unsupported; querying tickets, cached API docs, or rationale.
- **Git and worktrees:** commits, merges, merge plans, pooled worktree acquire/release, and housekeeping checkouts.
- **Memory and coordination:** updating working `agenda`, writing durable `notes`, summoning the user (`call_user` / `<ws:alarm-check>`), and handling peer-lead mail (treat peers as fellow leads, never as workers or bosses).
