# claude-lead-partial-thinking-live.jsonl

Sanitized capture of one real Claude lead CLI turn (2026-12-30, CLI 2.1.358,
model claude-sonnet-5-6, `--effort high`), taken to settle whether
`system/thinking_tokens` arrives with `--include-partial-messages`.

## Launch

Hosted lead flags (`-p`, stream-json in and out, `--verbose`,
`--include-partial-messages`, `--permission-mode auto`,
`--permission-prompt-tool stdio`, `--model`, `--effort`) with
`CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1`. Isolation additions that a hosted
lead does not pass: `--setting-sources ""`, `--strict-mcp-config`,
`--tools ""`, `--disable-slash-commands`, `--no-session-persistence`.

## Findings

- `system/thinking_tokens` arrives, after the thinking `content_block_start`
  and before the first `thinking_delta`. In this turn each such line directly
  precedes its `thinking_delta`; the last delta (empty text) has none.
- Estimates: `estimated_tokens` 50, 350, 550; `estimated_tokens_delta` 50,
  300, 200. The line carries no `parent_tool_use_id`.
- Every `thinking_delta.thinking` was empty; the block ends with
  `signature_delta`, the `assistant` thinking line, then `content_block_stop`.
- One model request only, so this capture does not show the per-request reset.

## Sanitization

All lines, types, order and numeric values are kept. Identifiers are
deterministic placeholders, reply text is `x ` per delta, signatures are `x`,
timestamps and other free strings are fixed. The `system/init`,
`rate_limit_event` and `result` lines are reduced to a few fields.
