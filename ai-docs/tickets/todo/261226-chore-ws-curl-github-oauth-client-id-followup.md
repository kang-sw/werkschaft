---
title: "ws/curl GitHub OAuth App public client_id 등록 및 반영"
blocked-by:
  - 261224-feat-ws-curl-domain-auth-store-and-secret-modal
related:
  261224-feat-ws-curl-domain-auth-store-and-secret-modal: upstream Phase 2 injectable github.com client_id seam and disabled-when-empty gate
  261224-feat-forge-github-gitlab-builtin-extension: downstream consumer of github.com OAuth Device Flow sign-in
---

# Populate Werkschaft GitHub OAuth App public client_id for ws/curl Device Flow

## Background

261224-feat-ws-curl-domain-auth-store-and-secret-modal Phase 2 ships the four Secret Manager UI surfaces, async registration tool, dashboard routes, PAT/general/GHE/GitLab flows, and the injectable github.com GitHub OAuth App client_id seam left empty ("") per Owner decision (7711)=a so Owner can dogfood immediately.

While the built-in client_id is empty, only the github.com browser-login / device-code start action is disabled. The PAT tab defaults and works; GHE user-supplied client_id and GitLab PKCE work.

This chore tracks the one-line follow-up to populate the Owner-registered Werkschaft GitHub OAuth App public client_id once registered, enabling one-click github.com Device Flow sign-in.

## Decisions

- **(8132)=a [policy, Owner-confirmed 2026-12-26 as board 7600=a, timing amended by (7711)=a]:** github.com interactive sign-in (oauth2_device) uses a Werkschaft-registered GitHub OAuth App with Device Flow enabled; its public client_id ships in the binary (no client secret); scopes repo / read:org; non-expiring token (no GitHub refresh_token rotation).
- **(7711)=a [policy, Owner-confirmed 2026-12-26 as board 7711=a]:** Phase 2 lands with the built-in github.com client_id empty (""); populating the Owner-registered client_id is tracked as this separate one-line follow-up chore.
- **(8149) [technical, auto-confirmed via 261224-feat-ws-curl-domain-auth-store-and-secret-modal Sage design review]:** The built-in client_id is an injectable seam (package var / -ldflags -X, not Go const); existing tests inject "" or a test ID to pin the disabled/fail-closed gate and never assert that the shipped value equals "", so populating it remains a single-line change.
- **Placement [announced, auto-confirmed under pref.ticket-settlement-autonomy]:** Tracked as standalone chore 261226-chore-ws-curl-github-oauth-client-id-followup in todo/, blocked-by 261224-feat-ws-curl-domain-auth-store-and-secret-modal, waiting on Owner OAuth App registration.

## Constraints

- **External precondition:** Owner registers the Werkschaft GitHub OAuth App (Device Flow enabled, public client_id only, no client secret) and provides the public client_id before this chore moves to ready/ or runs.
- **Compatibility tier:** T0 (transparent) — populating an existing empty build/runtime variable enables an already-shipped UI/route path with no MCP schema, store, event, or manifest change.
- **Security hygiene:** Public OAuth App client_id only; never introduce or commit any client secret, PAT, or machine-local host/IP.
- **Manuals:** ai-docs/manuals/release-compatibility.md, ai-docs/manuals/testing.md.

## Phases

### Phase 1: Populate built-in GitHub OAuth App client_id and verify github.com Device Flow

- Populate the injectable built-in github.com GitHub OAuth App client_id seam introduced by 261224-feat-ws-curl-domain-auth-store-and-secret-modal Phase 2 with the Owner-supplied public client_id.
- Confirm the github.com "Sign in with GitHub" device-code start control is enabled by default in the Secret Manager modal / Settings HTTP auth surface without altering GHE or PAT flows.
- Verification:
  - Existing injected-empty-client_id tests (disabled button, localized PAT hint across all 11 locales, fail-closed github_oauth_app_unconfigured route error) continue to pass unchanged.
  - Unit/integration test verifies the shipped default value is non-empty and passes the configured client_id to the Device Flow endpoint (httptest).
  - Manual / dogfood check with Owner confirms live github.com Device Flow sign-in issues and seals a working token in auth/http-auth.json.
