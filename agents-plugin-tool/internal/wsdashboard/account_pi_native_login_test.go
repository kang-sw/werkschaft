package wsdashboard

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// ---- fake Pi RPC child (re-exec of the test binary) ----

func piNativeHelperEmit(m map[string]any) {
	raw, _ := json.Marshal(m)
	fmt.Println(string(raw))
}

func piNativeHelperNotify(frame map[string]any) {
	raw, _ := json.Marshal(frame)
	piNativeHelperEmit(map[string]any{
		"type": "extension_ui_request", "id": "n-" + fmt.Sprint(time.Now().UnixNano()),
		"method": "notify", "message": "WSLOGIN " + string(raw), "notifyType": "info",
	})
}

func piNativeHelperPrompt(reqID string, frame map[string]any) {
	raw, _ := json.Marshal(frame)
	piNativeHelperEmit(map[string]any{"type": "extension_ui_request", "id": reqID, "method": "input", "title": "WSLOGIN " + string(raw)})
}

func piNativeHelperWriteAuth(dir, provider string, entry map[string]any) {
	doc := map[string]any{}
	if raw, err := os.ReadFile(filepath.Join(dir, "auth.json")); err == nil {
		_ = json.Unmarshal(raw, &doc)
	}
	doc[provider] = entry
	raw, _ := json.Marshal(doc)
	_ = os.WriteFile(filepath.Join(dir, "auth.json"), raw, 0o600)
}

// Re-exec the Go test host with the SDK arguments intact after the test flag.
func piNativeHelperCommand(scenario string) func(*exec.Cmd) {
	return func(cmd *exec.Cmd) {
		cmd.Args = append([]string{cmd.Path, "-test.run=^TestPiNativeHelperProcess$"}, cmd.Args[1:]...)
		cmd.Env = append(cmd.Env, "WS_PI_NATIVE_HELPER="+scenario)
	}
}

func TestPiNativeHelperProcess(t *testing.T) {
	scenario := os.Getenv("WS_PI_NATIVE_HELPER")
	if scenario == "" {
		return
	}
	if len(os.Args) != 4 || !filepath.IsAbs(os.Args[2]) || filepath.Base(os.Args[2]) != "pi-mux-host.mjs" || os.Args[3] != "--login" {
		os.Exit(2)
	}
	in := bufio.NewReader(os.Stdin)
	readResp := func() map[string]any {
		line, err := in.ReadString('\n')
		if err != nil {
			os.Exit(3) // stdin EOF = cancel
		}
		var m map[string]any
		_ = json.Unmarshal([]byte(line), &m)
		return m
	}
	// Simulate a child that ignores stdin closure, so cancellation must
	// terminate the process even after delivering a prompt response.
	hang := func() {
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		<-ctx.Done()
		t.Fatal("fake login host survived cancellation")
	}
	dir := os.Getenv("PI_CODING_AGENT_DIR")
	provider := os.Getenv("WS_PI_LOGIN_PROVIDER")
	piNativeHelperNotify(map[string]any{"type": "hello", "provider": provider, "providers": []string{provider}})
	done := func() {
		piNativeHelperNotify(map[string]any{"type": "done", "providers": []map[string]string{{"providerId": provider, "type": "api_key"}}})
		os.Exit(0)
	}
	if os.Getenv("WS_PI_LOGIN_ACTION") == "logout" {
		doc := map[string]any{}
		if raw, err := os.ReadFile(filepath.Join(dir, "auth.json")); err == nil {
			_ = json.Unmarshal(raw, &doc)
		}
		delete(doc, provider)
		raw, _ := json.Marshal(doc)
		_ = os.WriteFile(filepath.Join(dir, "auth.json"), raw, 0o600)
		if scenario == "logout-hang" {
			hang()
		}
		done()
	}
	switch scenario {
	case "apikey":
		piNativeHelperPrompt("r1", map[string]any{"type": "prompt", "prompt_id": "p1", "kind": "secret", "message": "Enter key"})
		resp := readResp()
		if resp["cancelled"] == true {
			piNativeHelperNotify(map[string]any{"type": "error", "code": "cancelled", "message": "cancelled"})
			os.Exit(1)
		}
		piNativeHelperWriteAuth(dir, provider, map[string]any{"type": "api_key", "key": resp["value"]})
		done()
	case "oauth":
		piNativeHelperNotify(map[string]any{"type": "event", "event": map[string]any{"type": "auth_url", "url": "https://example.test/auth?x=1&y=2", "instructions": "Sign in"}})
		piNativeHelperPrompt("r1", map[string]any{"type": "prompt", "prompt_id": "p1", "kind": "manual_code", "message": "Paste the authorization code"})
		readResp() // fixture releases the callback once SSE has delivered the prompt
		piNativeHelperNotify(map[string]any{"type": "prompt_cancel", "prompt_id": "p1"})
		piNativeHelperNotify(map[string]any{"type": "event", "event": map[string]any{"type": "progress", "message": "Exchanging authorization code for tokens..."}})
		piNativeHelperWriteAuth(dir, provider, map[string]any{"type": "oauth", "access": "a", "refresh": "r", "expires": 1})
		done()
	case "unsafe":
		piNativeHelperNotify(map[string]any{"type": "event", "event": map[string]any{"type": "auth_url", "url": "javascript:alert(1)"}})
		readResp()
	case "links":
		piNativeHelperNotify(map[string]any{"type": "event", "event": map[string]any{
			"type": "device_code", "userCode": "ABCD-1234", "verificationUri": "https://example.test/device",
			"verificationUriComplete": "javascript:alert(1)", "intervalSeconds": 5}})
		piNativeHelperNotify(map[string]any{"type": "event", "event": map[string]any{
			"type": "info", "message": "docs", "links": []map[string]string{
				{"label": "ok", "url": "https://docs.example.test/a"},
				{"label": "file", "url": "file:///etc/passwd"},
				{"label": "data", "url": "data:text/html,<script>1</script>"},
				{"label": "ws", "url": "ftp://example.test/x"}}}})
		piNativeHelperWriteAuth(dir, provider, map[string]any{"type": "api_key", "key": "k"})
		done()
	case "silent":
		os.Exit(0)
	case "block":
		piNativeHelperPrompt("r1", map[string]any{"type": "prompt", "prompt_id": "p1", "kind": "text", "message": "waiting"})
		readResp()
		hang()
	case "multi":
		piNativeHelperPrompt("r1", map[string]any{"type": "prompt", "prompt_id": "p1", "kind": "select", "message": "Pick",
			"options": []map[string]string{{"id": "bearer", "label": "Bearer token", "description": "paste"}, {"id": "chain", "label": "Chain"}}})
		sel := readResp()
		piNativeHelperPrompt("r2", map[string]any{"type": "prompt", "prompt_id": "p2", "kind": "text", "message": "Enterprise URL", "placeholder": "blank for github.com"})
		txt := readResp()
		piNativeHelperNotify(map[string]any{"type": "event", "event": map[string]any{"type": "progress",
			"message": fmt.Sprintf("sel=%v text=%q", sel["value"], txt["value"])}})
		piNativeHelperWriteAuth(dir, provider, map[string]any{"type": "api_key", "key": "test-bearer-token"})
		done()
	case "env":
		has := func(k string) bool { _, ok := os.LookupEnv(k); return ok }
		piNativeHelperNotify(map[string]any{"type": "event", "event": map[string]any{"type": "progress",
			"message": fmt.Sprintf("anthropic=%t aws=%t deepseek=%t openai=%t path=%t dir=%s action=%s method=%s",
				has("ANTHROPIC_API_KEY"), has("AWS_SECRET_ACCESS_KEY"), has("DEEPSEEK_API_KEY"), has("OPENAI_API_KEY"), has("PATH"),
				dir, os.Getenv("WS_PI_LOGIN_ACTION"), os.Getenv("WS_PI_LOGIN_METHOD"))}})
		piNativeHelperWriteAuth(dir, provider, map[string]any{"type": "api_key", "key": "k"})
		done()
	}
	os.Exit(0)
}

// ---- fixture ----

type nativeLogBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *nativeLogBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *nativeLogBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type nativeFixture struct {
	d   *Daemon
	srv *httptest.Server
	reg *wscred.AccountSlotRegistry
	log *nativeLogBuffer
}

func newNativeFixture(t *testing.T, scenario string, ready bool) *nativeFixture {
	t.Helper()
	mgr := testPiRuntime(t, ready)
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	logbuf := &nativeLogBuffer{}
	d := &Daemon{
		dir: t.TempDir(), home: t.TempDir(), log: logbuf, stop: make(chan struct{}),
		piRuntime: mgr, accountSlots: reg,
	}
	d.piNative.command = piNativeHelperCommand(scenario)
	srv := httptest.NewServer(http.HandlerFunc(d.handleAccount))
	t.Cleanup(func() {
		srv.Close()
		d.piNative.stop(d)
	})
	return &nativeFixture{d: d, srv: srv, reg: reg, log: logbuf}
}

func (f *nativeFixture) do(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, f.srv.URL+"/api/account/"+path, rd)
	req.Header.Set("Origin", f.srv.URL)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("%s %s Cache-Control = %q", method, path, cc)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

type nativeSSEEvent struct {
	ID   string
	Name string
	Data map[string]any
	Raw  string
}

func (f *nativeFixture) events(t *testing.T, attempt, lastID string) <-chan nativeSSEEvent {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, f.srv.URL+"/api/account/pi/native-login/events?attempt="+attempt, nil)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("events status %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	ch := make(chan nativeSSEEvent, 64)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 1<<16), 1<<20)
		var ev nativeSSEEvent
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "id: "):
				ev.ID = line[4:]
			case strings.HasPrefix(line, "event: "):
				ev.Name = line[7:]
			case strings.HasPrefix(line, "data: "):
				ev.Raw = line[6:]
				_ = json.Unmarshal([]byte(ev.Raw), &ev.Data)
			case line == "" && ev.Name != "":
				ch <- ev
				ev = nativeSSEEvent{}
			}
		}
	}()
	t.Cleanup(func() { resp.Body.Close() })
	return ch
}

// until reads events through the first named one (inclusive).
func until(t *testing.T, ch <-chan nativeSSEEvent, name string) []nativeSSEEvent {
	t.Helper()
	var got []nativeSSEEvent
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("stream closed before %q; got %v", name, eventNames(got))
			}
			got = append(got, ev)
			if ev.Name == name {
				return got
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %q; got %v", name, eventNames(got))
		}
	}
}

func eventNames(evs []nativeSSEEvent) []string {
	out := make([]string, len(evs))
	for i, e := range evs {
		out[i] = e.Name
	}
	return out
}

func (f *nativeFixture) start(t *testing.T, body map[string]any) string {
	t.Helper()
	code, out := f.do(t, http.MethodPost, "pi/native-login/start", body)
	if code != http.StatusOK {
		t.Fatalf("start = %d %v", code, out)
	}
	return out["attempt"].(string)
}

func (f *nativeFixture) managedDirs(t *testing.T) []string {
	t.Helper()
	ents, _ := os.ReadDir(filepath.Join(f.d.dir, "slots", piRPCHarnessName))
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

// ---- catalog ----

func TestPiNativeCatalogIntegrity(t *testing.T) {
	if piCatalog.Version != "1.5.2" {
		t.Fatalf("version = %q", piCatalog.Version)
	}
	if n := len(piCatalog.Providers); n != 43 {
		t.Fatalf("providers = %d, want 43", n)
	}
	ids := make([]string, len(piCatalog.Providers))
	apiKey, oauth := 0, 0
	for i, p := range piCatalog.Providers {
		ids[i] = p.ID
		if !piLoginProviderRe.MatchString(p.ID) || strings.TrimSpace(p.Name) == "" {
			t.Errorf("bad provider %+v", p)
		}
		if p.APIKey == nil && p.OAuth == nil {
			t.Errorf("%s has no login method", p.ID)
		}
		if p.APIKey != nil {
			apiKey++
		}
		if p.OAuth != nil {
			oauth++
		}
	}
	if !sort.StringsAreSorted(ids) {
		t.Error("catalog is not sorted by id")
	}
	if apiKey != 42 || oauth != 9 {
		t.Errorf("api_key=%d oauth=%d, want 42/9", apiKey, oauth)
	}
	if p := piCatalogByID["openai-codex"]; p == nil || p.APIKey != nil || p.OAuth == nil {
		t.Errorf("openai-codex must be OAuth-only: %+v", p)
	}
	if p := piCatalogByID["anthropic"]; p == nil || !p.supports("oauth") || !p.supports("api_key") || !p.OAuth.Subscription {
		t.Errorf("anthropic: %+v", p)
	}
	if p := piCatalogByID["openai"]; p == nil || p.OAuth.LoginLabel != "Sign in with ChatGPT" {
		t.Errorf("openai: %+v", p)
	}
	for _, id := range []string{"amazon-bedrock", "github-copilot", "azure"} {
		if piCatalogByID[id] == nil {
			t.Errorf("missing %s", id)
		}
	}
	if len(piProvidersJSON) >= 40960 {
		t.Errorf("catalog too large: %d", len(piProvidersJSON))
	}
	var p piProviderInfo
	if p.supports("oauth") || p.supports("") || p.supports("x") {
		t.Error("empty provider must support nothing")
	}
}

func TestPiNativeProvidersRouteAndGuards(t *testing.T) {
	f := newNativeFixture(t, "apikey", true)
	slotDir := filepath.Join(t.TempDir(), "work")
	if err := os.MkdirAll(slotDir, 0o700); err != nil {
		t.Fatal(err)
	}
	piNativeHelperWriteAuth(slotDir, "openai", map[string]any{"type": "oauth", "access": "TOPSECRET", "refresh": "TOPSECRET2"})
	if _, err := f.reg.AddSlot(wscred.AccountSlot{ID: "work", Harness: piRPCHarnessName, Label: "Work", ConfigDir: slotDir, Managed: true}); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, f.srv.URL+"/api/account/pi/providers", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("providers = %d %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	if strings.Contains(string(raw), "TOPSECRET") {
		t.Fatal("providers route leaked a credential")
	}
	var body struct {
		Version   string
		Providers []map[string]any
		Slots     map[string][]wscred.PiSlotProvider
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body.Version != "1.5.2" || len(body.Providers) != 43 {
		t.Fatalf("version %q providers %d", body.Version, len(body.Providers))
	}
	if got := body.Slots["work"]; len(got) != 1 || got[0] != (wscred.PiSlotProvider{ID: "openai", Type: "oauth", Name: "OpenAI"}) {
		t.Fatalf("work slot providers = %+v", got)
	}
	if _, ok := body.Slots["default"]; !ok {
		t.Fatal("default slot missing from slots")
	}

	// Non-local viewer: answered 404 as if the route did not exist.
	req, _ = http.NewRequest(http.MethodGet, f.srv.URL+"/api/account/pi/providers", nil)
	req.Host = "example.com"
	if resp, err = http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("non-local host = %d, want 404", resp.StatusCode)
	}
	// Cross-origin / originless POST refused; wrong method refused.
	req, _ = http.NewRequest(http.MethodPost, f.srv.URL+"/api/account/pi/native-login/cancel", strings.NewReader(`{"attempt":"x"}`))
	if resp, err = http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("originless POST = %d, want 403", resp.StatusCode)
	}
	if code, _ := f.do(t, http.MethodPost, "pi/providers", nil); code != http.StatusMethodNotAllowed {
		t.Fatalf("POST providers = %d", code)
	}
	if code, _ := f.do(t, http.MethodGet, "pi/native-login/start", nil); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET start = %d", code)
	}
}

func TestPiNativeStartValidation(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "block", true)
	cases := []struct {
		name string
		body map[string]any
		want int
		err  string
	}{
		{"unknown provider", map[string]any{"provider": "nope", "method": "oauth"}, 400, "invalid_provider"},
		{"bad id", map[string]any{"provider": "../x", "method": "oauth"}, 400, "invalid_provider"},
		{"codex api key", map[string]any{"provider": "openai-codex", "method": "api_key"}, 400, "invalid_method"},
		{"bad method", map[string]any{"provider": "openai", "method": "pty"}, 400, "invalid_method"},
		{"long label", map[string]any{"provider": "openai", "method": "oauth", "label": strings.Repeat("x", 81)}, 400, "invalid_request"},
		{"missing slot", map[string]any{"provider": "openai", "method": "oauth", "slot_id": "ghost"}, 404, "account_slot_not_found"},
	}
	for _, tc := range cases {
		code, out := f.do(t, http.MethodPost, "pi/native-login/start", tc.body)
		if code != tc.want || out["error"] != tc.err {
			t.Errorf("%s: got %d %v, want %d %s", tc.name, code, out, tc.want, tc.err)
		}
	}
	if code, out := f.do(t, http.MethodPost, "pi/native-login/start", map[string]any{"provider": "openai", "method": "api_key", "bogus": 1}); code != 400 {
		t.Errorf("unknown field = %d %v", code, out)
	}
	if got := f.managedDirs(t); len(got) != 0 {
		t.Errorf("rejected starts left staging dirs: %v", got)
	}

	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key", "label": "One"})
	if code, out := f.do(t, http.MethodPost, "pi/native-login/start", map[string]any{"provider": "openai", "method": "api_key"}); code != 409 || out["error"] != "login_in_progress" {
		t.Errorf("second start = %d %v", code, out)
	}
	f.do(t, http.MethodPost, "pi/native-login/cancel", map[string]any{"attempt": attempt})

	missing := newNativeFixture(t, "block", false)
	if code, out := missing.do(t, http.MethodPost, "pi/native-login/start", map[string]any{"provider": "openai", "method": "api_key"}); code != 409 || out["error"] != "runtime_not_installed" {
		t.Errorf("no runtime = %d %v", code, out)
	}
}

// ---- flows ----

func TestPiNativeAPIKeyFlowSecretNonLogging(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	const secret = "sk-test-SECRET-12345"
	f := newNativeFixture(t, "apikey", true)
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key", "label": "Work Pi"})
	ch := f.events(t, attempt, "")
	evs := until(t, ch, "prompt")
	if names := eventNames(evs); strings.Join(names, ",") != "hello,prompt" {
		t.Fatalf("events = %v", names)
	}
	hello, prompt := evs[0].Data, evs[1].Data
	if hello["provider"] != "openai" || hello["method"] != "api_key" || hello["label"] != "Work Pi" || hello["existing"] != false {
		t.Fatalf("hello = %v", hello)
	}
	if prompt["kind"] != "secret" || prompt["prompt_id"] != "p1" {
		t.Fatalf("prompt = %v", prompt)
	}

	// Late viewer replays the pending prompt.
	replay := until(t, f.events(t, attempt, ""), "prompt")
	if strings.Join(eventNames(replay), ",") != "hello,prompt" {
		t.Fatalf("replay = %v", eventNames(replay))
	}

	code, out := f.do(t, http.MethodPost, "pi/native-login/respond", map[string]any{"attempt": attempt, "prompt_id": "p1", "value": secret})
	if code != 200 {
		t.Fatalf("respond = %d %v", code, out)
	}
	done := until(t, ch, "done")
	last := done[len(done)-1]
	slotID, _ := last.Data["slot_id"].(string)
	if slotID == "" || last.Data["label"] != "Work Pi" {
		t.Fatalf("done = %v", last.Data)
	}
	provs, _ := last.Data["providers"].([]any)
	if len(provs) != 1 || provs[0].(map[string]any)["id"] != "openai" || provs[0].(map[string]any)["type"] != "api_key" {
		t.Fatalf("done providers = %v", last.Data["providers"])
	}
	if slot, ok := f.reg.ResolveSlot(piRPCHarnessName, slotID); !ok || !slot.Managed || slot.Label != "Work Pi" {
		t.Fatalf("slot not registered: %+v %v", slot, ok)
	}
	if !wscred.SlotAuthReady(piRPCHarnessName, mustSlotDir(t, f, slotID)) {
		t.Fatal("auth not ready after done")
	}

	// Secret never reaches SSE bodies, the daemon log or any later replay.
	later := until(t, f.events(t, attempt, ""), "done")
	for _, ev := range append(append(evs, done...), later...) {
		if strings.Contains(ev.Raw, secret) {
			t.Fatalf("secret leaked into %s event: %s", ev.Name, ev.Raw)
		}
	}
	if strings.Contains(f.log.String(), secret) {
		t.Fatalf("secret leaked into daemon log: %s", f.log.String())
	}
	for _, ev := range later {
		if ev.Name == "prompt" {
			t.Fatal("a resolved prompt must not be replayed")
		}
	}
	// Last-Event-ID resumes after the given event.
	tail := until(t, f.events(t, attempt, evs[0].ID), "done")
	if tail[0].Name == "hello" {
		t.Fatalf("Last-Event-ID replayed hello: %v", eventNames(tail))
	}
	if code, _ := f.do(t, http.MethodPost, "pi/native-login/respond", map[string]any{"attempt": attempt, "prompt_id": "p1", "value": "x"}); code != 409 {
		t.Fatalf("respond after done = %d, want 409", code)
	}
	if f.d.piNative.isRunning() {
		t.Fatal("controller still running after done")
	}
}

func mustSlotDir(t *testing.T, f *nativeFixture, slotID string) string {
	t.Helper()
	dir, ok := f.d.piSlotDir(slotID)
	if !ok {
		t.Fatalf("slot %s has no dir", slotID)
	}
	return dir
}

func TestPiNativeOAuthManualCodeAutoDismiss(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "oauth", true)
	attempt := f.start(t, map[string]any{"provider": "anthropic", "method": "oauth"})
	ch := f.events(t, attempt, "")
	evs := until(t, ch, "prompt")
	att, _ := f.d.piNative.byID(attempt)
	if err := att.writeFrame(map[string]any{"fixture": "callback"}); err != nil {
		t.Fatal(err)
	}
	evs = append(evs, until(t, ch, "done")...)
	if got := strings.Join(eventNames(evs), ","); got != "hello,auth_url,prompt,prompt_cancel,progress,done" {
		t.Fatalf("events = %s", got)
	}
	if u := evs[1].Data["url"]; u != "https://example.test/auth?x=1&y=2" {
		t.Fatalf("auth_url mangled: %v", u)
	}
	if evs[2].Data["kind"] != "manual_code" || evs[3].Data["prompt_id"] != "p1" {
		t.Fatalf("manual_code/prompt_cancel = %v / %v", evs[2].Data, evs[3].Data)
	}
	if code, out := f.do(t, http.MethodPost, "pi/native-login/respond", map[string]any{"attempt": attempt, "prompt_id": "p1", "value": "late"}); code != 409 {
		t.Fatalf("respond after prompt_cancel = %d %v", code, out)
	}
}

func TestPiNativeRespondValidation(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "multi", true)
	attempt := f.start(t, map[string]any{"provider": "github-copilot", "method": "oauth"})
	ch := f.events(t, attempt, "")
	evs := until(t, ch, "prompt")
	opts, _ := evs[len(evs)-1].Data["options"].([]any)
	if len(opts) != 2 || opts[0].(map[string]any)["description"] != "paste" {
		t.Fatalf("select options = %v", evs[len(evs)-1].Data)
	}
	post := func(prompt string, value any) (int, string) {
		code, out := f.do(t, http.MethodPost, "pi/native-login/respond", map[string]any{"attempt": attempt, "prompt_id": prompt, "value": value})
		s, _ := out["error"].(string)
		return code, s
	}
	for name, tc := range map[string]struct {
		prompt string
		value  any
		want   int
		err    string
	}{
		"not an option": {"p1", "other", 400, "invalid_value"},
		"newline":       {"p1", "bearer\n", 400, "invalid_value"},
		"nul":           {"p1", "a\x00b", 400, "invalid_value"},
		"cr":            {"p1", "a\rb", 400, "invalid_value"},
		"too large":     {"p1", strings.Repeat("a", 8<<10+1), 400, "invalid_value"},
		"null":          {"p1", nil, 400, "invalid_value"},
		"wrong prompt":  {"p9", "bearer", 409, "prompt_not_active"},
	} {
		if code, e := post(tc.prompt, tc.value); code != tc.want || e != tc.err {
			t.Errorf("%s: got %d %q, want %d %q", name, code, e, tc.want, tc.err)
		}
	}
	if code, out := f.do(t, http.MethodPost, "pi/native-login/respond", map[string]any{"attempt": "ghost", "prompt_id": "p1", "value": "x"}); code != 404 {
		t.Errorf("unknown attempt = %d %v", code, out)
	}
	if code, e := post("p1", "bearer"); code != 200 {
		t.Fatalf("valid select = %d %s", code, e)
	}
	evs = until(t, ch, "prompt")
	if evs[len(evs)-1].Data["prompt_id"] != "p2" || evs[len(evs)-1].Data["placeholder"] != "blank for github.com" {
		t.Fatalf("text prompt = %v", evs[len(evs)-1].Data)
	}
	// An empty text submit is allowed (blank enterprise URL, credential chain).
	if code, e := post("p2", ""); code != 200 {
		t.Fatalf("empty text = %d %s", code, e)
	}
	evs = until(t, ch, "done")
	var progress string
	for _, ev := range evs {
		if ev.Name == "progress" {
			progress, _ = ev.Data["message"].(string)
		}
	}
	if progress != `sel=bearer text=""` {
		t.Fatalf("child saw %q", progress)
	}
}

func TestPiNativeSecretRejectsEmpty(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "apikey", true)
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key"})
	until(t, f.events(t, attempt, ""), "prompt")
	if code, out := f.do(t, http.MethodPost, "pi/native-login/respond", map[string]any{"attempt": attempt, "prompt_id": "p1", "value": ""}); code != 400 {
		t.Fatalf("empty secret = %d %v", code, out)
	}
	f.do(t, http.MethodPost, "pi/native-login/cancel", map[string]any{"attempt": attempt})
}

func TestPiNativeURLSanitization(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "links", true)
	attempt := f.start(t, map[string]any{"provider": "github-copilot", "method": "oauth"})
	evs := until(t, f.events(t, attempt, ""), "done")
	var device, info nativeSSEEvent
	for _, ev := range evs {
		switch ev.Name {
		case "device_code":
			device = ev
		case "info":
			info = ev
		}
	}
	if device.Data["userCode"] != "ABCD-1234" || device.Data["verificationUri"] != "https://example.test/device" {
		t.Fatalf("device_code = %v", device.Data)
	}
	if _, ok := device.Data["verificationUriComplete"]; ok {
		t.Fatalf("javascript: verificationUriComplete was not dropped: %v", device.Data)
	}
	links, _ := info.Data["links"].([]any)
	if len(links) != 1 || links[0].(map[string]any)["url"] != "https://docs.example.test/a" {
		t.Fatalf("info links = %v", info.Data["links"])
	}
	for _, ev := range evs {
		for _, bad := range []string{"javascript:", "file:", "data:", "ftp:"} {
			if strings.Contains(ev.Raw, bad) {
				t.Errorf("%s event kept %s: %s", ev.Name, bad, ev.Raw)
			}
		}
	}
}

func TestPiNativeSanitizeHelpers(t *testing.T) {
	for _, ok := range []string{"http://a.test/x", "https://a.test/p?q=1&r=%20#f", "HTTPS://A.test"} {
		if got, good := sanitizePiURL(ok); !good || got != ok {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "javascript:alert(1)", "file:///etc/passwd", "ftp://a.test", "//a.test", "https://", "https://a.test/ x",
		"https://a.test/\x00", "https://a.test/a\nb", "vbscript:x", strings.Repeat("a", 5000)} {
		if _, good := sanitizePiURL(bad); good {
			t.Errorf("%q accepted", bad)
		}
	}
	if got := cleanPiText("a\x00b\x1bc\nd\u007f", 100); got != "a b c\nd " {
		t.Errorf("cleanPiText = %q", got)
	}
	if got := cleanPiText(strings.Repeat("é", 50), 10); len([]rune(got)) != 10 {
		t.Errorf("cleanPiText length = %d", len([]rune(got)))
	}
}

func TestPiNativeUnsafeAuthURLFailsAndCleansUp(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "unsafe", true)
	attempt := f.start(t, map[string]any{"provider": "anthropic", "method": "oauth"})
	evs := until(t, f.events(t, attempt, ""), "error")
	if evs[len(evs)-1].Data["code"] != "unsafe_url" {
		t.Fatalf("error = %v", evs[len(evs)-1].Data)
	}
	if got := f.managedDirs(t); len(got) != 0 {
		t.Fatalf("staging dir not removed: %v", got)
	}
	if n := len(f.reg.Slots(piRPCHarnessName)); n != 1 {
		t.Fatalf("a failed login registered a slot: %d slots", n)
	}
}

func TestPiNativeExitWithoutDoneIsFailure(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "silent", true)
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key"})
	evs := until(t, f.events(t, attempt, ""), "error")
	if evs[len(evs)-1].Data["code"] != "login_exited" {
		t.Fatalf("error = %v", evs[len(evs)-1].Data)
	}
	if len(f.reg.Slots(piRPCHarnessName)) != 1 || len(f.managedDirs(t)) != 0 {
		t.Fatal("exit 0 without a done frame must not register or keep a slot")
	}
}

func TestPiNativeCancelKillsChildAndCleans(t *testing.T) {
	f := newNativeFixture(t, "block", true)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WS_DESKTOP_ELECTRON_BINARY", exe)
	t.Setenv("WS_HOSTED_SESSION", "parent")
	t.Setenv("WS_MCP_SESSION_TOKEN", "parent")
	t.Setenv("WS_PI_LOGIN_METHOD", "api_key")
	t.Setenv("PI_CODING_AGENT_DIR", "parent")
	t.Setenv("PI_OFFLINE", "1")
	t.Setenv("NODE_OPTIONS", "parent")
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "oauth", "label": "Cancelme"})
	ch := f.events(t, attempt, "")
	until(t, ch, "prompt")
	att, running := f.d.piNative.byID(attempt)
	if att == nil || !running {
		t.Fatal("attempt not active")
	}
	// The bundled OpenAI bridge derives its device ID from this exact directory.
	dir := filepath.Join(f.d.dir, "slots", piRPCHarnessName, att.slotID)
	st := f.d.piRuntime.Status()
	if !st.Electron || att.cmd.Path != exe || att.cmd.Dir != dir || att.cmd.Args[2] != st.EntryPath {
		t.Fatalf("unexpected native SDK invocation: %q in %q", att.cmd.Args, att.cmd.Dir)
	}
	want := map[string]string{"PI_CODING_AGENT_DIR": dir, "WS_PI_LOGIN_PROVIDER": "openai", "WS_PI_LOGIN_ACTION": "login", "WS_PI_LOGIN_METHOD": "oauth", "ELECTRON_RUN_AS_NODE": "1"}
	for _, pair := range att.cmd.Env {
		key, value, _ := strings.Cut(pair, "=")
		switch key {
		case "WS_HOSTED_SESSION", "WS_MCP_SESSION_TOKEN", "PI_OFFLINE", "NODE_OPTIONS", "WS_DESKTOP_ELECTRON_BINARY":
			t.Fatalf("leaked %s", key)
		}
		if expected, ok := want[key]; ok && value == expected {
			delete(want, key)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing native environment: %v", want)
	}
	code, out := f.do(t, http.MethodPost, "pi/native-login/cancel", map[string]any{"attempt": attempt})
	if code != 200 || out["state"] != "cancelled" {
		t.Fatalf("cancel = %d %v", code, out)
	}
	evs := until(t, ch, "cancelled")
	if evs[len(evs)-1].Name != "cancelled" {
		t.Fatalf("events = %v", eventNames(evs))
	}
	wstestutil.WaitSignal(t, "native child exited", att.exited)
	if len(f.managedDirs(t)) != 0 || len(f.reg.Slots(piRPCHarnessName)) != 1 {
		t.Fatal("cancel must discard the staging dir and register nothing")
	}
	if code, out := f.do(t, http.MethodPost, "pi/native-login/cancel", map[string]any{"attempt": attempt}); code != 200 || out["state"] != "cancelled" {
		t.Fatalf("repeat cancel = %d %v", code, out)
	}
	if code, _ := f.do(t, http.MethodPost, "pi/native-login/cancel", map[string]any{"attempt": "ghost"}); code != 404 {
		t.Fatalf("unknown cancel = %d", code)
	}
	if f.d.piNative.isRunning() {
		t.Fatal("controller still running after cancel")
	}
	// A new attempt can start immediately.
	next := f.start(t, map[string]any{"provider": "openai", "method": "api_key"})
	f.do(t, http.MethodPost, "pi/native-login/cancel", map[string]any{"attempt": next})
}

func TestPiNativeDaemonStopTerminatesChild(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "block", true)
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key"})
	ch := f.events(t, attempt, "")
	until(t, ch, "prompt")
	att, _ := f.d.piNative.byID(attempt)
	f.d.piNative.stop(f.d)
	wstestutil.WaitSignal(t, "native child exited", att.exited)
	evs := until(t, ch, "cancelled")
	if evs[len(evs)-1].Data["reason"] != "daemon_closed" {
		t.Fatalf("cancelled = %v", evs[len(evs)-1].Data)
	}
	if code, out := f.do(t, http.MethodPost, "pi/native-login/start", map[string]any{"provider": "openai", "method": "api_key"}); code == 200 {
		t.Fatalf("start after stop = %d %v", code, out)
	}
}

func TestPiNativeIdleTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "block", true)
	f.d.piNative.idleTimeout = 300 * time.Millisecond
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key"})
	evs := until(t, f.events(t, attempt, ""), "error")
	if evs[len(evs)-1].Data["code"] != "idle_timeout" {
		t.Fatalf("error = %v", evs[len(evs)-1].Data)
	}
}

func TestPiNativeMaxTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "block", true)
	f.d.piNative.maxTimeout = 300 * time.Millisecond
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key"})
	evs := until(t, f.events(t, attempt, ""), "error")
	if evs[len(evs)-1].Data["code"] != "timed_out" {
		t.Fatalf("error = %v", evs[len(evs)-1].Data)
	}
}

func TestPiNativeEnvironmentScrubbed(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	t.Setenv("ANTHROPIC_API_KEY", "ambient-secret")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "ambient-secret")
	t.Setenv("DEEPSEEK_API_KEY", "ambient-secret")
	t.Setenv("OPENAI_API_KEY", "ambient-secret")
	t.Setenv("PI_CODING_AGENT_DIR", "/should/be/overridden")
	f := newNativeFixture(t, "env", true)
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key"})
	evs := until(t, f.events(t, attempt, ""), "done")
	var msg string
	for _, ev := range evs {
		if ev.Name == "progress" {
			msg, _ = ev.Data["message"].(string)
		}
	}
	if !strings.HasPrefix(msg, "anthropic=false aws=false deepseek=false openai=false path=true dir=") {
		t.Fatalf("child env = %q", msg)
	}
	if strings.Contains(msg, "/should/be/overridden") || !strings.HasSuffix(msg, "action=login method=api_key") {
		t.Fatalf("child env = %q", msg)
	}

	env := piNativeEnv(piNativeSpec{action: "login", provider: "x", method: "oauth", dir: "/tmp/slot/"})
	if env["PI_CODING_AGENT_DIR"] != filepath.Clean("/tmp/slot/") || env["WS_PI_LOGIN_PROVIDER"] != "x" {
		t.Fatalf("env = %v", env)
	}
	for k := range env {
		up := strings.ToUpper(k)
		if strings.Contains(up, "KEY") || strings.Contains(up, "SECRET") || strings.Contains(up, "TOKEN") {
			t.Errorf("secret-looking variable %s survived the scrub", k)
		}
	}
	for _, k := range []string{"AWS_ACCESS_KEY_ID", "GITHUB_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"} {
		if piNativeEnvAllowed(k) {
			t.Errorf("%s must not be allowed", k)
		}
	}
	for _, k := range []string{"PATH", "SYSTEMROOT", "PROGRAMFILES(X86)", "LC_ALL", "SSL_CERT_FILE", "HTTPS_PROXY"} {
		if !piNativeEnvAllowed(k) {
			t.Errorf("%s must be allowed", k)
		}
	}
}

func TestPiNativeExistingSlotLoginKeepsSlot(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "apikey", true)
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key", "slot_id": "default"})
	ch := f.events(t, attempt, "")
	head := until(t, ch, "prompt")
	f.do(t, http.MethodPost, "pi/native-login/respond", map[string]any{"attempt": attempt, "prompt_id": "p1", "value": "k1"})
	evs := until(t, ch, "done")
	if evs[len(evs)-1].Data["slot_id"] != "default" || head[0].Data["existing"] != true {
		t.Fatalf("events = %v / %v", head, evs)
	}
	if len(f.reg.Slots(piRPCHarnessName)) != 1 || len(f.managedDirs(t)) != 0 {
		t.Fatal("an existing-slot login must not create staging dirs or slots")
	}
	// status shows the stored providers for the default slot.
	var st accountStatus
	f.d.populatePiAccountStatus(&st)
	got := st.Slots[piRPCHarnessName][0].PiProviders
	if len(got) != 1 || got[0].ID != "openai" || got[0].Type != "api_key" {
		t.Fatalf("status pi_providers = %+v", got)
	}
}

func TestPiNativeLogout(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "apikey", true)
	dir := mustSlotDir(t, f, "default")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	piNativeHelperWriteAuth(dir, "openai", map[string]any{"type": "api_key", "key": "k1"})
	piNativeHelperWriteAuth(dir, "anthropic", map[string]any{"type": "oauth", "access": "a"})

	code, out := f.do(t, http.MethodPost, "pi/native-login/logout", map[string]any{"slot_id": "default", "provider": "openai"})
	if code != 200 || out["ok"] != true || out["slot_id"] != "default" {
		t.Fatalf("logout = %d %v", code, out)
	}
	provs, _ := out["providers"].([]any)
	if len(provs) != 1 || provs[0].(map[string]any)["id"] != "anthropic" {
		t.Fatalf("providers after logout = %v", out["providers"])
	}
	if _, ok := f.reg.ResolveSlot(piRPCHarnessName, "default"); !ok && len(f.reg.Slots(piRPCHarnessName)) != 1 {
		t.Fatal("logout must never delete the slot")
	}
	for body, want := range map[string]int{
		`{"slot_id":"default","provider":"../x"}`: 400,
		`{"slot_id":"ghost","provider":"openai"}`: 404,
	} {
		var m map[string]any
		_ = json.Unmarshal([]byte(body), &m)
		if code, out := f.do(t, http.MethodPost, "pi/native-login/logout", m); code != want {
			t.Errorf("%s = %d %v, want %d", body, code, out, want)
		}
	}
}

func TestPiNativeLogoutTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "logout-hang", true)
	dir := mustSlotDir(t, f, "default")
	_ = os.MkdirAll(dir, 0o700)
	piNativeHelperWriteAuth(dir, "openai", map[string]any{"type": "api_key", "key": "k1"})
	ctx, cancel := wstestutil.ShortTimeoutContext(t, time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, f.srv.URL+"/api/account/pi/native-login/logout",
		strings.NewReader(`{"slot_id":"default","provider":"openai"}`))
	req.Header.Set("Origin", f.srv.URL)
	// Cancel the request early: the bridge child must not outlive it.
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Fatalf("expected the hung logout to outlast the client timeout: %d %s", resp.StatusCode, raw)
	}
	if ctx.Err() == nil {
		t.Fatalf("logout failed before cancellation: %v", err)
	}
	wstestutil.Wait(t, "logout slot released", func() (bool, string) {
		return !f.d.piNative.isRunning(), "logout still running"
	})
}

func TestPiNativeNativeAndPTYMutualExclusion(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	f := newNativeFixture(t, "block", true)
	f.d.piLogin.mu.Lock()
	f.d.piLogin.starting = true
	f.d.piLogin.mu.Unlock()
	if code, out := f.do(t, http.MethodPost, "pi/native-login/start", map[string]any{"provider": "openai", "method": "api_key"}); code != 409 || out["error"] != "login_in_progress" {
		t.Fatalf("start during PTY login = %d %v", code, out)
	}
	f.d.piLogin.mu.Lock()
	f.d.piLogin.starting = false
	f.d.piLogin.mu.Unlock()
	attempt := f.start(t, map[string]any{"provider": "openai", "method": "api_key"})
	if !f.d.piNative.isRunning() {
		t.Fatal("native login did not start after PTY release")
	}
	f.do(t, http.MethodPost, "pi/native-login/cancel", map[string]any{"attempt": attempt})
}

func TestPiNativeSDKAPIKeyLoginAndLogout(t *testing.T) {
	f := newNativeFixture(t, "apikey", true)
	const secret = "sk-ws-smoke-0123456789"
	attempt := f.start(t, map[string]any{"provider": "deepseek", "method": "api_key", "label": "Smoke"})
	ch := f.events(t, attempt, "")
	evs := until(t, ch, "prompt")
	prompt := evs[len(evs)-1].Data
	if prompt["kind"] != "secret" {
		t.Fatalf("SDK prompt = %v", prompt)
	}
	if code, out := f.do(t, http.MethodPost, "pi/native-login/respond", map[string]any{"attempt": attempt, "prompt_id": prompt["prompt_id"], "value": secret}); code != 200 {
		t.Fatalf("respond = %d %v", code, out)
	}
	done := until(t, ch, "done")
	last := done[len(done)-1]
	slotID, _ := last.Data["slot_id"].(string)
	if slotID == "" {
		t.Fatalf("done = %v", last.Data)
	}
	dir := mustSlotDir(t, f, slotID)
	raw, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil || !strings.Contains(string(raw), "deepseek") {
		t.Fatalf("Pi did not persist auth.json: %v %s", err, raw)
	}
	for _, ev := range done {
		if strings.Contains(ev.Raw, secret) {
			t.Fatalf("secret leaked via SSE: %s", ev.Raw)
		}
	}
	if strings.Contains(f.log.String(), secret) {
		t.Fatal("secret leaked into the daemon log")
	}

	code, out := f.do(t, http.MethodPost, "pi/native-login/logout", map[string]any{"slot_id": slotID, "provider": "deepseek"})
	if code != 200 {
		t.Fatalf("logout = %d %v", code, out)
	}
	if provs, _ := out["providers"].([]any); len(provs) != 0 {
		t.Fatalf("providers after logout = %v", out["providers"])
	}
	if got, _ := wscred.ReadPiSlotProviders(dir); len(got) != 0 {
		t.Fatalf("auth.json still lists %v", got)
	}
	if _, ok := f.reg.ResolveSlot(piRPCHarnessName, slotID); !ok {
		t.Fatal("logout deleted the slot record")
	}
}
