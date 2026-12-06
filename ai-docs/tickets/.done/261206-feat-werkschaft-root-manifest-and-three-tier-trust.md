---
title: "Track 1: .werkschaft/ 루트 · 공통 매니페스트 · 3등급 신뢰 영수증 엔진"
parent: 261206-epic-werkschaft-extensibility-and-unified-marketplace
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2afea90ac49858cf
sage-review-completeness-reviewed: 2afea90ac49858cf
completed: 2026-12-06
---

# Track 1: `.werkschaft/` Discovery Root, Common Package Manifest, and 3-Tier Trust Engine

## Background

Werkschaft currently splits extensibility across four independent storage and trust mechanisms with no shared discovery root or package identity:

- `wsext` executable extensions live under `<config-home>/extensions/` + `extensions-local.json` with `ws-extension.json` (`agents-plugin-tool/internal/wsdashboard/extension_pack_schema.go#L13-L106`, `agents-plugin-tool/internal/wsdashboard/extension_pack_install.go#L25-L64`, `agents-plugin-tool/internal/wsdashboard/extension_local_registry.go#L24-L208`).
- Companion VRM asset packs live under `<config-home>/companions/<id>/pack.json` (`agents-plugin-tool/internal/wsdashboard/companion_pack_store.go#L146-L210`).
- Skills are scattered across bundled `wsrsrc`, `.claude/skills`, `.agents/skills`, and Claude/Codex plugin caches (`agents-plugin-tool/internal/wsrsrc/loader.go#L12-L78`, `agents-plugin-tool/internal/wsagent/werk_skills.go#L54-L630`).
- Custom MCP servers exist only as raw profile objects in `agent.profile.*`, with every repo-scoped mcp_servers object (including URL transports), plugins, and lead profiles blocked for security (`agents-plugin-tool/internal/wsagent/profile.go#L342-L370`, `agents-plugin-tool/internal/mcp/agent_profile.go#L8-L58`).

This ticket builds the shared foundation required by Tracks 2, 3, and 4: one `.werkschaft/` discovery convention (project + user), one optional common package/bundle manifest (`ws-package.json`), deterministic precedence over legacy locations, and one generalized 3-tier trust receipt engine.

## Decisions

- **3-Tier Package & Trust Taxonomy `(2567)=a`:** Classify package contributions into three trust tiers:
  - **Tier A — Asset** (`avatars`, `shaders`): non-executable resources; no executable-code consent required.
  - **Tier B — Declarative** (`skills`, `agents`): prompt/playbook layer; no arbitrary code execution.
  - **Tier C — Executable** (`mcp`, `extensions`): code-bearing definitions; fail-closed explicit trust consent bound to a deterministic content/command hash.
  - Composite bundles declaring multiple kinds inherit the consent requirement of their highest risk tier.
  - *Rejected:* Keeping separate unrelated trust models per subsystem (`(2567)=b`) or forcing executable-consent prompts on pure asset packs (`(2567)=c`).
- **Official `.werkschaft/` Project & User Roots `(2568)=a`:** Discover extensions and packs from both `<repo>/.werkschaft/` and `~/.werkschaft/` using the canonical layout:

```text
$(pos)/.werkschaft/
  ws-package.json       # optional: unified marketplace / composite bundle manifest (2580)
  skills/<name>/SKILL.md
  agents/<stem>.md      # custom playbooks (with frontmatter mcp/grants declarations)
  mcp/<id>.json         # external MCP server declaration (Tier C: every scope requires 1-time hash-bound trust consent)
  avatars/<id>/         # VRM/VRMA companion asset packs
  shaders/<id>/         # ShaderPack v1 scenery packs (format owned by 261206-feat-shader-pack-v1-core-live-reload-and-midwater-v3)
  extensions/<id>/      # wsext executable extensions (Tier C: every scope requires 1-time hash-bound trust consent)
```

  - **Scope split `(2576)=a` (epic):** Session-bound kinds (`skills`, `agents`, `mcp`) resolve per session root: `<repo>/.werkschaft` (the session's own root) > `~/.werkschaft` > legacy > bundled `wsflow`. Daemon-wide kinds (`avatars`, `shaders`, `extensions`) resolve `~/.werkschaft` > legacy > bundled only; the resolver reports a root's `<repo>/.werkschaft/{avatars,shaders,extensions}` entries as project-provided import candidates (provenance `repo`, never loaded in place). An explicit user import copies one into the user store (a Tier C import requires consent bound to the imported copy).
  - **Import and consumer wiring live in Track 4:** Track 1 ships the inventory (user, legacy, bundled layers plus repo import candidates) for daemon-wide kinds, but does not switch the existing consumers (wsext supervisor, `CompanionPackStore`, ShaderPack store) to read `~/.werkschaft/{extensions,avatars,shaders}` and does not ship the import action. Track 4 ships both together: import into `~/.werkschaft/<kind>/<id>/`, installer policy chosen per kind by `marketplacePolicyForKind` (`2559e5fd`), Tier C import receipts in `trust-receipts.json`. Existing wsext launches keep their current consent path in Track 1 (`T0`).
    - *Rejected:* Shipping import plus consumer wiring in Track 1 - it would converge the wsext/companion stores ahead of the Marketplace that owns that convergence, and an import into a `~/.werkschaft` layer no consumer reads would do nothing.
  - Legacy roots: `.ws-workflow`, `.claude`, `.agents`, `<config-home>/extensions`, `<config-home>/companions`, `extensions-local.json`, and `<global config dir>/scenery-packs/` (ShaderPack v1 Installed root, `(2575)=a` epic, `T0`). That store has not landed yet (261206-feat-shader-pack-v1-core-live-reload-and-midwater-v3 Phase 1 pending), so the `scenery-packs/` adapter only lists `<id>/` directories holding `shader-pack.json` and leaves validation to ShaderPack's store; Track 1 writes no shader-pack validator (`(2575)=a`: no second format).
  - The precedence chain binds Werkschaft-resolved inventories only; Claude and Codex native loaders of `.claude/skills`, `.agents/skills`, and plugin caches are outside it (Track 2 owns same-name behavior there). Profile `agent.profile.*` `mcp_servers` stay outside the resolver, unchanged (`T0`).
  - Repo-committed executable entries (`mcp/`, `extensions/`) MUST NOT auto-execute on workspace open / `git clone`; repo `mcp/` stays blocked until one-time explicit user approval records a hash-bound trust receipt, and repo `extensions/` run only after an explicit consented import (extending `agents-plugin-tool/internal/wsdashboard/extension_marketplace_policy.go#L19-L55` and preserving `agents-plugin-tool/internal/wsagent/profile.go#L342-L370`).
  - *Rejected:* Limiting `.werkschaft/` to project authoring only (`(2568)=b`) or forcibly migrating `.ws-workflow/` (`(2568)=c`).
- **User-only consent grant/revoke route (epic consent ownership):** Track 1 ships, beside the receipt engine, a minimal consent grant/revoke surface for Tier C entries that requires dashboard `TrustedWrite` access and an explicit `trust_consent: true` plus the expected hash, following the existing local-register `trust_consent` + `ExpectedManifestSHA256` pattern; source install accepts `trust_consent` but no expected-hash request field (`agents-plugin-tool/internal/wsdashboard/extension_routes.go#L265-L281`, `agents-plugin-tool/internal/wsdashboard/extension_routes.go#L359-L368`, `agents-plugin-tool/internal/wsdashboard/extension_routes.go#L447-L469`; both use `companionTrustedPost` → `TrustedWrite`, `agents-plugin-tool/internal/wsdashboard/companion_pack_install_routes.go#L40-L58`). No agent-facing MCP tool can grant or revoke consent at any authority. Track 3 launches servers against it before Track 4 lands; Track 4 builds the Marketplace consent UI on top of it.
- **Minimum `mcp/<id>.json` fields and whole-declaration hash:** Track 1 fixes the field names its refusal and hash need: `transport` (`stdio` | `http`), `command`, `args`, `url`, `env`, `headers`. Track 3 extends the schema without renaming these. A new-engine receipt hashes the whole canonicalized declaration (sorted keys, normalized JSON), so any field change, including `url`, `headers`, or `env`, invalidates consent. The same rule applies to any other Tier C declaration the engine writes receipts for.
- **Repo-scope `mcp/` never runs repo-resident code:** Repo-scope stdio declarations are refused when their command, any argv element, or any declared `env` value resolves inside the session root after normalization and symlink resolution. List-valued env values (`PYTHONPATH`, `NODE_PATH`, and any value containing the OS list separator) are split on that separator and each element checked. Declarations cannot interpolate the session root into `args` or `env`; the daemon alone injects it, as one reserved environment variable, and a declaration that sets that reserved name is refused. The daemon spawns them with a daemon-owned working directory outside the root, never the root itself. Remote (`http`) transports skip the path refusal but are still hash-bound as a whole. The refusal sits at the resolver's entry-resolution seam (the `0a3228a5` single-seam precedent), so listing, the consent grant route, and launch all refuse the same entry; it runs again at launch beside the hash recheck. A `git pull` therefore cannot change consented launched code; what a PATH-resolved, consented executable chooses to read from the root at runtime is data, as with any user tool.
  - *Rejected:* Hashing "the full executable tree and every launched repo file" — the file set an interpreter loads (`python -m`, `node .`, transitive imports, cwd-relative module lookup) is not derivable from the declaration, so the hash cannot be complete.
- **Bundle manifest filename `ws-package.json` `(2580)=a`:** Supersedes the `package.json` filename in `(2568)=a`'s layout; matches `ws-extension.json` and avoids Node's upward `package.json` resolution (`type`/`exports`/`imports`) and npm workspace globs picking the file up. The epic and Tracks 2-4 still say `package.json` and are updated outside this ticket.
  - *Rejected:* Keeping `package.json` with an npm-key denylist (`(2580)=b`: npm workspace globs and tooling still treat the folder as a package).
- **Common manifest fields:** `schema` (`"ws-package/v1"`), `id`, `version`, optional display-only `name`/`description`/`homepage`, and `contributions` (per kind, a list of relative paths under the bundle). No author-declared field feeds the resolver's computed provenance (`repo|user|legacy|bundled`). Contributions add to the drop-in kind folders and must stay inside the bundle root (containment check). The computed effective tier governs install/import consent only: at discovery, Tier A/B entries load regardless of the bundle's tier, and Tier C entries are gated one by one by their own receipts. Executable identity is never declared in the bundle manifest; it stays in each Tier C entry's own declaration (`mcp/<id>.json`, `ws-extension.json`), which is what receipts hash. Unknown fields are ignored (the manifest is read-only to Werkschaft); an unknown `schema` value is refused, as `ws-extension-marketplace/v1` parsing does (`agents-plugin-tool/internal/wsdashboard/extension_pack_schema.go#L136-L148`). Effective tier is computed from `contributions`, never declared.
  - *Rejected:* Declaring a trust tier or executable identity in the bundle manifest - a declared tier can understate, and duplicated identity can disagree with the entry that actually launches.
- **Receipt store:** One versioned, user-owned JSON file beside the global config (`<global config dir>/trust-receipts.json`, `schema_version: 1`), keyed by kind + scope + entry id (+ repository identity for repo scope, `(2589)=a` below), each record holding a small set of consented SHA-256 declaration hashes with their grant times (grant adds a hash; revoke removes the named hash or all of them), so linked worktrees whose branches carry different declarations for one id do not cancel each other's consent. Read on first use into memory, written whole and atomically only on grant/revoke, unknown fields preserved, newer schema refused - the `extensions-local.json` model (`9a92749c`, `extension_local_registry.go#L24-L146`). Existing `wsext` install-time consent stays where it is (`T0`); the engine reads it through an adapter that keeps the legacy field set (runtime, entrypoint, command per `extensionConsentMatches`, `extension_pack_install.go#L141-L145`), so no installed extension re-prompts after upgrade. The whole-declaration hash applies only to receipts the new engine writes.
  - *Rejected:* SQLite - a handful of records changed only by user action is a Type 5 whole-file store under `performance.md`, and a database adds a schema and migration surface for no query need.
- **Repo-scope consent is per repository `(2589)=a`:** Repo-scope receipts are keyed by repository identity (the git common dir; the checkout path for a non-git root), so one consent covers every linked or pooled worktree whose declaration has the same canonical SHA-256. A branch that edits the declaration fails the hash and needs fresh consent; the repo-resident path refusal still runs against each session's own root.
  - *Rejected:* Per checkout path (`(2589)=b`: every new pooled/agent worktree silently loses servers the user already approved).
- **Snapshot invalidation:** The resolver keeps immutable in-memory snapshots (one daemon-wide, one per session root loaded lazily on first use), replaced atomically on install, register, import, consent grant/revoke, and an explicit refresh. Refresh is a `TrustedWrite` dashboard route (path follows existing dashboard route naming) and also runs when a session root is first registered. A per-root snapshot is dropped when no live session uses that root, so snapshot count tracks live roots. There is no filesystem watcher and no per-turn walk (the `CompanionPackStore` snapshot model). Before any Tier C launch the engine re-reads that one declaration and recomputes its hash, so security never depends on snapshot freshness. Downstream tracks may add finer invalidation for their own kinds.
  - *Rejected:* Filesystem watchers on every root - one handle set per worktree across many roots, Windows AV cost, and no security benefit given the pre-launch recheck.
- **Compatibility Tier (`T0` Transparent):** Purely additive discovery and trust storage. Older `ws-mcp` binaries ignore `.werkschaft/` and continue reading legacy `.ws-workflow/config.json`, `<config-home>/extensions/`, and `<config-home>/companions/` unchanged.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/) — File Access priority #1 on Windows AV: no per-turn recursive directory scans; cached discovery with bounded I/O
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Symlink traversal and path escape outside allowed roots MUST be rejected. The existing local registry only resolves root symlinks and excludes managed extension/staging directories rather than enforcing allowed-root containment (`agents-plugin-tool/internal/wsdashboard/extension_local_registry.go#L149-L208`), so the resolver adds its own containment check instead of reusing that one as-is.

## Prior Decisions

- 261206-epic-werkschaft-extensibility-and-unified-marketplace (2026-12-06, Cross-Child Decisions): "**Execution Ordering `(2572)=a`:** Capture as 1 epic + 4 track child tickets, landing Track 1 (foundation) before Tracks 2, 3, and 4" — bearing: supports
- 261206-feat-werkschaft-custom-agents-and-cross-harness-skills (2026-12-06, Decisions): "**Tier B Declarative Trust Posture `(2567)=a`, `(2568)=a`:** `.werkschaft/agents/<stem>.md` and `.werkschaft/skills/<name>/SKILL.md` load as Tier B (Declarative) packs" — bearing: supports
- 261206-feat-werkschaft-mcp-proxy-ws-do-and-playbook-grants (2026-12-06, Decisions): "**Tier C Fail-Closed Executable Consent `(2567)=a`, `(2568)=a`:** Every `.werkschaft/mcp/<id>.json` server (especially repo-committed definitions) is Tier C (Executable)" — bearing: supports
- 9a92749c (2026-12-03, commit): "The separate extensions-local.json registry preserves unknown top-level and entry fields, reloads before atomic writes, and refuses newer schemas." — bearing: constrains
- 2559e5fd (2026-12-01, commit): "Selected installer policy (allowFlatAssetsOnly vs allowCodeTree + requireTrustConsent) strictly from caller install kind (marketplacePolicyForKind)" — bearing: constrains
- 7c2df9c6 (2026-11-23, commit): "Keep profile admission on the registration seam; MCP and dashboard writes share the scope validation used by profile reads." — bearing: constrains
- 261118-feat-ws-embed-rsrc-in-daemon (2026-11-19, commit): "Phase 1 only: production playbooks follow the daemon build, not connecting plugin roots." — bearing: constrains
- 0a3228a5 (2026-11-08, commit): "The check sits in resolvedValue, so launch, config.get, and the config.list knob all refuse the same entry with its file and key." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/{wsdashboard,wsagent,mcp,wsrsrc}; shared discovery and receipt engine |
| scope.surface | cross-module | Resolver inventory for session-bound and daemon-wide kinds (consumer wiring of daemon-wide stores is Track 4's); dashboard consent, consent-status and refresh routes |
| scope.new_public_symbol | unknown | Shared Go API and route names remain unspecified |
| scope.new_type_contract | yes | Common package manifest and generalized trust receipt schema |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/extension_local_registry_test.go; Phase 1 also requires new resolver coverage whose filenames are unspecified |
| complexity.reuse_points | confirmed | Read ExtensionTrustConsent, extensionConsentMatches, marketplacePolicyForKind, CompanionPackStore snapshots, discoverWerkSkills and CheckProfileScope |
| complexity.side_effect_risk | high | Persists executable consent receipts and gates external process launch (repository imports are Track 4's) |
| risk.correctness | high | Per-session precedence and daemon-wide import-only resolution must remain distinct |
| risk.fit | high | New shared contracts feed three dependent tracks; manifest, receipt storage, invalidation and minimum mcp/ fields now settled in Decisions |
| risk.test | high | Requires adversarial path, consent, cross-scope cache and legacy coexistence integration coverage |
| risk.security_or_contract | high | User-only trust grants, executable identity hashes and repo-resident code refusal govern launch authority |

## Phases

### Phase 1: `.werkschaft/` Root Discovery, Common Manifest Schema, and 3-Tier Trust Receipt Engine

Deliver the shared Go package(s) providing:

1. **Discovery & Precedence Resolver:** Scan `~/.werkschaft/` and, per session root, `<repo>/.werkschaft/` alongside legacy source adapters (including `<global config dir>/scenery-packs/`), returning a normalized, precedence-resolved inventory partitioned by contribution kind (`skills`, `agents`, `mcp`, `avatars`, `shaders`, `extensions`) with provenance (`repo`, `user`, `legacy`, `bundled`) and conflict visibility. Session-bound kinds resolve per session root; daemon-wide kinds resolve without any repo layer and expose repo entries only as import candidates (`(2576)=a`).
2. **Common Package Manifest (`ws-package.json`):** Schema and validator supporting both standalone kind folders (zero-boilerplate drop-in files under `.werkschaft/<kind>/`) and multi-contribution composite bundles with the fields in the Common manifest decision, contributions contained in the bundle, and computed effective trust tier (`asset` < `declarative` < `executable`) used for install/import consent only.
3. **Generalized 3-Tier Trust Receipt Engine:** Fail-closed consent verification for Tier C entries, bound to the SHA-256 of the whole canonicalized declaration (minimum `mcp/<id>.json` fields per the decision above), generalizing the receipt semantics in `agents-plugin-tool/internal/wsdashboard/extension_pack_install.go#L25-L64` and `agents-plugin-tool/internal/wsdashboard/extension_marketplace_policy.go#L19-L55`. Any declaration change invalidates prior consent and blocks launch until re-approved. Repo-scope `mcp/` declarations pass the repo-resident-code refusal at the resolver seam, at grant, and again at launch. Legacy wsext consent is read through the field-preserving adapter; existing wsext launches are not routed through the engine in this phase.
   - Consent grant/revoke surface: `TrustedWrite`-gated, explicit `trust_consent: true` + expected hash, refuses entries the resolver refuses, no agent-facing tool path. A read-side `TrustedWrite`-local GET route reports each Tier C entry's current canonical hash, refusal reason, and consent state, so a user can grant consent before Track 4's UI exists. The import action is Track 4's.
   - Refresh route (`TrustedWrite`) and per-root snapshot lifetime per the Snapshot invalidation decision.
4. **Performance & Verification:**
   - Memory-first cached discovery snapshot so interactive/turn paths incur zero repeated directory walks (`ai-docs/manuals/performance.md`).
   - Unit and integration tests covering precedence (`repo` > `user` > `legacy` > `bundled`), symlink/path-escape rejection including contributions escaping the bundle, composite-bundle highest-tier computation with Tier A/B entries still loading under an executable bundle, whole-declaration hash invalidation (including `url`, `headers`, `env` edits), repo-scope executable fail-closed default, `T0` coexistence with existing `extensions/` and `companions/` stores (legacy wsext consent accepted without re-prompt), `scenery-packs/` listing only (directories with `shader-pack.json`, no validation), daemon-wide kinds never loaded from `<repo>/.werkschaft` (import-candidate only), repo-scope `mcp/` refusal of in-root command/argv/env values and of root interpolation, neutral cwd, refusal identical across listing/grant/launch, consent grant/revoke refused without `TrustedWrite` and unreachable from agent tools, per-root snapshot drop when no live session uses the root, and one repo-scope receipt honored across linked worktrees of the same repository (git common dir) while an edited declaration in one worktree is refused, two consented hashes for one key coexisting, list-valued env elements checked individually, a declaration setting the reserved root variable refused, and the consent-status route reporting hash, refusal reason, and consent state.

### Result (f64216bd3) - 2026-12-06

Implemented the shared foundation in `agents-plugin-tool/internal/wscatalog` and integrated its local dashboard lifecycle and consent routes in `internal/wsdashboard`.

- Discovery resolves session-bound kinds per root and daemon-wide kinds without a repo layer, retains conflicts, and reports repo daemon-wide contributions only as import candidates. Legacy directories, dynamically registered local extensions, bundled skills/playbooks, and marker-only `scenery-packs/` listings coexist with the new roots.
- Optional `ws-package/v1` manifests validate kind-specific shapes and lexical/symlink containment. Effective bundle tier is computed; executable bundle membership does not gate Asset or Declarative contributions.
- Whole-declaration canonical SHA-256 receipts preserve unknown fields, exact JSON numbers, multiple hashes and grant times. The sibling `trust-receipts.json` is a lazy Type 5 atomic store, refuses unsupported schemas, and keys repo consent by git common directory (normalized checkout path outside git).
- Status, grant and prelaunch recheck declaration content and containment. Repo stdio admission checks command, arguments and individual environment-list elements, refuses root interpolation and the reserved root variable, and uses a daemon-owned neutral cwd. Prelaunch returns an admitted launch plan; Track 3 owns process wiring.
- `/api/catalog` exposes sanitized hash/refusal/consent metadata for a live session or the global inventory. `/api/catalog/{consent,revoke,refresh}` require local `TrustedWrite`; consent mutations also require explicit consent and expected hash. The entire catalog prefix is inaccessible through `daemon.curl`.
- Snapshots are immutable and memory-first, refreshed on explicit action and existing extension mutations; registration lifecycle retains live roots and drops the last departed root. Historical session requests cannot recreate an evicted root.

Verification (final implementation `f64216bd3c2792edace21f53df468c4309939ddd`):

- `env -u WS_MCP_NAMESPACE go test -short -race -count=1 -timeout=30m ./internal/wscatalog ./internal/wsdashboard ./internal/wstestutil` — PASS; complete output read (`wscatalog` 2.032s, `wsdashboard` 252.318s, `wstestutil` 26.194s). Covers the touched packages and the AST timer ratchet.
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...` — PASS for the full tooling module (exit 0).
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` — PASS. The pooled checkout initially lacked ignored generated inputs; generated the package assets and frontend bundles, leaving tracked authoring inputs unchanged.
- All 19 touched Go files are LF-only and below 40,960 B (maximum 37,612 B); no added `time.Sleep`/`time.After` calls; `git diff --check a7098ffb5d482a835ecd7c2d8eb1e5bc78a657e7` — PASS.
- `TestCatalogWarmInventoryFileOperationCount` — PASS: cold inventory 80 instrumented operation attempts, 100 warm inventories 0, fresh prelaunch 10. `EvalSymlinks` counts as one operation attempt rather than its internal system calls; this is macOS supporting evidence, not a native Windows AV latency measurement.

Independent review:

- One fresh `code-review-lite` pass over exact base `a7098ffb5d482a835ecd7c2d8eb1e5bc78a657e7` through `f64216bd3c2792edace21f53df468c4309939ddd`: clean, no Critical or Important findings; full artifact read.
- Report: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/4198b804-01-findings.md`.

Decisions:

- Added `internal/wscatalog` as the shared package; the ticket intentionally left its Go package and route names open. Integration uses the existing dashboard session-index callback, avoiding duplicate MCP lifecycle wiring.
- Configured-root aliases are normalized consistently while original declaration paths are retained for fresh symlink-retarget checks. Both bundle and allowed-root boundaries are rechecked before launch.
- T0 is preserved: the new engine writes only its sibling receipt file; existing extension install/local receipt field matching and launchers remain unchanged. Tests verify that status reads accept legacy consent without modifying either legacy receipt store. Daemon-wide consumer migration and import remain Track 4 deliverables; profile MCP scope is unchanged.

Unresolved: none.

Omitted: native Windows runtime/AV latency measurements, live browser interaction and non-short browser suites were not run; this change adds no frontend surface. Track 2–4 consumer/import work remains excluded by the ticket's explicit scope. No merge, push, daemon restart or worktree release was performed.
