package wscred

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// AgyGeminiDir returns the AgY gemini directory for an account slot whose
// registry ConfigDir is slotHome. AgY keeps everything (OAuth token, onboarding
// cache, logs) under <gemini dir>/antigravity-cli, so the slot home doubles as
// a fake HOME for the usage probe (<slotHome>/.gemini).
func AgyGeminiDir(slotHome string) string {
	slotHome = strings.TrimSpace(slotHome)
	if slotHome == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(slotHome), ".gemini")
}

// AgyCLIDir returns <gemini dir>/antigravity-cli for slotHome.
func AgyCLIDir(slotHome string) string {
	dir := AgyGeminiDir(slotHome)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "antigravity-cli")
}

// AgySlotLoginEnv is the environment contract for a slot-dir-aware AgY login.
// Set entries replace (case-insensitively on Windows) existing variables;
// Strip entries are removed from the inherited environment.
type AgySlotLoginEnv struct {
	Set   map[string]string
	Strip []string
}

// AgySlotLoginSpec returns the CLI args and environment contract that sign AgY
// into the isolated slot rooted at slotHome. Credentials land only under
// <slotHome>/.gemini/antigravity-cli: the file token store is forced so
// nothing reaches the OS keychain, and the browser launcher is stubbed so the
// CLI prints the authorization URL instead of opening a local browser.
func AgySlotLoginSpec(slotHome string) (args []string, env AgySlotLoginEnv) {
	args = []string{"acp", "--gemini-dir", AgyGeminiDir(slotHome), "--login"}
	env = AgySlotLoginEnv{
		Set: map[string]string{
			"AGY_CLI_FORCE_FILE_TOKEN_STORAGE": "1",
			"AGY_CLI_DISABLE_AUTO_UPDATE":      "true",
			"BROWSER":                          "/usr/bin/false",
		},
		Strip: []string{"WS_MCP_HARNESS"},
	}
	return args, env
}

type agyTokenFile struct {
	Token        json.RawMessage `json:"token"`
	IDTokenEmail string          `json:"id_token_email"`
}

func readAgyTokenFile(slotHome string) (agyTokenFile, bool) {
	dir := AgyCLIDir(slotHome)
	if dir == "" {
		return agyTokenFile{}, false
	}
	raw, err := os.ReadFile(filepath.Join(dir, "antigravity-oauth-token"))
	if err != nil {
		return agyTokenFile{}, false
	}
	var doc agyTokenFile
	if json.Unmarshal(raw, &doc) != nil {
		return agyTokenFile{}, false
	}
	return doc, true
}

// agySlotAuthReady reports whether slotHome holds a structurally valid AgY
// OAuth token file with a non-empty "token" member. It never returns or logs
// token bytes.
func agySlotAuthReady(slotHome string) bool {
	doc, ok := readAgyTokenFile(slotHome)
	if !ok {
		return false
	}
	tok := strings.TrimSpace(string(doc.Token))
	return tok != "" && tok != "null" && tok != `""` && tok != "{}"
}

// ReadAgySlotEmail returns the optional account email recorded by the AgY
// login ("id_token_email"), or "" when absent. The email is account metadata,
// not a credential.
func ReadAgySlotEmail(slotHome string) string {
	doc, ok := readAgyTokenFile(slotHome)
	if !ok {
		return ""
	}
	email := strings.TrimSpace(doc.IDTokenEmail)
	if len(email) > 254 {
		return ""
	}
	for i := 0; i < len(email); i++ {
		if email[i] < 0x20 || email[i] == 0x7f {
			return ""
		}
	}
	return email
}
