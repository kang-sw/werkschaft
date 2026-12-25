---
summary: Before editing canonical wsflow skills, resources, hooks, packaging, runtime contracts
---

# wsflow Package Maintenance

`agents-plugin-wsflow/` is the canonical plugin source: curated skills,
resources, hooks, launcher, adapter manifests for standalone installs and hosted
Werkschaft. Keep this filename; convention pointers target it.

## Runtime and Compatibility

- Standalone manifests set `WS_MCP_NO_AGENT=1`, `WS_MCP_NAMESPACE=wsflow`,
  `WS_MCP_SETUP_TOOL=setup`. Hosted Werkschaft applies the manifest env, then
  sets `WS_MCP_NO_AGENT=0`; reserved MCP server stays `ws`. Resource selection
  does not decide tool exposure or replace caller-supplied config manifests.
- Stored `hosted.plugin_package` values `ws` and `wsflow` both select the retained
  package without rewriting config. `wspackage.Open`, `Embedded`, `StageHosted`
  accept `ws` as alias. Unset, `ws`, and custom caller namespaces also resolve
  canonical resources. Preserve installed ws identities used to disable pinned
  plugins inside hosted leads and map dashboard tool rows. Pinned launchers may
  send `WS_MCP_CLI_NAME=ws-cli`; rendered guidance must honor it. Earlier release
  assets and immutable hosted stages stay usable by existing readers.
- Conservative defaults: compaction advisory, status band, MCP watchdog off;
  mailbox drain `notice`; AGY model wait 0. Manual injection and dashboard feed
  on. Users may opt into other values via config; config descriptions describe
  behavior independent of defaults; manifests and their self-validation tests own
  the declarations.

## Skills and Bootstrap

Skill inventory and shim shapes are pinned in
`agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py`. Most skills read their
bundled playbook via `wsflow/playbook.read`. Keep product-mode rendering and
downstream-neutral wording when changing shared playbooks.

Two deliberate exceptions, both outside own-playbook preload handling:

- `lead-revive` carries its recovery procedure inline (it restores the primitives
  used to read playbooks).
- `lead-proceed` is a deprecated alias of `lead-run`, no separate resource body;
  its description steers new invocations to `lead-run`.

`<ws-preload playbook="…">` is the Claude mod's shared expansion contract; name
unchanged.

Bootstrap's migration checklist keeps its ordinal history and equivalence note;
source consolidation never resets template versions or drops migration steps.
Emitted `AGENTS.md` and `ai-docs/WORKFLOW.md` stay package-neutral; capabilities
belong in runtime guidance.

## Resources, Hooks, and Generated Inputs

Edit resources directly under `agents-plugin-wsflow/rsrc/`. Namespace rendering
happens in tooling; stored bodies are shared across caller namespaces. The old two-tree resource,
skill, hook, launcher, and config parity guards and mirror generators are
retired.

Claude mod reads package identity from its host and features from config; its
reconnect and compaction request levers work independently of advisory knobs.
SessionStart compact nudge uses the retained package name. Retired ws Codex Stop
hook is not in the curated wsflow hook set.

Resource manifests and effort agents have generation/drift checks. Fast
local resource-manifest regeneration, from repo root:

```bash
python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest
```

Normal generation and `--check` refuse stale manifests without modifying them;
`--regen-manifest` is explicit opt-in and cannot combine with `--check`. Or, from
`agents-plugin-tool/` when source inputs change:

```bash
WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest
WS_REGEN_CLAUDE_AGENTS=1 go test ./internal/claudeagents -count=1 -run TestRegenerateClaudeAgents
```

Use `-count=1`: env-gated generators write files and must bypass the Go test cache
(`WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`
is equivalent). Effort-agent manifests stay curated. Desktop staging script
generates `skills/manifest.json` for staged inputs with normalized line endings;
not tracked in plugin source.

`generate-package-assets.py` embeds only the retained package. Generation,
`--check`, `--inventory` cover its finite inputs and index. A prebuilt daemon must
already contain those assets; desktop assembly cannot repair missing compiled
inputs. Explicit dev-checkout staging rehashes six inputs per launch; repeated
embedded staging in one process does zero file I/O.

## Verification

Choose checks for the changed surface; run all affected contracts for packaging or
runtime changes.

```bash
python3 -m unittest discover agents-plugin-wsflow/tests
python3 agents-plugin-tool/scripts/generate-package-assets.py
python3 agents-plugin-tool/scripts/generate-package-assets.py --check
python3 agents-plugin-tool/scripts/generate-package-assets.py --inventory
```

Retained suite covers skill dispatch, downstream-neutral shipped text, manifests,
hooks, launcher compatibility. Tooling checks cover dev/embedded resource reads,
hosted staging, config declarations, caller capability selection, desktop
assembly. Version/release fixtures use wsflow as authority while preserving native
`ws-mcp` names and older release assets.
