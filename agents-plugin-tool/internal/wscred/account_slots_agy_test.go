package wscred

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func writeAgyToken(t *testing.T, slotHome, body string) {
	t.Helper()
	dir := AgyCLIDir(slotHome)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "antigravity-oauth-token"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRestrictAgySlotToken(t *testing.T) {
	home := t.TempDir()
	if err := RestrictAgySlotToken(home); err != nil {
		t.Fatalf("missing token directory must not error: %v", err)
	}
	if err := os.MkdirAll(AgyCLIDir(home), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := RestrictAgySlotToken(home); err != nil {
		t.Fatalf("missing token file in existing directory must not error: %v", err)
	}
	if err := RestrictAgySlotToken(""); err != nil {
		t.Fatalf("empty home must not error: %v", err)
	}
	writeAgyToken(t, home, `{"token":"x"}`)
	path := filepath.Join(AgyCLIDir(home), "antigravity-oauth-token")
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RestrictAgySlotToken(home); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("token mode = %v (err=%v), want 0600", info.Mode().Perm(), err)
	}
}

func TestAgyGeminiDir(t *testing.T) {
	if got := AgyGeminiDir(""); got != "" {
		t.Fatalf("AgyGeminiDir(\"\") = %q, want empty", got)
	}
	home := filepath.Join(t.TempDir(), "slot")
	if got, want := AgyGeminiDir(home), filepath.Join(home, ".gemini"); got != want {
		t.Fatalf("AgyGeminiDir = %q, want %q", got, want)
	}
	if got, want := AgyCLIDir(home), filepath.Join(home, ".gemini", "antigravity-cli"); got != want {
		t.Fatalf("AgyCLIDir = %q, want %q", got, want)
	}
}

func TestSlotAuthReadyAgy(t *testing.T) {
	if SlotAuthReady("agy", "") {
		t.Fatal("empty agy slot home must not be auth-ready")
	}
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"token object", `{"token":{"access_token":"x","refresh_token":"y"},"auth_method":"oauth","id_token_email":"a@b.c"}`, true},
		{"token string", `{"token":"opaque"}`, true},
		{"missing token", `{"auth_method":"oauth"}`, false},
		{"null token", `{"token":null}`, false},
		{"empty string token", `{"token":""}`, false},
		{"empty object token", `{"token":{}}`, false},
		{"object with only empty strings", `{"token":{"access_token":"","refresh_token":"  "}}`, false},
		{"object with only non-string values", `{"token":{"expiry":123,"scopes":["a"]}}`, false},
		{"array token", `{"token":["x"]}`, false},
		{"not json", `not-json`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if SlotAuthReady("agy", home) {
				t.Fatal("slot home without token file must not be auth-ready")
			}
			writeAgyToken(t, home, tc.body)
			if got := SlotAuthReady("agy", home); got != tc.want {
				t.Fatalf("SlotAuthReady(agy) = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReadAgySlotEmail(t *testing.T) {
	home := t.TempDir()
	if got := ReadAgySlotEmail(home); got != "" {
		t.Fatalf("email without token file = %q", got)
	}
	writeAgyToken(t, home, `{"token":{"a":"b"},"id_token_email":"  user@example.com "}`)
	if got := ReadAgySlotEmail(home); got != "user@example.com" {
		t.Fatalf("ReadAgySlotEmail = %q", got)
	}
	writeAgyToken(t, home, `{"token":{"a":"b"}}`)
	if got := ReadAgySlotEmail(home); got != "" {
		t.Fatalf("email absent = %q, want empty", got)
	}
	writeAgyToken(t, home, `{"token":{"a":"b"},"id_token_email":"bad\u0007@x"}`)
	if got := ReadAgySlotEmail(home); got != "" {
		t.Fatalf("control-character email = %q, want empty", got)
	}
}

func TestAgySlotLoginSpec(t *testing.T) {
	home := filepath.Join(t.TempDir(), "slot")
	args, env := AgySlotLoginSpec(home)
	want := []string{"acp", "--gemini-dir", filepath.Join(home, ".gemini"), "--login"}
	if !slices.Equal(args, want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
	for k, v := range map[string]string{
		"AGY_CLI_FORCE_FILE_TOKEN_STORAGE": "1",
		"AGY_CLI_DISABLE_AUTO_UPDATE":      "true",
		"BROWSER":                          "/usr/bin/false",
	} {
		if env.Set[k] != v {
			t.Fatalf("env.Set[%s] = %q, want %q", k, env.Set[k], v)
		}
	}
	if !slices.Contains(env.Strip, "WS_MCP_HARNESS") {
		t.Fatalf("env.Strip = %v, want WS_MCP_HARNESS", env.Strip)
	}
	for k := range env.Set {
		if strings.EqualFold(k, "HOME") || strings.EqualFold(k, "USERPROFILE") {
			t.Fatalf("login env must not override %s", k)
		}
	}
}

func TestAgySlotRegistryAndOldBinaryRoundTripT0(t *testing.T) {
	if !SupportedSlotHarness("agy") {
		t.Fatal("SupportedSlotHarness(agy) = false")
	}
	// agy is slot-capable but has no env-key based home spec.
	if got := SlotConfigEnvKey("agy"); got != "" {
		t.Fatalf("SlotConfigEnvKey(agy) = %q, want empty", got)
	}
	if got := ResolveHarnessHome(HarnessHomeOptions{Harness: "agy", SlotConfigDir: "/x"}); got != "" {
		t.Fatalf("ResolveHarnessHome(agy) = %q, want empty", got)
	}

	tmp := t.TempDir()
	slotDir, err := CreateManagedSlotDirUnder(tmp, "agy", "work")
	if err != nil {
		t.Fatalf("CreateManagedSlotDirUnder(agy): %v", err)
	}
	path := filepath.Join(tmp, AccountSlotsFileName)
	reg := NewAccountSlotRegistry(path)
	t.Cleanup(reg.Close)
	if _, err := reg.AddSlot(AccountSlot{ID: "work", Harness: "agy", Label: "me@example.com", ConfigDir: slotDir, Managed: true}); err != nil {
		t.Fatalf("AddSlot(agy): %v", err)
	}
	if err := reg.SetActive("agy", "work"); err != nil {
		t.Fatalf("SetActive(agy): %v", err)
	}
	if got := reg.ActiveSlots()["agy"]; got != "work" {
		t.Fatalf("ActiveSlots()[agy] = %q, want work", got)
	}
	if got := reg.ActiveSlots(); got["codex"] != DefaultAccountSlotID || got["claude"] != DefaultAccountSlotID {
		t.Fatalf("other harness defaults changed: %v", got)
	}

	// An old binary only knows codex/claude/pi-rpc. It rewrites the document
	// when it mutates a codex slot; agy rows and active["agy"] must survive.
	oldRaw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(oldRaw, &top); err != nil {
		t.Fatal(err)
	}
	var schema int
	if err := json.Unmarshal(top["schema_version"], &schema); err != nil || schema != 1 {
		t.Fatalf("schema_version = %s (err %v), want 1", top["schema_version"], err)
	}
	reg2 := NewAccountSlotRegistry(path)
	t.Cleanup(reg2.Close)
	if _, err := reg2.AddSlot(AccountSlot{ID: "cx", Harness: "codex", ConfigDir: filepath.Join(tmp, "cx")}); err != nil {
		t.Fatalf("AddSlot(codex): %v", err)
	}
	if _, err := reg2.AddSlot(AccountSlot{ID: "cl", Harness: "claude", ConfigDir: filepath.Join(tmp, "cl")}); err != nil {
		t.Fatalf("AddSlot(claude): %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		SchemaVersion int               `json:"schema_version"`
		Active        map[string]string `json:"active"`
		Slots         []AccountSlot     `json:"slots"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 1 || doc.Active["agy"] != "work" {
		t.Fatalf("persisted doc lost agy activation: %+v", doc)
	}
	found := false
	for _, s := range doc.Slots {
		if s.Harness == "agy" && s.ID == "work" && s.Managed && s.ConfigDir == filepath.Clean(slotDir) {
			found = true
		}
	}
	if !found {
		t.Fatalf("persisted slots missing agy slot: %+v", doc.Slots)
	}
	// No new field: the agy row carries exactly the existing AccountSlot members.
	var rows struct {
		Slots []map[string]json.RawMessage `json:"slots"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"id": true, "harness": true, "label": true, "config_dir": true, "managed": true, "created_at": true}
	for _, row := range rows.Slots {
		for k := range row {
			if !allowed[k] {
				t.Fatalf("slot row carries unexpected member %q: %v", k, row)
			}
		}
	}
}
