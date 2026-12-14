package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

const (
	agyTestCode        = "4/0AeaYSHAbcDEFghi_secret-code"
	agyTestCallbackURL = "https://antigravity.google/oauth-callback?code=4%2F0AfJohXsecretcode&state=st9&scope=openid"
	agyTestTokenSecret = "ya29.agy-access-token-SECRET"
)

type syncLogBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// agyLoginScript fakes `agy acp --gemini-dir <dir> --login`: the daemon
// appends the real login args after the hook's leading args, so the script
// verifies them as $1..$4 and its environment contract, prints the OAuth URL,
// reads one stdin line (recording it in capture), then writes the token file.
func agyLoginScript(t *testing.T, capture string, finish string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	return writeFakeSlotLoginScript(t, fmt.Sprintf(`
if [ "$1" != "acp" ] || [ "$2" != "--gemini-dir" ] || [ "$4" != "--login" ]; then echo "bad args: $*" >&2; exit 2; fi
GD="$3"
case "$GD" in */.gemini) ;; *) echo "gemini dir not under slot home" >&2; exit 2;; esac
if [ "$AGY_CLI_FORCE_FILE_TOKEN_STORAGE" != "1" ] || [ "$AGY_CLI_DISABLE_AUTO_UPDATE" != "true" ] || [ "$BROWSER" != "/usr/bin/false" ]; then echo "bad env" >&2; exit 3; fi
if [ -n "${WS_MCP_HARNESS+x}" ]; then echo "WS_MCP_HARNESS leaked" >&2; exit 4; fi
echo "Authentication required. Please visit the URL below:"
echo "https://accounts.google.com/o/oauth2/auth?client_id=abc&redirect_uri=https%%3A%%2F%%2Fantigravity.google%%2Foauth-callback&response_type=code&state=st9"
IFS= read -r INPUT || exit 5
printf '%%s' "$INPUT" > %q
mkdir -p "$GD/antigravity-cli"
%s
`, capture, finish))
}

const agyFinishOK = `printf '{"token":{"access_token":"` + agyTestTokenSecret + `","refresh_token":"r"},"auth_method":"oauth","id_token_email":"me@example.com"}' > "$GD/antigravity-cli/antigravity-oauth-token"
chmod 600 "$GD/antigravity-cli/antigravity-oauth-token"
echo "Logged in as me@example.com."
exit 0`

type agySignInEnv struct {
	d   *Daemon
	log *syncLogBuf
}

func newAgySignInEnv(t *testing.T, script string) *agySignInEnv {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake login shim test")
	}
	d := authFixture(t)
	d.dir = t.TempDir()
	logBuf := &syncLogBuf{}
	d.log = logBuf
	d.accountSlots = wscred.NewAccountSlotRegistry(filepath.Join(d.dir, "auth", wscred.AccountSlotsFileName))
	t.Cleanup(d.accountSlots.Close)
	t.Cleanup(d.slotSignIn.stop)
	d.openSystem = func(string) error { t.Error("agy sign-in must not open a local browser"); return nil }
	d.slotLoginCmd = func(harness string, mode wscred.SlotLoginMode) (string, []string, error) {
		if harness != "agy" || mode != wscred.SlotLoginModeBrowser {
			return "", nil, fmt.Errorf("unexpected %s/%s", harness, mode)
		}
		return "/bin/sh", []string{script}, nil
	}
	// Loopback replay must never be used for agy: any request would fail the test.
	prev := slotCallbackReplayClient
	slotCallbackReplayClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("agy sign-in issued an HTTP replay request to %s", r.URL.Host)
		return nil, fmt.Errorf("replay forbidden")
	})}
	t.Cleanup(func() { slotCallbackReplayClient = prev })
	return &agySignInEnv{d: d, log: logBuf}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func (e *agySignInEnv) start(t *testing.T, body string) accountSlotSignInStatus {
	t.Helper()
	w := requestAccount(t, e.d, http.MethodPost, "slots/sign-in/start", body)
	if w.Code != http.StatusAccepted {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	var st accountSlotSignInStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func (e *agySignInEnv) waitFor(t *testing.T, what string, ok func(accountSlotSignInStatus) bool) accountSlotSignInStatus {
	t.Helper()
	var st accountSlotSignInStatus
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
		w := requestAccount(t, e.d, http.MethodGet, "slots/sign-in/status", "")
		st = accountSlotSignInStatus{}
		_ = json.Unmarshal(w.Body.Bytes(), &st)
		if ok(st) {
			return st
		}
	}
	t.Fatalf("timed out waiting for %s: %+v", what, st)
	return st
}

func (e *agySignInEnv) complete(t *testing.T, attempt, input string) *httpRecorder {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"attempt": attempt, "input": input})
	w := requestAccount(t, e.d, http.MethodPost, "slots/sign-in/complete", string(body))
	return &httpRecorder{Code: w.Code, Body: w.Body.String()}
}

type httpRecorder struct {
	Code int
	Body string
}

// assertNoSecrets fails when any observable surface leaks a pasted auth
// input or token bytes: daemon log, sign-in status, and account status JSON.
func (e *agySignInEnv) assertNoSecrets(t *testing.T, secrets ...string) {
	t.Helper()
	surfaces := map[string]string{"daemon log": e.log.String()}
	for _, route := range []string{"slots/sign-in/status", "status"} {
		w := requestAccount(t, e.d, http.MethodGet, route, "")
		surfaces[route] = w.Body.String()
	}
	if raw, err := os.ReadFile(e.d.accountSlots.Path()); err == nil {
		surfaces["registry"] = string(raw)
	}
	for name, text := range surfaces {
		for _, secret := range secrets {
			if secret != "" && strings.Contains(text, secret) {
				t.Fatalf("%s leaks secret material", name)
			}
		}
	}
}

func TestAgySlotSignInDeliversCodeOrCallbackURLToStdin(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	cases := []struct {
		name  string
		input string
	}{
		{"bare_code", agyTestCode},
		{"full_https_callback_url", agyTestCallbackURL},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			capture := filepath.Join(t.TempDir(), "stdin.txt")
			env := newAgySignInEnv(t, agyLoginScript(t, capture, agyFinishOK))
			started := env.start(t, `{"harness":"agy","slot_id":"work","mode":"browser","copy_only":true}`)
			if started.Harness != "agy" || started.SlotID != "work" {
				t.Fatalf("start status = %+v", started)
			}
			st := env.waitFor(t, "authorize url", func(s accountSlotSignInStatus) bool { return s.AuthorizeURL != "" && s.StdinReady })
			if !strings.HasPrefix(st.AuthorizeURL, "https://accounts.google.com/") {
				t.Fatalf("authorize url = %q", st.AuthorizeURL)
			}

			slotHome := filepath.Join(env.d.dir, "slots", "agy", "work")
			info, err := os.Stat(slotHome)
			if err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
				t.Fatalf("slot home %q: %v %v", slotHome, err, info)
			}
			inDeny := false
			for _, p := range deniedBasePaths(nil) {
				if sameSlotPath(p, slotHome) {
					inDeny = true
				}
			}
			if !inDeny {
				t.Fatalf("in-progress agy slot home %q is not in deniedBasePaths", slotHome)
			}

			// Garbage is refused without consuming the stdin pipe.
			if r := env.complete(t, started.Attempt, "http://127.0.0.1:9/cb?code=x"); r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body, "invalid_callback_url") {
				t.Fatalf("non-https url = %d %s", r.Code, r.Body)
			}
			if r := env.complete(t, started.Attempt, "bad\x07code"); r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body, "invalid_auth_code") {
				t.Fatalf("control chars = %d %s", r.Code, r.Body)
			}
			if r := env.complete(t, started.Attempt, "   "); r.Code != http.StatusBadRequest {
				t.Fatalf("blank = %d %s", r.Code, r.Body)
			}

			if r := env.complete(t, started.Attempt, tc.input); r.Code != http.StatusAccepted {
				t.Fatalf("complete = %d %s", r.Code, r.Body)
			}
			env.waitFor(t, "success", func(s accountSlotSignInStatus) bool { return s.State == "succeeded" })

			got, err := os.ReadFile(capture)
			if err != nil || string(got) != tc.input {
				t.Fatalf("stdin received %q (err %v), want the pasted input verbatim", got, err)
			}
			slot, ok := env.d.accountSlots.ResolveSlot("agy", "work")
			if !ok || !slot.Managed || !sameSlotPath(slot.ConfigDir, slotHome) {
				t.Fatalf("registered slot = %+v ok=%v", slot, ok)
			}
			if slot.Label != "me@example.com" {
				t.Fatalf("empty label must default to the account email, got %q", slot.Label)
			}
			if !wscred.SlotAuthReady("agy", slot.ConfigDir) {
				t.Fatal("registered slot is not auth-ready")
			}
			tokenPath := filepath.Join(wscred.AgyGeminiDir(slot.ConfigDir), "antigravity-cli", "antigravity-oauth-token")
			if fi, err := os.Stat(tokenPath); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0) {
				t.Fatalf("token file %s: %v %v", tokenPath, fi, err)
			}
			// Nothing written outside the slot home.
			env.assertNoSecrets(t, agyTestCode, "4%2F0AfJohXsecretcode", "4/0AfJohXsecretcode", agyTestTokenSecret)
		})
	}
}

func TestAgySlotSignInExplicitLabelAndStatusListsAgy(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	capture := filepath.Join(t.TempDir(), "stdin.txt")
	env := newAgySignInEnv(t, agyLoginScript(t, capture, agyFinishOK))
	started := env.start(t, `{"harness":"agy","slot_id":"pro","label":"Work Pro","mode":"browser","copy_only":true}`)
	env.waitFor(t, "stdin ready", func(s accountSlotSignInStatus) bool { return s.StdinReady && s.AuthorizeURL != "" })
	if r := env.complete(t, started.Attempt, agyTestCode); r.Code != http.StatusAccepted {
		t.Fatalf("complete = %d %s", r.Code, r.Body)
	}
	env.waitFor(t, "success", func(s accountSlotSignInStatus) bool { return s.State == "succeeded" })

	w := requestAccount(t, env.d, http.MethodGet, "status", "")
	var st struct {
		Slots          map[string][]wscred.AccountSlotView `json:"slots"`
		SlotLoginModes map[string][]string                 `json:"slot_login_modes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	var found *wscred.AccountSlotView
	for i, v := range st.Slots["agy"] {
		if v.ID == "pro" {
			found = &st.Slots["agy"][i]
		}
	}
	if found == nil || found.Label != "Work Pro" || !found.Managed {
		t.Fatalf("status slots[agy] = %+v", st.Slots["agy"])
	}
	if len(st.Slots["agy"]) == 0 || !st.Slots["agy"][0].Implicit {
		t.Fatalf("status must list the implicit default agy slot first: %+v", st.Slots["agy"])
	}
	if got := st.SlotLoginModes["agy"]; len(got) != 1 || got[0] != "browser" {
		t.Fatalf("slot_login_modes[agy] = %v", got)
	}
}

func TestAgySlotSignInFailureCleansSlotDir(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	cases := []struct {
		name   string
		finish string
		reason string
	}{
		{"cli_exit_nonzero", `echo "login failed" >&2; exit 1`, "login_failed"},
		{"exit_zero_without_token", `exit 0`, "auth_not_ready"},
		{"exit_zero_with_empty_token", `printf '{"token":null}' > "$GD/antigravity-cli/antigravity-oauth-token"; exit 0`, "auth_not_ready"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			capture := filepath.Join(t.TempDir(), "stdin.txt")
			env := newAgySignInEnv(t, agyLoginScript(t, capture, tc.finish))
			started := env.start(t, `{"harness":"agy","slot_id":"doomed","mode":"browser","copy_only":true}`)
			env.waitFor(t, "stdin ready", func(s accountSlotSignInStatus) bool { return s.StdinReady && s.AuthorizeURL != "" })
			if r := env.complete(t, started.Attempt, agyTestCode); r.Code != http.StatusAccepted {
				t.Fatalf("complete = %d %s", r.Code, r.Body)
			}
			st := env.waitFor(t, "failure", func(s accountSlotSignInStatus) bool { return s.State == "failed" })
			if st.Reason != tc.reason {
				t.Fatalf("reason = %q, want %q", st.Reason, tc.reason)
			}
			if st.AuthorizeURL != "" || st.StdinReady {
				t.Fatalf("failure left sign-in material in status: %+v", st)
			}
			slotHome := filepath.Join(env.d.dir, "slots", "agy", "doomed")
			// The failed state is published before runSlotSignIn's deferred cleanup
			// (dir removal, temp-deny release) runs, so poll for both.
			deadline := time.Now().Add(5 * time.Second)
			denied := func() bool {
				for _, p := range deniedBasePaths(nil) {
					if sameSlotPath(p, slotHome) {
						return true
					}
				}
				return false
			}
			for {
				_, err := os.Stat(slotHome)
				if os.IsNotExist(err) && !denied() {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("failed sign-in cleanup incomplete: stat=%v denied=%v", err, denied())
				}
				time.Sleep(10 * time.Millisecond)
			}
			if _, ok := env.d.accountSlots.ResolveSlot("agy", "doomed"); ok {
				t.Fatal("failed sign-in registered a slot")
			}
			env.assertNoSecrets(t, agyTestCode, agyTestTokenSecret)
		})
	}
}

func TestAgySlotSignInRejectsUnsupportedModeAndMissingCLI(t *testing.T) {
	env := newAgySignInEnv(t, "/bin/true")
	w := requestAccount(t, env.d, http.MethodPost, "slots/sign-in/start", `{"harness":"agy","slot_id":"x","mode":"device_auth"}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "account_slot_unsupported") {
		t.Fatalf("device_auth = %d %s", w.Code, w.Body.String())
	}
	env.d.slotLoginCmd = func(string, wscred.SlotLoginMode) (string, []string, error) {
		return "", nil, fmt.Errorf("no agy")
	}
	w = requestAccount(t, env.d, http.MethodPost, "slots/sign-in/start", `{"harness":"agy","slot_id":"x","mode":"browser"}`)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "cli_unavailable") {
		t.Fatalf("missing cli = %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(env.d.dir, "slots", "agy", "x")); !os.IsNotExist(err) {
		t.Fatalf("missing CLI left a slot dir: %v", err)
	}
}

func TestSetEnvVarFoldWindowsCaseInsensitive(t *testing.T) {
	env := []string{"Path=C:\\bin", "Home=C:\\old", "HOME=C:\\older", "=C:=C:\\dir", "WS_mcp_harness=agy"}

	got := setEnvVarFold(env, "HOME", `C:\slot`, true)
	var homes []string
	for _, kv := range got {
		if name := envEntryName(kv); strings.EqualFold(name, "home") {
			homes = append(homes, kv)
		}
	}
	if len(homes) != 1 || homes[0] != `HOME=C:\slot` {
		t.Fatalf("folded replace kept %v, want a single HOME=C:\\slot", homes)
	}
	if got[0] != `Path=C:\bin` || got[1] != `HOME=C:\slot` {
		t.Fatalf("replacement must take the first match's position: %v", got)
	}
	if !containsEntry(got, "=C:=C:\\dir") {
		t.Fatalf("drive-cwd entry lost: %v", got)
	}

	cs := setEnvVarFold(env, "HOME", `/slot`, false)
	if !containsEntry(cs, `Home=C:\old`) || !containsEntry(cs, `HOME=/slot`) || containsEntry(cs, `HOME=C:\older`) {
		t.Fatalf("case-sensitive replace = %v", cs)
	}

	stripped := stripEnvVarsFold(env, []string{"WS_MCP_HARNESS"}, true)
	for _, kv := range stripped {
		if strings.EqualFold(envEntryName(kv), "WS_MCP_HARNESS") {
			t.Fatalf("folded strip kept %q", kv)
		}
	}
	if len(stripEnvVarsFold(env, []string{"WS_MCP_HARNESS"}, false)) != len(env) {
		t.Fatal("case-sensitive strip removed a differently cased name")
	}

	contract := applyEnvContract(env, map[string]string{"B": "2", "A": "1", "PATH": "x"}, []string{"ws_mcp_harness"}, true)
	if containsEntry(contract, "WS_mcp_harness=agy") {
		t.Fatalf("contract kept stripped var: %v", contract)
	}
	if !containsEntry(contract, "PATH=x") || containsEntry(contract, `Path=C:\bin`) {
		t.Fatalf("contract did not fold-replace Path: %v", contract)
	}
}

func containsEntry(env []string, want string) bool {
	for _, kv := range env {
		if kv == want {
			return true
		}
	}
	return false
}

func TestAgySlotSignInAuditLogAndOptInActivate(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	capture := filepath.Join(t.TempDir(), "stdin.txt")
	env := newAgySignInEnv(t, agyLoginScript(t, capture, agyFinishOK))
	started := env.start(t, `{"harness":"agy","slot_id":"active-work","label":"Active Work","mode":"browser","copy_only":true,"activate":true}`)
	env.waitFor(t, "stdin ready", func(s accountSlotSignInStatus) bool { return s.StdinReady && s.AuthorizeURL != "" })
	if r := env.complete(t, started.Attempt, agyTestCode); r.Code != http.StatusAccepted {
		t.Fatalf("complete = %d %s", r.Code, r.Body)
	}
	env.waitFor(t, "success", func(s accountSlotSignInStatus) bool { return s.State == "succeeded" })

	if got := env.d.accountSlots.ActiveSlot("agy").ID; got != "active-work" {
		t.Fatalf("active slot after opt-in activate = %q, want active-work", got)
	}
	logText := env.log.String()
	if !strings.Contains(logText, `account slot sign-in completed harness=agy slot_id=active-work label="Active Work" activated=true`) {
		t.Fatalf("expected sign-in audit log, got: %q", logText)
	}

	// Verify slots/switch also writes a concise audit log with zero secrets.
	w := requestAccount(t, env.d, http.MethodPost, "slots/switch", `{"harness":"agy","slot_id":"default"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("switch = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(env.log.String(), "account slot switch harness=agy slot_id=default queued=0 skipped=0") {
		t.Fatalf("expected switch audit log, got: %q", env.log.String())
	}

	// Per-conversation queued switch must log the requested pending target slot
	// alongside the current slot (never only the old current slot).
	env.d.agents = &queuedTargetSlotHost{
		stubAccountSlotHost: stubAccountSlotHost{
			convs: []AccountSlotConversation{
				{ID: "conv-agy-1", Backend: "agy", Label: "Lead", AccountSlotID: "default"},
			},
		},
	}
	wConv := requestAccount(t, env.d, http.MethodPost, "slots/switch", `{"conversation_id":"conv-agy-1","slot_id":"active-work","mode":"queue"}`)
	if wConv.Code != http.StatusOK {
		t.Fatalf("queued conv switch = %d %s", wConv.Code, wConv.Body.String())
	}
	if !strings.Contains(env.log.String(), "account slot switch conversation=conv-agy-1 slot_id=default target_slot_id=active-work mode=queued") {
		t.Fatalf("expected queued conversation switch log with target_slot_id=active-work, got: %q", env.log.String())
	}
	env.assertNoSecrets(t, agyTestCode, agyTestTokenSecret)
}

type queuedTargetSlotHost struct {
	stubAccountSlotHost
}

func (h *queuedTargetSlotHost) QueueConversationAccountSlot(convID, slotID string) (AccountSlotSwitchResult, error) {
	return AccountSlotSwitchResult{
		ConversationID:       convID,
		AccountSlotID:        "default",
		PendingAccountSlotID: slotID,
		Mode:                 "queued",
	}, nil
}
