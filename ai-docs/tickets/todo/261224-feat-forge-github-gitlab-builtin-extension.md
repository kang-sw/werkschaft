---
title: "GitHub · GitLab 내장 고정 패널 확장 기능 (origin 업스트림 PR · 이슈 트래커 · 알림 · 0.57 공용 인증 연동)"
blocked-by: [261224-feat-ws-curl-domain-auth-store-and-secret-modal]
related:
  261224-feat-at-rest-secret-envelope-encryption: Track 2 0.57 AES-256-GCM envelope crypto foundation
  261224-feat-session-curl-access-toggle-and-ws-curl: sibling consumer of the managed HTTP auth registry
  261226-chore-ws-curl-github-oauth-client-id-followup: post-Phase-2 GitHub OAuth App client_id follow-up (timing amended by (7711)=a)
---

# Built-in GitHub & GitLab Pinned Panel Extension (`#bgal` Repo-Scoped `SYS` Slot, `0.57`)

## Background

Users working on repositories hosted on GitHub (`github.com` / GitHub Enterprise) or GitLab (`gitlab.com` / self-hosted GitLab) want a first-class pinned panel in Werkschaft to browse upstream PRs/MRs and issues, inspect diffs and review comments, reference items directly in the agent composer (`@pr:#N`, `@issue:#N`), and receive timely arrival notifications without spawning extra background processes or duplicating credentials.

Architecture and codebase grounding completed on 2026-12-24 confirmed:

- `#bgal` already separates daemon-global docked panels (`.gal-group-global`: `ext-chat`, `ext-mail`, `tracker`) from repo-scoped system pages (`.gal-group-sys`: `SYS = ["workpanel", "ticketmap", "git"]` in `gallery.js:117`). Placing Forge below `git` with a `.gal-sep` margin/divider keeps repo-scoped `origin` state out of `global_panels.go`.
- External `wsext` (`ws-ext/v1`) extensions are daemon-global only (no `worktree`/`origin` context), restrict `ui_panels[].slot` to `"settings"`, and require an extra resident process. A built-in Go + TS module adds **zero** resident processes (`performance.md` Rule 6, Windows V3 scan budget) and directly reuses `gwRender` unified diff rendering (`dashboard-git.js:880-1035`), `WsComposer` `@` mention hooks (`dashboard-composer-references.js:28-75`), and the existing `goldmark v1.8.7` + `golang.org/x/net/html` server-side sanitizer (`whiteboard_preview.go:94-126,1112-1251`).
- Existing alert/push plumbing is reusable with targeted additive extensions: `Daemon.DispatchUserAlert` / `UserAlertRouter` / `LocalDashboardSink` (`user_alert.go:73-147,315,331`, `wsalerthistory.Store`), Electron renderer-pulled `window.werkschaftNotify` (`preload.cjs:245`, `native-bridges.cjs:207-222`, `notify.cjs:65`), and `wsremote.WebPushSender` / `Bridge.enqueueWebPush` (`webpush.go:32-61`, `bridge_push.go:49`, `site/remote/sw.js:37-105`).

## Decisions

- **(7301)=a:** Built-in repo-scoped `SYS` page inside `#bgal` below `git` separated by a `.gal-sep` margin/divider — in-process Go HTTP client + TS controller reusing `gwRender` diff rendering and `WsComposer` `@` mention hooks, with zero additional resident processes (`performance.md` Rule 6). Hidden or showing a minimal onboarding/unsupported state when the active repository's `origin` is not a supported GitHub/GitLab remote.
  - *Rejected:* `(7301)` b extending `wsext` (`ws-ext/v1`) to support repo/origin context and non-settings `ui_panels` slots as a separate resident process.
- **(7302)=a:** Shared `0.57` encrypted auth store (`261224-feat-ws-curl-domain-auth-store-and-secret-modal`) extended upfront with 4 alignment seams, shipping **GitHub Device Flow / GitLab PKCE (`Sign in with...`) + PAT fallback (including self-hosted GHE and GitLab)** simultaneously in Forge v1 (pulling interactive OAuth forward from v2 in `(7263)=a` to avoid a second credential store or schema migration):
  1. Encrypted token union supporting `oauth2_device` / `oauth2_pkce` (`access_token`, `refresh_token`, `expires_at`, `scopes`, `token_endpoint`) inside Track 2's AES-256-GCM envelope schema from day one.
  2. `git_host` ↔ `api_host` mapping (`github.com` → `api.github.com`, GHE `<host>` → `<host>/api/v3`, GitLab `<host>` → `<host>/api/v4`) and profile binding.
  3. Internal daemon Go consumer API (`Resolve` / `RoundTripper`, strictly decoupled from per-session `ws/curl` toggles and never exposing raw tokens to LLM context) plus a shared user-initiated sign-in / PAT entry point usable directly from the Forge panel and settings.
  4. Consistent token scrubbing in `wsredact` (`PRIVATE-TOKEN`, `ghp_`, `gho_`, `github_pat_`) and strict compliance with `fs_denied.go:144-154` (`~/.config/gh` block — never silently scrape CLI credentials from disk; only allow explicit user-initiated import if offered).
  - *Rejected:* `(7302)` b PAT-only Forge v1 deferring `Sign in with...` to v2; `(7302)` c `Sign in with...` only without PAT/self-hosted support.
- **(7303)=a:** Read + agent-integration focused v1 — auto-detect `origin` (GitHub.com, GHE, GitLab.com, self-hosted GitLab), PR/MR list + detail + diff + review comments, Issue list + detail + comments, search/filter, 1-click `@pr:#N` / `@issue:#N` composer mention insertion, and open-in-browser links. Write actions (posting PR comments/reviews, merging, creating/editing/closing issues or labels) are explicitly deferred to v2.
  - *Rejected:* `(7303)` b bidirectional read + write actions in v1.
- **(7305)=a:** Tiered PR/Issue arrival notification model — **v1 ships Tier-1 Human Alarm + 1-click `@pr:#N`**: opt-in per-repo background polling using conditional `ETag` / `If-None-Match` (`304 Not Modified`, zero rate-limit burn on unchanged state) feeding `UserAlertRouter` / `LocalDashboardSink` (with a new Forge alert `Kind`, tag prefix, and click target opening the Forge panel/item), Electron native/tray notifications (`window.werkschaftNotify`), and PWA Web Push (`wsremote.WebPushSender` / `enqueueWebPush` with a new `WebPushKind*` constant and `site/remote/sw.js` handler). **v2 defers Tier-2 Isolated `read-only` Debounced Triage** (per-session subscription, debounced batches to prevent external PR-flood quota saturation, strict `<untrusted-pr-data>` prompt-injection boundary, isolated `read-only` triage worker). Direct automatic wakeup of live working leads on untrusted external PRs is rejected for v1.
  - *Rejected:* `(7305)` b shipping Tier-1 + Tier-2 isolated triage together in v1; `(7305)` c manual `@pr:#N` only without arrival alarms in v1.
- **Compatibility tier (T0 on `0.57.0`):** Additive built-in dashboard panel, additive Forge alert/WebPush kinds (old clients/SW ignore unknown kinds or stay on `0.57.0`), and shared consumer of `261224-feat-ws-curl-domain-auth-store-and-secret-modal` (Track 2 owns the `0.57.0` T3 crypto boundary).
- **(7317)=ok:** Placement confirmed — standalone `0.57` `todo/` ticket `261224-feat-forge-github-gitlab-builtin-extension` (`blocked-by: [261224-feat-ws-curl-domain-auth-store-and-secret-modal]`, T0 on `0.57.0`), committed alongside the `(7302)=a` 4-seam update in `261224-feat-ws-curl-domain-auth-store-and-secret-modal` (held in `todo/` until `0.57.0-dev` opens).
- **Upstream `(8132)=a` (`(7600)=a`) GitHub OAuth App narrowing (from `261224-feat-ws-curl-domain-auth-store-and-secret-modal`):** Confirmed by Owner. `github.com` Device Flow uses a Werkschaft-registered GitHub OAuth App with a public `client_id` and non-expiring token (`refresh_token` / `expires_at` optional in the encrypted token union, narrowing `(7302)=a`'s GitHub refresh-rotation wording without altering `(7302)=a` verbatim); self-hosted GHE uses user-supplied `client_id` or PAT. Owner registers the GitHub OAuth App (Device Flow enabled) and supplies its public `client_id` as a post-Phase-2 follow-up (timing amended by `(7711)=a`, tracked in `261226-chore-ws-curl-github-oauth-client-id-followup`; whether Forge blocks on that chore or accepts PAT-only `github.com` sign-in until then remains open to settle at Forge promotion).

## Constraints

- **Held in `todo/` until `v0.56.2` ships, `develop` advances to `0.57.0-dev` (`(7288)=a`), and `261224-feat-ws-curl-domain-auth-store-and-secret-modal` is ready/landed.**
- **Zero extra resident processes (`performance.md` Rule 6):** Runs strictly in-process inside the Werkschaft daemon; no helper subprocesses or `gh`/`glab` CLI shelling on hot paths.
- **Rate-limit & polling discipline (`performance.md`):** Opt-in per-repo polling only; must use conditional `ETag` / `If-None-Match` (`304 Not Modified`) and bounded working-set caches (no unbounded full-repo PR/issue mirroring on disk or RAM).
- **Zero raw secret leakage & `fs_denied` boundary:** Raw OAuth tokens, refresh tokens, and PATs stay inside the `0.57` encrypted store and Go `RoundTripper`; never leak to LLM prompts, `@pr:#N`/`@issue:#N` expansions, audit logs, error strings, or browser storage. Never silently read `~/.config/gh` or `~/.config/glab-cli` (`fs_denied.go:144-154`).
- **Untrusted remote content & XSS sanitization:** Render PR/Issue and comment Markdown server-side via the existing `goldmark v1.8.7` + `golang.org/x/net/html` pipeline (`whiteboard_preview.go:94-126,1112-1251`) using a dedicated Forge GFM policy that adds `extension.Linkify` and safely allow-lists `img`, `details`, and `summary` (no raw unsafe HTML, no second Markdown parser). Wrap any agent-inserted PR/issue bodies in untrusted-content framing so untrusted external authors cannot spoof system instructions.
- **Deferred to v2 (explicitly out of scope for v1):**
  - Write actions (submitting PR comments/reviews, approving/merging PRs, creating/editing/closing issues or labels).
  - Tier-2 isolated `read-only` debounced PR triage agents and per-session automatic PR-triggered agent wakeup.
- **UI mockup & schema finalization:** Finalize `#bgal` Forge panel layout, PR/Issue detail + diff + comment view, notification click target, and Sign-in-with/PAT onboarding via `/lead-mockup` and finalize exact HTTP/SSE/alert schemas during `0.57` `ready/` promotion.
- **Implementation Conventions manuals to follow at promotion/implementation time (per `AGENTS.md`):**
  - Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
  - Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
  - Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
  - Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
  - Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
  - Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Alignment Notes to Settle Before `ready/` Promotion

*(Not settled decisions — resolve during `0.57` `ready/` promotion alongside `/lead-mockup` and `## Route Facts` population.)*

1. **OAuth App Client IDs:** GitHub.com and GHE are settled upstream by Owner `(8132)=a` (`(7600)=a`) on `261224-feat-ws-curl-domain-auth-store-and-secret-modal` (Werkschaft-registered GitHub OAuth App with Device Flow and public `client_id`, non-expiring token; user-supplied `client_id` or PAT for GHE). Remaining before Forge `ready/` promotion: confirm GitLab.com PKCE `client_id` configuration/defaults and self-hosted GitLab instance URL + custom `client_id` or PAT entry UX.
2. **Exact Forge Alert Kind & Web Push payload:** Confirm `wsalerthistory` `Kind` enum value, tag prefix (parallel to `ws-call-user:`), click routing target (`dashboard-notifications.js` / `user-alert-controller.ts`), `WebPushKind*` constant (`internal/wsremote/webpush.go`), and `site/remote/sw.js` push handling + badge refresh behavior.
3. **Composer `@pr:#N` / `@issue:#N` expansion budget:** Define bounded context serialization (title, author, state, URL, truncated body/diff/comments with untrusted-data framing) so large PR diffs do not blow out composer or lead context.
4. **Polling cadence & per-repo opt-in storage:** Finalize default opt-in poll interval, backoff on `403`/`429` `Retry-After` / `X-RateLimit-Reset`, and where per-repo opt-in notification preferences are stored.

## Phases

### Phase 1: Built-in `#bgal` Forge Panel, GitHub/GitLab Read Client, `@pr`/`@issue` Mentions, and Tier-1 Human Arrival Alarms

#### Intended Behavior

1. **Repo-Scoped `#bgal` Forge Slot & `origin` Detection (`(7301)=a`, `(7303)=a`):**
   - Add a repo-scoped Forge slot inside `.gal-group-sys` below `git` separated by `.gal-sep` margin/divider.
   - Auto-detect the active worktree's `origin` remote and resolve it to GitHub (`github.com` / GHE) or GitLab (`gitlab.com` / self-hosted GitLab) via the shared `0.57` auth store's `git_host` ↔ `api_host` mapping.
   - Hide the slot (or show a minimal unsupported-origin hint) when the repository has no supported Forge `origin`.
2. **Shared `0.57` Auth Store Consumption (`(7302)=a`):**
   - Consume the daemon Go `Resolve` / `RoundTripper` API from `261224-feat-ws-curl-domain-auth-store-and-secret-modal` (independent of per-session `ws/curl` toggles).
   - Provide direct user onboarding in the Forge panel for **Sign in with GitHub (Device Flow)**, **Sign in with GitLab (OAuth2 + PKCE)**, and **PAT fallback** (including self-hosted GHE/GitLab), storing tokens exclusively in the `0.57` encrypted store with automatic `wsredact` scrubbing.
3. **Read-Only PR/MR & Issue Browser + `@pr:#N` / `@issue:#N` Composer Mentions (`(7303)=a`):**
   - In-process Go Forge clients for GitHub REST (`api.github.com` / `<ghe>/api/v3`) and GitLab REST (`<host>/api/v4`) supporting PR/MR list, detail, unified diff (reusing `gwRender`), review comments, Issue list, detail, comments, search, and state/label filters.
   - Render PR/Issue and comment Markdown server-side via the shared `goldmark v1.8.7` + `golang.org/x/net/html` pipeline with a dedicated Forge GFM policy (`Linkify` + sanitized `img`/`details`/`summary`).
   - Provide 1-click **Insert `@pr:#N` / `@issue:#N`** into the active session composer (`WsComposer` `@` mention hook) with bounded untrusted-data framing, plus 1-click open-in-browser links.
4. **Tier-1 Opt-In Human Arrival Alarms (`(7305)=a`):**
   - Opt-in per-repo conditional `ETag` / `If-None-Match` (`304 Not Modified`) poller detecting newly opened/updated PRs/MRs and issues matching user-configured repo subscriptions.
   - Route arrival events through `Daemon.DispatchUserAlert` / `UserAlertRouter` (`LocalDashboardSink` + `wsalerthistory` new Forge `Kind`, tag prefix, and click navigation to the Forge panel/item), Electron native/tray `window.werkschaftNotify`, and `wsremote.WebPushSender` / `enqueueWebPush` (`WebPushKind*` + `site/remote/sw.js` handler).
5. **Verification Expectations:**
   - **Provider clients & host mapping:** Unit/httptest coverage for GitHub.com, GHE, GitLab.com, and self-hosted GitLab URL detection, `git_host` ↔ `api_host` resolution, pagination/filtering, conditional `ETag`/`304` zero-cost polling, and `403`/`429` rate-limit backoff.
   - **Auth & secret boundaries:** Tokens flow exclusively via the `0.57` encrypted store Go consumer API; zero raw tokens in API responses, `@pr:#N`/`@issue:#N` mentions, logs, or errors; `~/.config/gh` never read automatically.
   - **GFM sanitization & XSS:** Server-side `goldmark` + `x/net/html` tests confirming tables, task lists, strikethrough, `Linkify`, safe `img`/`details`/`summary` render cleanly while `<script>`, event handlers, `javascript:` URLs, and raw unsafe HTML are stripped.
   - **Tier-1 notifications:** End-to-end tests for `UserAlertRouter` / `wsalerthistory` Forge `Kind`, click navigation tag handling, `window.werkschaftNotify` payload shape, and `wsremote` Web Push payload + `site/remote/sw.js` handling.
   - **Frontend & compatibility:** `#bgal` `.gal-group-sys` placement below `git` with `.gal-sep`, `gwRender` diff integration, `@pr:#N`/`@issue:#N` composer insertion, 11-locale `wsi18n` parity, zero extra resident processes (`TestThreeProcessLiveGuard`), T0 Scenario Sheet row in `ai-docs/manuals/release-compatibility.md`, and unified Go test wait criteria (`ai-docs/manuals/testing.md`).
