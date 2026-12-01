package wscred

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExtensionPluginTwoTierCredentialsAndT0RoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth", FileName)
	fixed := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	seed := `{
  "schema_version": 1,
  "providers": {
    "openrouter": {
      "kind": "api_key",
      "api_key": "sk-or-v1-existing-key-12345678",
      "updated_at": "2026-11-30T00:00:00Z"
    }
  },
  "extensions": {
    "source_tokens": {
      "https://git.example.invalid/org/market": {
        "token": "ghp_existingtoken123456",
        "updated_at": "2026-12-01T00:00:00Z"
      }
    },
    "plugins": {
      "example-chat": {
        "webhook_secret": "future-phase3-webhook-secret"
      },
      "other-plugin": {
        "config_secrets": {"token": "other-secret-value-1234"}
      }
    },
    "future_ext_member": {"keep": true}
  },
  "future_top_level": "preserve-me"
}`
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(path)
	store.now = func() time.Time { return fixed }

	// Tier 1: user-edited config_secrets (including multiline_secret).
	apiToken := "xoxb-secret-token-value-9876"
	pemSecret := "-----BEGIN SECRET-----\nline-two-body\n-----END SECRET-----"
	changed, err := store.SetExtensionPluginConfigSecret("example-chat", "api_token", NewSecret(apiToken))
	if err != nil || !changed {
		t.Fatalf("SetExtensionPluginConfigSecret(api_token) = (%v, %v), want (true, nil)", changed, err)
	}
	// Identical write is a no-op (0 extra writes).
	changed, err = store.SetExtensionPluginConfigSecret("example-chat", "api_token", NewSecret(apiToken))
	if err != nil || changed {
		t.Fatalf("repeat SetExtensionPluginConfigSecret = (%v, %v), want (false, nil)", changed, err)
	}
	changed, err = store.SetExtensionPluginConfigSecret("example-chat", "signing_key", NewSecret(pemSecret))
	if err != nil || !changed {
		t.Fatalf("SetExtensionPluginConfigSecret(signing_key) = (%v, %v), want (true, nil)", changed, err)
	}

	// Tier 2: adapter-managed runtime_session.
	sess := map[string]any{
		"cookie":     "sid=opaque-runtime-cookie",
		"expires_at": float64(1796136000),
		"nested":     map[string]any{"ok": true},
	}
	changed, err = store.SaveExtensionPluginRuntimeSession("example-chat", sess)
	if err != nil || !changed {
		t.Fatalf("SaveExtensionPluginRuntimeSession = (%v, %v), want (true, nil)", changed, err)
	}
	// Identical session write is a no-op.
	changed, err = store.SaveExtensionPluginRuntimeSession("example-chat", map[string]any{
		"nested":     map[string]any{"ok": true},
		"expires_at": float64(1796136000),
		"cookie":     "sid=opaque-runtime-cookie",
	})
	if err != nil || changed {
		t.Fatalf("repeat SaveExtensionPluginRuntimeSession = (%v, %v), want (false, nil)", changed, err)
	}

	// Reopen and verify isolation, redaction, and schema_version=1.
	reopened := NewStore(path)
	gotSecrets, err := reopened.ExtensionPluginConfigSecrets("example-chat")
	if err != nil {
		t.Fatalf("ExtensionPluginConfigSecrets: %v", err)
	}
	if gotSecrets["api_token"].Reveal() != apiToken || gotSecrets["signing_key"].Reveal() != pemSecret {
		t.Fatalf("config_secrets mismatch: got keys=%d", len(gotSecrets))
	}
	gotSess, err := reopened.ExtensionPluginRuntimeSession("example-chat")
	if err != nil {
		t.Fatalf("ExtensionPluginRuntimeSession: %v", err)
	}
	if gotSess["cookie"] != "sid=opaque-runtime-cookie" {
		t.Fatalf("runtime_session = %#v, want cookie preserved", gotSess)
	}

	// Redacted auth status must never expose raw secret values or multiline tails.
	authStatus, err := reopened.ExtensionPluginAuthStatus("example-chat")
	if err != nil {
		t.Fatalf("ExtensionPluginAuthStatus: %v", err)
	}
	if !authStatus.HasRuntimeSession || len(authStatus.ConfigSecrets) != 2 {
		t.Fatalf("authStatus = %+v", authStatus)
	}
	statusJSON, _ := json.Marshal(authStatus)
	for _, forbidden := range []string{"xoxb-secret", "BEGIN SECRET", "line-two-body", "END SECRET", "opaque-runtime-cookie"} {
		if strings.Contains(string(statusJSON), forbidden) {
			t.Fatalf("redacted authStatus leaked %q: %s", forbidden, statusJSON)
		}
	}
	if authStatus.ConfigSecrets[0].Key != "api_token" || authStatus.ConfigSecrets[0].Masked != "****9876" {
		t.Fatalf("api_token status = %+v, want masked ****9876", authStatus.ConfigSecrets[0])
	}
	if authStatus.ConfigSecrets[1].Key != "signing_key" || authStatus.ConfigSecrets[1].Masked != "****" {
		t.Fatalf("signing_key status = %+v, want **** for multiline", authStatus.ConfigSecrets[1])
	}

	// Clearing runtime_session leaves config_secrets and unknown plugin fields untouched.
	cleared, err := reopened.ClearExtensionPluginRuntimeSession("example-chat")
	if err != nil || !cleared {
		t.Fatalf("ClearExtensionPluginRuntimeSession = (%v, %v), want (true, nil)", cleared, err)
	}
	clearedAgain, err := reopened.ClearExtensionPluginRuntimeSession("example-chat")
	if err != nil || clearedAgain {
		t.Fatalf("second ClearExtensionPluginRuntimeSession = (%v, %v), want (false, nil)", clearedAgain, err)
	}
	gotSecretsAfterClear, err := reopened.ExtensionPluginConfigSecrets("example-chat")
	if err != nil || gotSecretsAfterClear["api_token"].Reveal() != apiToken {
		t.Fatalf("config_secrets damaged by runtime_session clear: %v", err)
	}

	// Existing schema-1 decodeDocument / encode / Apply round-trip preserves everything.
	rawBeforeApply, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeDocument(rawBeforeApply)
	if err != nil {
		t.Fatalf("decodeDocument: %v", err)
	}
	reencoded, err := decoded.encode()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if !strings.Contains(string(reencoded), `"future-phase3-webhook-secret"`) {
		t.Fatalf("decodeDocument/encode dropped unknown plugin field")
	}

	res, err := reopened.Apply(Change{
		Op:       OpSet,
		Provider: ProviderOpenRouter,
		APIKey:   NewSecret("sk-or-v1-updated-key-99998888"),
	})
	if err != nil || !res.Changed {
		t.Fatalf("Apply(openrouter) = (%+v, %v), want changed", res, err)
	}

	rawAfterApply, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(rawAfterApply, &doc); err != nil {
		t.Fatal(err)
	}
	if v, ok := doc["schema_version"].(float64); !ok || int(v) != 1 {
		t.Fatalf("schema_version = %v, want 1", doc["schema_version"])
	}
	if doc["future_top_level"] != "preserve-me" {
		t.Fatalf("future_top_level dropped: %v", doc["future_top_level"])
	}
	ext, _ := doc["extensions"].(map[string]any)
	plugins, _ := ext["plugins"].(map[string]any)
	exChat, _ := plugins["example-chat"].(map[string]any)
	if exChat["webhook_secret"] != "future-phase3-webhook-secret" {
		t.Fatalf("unknown plugin field dropped: %#v", exChat)
	}
	if _, ok := plugins["other-plugin"]; !ok {
		t.Fatal("other-plugin dropped")
	}
	if _, ok := ext["source_tokens"]; !ok {
		t.Fatal("source_tokens dropped")
	}
	if _, ok := ext["future_ext_member"]; !ok {
		t.Fatal("future_ext_member dropped")
	}
	providers, _ := doc["providers"].(map[string]any)
	if _, leaked := providers["example-chat"]; leaked {
		t.Fatal("plugin id leaked into providers")
	}

	// Uninstall cleanup removes only example-chat, preserving other-plugin & source_tokens.
	removed, err := reopened.RemoveExtensionPlugin("example-chat")
	if err != nil || !removed {
		t.Fatalf("RemoveExtensionPlugin = (%v, %v), want (true, nil)", removed, err)
	}
	otherSecrets, err := reopened.ExtensionPluginConfigSecrets("other-plugin")
	if err != nil || otherSecrets["token"].Reveal() != "other-secret-value-1234" {
		t.Fatalf("other-plugin damaged by RemoveExtensionPlugin: %v", err)
	}
}

func TestExtensionPluginCredentialsValidationAndNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth", FileName)
	store := NewStore(path)

	if _, err := store.SetExtensionPluginConfigSecret("../escape", "api_token", NewSecret("secret")); err == nil {
		t.Fatal("expected error for invalid plugin id")
	}
	if _, err := store.SetExtensionPluginConfigSecret("example-chat", "bad key!", NewSecret("secret")); err == nil {
		t.Fatal("expected error for invalid secret key")
	}
	badSecret := "contains-\x00-nul-secret"
	if _, err := store.SetExtensionPluginConfigSecret("example-chat", "api_token", NewSecret(badSecret)); err == nil {
		t.Fatal("expected error for NUL byte in secret")
	} else if strings.Contains(err.Error(), "nul-secret") {
		t.Fatalf("error quoted secret content: %v", err)
	}
	if _, err := store.SaveExtensionPluginRuntimeSession("example-chat", nil); err == nil {
		t.Fatal("expected error for nil runtime_session")
	}

	// Newer schema_version=2 refuses writes while keeping reads working.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	newer := `{"schema_version": 2, "providers": {}, "extensions": {"plugins": {"example-chat": {"config_secrets": {"api_token": "tok-ro"}, "runtime_session": {"k": "v"}}}}}`
	if err := os.WriteFile(path, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := NewStore(path)
	sec, err := s2.ExtensionPluginConfigSecrets("example-chat")
	if err != nil || sec["api_token"].Reveal() != "tok-ro" {
		t.Fatalf("read config_secrets on schema 2 = (%v, %v), want readable", len(sec), err)
	}
	sess, err := s2.ExtensionPluginRuntimeSession("example-chat")
	if err != nil || sess["k"] != "v" {
		t.Fatalf("read runtime_session on schema 2 = (%#v, %v), want readable", sess, err)
	}
	if _, err := s2.SetExtensionPluginConfigSecret("example-chat", "api_token", NewSecret("new-val")); err == nil {
		t.Fatal("expected write refusal for config_secrets on schema 2")
	}
	if _, err := s2.SaveExtensionPluginRuntimeSession("example-chat", map[string]any{"k": "v2"}); err == nil {
		t.Fatal("expected write refusal for runtime_session on schema 2")
	}
	if _, err := s2.ClearExtensionPluginRuntimeSession("example-chat"); err == nil {
		t.Fatal("expected write refusal for clear runtime_session on schema 2")
	}
}
