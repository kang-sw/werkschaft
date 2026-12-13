---
summary: Required before editing canonical wsflow skills, resources, hooks, packaging, or runtime contracts
---

# wsflow Package Maintenance

`agents-plugin-wsflow/` is the canonical plugin source. It owns the curated
skills, resources, hooks, launcher, and adapter manifests used by standalone
installs and hosted Werkschaft. This manual keeps its historical filename so
existing convention pointers continue to resolve.

## Runtime and Compatibility

Standalone manifests set `WS_MCP_NO_AGENT=1`, `WS_MCP_NAMESPACE=wsflow`, and
`WS_MCP_SETUP_TOOL=setup`. Hosted Werkschaft applies the manifest environment,
then explicitly sets `WS_MCP_NO_AGENT=0`; its reserved MCP server remains `ws`.
Resource selection does not decide tool exposure or replace caller-supplied
config manifests.

The stored `hosted.plugin_package` values `ws` and `wsflow` both select the
retained package without rewriting config. `wspackage.Open`, `Embedded`, and
`StageHosted` accept `ws` as an alias. Unset, `ws`, and custom caller namespaces
also resolve the canonical resources. Preserve installed ws identities used to
disable pinned plugins inside hosted leads and map their dashboard tool rows.
Pinned launchers may still send `WS_MCP_CLI_NAME=ws-cli`; rendered guidance must
honor that name. Earlier release assets and immutable hosted stages remain
usable by their existing readers.

The package keeps conservative defaults: compaction advisory, status band, and
MCP watchdog off; mailbox drain `notice`; AGY model wait 0. Manual injection
and the dashboard feed remain on. Users may opt into other values through
configuration. Config descriptions describe behavior independently of defaults;
the manifests and their self-validation tests own the declarations.

## Skills and Bootstrap

The skill inventory and shim shapes are pinned in
`agents-plugin-wsflow/tests/test_wsflow_skill_bundle.py`. Most skills read their
matching bundled playbook through `wsflow/playbook.read`. Keep product-mode
rendering and downstream-neutral wording when changing shared playbooks.

Two deliberate exceptions remain:

- `lead-revive` carries its recovery procedure inline because it restores the
  primitives used to read playbooks.
- `lead-proceed` is a deprecated alias of `lead-run`, with no separate resource
  body. Its description steers new invocations toward `lead-run`.

The `<ws-preload playbook="…">` marker is the Claude mod's shared expansion
contract. Its name stays unchanged. The alias and inline recovery skill are
excluded from ordinary own-playbook preload handling.

Bootstrap's migration checklist retains its existing ordinal history and
equivalence note. Source consolidation does not reset template versions or
drop migration steps. The emitted `AGENTS.md` and `ai-docs/WORKFLOW.md` remain
package-neutral; capabilities belong in runtime guidance.

## Resources, Hooks, and Generated Inputs

Edit resources directly under `agents-plugin-wsflow/rsrc/`. Namespace rendering
happens in tooling; the stored bodies are shared across caller namespaces.
The old two-tree resource, skill, hook, launcher, and config parity guards and
mirror generators are retired.

The Claude mod reads package identity from its host and features from config.
Its reconnect and compaction request levers remain available independently of
advisory knobs. The SessionStart compact nudge uses the retained package name.
The retired ws Codex Stop hook is not part of the curated wsflow hook set.

Resource manifests and effort agents still have generation and drift checks.
For fast local resource-manifest regeneration, run from the repository root:

```bash
python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest
```

Normal generation and `--check` refuse stale manifests without modifying them.
`--regen-manifest` is explicit opt-in and cannot be combined with `--check`.
Alternatively, run these from `agents-plugin-tool/` when their source inputs change:

```bash
WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest
WS_REGEN_CLAUDE_AGENTS=1 go test ./internal/claudeagents -count=1 -run TestRegenerateClaudeAgents
```

Use `-count=1` because the env-gated generators write files and must bypass the
Go test cache (`WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`
is equivalent). Effort-agent manifests stay curated. The desktop staging script
generates `skills/manifest.json` for its staged inputs with normalized line
endings; that file is not tracked in the plugin source.

`generate-package-assets.py` embeds only the retained package. Generation,
`--check`, and `--inventory` cover its finite inputs and index. A prebuilt
daemon must already contain those assets; desktop assembly cannot repair
missing compiled inputs. Explicit dev-checkout staging rehashes six inputs per
launch, while repeated embedded staging in one process performs zero file I/O.

## Verification

Choose checks for the changed surface; run all affected contracts for packaging
or runtime changes.

```bash
python3 -m unittest discover agents-plugin-wsflow/tests
python3 agents-plugin-tool/scripts/generate-package-assets.py
python3 agents-plugin-tool/scripts/generate-package-assets.py --check
python3 agents-plugin-tool/scripts/generate-package-assets.py --inventory
```

The retained suite covers skill dispatch, downstream-neutral shipped text,
manifests, hooks, and launcher compatibility. Tooling checks cover dev and
embedded resource reads, hosted staging, config declarations, caller capability
selection, and desktop assembly. Version and release fixtures use wsflow as
authority while preserving native `ws-mcp` names and older release assets.
