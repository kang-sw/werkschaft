---
title: "컴패니언 3단계 활성화(비활성 | 메신저 | 아바타) 및 좌하단 메신저 전용 진입점"
parent: 261122-epic-werkschaft-lead-companion
related:
  261128-feat-ws-companion-puppeteer-and-full-lead-messenger: 3-tier Brain/Puppeteer/Reflex baseline
  261129-research-companion-puppeteer-control-sheet: Puppeteer rework scoped strictly to avatar tier
  261119-feat-ws-config-git-sync: SYNC classification for dashboard.companion_level
  261127-refactor-split-oversized-multi-responsibility-files: overlapping companion Stage/Settings/Lifecycle modules
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: cdc8a2011530d919
sage-review-completeness-reviewed: cdc8a2011530d919
---

# Three-Tier Companion Activation (`off | messenger | avatar`) and Bottom-Left Messenger-Only Entry

## Background

Following `261128-feat-ws-companion-puppeteer-and-full-lead-messenger`, the Werkschaft Companion is split into Tier-0 client reflex, Tier-1 cosmetic Body/Puppeteer (`companion-body` + VRM 3D stage), and Tier-2 Mobile Full Lead Brain (`companion-work` owning Messenger, Soul/Episodes memory, 6 localized built-in persona presets, `ws/daemon.*`, and read-only `conv.*`). In practice, Brain has almost zero dependency on Body/VRM: `companion-work` already launches without a VRM pack, resolves personas from built-in presets or `persona.md` without pack data, is blocked from visual choreography tools, and `companion-vrm-runtime.mjs` (980 KiB) already lazy-loads only when a VRM pack mounts.

However, Companion enablement is still modeled as a binary toggle (`dashboard.companion_enabled: true | false`) coupled to 3D avatars in four places:

1. **Backend Puppeteer LLM leak:** `directorActive()` (`companion_director.go:305-311`) checks only `cfg.Enabled && cfg.Director == "agent"`, so Puppeteer LLM calls (`companion_body_tier`) still fire even when no VRM pack is installed (`pack == ""`).
2. **Brain system prompt Body wording:** `companionBrainHeadBody` (`companion_brain_prompt.go:46`) unconditionally states that a Puppeteer drives the VRM avatar and stage bubbles.
3. **Frontend Stage & Body listeners:** `shCompanionConfigure` (`dashboard-shell-host.js:33-52`) mounts the full Stage controller on `enabled === true`, keeping `dashboard-companion-relay.js`, `dashboard-companion-focus.js`, and `dashboard-companion-reflex.js` active even when `!isVrm()`, and placing the fallback circular FAB (`#companion-narrow-entry`) at bottom-right instead of bottom-left.
4. **Settings & Home Onboarding coupling:** Settings exposes a binary toggle alongside Puppeteer/Body controls, and Home 3-step Setup (`dashboard-onboarding.js:85`) requires both `companionOn && companionPack` to mark Step 2 complete.

Users who prefer not to display a 3D character should be able to use Brain and Messenger cleanly without opting into 3D VRM avatars, while keeping 3D Avatar opt-in and preserving zero-cost default-off behavior.

## Decisions

- **Three-tier activation model, default, and v0.54 upgrade auto-mapping (`(01)=a`):**
  - Split Companion activation into three tiers: `off` (비활성) | `messenger` (메신저) | `avatar` (아바타).
  - Keep the built-in default at `off` in both `ws` (`agents-plugin/`) and `wsflow` (`agents-plugin-wsflow/`), preserving the opt-in zero-cost invariant from `261122-epic-werkschaft-lead-companion`.
  - When upgrading from `v0.54.0` (`dashboard.companion_level` absent in `config.json`), infer the effective tier automatically without breaking existing users:
    - `companion_enabled == false` → `off`
    - `companion_enabled == true && companion_pack != ""` → `avatar`
    - `companion_enabled == true && companion_pack == ""` → `messenger`
  - *Rejected:* Raising `ws` default to `messenger` (violates opt-in default-off posture); keeping binary enablement with only empty-state polish (leaves Puppeteer/onboarding/Settings coupled to VRM).

- **Additive T0 config key `dashboard.companion_level` & bidirectional legacy mirror (`(04)=a`, `(05)=ok`):**
  - Introduce global-only key `dashboard.companion_level`:
    ```json
    {
      "key": "dashboard.companion_level",
      "type": "enum",
      "enum": ["off", "messenger", "avatar"],
      "default": "off",
      "default_scope": "global"
    }
    ```
    Mirror identically in `agents-plugin/dashboard-config-manifest.json` and `agents-plugin-wsflow/dashboard-config-manifest.json`, register global-only via `manifestGlobalOnlyKeys`, and classify as `SYNC` in `261119-feat-ws-config-git-sync`.
  - Mark `dashboard.companion_enabled` as `"surface": "deprecated"` in `dashboard-settings-catalog.json` alongside `dashboard.companion_mode` (hidden from Settings UI, preserved for CLI/legacy callers and older binaries).
  - Add additive JSON field `level` (`"off" | "messenger" | "avatar"`) to `CompanionConfig` (`companion_config.go:85-120`) while keeping existing `enabled` (`level != "off"`).
  - **Bidirectional mirror & reconciliation rules (`companion_legacy.go`):**
    | Write / Stored State | Result |
    |---|---|
    | Write `companion_level = "off"` | Mirrors `companion_enabled = "false"`, `companion_mode = "off"` |
    | Write `companion_level = "messenger"` or `"avatar"` | Mirrors `companion_enabled = "true"`, `companion_mode = "visual"` |
    | Legacy write `companion_enabled = "false"` or `companion_mode = "off"` | Mirrors `companion_level = "off"` |
    | Legacy write `companion_enabled = "true"` or `companion_mode = "visual"\|"full"` | If `companion_level` is `"messenger"` or `"avatar"`, preserve it; otherwise infer `"avatar"` when `companion_pack != ""`, else `"messenger"` |
    | Reset (remove override) of `companion_level`, `companion_enabled`, or `companion_mode` | Removes all three overrides (`companion_level`, `companion_enabled`, `companion_mode`) so every key falls back to its built-in default (`"off"` / `"false"`) |
    | Read reconcile (`reconcileCompanionOverrides`): old binary wrote `companion_mode`/`companion_enabled` to disabled while `companion_level != "off"` | Reconcile `companion_level` to `"off"` |
    | Read reconcile: old binary wrote `companion_enabled = "true"` or `companion_mode = "visual"\|"full"` while `companion_level == "off"` | Reconcile `companion_level` to `"avatar"` when `companion_pack != ""`, else `"messenger"` |
    | Read reconcile: old binary kept `companion_enabled = "true"` while `companion_level` is `"messenger"` or `"avatar"` | Preserve `companion_level` verbatim |
    | Read reconcile: `companion_level` absent and `companion_enabled` or `companion_mode` is stored | Infer from `companion_enabled` + `companion_pack` as above (never inject an explicit `companion_level` override on fresh installs where none of the three keys are stored) |
  - **Compatibility Tier Verdict: `T0 transparent`** (patch-release eligible):
    - *Old binary reads `config.json` (`v0.51.0–v0.54.0`):* `wsconfig.loadConfigFile` (`agents-plugin-tool/internal/wsconfig/config.go:112-125`) unmarshals `overrides` as `map[string]string`; `dashboardCompanionConfig` (`agents-plugin-tool/internal/mcp/dashboard_settings_config.go:253-291`) and `wsconfigservice.Catalog.Entries` (`agents-plugin-tool/internal/wsconfigservice/snapshot.go:57-94`) ignore unknown key `dashboard.companion_level` and read the mirrored `companion_enabled` (`true`/`false`) + `companion_mode` (`off`/`visual`) with zero validation warnings or fallback errors.
    - *Old binary writes `config.json` (`v0.51.0–v0.54.0`):* `updateConfigFile` → `preserveConfigMembers` (`wsconfig/config.go:860-882`, `wsconfig/preserve.go:14-46`) and `setOverrideInFile` (`wsconfig/resolver.go:337-362`) preserve unknown string keys in `overrides` (verified by `dashboard_companion_compat_test.go:325-328`). Reopening on the new binary retains `"messenger"`/`"avatar"` unchanged, or honors an explicit old-binary off/on toggle via `reconcileCompanionOverrides`.
    - *HTTP/SSE (`CompanionConfig`):* `GET /api/config` (`config_routes.go:58,373`) and SSE `"companion"` (`sse.go:623-628`) carry additive `level` alongside `enabled`; `DisallowUnknownFields` is restricted to incoming POST `configRequest` (`config_routes.go:377-382`), so old/new JSON & JS readers remain T0 transparent.
  - *Rejected:* Reusing `dashboard.companion_mode` by adding `"messenger"` to its enum (causes T1 validation warnings and `"off"` fallback on v0.51–v0.54 per `companion_legacy.go:58-66` and `config_manifest.go:568-575`, plus risk of old writes overwriting `"messenger"` to `"visual"`); adding a separate `dashboard.companion_avatar` boolean (forces two-key CLI/`config.tune` coordination instead of one canonical 3-state knob).

- **Subsystem gating matrix (`(05)=ok`):**
  | Subsystem | `off` | `messenger` | `avatar` |
  |---|:---:|:---:|:---:|
  | Tier-2 Brain (`companion-work`), `GET /api/companion/brain`, `SetCompanionBrainReplyID` `handoff` SSE | OFF | **ON** | **ON** |
  | Soul / 6 built-in presets / Episodes / `ws/daemon.*` / `conv.*` / `CompanionLiveSnapshot` | OFF | **ON** | **ON** |
  | `#companion-messenger` popup + `/api/companion/messenger/presence` + bottom-left circular icon | OFF | **ON** (lightweight host) | **ON** (VRM click / fallback FAB) |
  | Tier-1 Body Puppeteer (`directorActive`, `CompanionDirectorEnabled`), `companion_director`, `companion_body_tier`, `directorObserveSnapshot`, `lead_nudge`, `away` | OFF | **OFF (0 tokens)** | **ON** only when `pack != ""` and `director == "agent"` |
  | `observeBrainRing` / `directorObserveBrainSnapshot` / `directorBrainIdle` (Puppeteer triggers & mood) | OFF | **OFF** | **ON** (`pack != ""`) |
  | VRM Stage, `companion-vrm-runtime.mjs` (980 KiB), WebGL/rAF, Stage quips/alerts/bleed | OFF | **OFF (0 load)** | **ON** (`pack != ""`) |
  | `dashboard-companion-relay.js`, `dashboard-companion-focus.js` (`agent()`), `dashboard-companion-reflex.js` | OFF | **OFF** (`companion-gate { active: false }`, focus `agent()` false) | **ON** |

  - **Avatar-without-pack safety fallback:** When `level == "avatar"` and `pack == ""`, `directorActive()` returns `false` (zero Puppeteer LLM tokens), VRM runtime is not imported, and the shell renders the circular Messenger icon + Settings gear shortcut to pick a pack.
  - **Mode-neutral Brain prompt (`companion_brain_prompt.go:46`):** Reword line 46 to a single tier-neutral sentence (e.g., *"When the optional 3D avatar stage is active, a separate lightweight Puppeteer drives its expressions, gestures, phone posture, and stage bubble reactions automatically — do not try to control avatar choreography directly."*) so the wording stays accurate in both `messenger` and `avatar` tiers while keeping `companionBrainHeadBody(sheet, lang)` independent of `level` (preserving **zero** `brainPromptObsolete` handoff and KV cache continuity on `messenger <-> avatar` switches; the one-time head-hash change on upgrading pre-existing Brain sessions to this wording is explicitly accepted).

- **Bottom-left circular Messenger icon & responsive fallback (`(02)=a`, `(07)=a`):**
  - **Variant A (minimalist circular icon alone — confirmed via `(07)=a`):**
    - **Precedence rule:** Rail-collapsed state takes precedence over desktop viewport width (`>= 1100px`): the docked slot is used only when the rail is expanded at `>= 1600px` (or on Home `:root[data-home-rail]`), and whenever the rail is collapsed at any desktop width `>= 1100px` it falls back to the floating bottom-left FAB.
    - **Wide desktop (`>= 1600px`, expanded rail) & Home (`:root[data-home-rail]`):** Render inside `#rail-companion-slot` at the bottom of `.rail` (directly above `#shell-bottom`) at a compact footer height (`~58px`) holding only the `44x44` circular Material Blue Messenger icon aligned left, with hover tooltip (`메신저 열기` / `메신저 닫기`) and a subtle hover-revealed `22px` Settings gear shortcut beside it. Clicking toggles `#companion-messenger` (`360x540`) anchored cleanly above/beside the icon.
    - **Collapsed rail (any desktop width `>= 1100px`, including `>= 1600px`) or Mid desktop (`1100px–1599px`, where `.rail` collapses to a slide-out drawer):** Float the `44x44` circular Messenger FAB at **bottom-left** (`left: max(12px, env(safe-area-inset-left)); bottom: calc(40px + env(safe-area-inset-bottom))`, cleanly above the `26px` `#shell-bottom` bar), anchoring `#companion-messenger` above/beside it.
    - **Mobile / narrow (`< 1100px`):** Move the `44x44` circular FAB to **top-right** below the topbar (`top: calc(var(--toph, 36px) + ...)`), avoiding both the top-left rail drawer hamburger and the full-width bottom composer, with `#companion-messenger` stretching cleanly between the FAB and `#shell-bottom`.
  - **Lightweight Messenger-only frontend host:** Because `WsCompanionMessenger` already appends `#companion-messenger` directly to `document.body` without depending on `.ws-companion` or `stage.js`, `level === "messenger"` mounts a thin Messenger-only entry controller (circular icon + gear + `WsCompanionMessenger` + `companion-brain-state` `handoff` listener + presence) and skips VRM Stage, PackLoader, Relay, Focus, and Reflex (`companion-gate { active: false }`).
  - *Rejected:* Variant B (icon + persona name/subtitle pill in the wide rail footer — more visual noise in the rail); always-floating FAB overlapping the rail; embedding a tiny icon inside the `26px` `#shell-bottom > #slot-bot-left` bar (loses circular FAB affordance).

- **Settings UI & Home 3-step Setup Card (`(03)=a`, `(05)=ok`, `(08)=ok`):**
  - **Settings (`companion` / `companion_avatars` / `companion_soul`):**
    - Top of `companion` sub-page renders a 3-way segmented radio (`비활성` | `메신저` | `아바타`) bound to `dashboard.companion_level` (with `off` labeled as default).
    - In `off`: show off banner; dim Brain, Puppeteer/Body, Avatars, and Soul controls.
    - In `messenger`: keep Brain tier (`companion_work_tier`) and `companion_soul` (6 built-in presets, `persona.md`, Approvals, Episodes, Sync) fully active; keep the Puppeteer/Body card header crisp with an `아바타 단계 전용` badge and a 1-click `아바타 단계로 전환` button while dimming its inner controls (`companion_director`, `companion_body_tier`, cooldown/hourly cap, stage reset); on `companion_avatars`, show a tonal callout banner with a 1-click switch to `avatar` above the dimmed VRM pack grid/dropzone.
    - In `avatar`: all controls active (dim cooldown/hourly-cap rows when `companion_director == "rules"`).
    - Update `probeCompanionAttention()` (`dashboard-settings.js`) to trigger whenever `companion_level != "off"`.
  - **Home 3-step Setup Card (`dashboard-onboarding.js`, `dashboard-onboarding-vrm.js`, `dashboard-onboarding-tour.js`):**
    - Reframe Step 2 copy from VRM-first to Companion (AI Messenger + optional 3D Avatar) with the 3-way segmented radio (`비활성` | `메신저` | `아바타`).
    - Completion logic: `off` → incomplete; **`messenger` → immediately complete** (shows confirmation + quick links to open Messenger / pick a persona preset, keeping official/BYO VRM pack picker collapsed/muted as opt-in); `avatar` → expands official cast & BYO `.vrm` upload and completes once a VRM pack is selected/installed (`level === "avatar" && !!companionPack`).
    - Step 3 Live Tour spotlights `#rail-companion-slot` (or the floating circular Messenger FAB when docked slot is hidden) in both `messenger` and `avatar` tiers.

- **Approved visual mockup reference (`(07)=a`, `(08)=ok`):**
  - Tracked HTML/CSS/JS mockup at `ai-docs/assets/mockups/261130/companion-activation-tiers/index.html` (commit `486b609`), using **Variant A** for the wide `messenger` rail footer.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- **Required manuals (from `AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin/`, `agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`)
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/` — zero extra disk I/O on interactive paths; config reads stay memory-backed)
  - `ai-docs/manuals/config-settings-ui.md` (manifest + `generate-package-assets.py` + `dashboard-settings-catalog.json` + all 11 `internal/wsi18n/tables/*.json` locales)
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, canonical CSS tokens, dark/light themes, zero `1px solid` outer borders)
- **Implementation worker routing:** UI surfaces matching the approved mockup + compat-sensitive config/runtime wiring should be implemented by a Claude worker (per repo note `claude-workers-not-pi-20261117` / `pi-worker-commit-attribution-20261113`), with side-by-side visual comparison against the mockup.
- **Explicitly out of scope (deferred / untouched):**
  - Splitting or lazily loading the unconditionally inlined `CompanionScript` / `CompanionCSS` shell bundles (`dashboard.tmpl:88,129`); VRM runtime (`companion-vrm-runtime.mjs`) is already lazy-loaded.
  - Introducing a separate Brain unread badge counter (Brain mode leaves `unreadClient = 0`; legacy phone unread path remains untouched).
  - Puppeteer Control Sheet / 2-axis FSM rework (tracked separately in `261129-research-companion-puppeteer-control-sheet`, which cleanly scopes to `avatar` tier).

## Prior Decisions

- 261128-feat-ws-companion-puppeteer-and-full-lead-messenger (2026-11-28, commit c1368614): "Owner-settled (1795)=a 3-tier Companion architecture pivot ... Tier-1 (companion-body) is a pure-cosmetic Puppeteer; Tier-2 (companion-work Brain) is an unlisted Mobile Full Lead owning direct Messenger, Persona, Soul" — bearing: supports
- 261128-feat-ws-companion-puppeteer-and-full-lead-messenger (2026-11-28, commit 582ca66a): "Pure T0/T1 release compatibility (no T3, no minor bump): retain dashboard.companion_body_tier and dashboard.companion_work_tier keys, keep legacy phone_*/delegate_work ... aliases" — bearing: constrains
- 261122-epic-werkschaft-lead-companion (2026-11-30, commit 30d7fe36): "Captured settled three-tier Companion activation design ((01)-(04)=a, (05)=ok, (06)=a, (07)=a, (08)=ok) with T0 compatibility proof and approved mockup reference (486b609)." — bearing: supports
- 261127-feat-ws-companion-layered-agents-and-naming (2026-11-28, commit b5354915): "(1727)=a (Companion/컴패니언 naming cleanup keeping dashboard.companion_* keys, T0)" — bearing: constrains
- 0e05f70e (2026-11-29, commit): "I3: below 1100px the narrow entry rides top-right under the topbar (the one-column composer owns the bottom-right)" — bearing: supports
- 0e05f70e (2026-11-29, commit): "companionBrainHeadBody neutralizes <!-- and --> in the whole head body before it is hashed, so custom Soul/Pack text can never forge the close marker or fail the fingerprint" — bearing: constrains
- 486b6094 (2026-11-30, commit): "Visual mockup authored by mockup-writer for settled 3-tier companion activation decisions ((01)-(04)=a, (05)=ok, (06)=a) before ticket capture." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Go: wsdashboard/companion_{config,legacy,director,puppeteer,brain_prompt,brain_route}.go, mcp/dashboard_settings_config.go; JS/CSS under wsdashboard/assets; both dashboard-config-manifest.json; 11 wsi18n tables |
| scope.surface | cross-module | new config key dashboard.companion_level, CompanionConfig JSON field level, HTTP/SSE payload, shipped manifests in agents-plugin and agents-plugin-wsflow |
| scope.new_public_symbol | yes | CompanionConfig.Level and dashboard.companion_level (search for companion_level in agents-plugin* returned nothing) |
| scope.new_type_contract | yes | CompanionConfig gains Level string json:level (companion_config.go) with legacy mirror rules |
| scope.test_surface | existing | mcp/dashboard_companion_compat_test.go, wsdashboard/frontend-companion-narrow-entry.test.js, frontend-companion-messenger.test.js; new tests are also required |
| complexity.reuse_points | confirmed | WsCompanionMessenger, mirrorCompanionOverrides and reconcileCompanionOverrides (companion_legacy.go:72,104), manifestGlobalOnlyKeys (mcp/dashboard_config.go:82), ws-companion-narrow-entry (dashboard-companion-stage.js:116) read |
| complexity.side_effect_risk | high | gating Puppeteer, relay, focus, and reflex listeners plus Brain prompt hash across tier switches touches many live subsystems |
| risk.correctness | high | bidirectional legacy mirror with old-binary reconcile and v0.54 upgrade inference is stateful and easy to get wrong |
| risk.fit | moderate | overlaps the pending oversized-file split of companion modules (261127-refactor-split-oversized-multi-responsibility-files) |
| risk.test | high | browser and visual checks across themes and three breakpoints; Go tests run on a remote host |
| risk.security_or_contract | moderate | T0 config and wire compatibility with v0.51-v0.54 binaries must be preserved; no auth surface changes |

## Phases

### Phase 1: Three-Tier Companion Activation (`off | messenger | avatar`), Bottom-Left Messenger Host, Settings & Home Onboarding

Implement the end-to-end 3-tier Companion activation contract (`off` | `messenger` | `avatar`) across config/compat, backend runtime gating, lightweight frontend Messenger host + bottom-left circular entry (Variant A), Settings UI, and Home 3-step Setup Step 2, matching `ai-docs/assets/mockups/261130/companion-activation-tiers/index.html` (`486b609`).

#### Deliverables

Recommended implementation sequence within Phase 1: (1) config manifests, mirror/reconcile, catalog & i18n → (2) backend runtime gating & Brain prompt → (3) frontend Messenger-only host, focus gating & bottom-left circular entry → (4) Settings UI & Home Setup Step 2.

1. **Config Manifests, Catalog, i18n, and T0 Legacy Mirroring (Go + Package Assets):**
   - Declare `dashboard.companion_level` (`enum: ["off", "messenger", "avatar"]`, default `"off"`, `default_scope: "global"`) in both `agents-plugin/dashboard-config-manifest.json` and `agents-plugin-wsflow/dashboard-config-manifest.json`; regenerate package assets via `generate-package-assets.py`.
   - Register `dashboard.companion_level` as global-only (`manifestGlobalOnlyKeys`), include in `IsCompanionConfigKey`, and add additive `Level string` (`json:"level"`) to `CompanionConfig` (`companion_config.go`, `dashboard_settings_config.go`).
   - Extend `companion_legacy.go` (`wsconfig.RegisterOverrideMirror`, `mirrorCompanionOverrides`, & `reconcileCompanionOverrides`) with the bidirectional mirror, reset-clears-all-three, v0.54 upgrade auto-mapping (`companion_enabled` + `companion_pack`, without injecting an explicit override on fresh installs), and old-binary off/on reconciliation (including old-binary enable while `companion_level == "off"`) specified in `## Decisions`.
   - Update `dashboard-settings-catalog.json` (add `dashboard.companion_level` under `"section": "companion"`, mark `dashboard.companion_enabled` `"surface": "deprecated"` alongside `dashboard.companion_mode`) and add localized strings across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` files.
   - Update `ai-docs/tickets/todo/261119-feat-ws-config-git-sync.md` SYNC table to include `dashboard.companion_level` as `global-only` `SYNC`.

2. **Backend Runtime Decoupling (Go):**
   - Gate `directorActive()` (`companion_director.go`) on `d.director.pool != nil && cfg.Level == "avatar" && cfg.Pack != "" && cfg.Director == "agent"`, and update `CompanionDirectorEnabled()` (`companion_phone_daemon.go:269-272`) to the same `cfg.Level == "avatar" && cfg.Pack != "" && cfg.Director == "agent"` condition (or remove it if unused).
   - Gate `directorObserveBrainSnapshot`, `observeBrainRing`, and `directorBrainIdle` (`companion_puppeteer.go:281,340,442`) on `cfg.Level == "avatar" && cfg.Pack != ""`, while keeping `SetCompanionBrainReplyID` (`companion_brain_route.go`) emitting `companion-brain-state` `{ kind: "handoff", replyId }` independently whenever Brain runs (`messenger` or `avatar`).
   - Reword the single Puppeteer/VRM sentence in `companionBrainHeadBody` (`companion_brain_prompt.go:46`) to the tier-neutral wording specified in `## Decisions`, keeping the head prompt independent of `level` (zero handoff on `messenger <-> avatar` switch; one-time upgrade head-hash handoff accepted).
   - Verify `GET /api/companion/brain`, `CompanionLiveSnapshot()`, Soul/Persona 4-tier resolution, `/api/companion/messenger/presence`, and `/api/companion/agents` work identically in `messenger` and `avatar` tiers with zero extra disk I/O.

3. **Frontend Lightweight Messenger Host & Bottom-Left Circular Icon (JS/CSS):**
   - Branch `shCompanionConfigure` (`dashboard-shell-host.js`) on `config.level` (falling back safely to `config.enabled` if `level` is absent) and gate `WsCompanion.focus`'s `agent()` helper (`dashboard-companion-focus.js:37`, which receives `ws-companion-config` directly from `dashboard-lifecycle.js:77-79`) on `level === "avatar"` (falling back to `enabled === true` when `level` is absent):
     - `off`: dispose everything, post `companion-gate { active: false }`.
     - `messenger`: mount a lightweight Messenger-only entry controller (reusing `WsCompanionMessenger` + `messengerPresence` + `companion-brain-state` `handoff` reload) without initializing VRM Stage, PackLoader, WebGL/rAF, `dashboard-companion-relay.js`, `dashboard-companion-focus.js` network posts (`agent() === false`), or `dashboard-companion-reflex.js`; keep `companion-gate { active: false }`.
     - `avatar`: mount full Stage + VRM + Messenger; when `pack == ""`, render the same bottom-left circular Messenger icon + gear shortcut cleanly without loading `companion-vrm-runtime.mjs`.
   - Implement Variant A bottom-left circular Messenger entry (`44x44` Material Blue FAB + hover tooltip + hover `22px` gear shortcut) across all three responsive states matching the approved mockup (collapsed rail takes precedence over viewport width at `>= 1100px`):
     - Wide (`>= 1600px`, expanded rail) & Home (`:root[data-home-rail]`): compact `~58px` `#rail-companion-slot` footer above `#shell-bottom`.
     - Collapsed rail (any desktop width `>= 1100px`) or Mid (`1100–1599px`): floating bottom-left (`left: max(12px, env(safe-area-inset-left)); bottom: calc(40px + env(safe-area-inset-bottom))`).
     - Mobile (`< 1100px`): top-right below topbar, popup stretching cleanly between FAB and `#shell-bottom`.
   - Anchor `#companion-messenger` popup cleanly beside/above the active bottom-left trigger (and top-right trigger on `< 1100px`).

4. **Settings UI & Home 3-Step Setup Step 2 (JS/CSS):**
   - Replace the binary enable toggle in `dashboard-settings-companion.js` with the 3-way segmented radio (`비활성` | `메신저` | `아바타`) bound to `dashboard.companion_level`, scoping/dimming Puppeteer/Body controls and `companion_avatars` with the `아바타 단계 전용` badge + 1-click `아바타 단계로 전환` action in `messenger` mode, and keeping `companion_work_tier` + `companion_soul` active.
   - Update `probeCompanionAttention()` (`dashboard-settings.js`) to check `level != "off"`.
   - Rework Home Setup Step 2 (`dashboard-onboarding.js`, `dashboard-onboarding-vrm.js`) to the 3-way selector where `messenger` marks Step 2 complete immediately and `avatar` unlocks opt-in official/BYO VRM pack selection (`complete` once a pack is chosen). Update Step 3 Live Tour (`dashboard-onboarding-tour.js`) to spotlight the active Messenger icon/slot in both `messenger` and `avatar` tiers.

#### Verification

- **Package asset & i18n checks:**
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` exits 0.
  - All 11 `internal/wsi18n/tables/*.json` locales pass keyset parity and duplicate checks.
- **Go unit & compatibility tests (run on remote build host `w5090` per repo note `no-local-go-test-v3-20261116`):**
  - `go test ./internal/wsconfig ./internal/mcp ./internal/wsdashboard ./internal/wsi18n ./internal/wspackage` — including new/updated tests in `dashboard_companion_compat_test.go` and `companion_*_test.go` covering:
    - `dashboard.companion_level` <-> `companion_enabled` / `companion_mode` mirror & reconcile across v0.51–v0.54 read/write scenarios (T0 preservation, old-binary off toggle, old-binary on toggle while stored `companion_level == "off"`, reset of any of the three keys clearing all three, fresh-install no-override injection, and v0.54 upgrade with/without pack).
    - `directorActive()` (and `CompanionDirectorEnabled()` if retained) returning `false` in `off`, `messenger`, and `avatar + pack == ""`, and `true` only in `avatar + pack != "" + director == "agent"`.
    - `SetCompanionBrainReplyID` emitting `handoff` SSE in `messenger` mode while `observeBrainRing`, `directorObserveBrainSnapshot`, and `directorBrainIdle` do not run Puppeteer.
    - `CompanionBrainLaunchPrompt` remaining independent of `level` (producing an identical hash across `messenger` and `avatar` so tier switches trigger zero handoffs, while accepting the one-time upgrade hash change from the reworded line).
- **Frontend & browser behavioral tests:**
  - Verify `off` mounts nothing; `messenger` mounts the lightweight Messenger host with `0` VRM runtime imports, `0` WebGL canvases, `0` `companion-relay`/`focus`/`reflex` activity (including `WsCompanion.focus` posting zero `/api/companion/focus` requests even when `director == "agent"`), `companion-gate { active: false }`, and working `#companion-messenger` open/close + `handoff` iframe swap; `avatar` + empty pack falls back cleanly; Settings 3-tier dimming/1-click switch and Home Step 2 immediate completion on `messenger` pass automated browser/DOM checks.
- **Side-by-side visual comparison (mandatory against approved mockup):**
  - Capture live screenshots across Dark & Light themes for: (1) Shell Wide `>=1600px` `messenger` Variant A (closed + popup open), (2) Shell Mid/collapsed `messenger` bottom-left FAB, (3) Shell Mobile `<1100px` top-right FAB + popup, (4) Settings `companion` (`off` / `messenger` / `avatar`) + `companion_avatars` (`messenger` callout), (5) Home Setup Step 2 (`off` / `messenger` completed / `avatar` opt-in expanded). Compare side by side against `ai-docs/assets/mockups/261130/companion-activation-tiers/index.html` (`486b609`) and record the comparison evidence in `### Result`.
