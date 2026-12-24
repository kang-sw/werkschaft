---
title: Werkschaft 자격 증명 및 원격 브리지 시크릿 저장소 암호화 (0.57.0 T3)
related:
  261224-bug-windows-dacl-hardening-dashboard-secrets: Track 1 predecessor (T0 Windows DACL hardening for dashboard endpoint/LAN/localhost tokens)
  261122-feat-ws-provider-auth-layer: supersedes Decision 5 ((5008)) rejecting OS-protected secret storage
---

# Encrypt Werkschaft Credential and Remote-Bridge Secrets at Rest (0.57.0 T3)

## Background

Werkschaft currently persists sensitive credentials and private keys in plaintext under the user's cache directory:

- `dashboard/auth/credentials.json` (`internal/wscred/store.go`, `schema_version: 1`): provider API keys (OpenRouter, voice, local endpoints), OpenAI OAuth tokens (`id_token`, `access_token`, `refresh_token`), and extension secrets (`extensions.source_tokens` PATs, plugin `config_secrets`, `runtime_session`, `webhook_secret`).
- `remote-bridge.sqlite` (`internal/wsremote/bridge_store.go`, `PRAGMA user_version = 1`): host X25519 `private_key` (`bridge_host`), `host_token` / `pending_host_token` (`bridge_serve`), device `slot_token` & `push_json` containing `Auth` and `VAPIDPrivateKey` (`bridge_devices`), account Ed25519 `approver_private` / `root_private` / `bootstrap_token` (`bridge_account_keys`), `accountStored.HostToken` (`bridge_account`), bootstrap token (`bridge_account_bootstrap_installed`), legacy relay `host_token` (`bridge_legacy_relay`), plus ephemeral pairing/grant secrets (`bridge_pairing_scope.code`, `bridge_slot_grants.grant_id`/`nonce`).

While owner-only OS file permissions (`0600` on POSIX, Windows owner-only DACL via `wscred.RestrictPrivateFile` and Track 1 `261224-bug-windows-dacl-hardening-dashboard-secrets`) protect against other local OS users on a live host, plaintext files remain exposed if backups, cloud sync folders, disk images, or stolen drives are read on another machine.

This ticket supersedes Decision 5 (`(5008)`) of `261122-feat-ws-provider-auth-layer` (`ai-docs/tickets/.done/261122-feat-ws-provider-auth-layer.md:78-94`), which deferred OS-protected storage to a later ticket behind the same store interface.

## Decisions

- **(7180)** Use **OS-best hybrid envelope encryption** with zero new external dependencies and zero CGo:
  - Encrypt secret payloads using a random 256-bit master key (DEK) with **AES-256-GCM** (Go stdlib `crypto/aes`, `crypto/cipher`, `crypto/rand`).
  - Protect/wrap the master key (KEK) per OS without GUI keyring prompts or headless daemon failures:
    - **Windows:** Native DPAPI (`CryptProtectData` / `CryptUnprotectData` via `golang.org/x/sys/windows`, already in `go.mod`).
    - **macOS:** KEK derived from hardware `IOPlatformUUID` + per-install random user salt (HKDF-SHA256, stored with `0600`).
    - **Linux / WSL:** KEK derived from `/etc/machine-id` + per-install random user salt (HKDF-SHA256, stored with `0600`).
  - *Threat model:* Protects against offline backup, cloud sync, archive, or disk theft read on another machine; explicitly does NOT claim defense against a malicious process running under the same OS user account.
  - *Rejected:* (b) Uniform machine-ID derivation across all OSes (weaker than native DPAPI on Windows); (c) Mandatory OS native keyrings (`Keychain`, `libsecret` — unacceptable macOS permission prompts and headless Linux/WSL failures).
- **(7181)** Split into two tracks and target **`0.57.0` (T3)** for combined encryption of **both** `credentials.json` and `remote-bridge.sqlite` (after Track 1 `261224-bug-windows-dacl-hardening-dashboard-secrets` lands on `0.56.x`).
  - *Rejected:* (b) Encrypting only `credentials.json` first (leaves long-lived remote-bridge X25519/Ed25519 private keys and host/device tokens in plaintext across two minor bumps); (c) Postponing encryption indefinitely.
- **(7200)** Hold this ticket in **`todo/`** until final `v0.56.2` ships and the `0.57` track opens; do NOT promote to `ready/` or land on `0.56.x`.

## Constraints

- **HELD IN `todo/` UNTIL `0.57` TRACK OPENS (`(7181)=a`, `(7200)=a`).** Must land on `track/0.57` or `0.57.0-dev` after `v0.56.2` cuts per `AGENTS.md` `### Branch Policy`.
- **Compatibility tier: T3 (`0.57.0` minor-bump boundary; strictly NEVER T4).**
  - `0.57.0` MUST automatically read and forward-migrate plaintext `v1` `credentials.json` and `v1` `remote-bridge.sqlite` cleanly without data loss (`ai-docs/manuals/release-compatibility.md:53-74`).
  - Once migrated to `v2`, `0.56.x` binaries cannot read/write encrypted secrets:
    - `remote-bridge.sqlite`: bumping `PRAGMA user_version` to `2` triggers hard open refusal (`wsremote: unsupported bridge schema 2`, `bridge_store.go:178-180`) on `0.56.x`.
    - `credentials.json`: bumping `schema_version` to `2` triggers write refusal on `0.56.x` (`store.go:517-519`), while `loadLocked` (`store.go:343-373`) does not refuse unknown versions on read; therefore the `0.57.0` minor cutover floor (`runtime.json`, `wsdashboard/proxy.go:299-301`, minor-bump LKG floor) is a mandatory enforcement dependency preventing `0.56.x` downgrade execution against migrated `0.57` data.
  - Must add source-backed Scenario Sheet rows in `ai-docs/manuals/release-compatibility.md` for both `credentials.json` (`schema_version: 2`) and `remote-bridge.sqlite` (`user_version: 2`).
- **Zero new external dependencies and zero CGo.** Use Go stdlib `crypto/*` and existing `golang.org/x/sys/windows` (`go.mod:17`).
- **Performance & AhnLab V3 (`ai-docs/manuals/performance.md`).** Keep decrypted/master key material cached in bounded process memory after startup/load — no repeated disk reads, DPAPI calls, or KDF derivations on hot request paths.
- **Testing & OS/CI parity (`ai-docs/manuals/testing.md`).** Unified wait criteria, OS-specific tests properly build-tagged, and round-trip migration tests covering `v1` plaintext -> `v2` encrypted for both stores.
- **Externally owned CLI slots out of scope:** `agy`, `codex`, `pi`, and `claude` slot authentication directories remain managed by their respective CLIs.

## Scope & Design Notes to Settle Before `ready/` Promotion

When promoting this ticket to `ready/` on the `0.57` track, settle these concrete design details (via `ticket-handler` / Owner ODQ where policy-bearing):

1. **Master-key file layout & sharing:** Whether `credentials.json` and `remote-bridge.sqlite` share a single wrapped master-key envelope file under `<CacheRoot>/dashboard/auth/` (or per-store wrapped DEKs), with owner-only permissions (`CREATE_NEW` + `SecurityDescriptor` on Windows, `0600` on POSIX).
2. **Linux / WSL missing `/etc/machine-id` fallback:** Exact deterministic fallback order (`/etc/machine-id` -> `/var/lib/dbus/machine-id` -> behavior in minimal containers where neither exists: fail-closed vs salt-only degraded mode with explicit diagnostic).
3. **Migration & recovery behavior on machine/hardware transfer or DPAPI profile reset:** Clear user-facing diagnostic and reset path when a copied/restored encrypted file cannot be unwrapped on a different machine or reset Windows user profile (never silently clobber encrypted data without explicit recovery action).
4. **SQLite encryption granularity & Windows `CREATE_NEW` TOCTOU:** Field-level AEAD envelope encryption (with authenticated associated data binding table/column/row identity to prevent cross-column ciphertext swapping) on all secret columns in `remote-bridge.sqlite` (`bridge_host`, `bridge_serve`, `bridge_devices`, `bridge_account_keys`, `bridge_account`, `bridge_account_bootstrap_installed`, `bridge_legacy_relay`, plus ephemeral `bridge_pairing_scope` and `bridge_slot_grants`), while also closing the pre-existing `OpenBridgeStore` (`wsremote/bridge_store.go:142-146`) `os.OpenFile` -> `restrictBridgeFiles` TOCTOU window using `CREATE_NEW` + `SecurityDescriptor`.
5. **Audit & `credentials.json` v2 envelope shape:** Keep non-secret envelope metadata (`schema_version: 2`, `alg`, `kdf`/`protector`, `nonce`, `ciphertext`, or per-secret encrypted fields) cleanly structured while preserving atomic write-and-replace semantics and `fs_denied.go` protections.

## Phases

### Phase 1: Shared Envelope Crypto Package + `credentials.json` (`schema_version: 2`) & `remote-bridge.sqlite` (`user_version: 2`) Migration

*(Detailed implementation steps and verification gates to be finalized upon `0.57` track opening and `ready/` promotion.)*
- Implement internal OS-best envelope encryption helper (AES-256-GCM DEK + Windows DPAPI / macOS `IOPlatformUUID` / Linux `/etc/machine-id` KEK wrapping, zero CGo, zero new deps).
- Upgrade `internal/wscred/store.go` to `schema_version = 2` with automatic forward migration from plaintext `v1` on first load/write.
- Upgrade `internal/wsremote/bridge_store.go` and sibling secret stores (`account_store.go`, `bridge_store_migration.go`, `pairing_scope_store.go`, `account_slot_store.go`) to `PRAGMA user_version = 2` with atomic forward migration from plaintext `v1` and Windows `CREATE_NEW` ACL tightening.
- Update `ai-docs/manuals/release-compatibility.md` with T3 `0.57.0` Scenario Sheet rows and add comprehensive unit + `v1 -> v2` migration + wrong-key/corrupt-envelope failure tests across OS targets.

