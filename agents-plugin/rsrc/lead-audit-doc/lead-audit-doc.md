---
kind: print
delegates: true
---

# Audit Doc

Draft or revise the requested project document under its existing instructions.
Preserve its meaning. Remove repeated exclusions that a positive owner or
default can state once, qualifications that change no reader action, scope, or
stop, and rationale written to defend the author rather than guide the reader.

The document keeps its own structure and style.

After writing, if the user did not already request an independent audit, ask
whether to spawn one. Give the independent auditor only the target paths or
excerpts.

<!-- ws:hosted-only:start -->
For hosted delegation when current discovery advertises the tool, call
`{{.McpNamespace}}/agent.spawn_playbook(playbook: "fresh-read-doc-auditor",
session_key: <your key>, authority: "read-only", prompt: <paths or excerpts>)`.
On a capability miss use the workflow manual's bundled launch fallback.
<!-- ws:hosted-only:end -->

For native delegation or the hosted fallback, render `fresh-read-doc-auditor`
through `{{.McpNamespace}}/playbook.render` with
`context: {TargetFiles: <paths or excerpts>}` and spawn with the returned
bindings.

Apply meaning-preserving findings. Return any finding that would change policy
or intent to the user.

Report the changed path and whether the independent audit ran.
