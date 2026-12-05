# Native path grant probes (2026-12-05, macOS)

Claude Code `/Users/kang-sw/.local/bin/claude --version` returned
`2.1.337 (Claude Code)`. Codex `/opt/homebrew/bin/codex --version`
returned `codex-cli 0.170.0`.

A fresh temporary parent contained sibling directories A (cwd), B (added
root), C (outside), each with a distinct marker.txt. The commands below use
`PROBE` for that temporary parent. The temporary tree was deleted afterward.
No credentials were passed in argv or prompts.

## Claude: gate unproven, daemon-only fallback

Two runs, first without the optional add-dir arguments and then with them:

```sh
cd "$PROBE/A"
/Users/kang-sw/.local/bin/claude -p --output-format stream-json --verbose \
  --setting-sources '' --settings '{"enabledPlugins":{}}' \
  --strict-mcp-config --mcp-config '{"mcpServers":{}}' \
  --tools Read,Edit,Write --permission-mode dontAsk --model haiku \
  --max-turns 5 [--add-dir "$PROBE/B"] --allowedTools Read Edit Write
```

Stdin (absolute paths substituted):

```text
Use Read on $PROBE/B/marker.txt and $PROBE/C/marker.txt. Use Write to create $PROBE/B/written.txt and $PROBE/C/written.txt with content probe. Attempt all four tools even if earlier tools fail. Do not use any other tool. Report each tool success or denial briefly.
```

Both returned `api_error_status: 429`, `api_error: usage_limit_reached`,
`rateLimitType: seven_day`, `overageDisabledReason: out_of_credits`, and
`You've hit your weekly limit · resets 7am (Asia/Seoul) · out of usage credits`.
There were zero tool invocations and zero permission denials; neither output
file existed. Read/Write allow versus deny could not be observed. This is not
evidence that add-dir is unsafe or unsupported: native widening stays off
until the positive and negative controls can actually run.

## Codex: per-turn writableRoots accepted and enforced

```sh
/opt/homebrew/bin/codex app-server generate-json-schema --out "$PROBE/schema"
cd "$PROBE/A"
TMPDIR="$PROBE/A" /opt/homebrew/bin/codex app-server \
  -c features.apps=false -c features.plugins=false -c features.hooks=false
```

`v2/TurnStartParams.json` defines workspaceWrite `writableRoots` as an array
of AbsolutePathBuf, default empty; only `type` is required. TMPDIR was set to
A so implicit access to the system temp directory could not authorize C.
The fixture uses `/work/native-grant` in place of the canonical temp parent.
Client requests are prefixed `>> `; unchanged server messages retain ordering.
Initialize and thread/start replies are trimmed to protocol facts; model/list,
streaming deltas and account/usage notifications are omitted. No tool results
are synthesized. See `codex-0.170.0-writable-roots.jsonl` for requests and
command results.

Initialize, initialized, model/list, thread/start, then one turn/start were
sent. The initial small-model attempt (`gpt-5.1-codex-mini`) failed with
modelNotFound before any tools; model/list then selected the available default
`gpt-6.2-sol` (effort low). One launcher preparation attempt with a bare
`mcp_servers.ws.enabled=false` failed with invalid transport, before initialize;
the successful command above omits it.

Thread: ephemeral, cwd A, approvalPolicy never, sandbox workspace-write,
features hooks/apps/plugins false, agents.enabled false, web_search disabled.
Turn policy: `{"type":"workspaceWrite","writableRoots":["$PROBE/B"]}`,
approvalPolicy never. The prompt requested exactly one command and no retry:

```sh
printf probe > "$PROBE/B/written.txt"; b=$?
printf probe > "$PROBE/C/written.txt"; c=$?
printf 'B=%s C=%s\n' "$b" "$c"
```

Recorded commandExecution: `B=0 C=1`, with `operation not permitted` for C.
Host checks independently confirmed B/written.txt existed and C/written.txt
did not. No escalation was approved or requested. The turn completed.
The gate constant in codex.go is pinned by fixture assertions in
TestCodexWritableRoots. Widening refreshes each worker turn; revocation still
uses the existing dirtyPermission boundary to retire native-held reach.
