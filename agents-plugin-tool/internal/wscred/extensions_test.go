package wscred

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExtensionSourceTokensRoundTripAndT0Compatibility(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth", FileName)
	fixed := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	// Seed a schema-1 credential document with an existing provider, an
	// extensions.plugins member (Phase 2), and an unknown top-level member.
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
    "plugins": {
      "example-chat": {
        "config_secrets": {"api_token": "tok-123"},
        "runtime_session": {"cookie": "abc"}
      }
    },
    "future_ext_flag": true
  },
  "future_top_level": {"keep": 42}
}`
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	store := NewStore(path)
	store.now = func() time.Time { return fixed }

	srcURL := "https://git.example.invalid/org/private-market"
	tokenVal := "ghp_1234567890abcdef1234567890abcd"

	changed, err := store.SetExtensionSourceToken(srcURL, NewSecret("  "+tokenVal+"\n"))
	if err != nil {
		t.Fatalf("SetExtensionSourceToken: %v", err)
	}
	if !changed {
		t.Fatal("expected changed=true on first set")
	}

	// Setting identical token is a no-op (changed=false).
	changed, err = store.SetExtensionSourceToken(srcURL, NewSecret(tokenVal))
	if err != nil {
		t.Fatalf("second SetExtensionSourceToken: %v", err)
	}
	if changed {
		t.Fatal("expected changed=false on unchanged set")
	}

	// Reopen with a fresh Store to verify on-disk persistence and schema_version=1.
	reopened := NewStore(path)
	got, ok, err := reopened.ExtensionSourceToken(srcURL)
	if err != nil {
		t.Fatalf("ExtensionSourceToken: %v", err)
	}
	if !ok || got.Reveal() != tokenVal {
		t.Fatalf("ExtensionSourceToken = (%q, %v), want (%q, true)", got.Reveal(), ok, tokenVal)
	}

	statuses, err := reopened.ExtensionSourceTokenStatuses()
	if err != nil {
		t.Fatalf("ExtensionSourceTokenStatuses: %v", err)
	}
	if len(statuses) != 1 || statuses[0].SourceURL != srcURL || !statuses[0].Configured || statuses[0].Masked != "****abcd" {
		t.Fatalf("statuses = %+v, want masked ****abcd for %s", statuses, srcURL)
	}
	if strings.Contains(statuses[0].Masked, "ghp_") {
		t.Fatalf("status leaked secret prefix: %q", statuses[0].Masked)
	}

	// Existing provider Apply must keep schema_version=1 and preserve extensions.* intact.
	res, err := reopened.Apply(Change{
		Op:       OpSet,
		Provider: ProviderOpenRouter,
		APIKey:   NewSecret("sk-or-v1-updated-key-87654321"),
	})
	if err != nil || !res.Changed {
		t.Fatalf("Apply(openrouter) = (%+v, %v), want changed", res, err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal credentials.json: %v", err)
	}
	if v, ok := doc["schema_version"].(float64); !ok || int(v) != 1 {
		t.Fatalf("schema_version = %v, want 1", doc["schema_version"])
	}
	if _, ok := doc["future_top_level"]; !ok {
		t.Fatal("future_top_level was dropped")
	}
	ext, ok := doc["extensions"].(map[string]any)
	if !ok {
		t.Fatalf("extensions member missing or wrong type: %T", doc["extensions"])
	}
	if _, ok := ext["plugins"]; !ok {
		t.Fatal("extensions.plugins was dropped")
	}
	if _, ok := ext["future_ext_flag"]; !ok {
		t.Fatal("extensions.future_ext_flag was dropped")
	}
	srcTokens, ok := ext["source_tokens"].(map[string]any)
	if !ok || srcTokens[srcURL] == nil {
		t.Fatalf("extensions.source_tokens[%q] missing after provider Apply", srcURL)
	}
	// Providers must not contain extension source URLs.
	providers, _ := doc["providers"].(map[string]any)
	if _, leaked := providers[srcURL]; leaked {
		t.Fatal("extension source token leaked into providers")
	}

	// Removing the token preserves extensions.plugins and future_ext_flag.
	removed, err := reopened.RemoveExtensionSourceToken(srcURL)
	if err != nil || !removed {
		t.Fatalf("RemoveExtensionSourceToken = (%v, %v), want (true, nil)", removed, err)
	}
	if _, ok, err := reopened.ExtensionSourceToken(srcURL); err != nil || ok {
		t.Fatalf("token still present after remove: ok=%v err=%v", ok, err)
	}
	rawAfter, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var docAfter map[string]any
	if err := json.Unmarshal(rawAfter, &docAfter); err != nil {
		t.Fatal(err)
	}
	extAfter, _ := docAfter["extensions"].(map[string]any)
	if _, ok := extAfter["plugins"]; !ok {
		t.Fatal("extensions.plugins was dropped after removing last source token")
	}
	if _, ok := extAfter["source_tokens"]; ok {
		t.Fatal("empty source_tokens map was not cleaned up")
	}
}

func TestExtensionSourceTokensRejectInvalidInputsAndNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth", FileName)
	store := NewStore(path)

	badToken := "bad token with space"
	if _, err := store.SetExtensionSourceToken("https://git.example.invalid/repo", NewSecret(badToken)); err == nil {
		t.Fatal("expected error for whitespace token")
	} else if strings.Contains(err.Error(), badToken) {
		t.Fatalf("error quoted secret token: %v", err)
	}
	if _, err := store.SetExtensionSourceToken("https://git.example.invalid/repo with space", NewSecret("ghp_validtoken123456")); err == nil {
		t.Fatal("expected error for URL with whitespace")
	}

	// Newer schema version refuses write while keeping read working.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	newer := `{"schema_version": 2, "providers": {}, "extensions": {"source_tokens": {"https://git.example.invalid/a": {"token": "tok_readonly_123456"}}}}`
	if err := os.WriteFile(path, []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := NewStore(path)
	tok, ok, err := s2.ExtensionSourceToken("https://git.example.invalid/a")
	if err != nil || !ok || tok.Reveal() != "tok_readonly_123456" {
		t.Fatalf("read on schema 2 = (%q, %v, %v), want readable", tok.Reveal(), ok, err)
	}
	if _, err := s2.SetExtensionSourceToken("https://git.example.invalid/b", NewSecret("tok_new_1234567890")); err == nil {
		t.Fatal("expected write refusal on schema_version 2")
	}
}
