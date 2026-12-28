//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// httpAuthCaptureAgents keeps each lead's slot grants in
// memory, so grants made in the browser are checked on the server side.
type httpAuthCaptureAgents struct {
	permUIStubAgents
	mu     sync.Mutex
	valid  func(string) bool
	grants map[string][]string
	purged []string
}

func (*httpAuthCaptureAgents) SessionMeta(replyID string) (AgentSessionMeta, bool) {
	if replyID != "livesession" && replyID != "boardsession" {
		return AgentSessionMeta{}, false
	}
	return AgentSessionMeta{Hosted: true, HasProcess: true, SafeStop: true, WhiteboardOnlyRev: 1, UserMessagePreRouterRev: 1}, true
}

func (a *httpAuthCaptureAgents) SetCurlSlotValidator(valid func(string) bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.valid = valid
}

func (a *httpAuthCaptureAgents) PurgeCurlSlot(slot string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.purged = append(a.purged, slot)
	for id, held := range a.grants {
		a.grants[id] = slices.DeleteFunc(held, func(s string) bool { return s == slot })
	}
	return nil
}

func (a *httpAuthCaptureAgents) GrantCurlSlot(id, slot string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !slices.Contains(a.grants[id], slot) {
		a.grants[id] = append(a.grants[id], slot)
	}
	return nil
}

func (a *httpAuthCaptureAgents) state(id string) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return map[string]any{
		"id": id, "lead": true, "is_child": false, "backend": "claude", "model": "claude-opus-4-7", "effort": "high",
		"permission_mode": "auto", "active_mode": "auto", "permission_level": "workdir-write",
		"permission_source": "explicit", "permission_enforcement": "partial",
		"can_control": true, "status": "idle", "process": true, "safe_stop": true,
		"whiteboard_only": false, "whiteboard_only_rev": 1, "user_message_pre_router_rev": 1,
		"ext_chat_access": []string{}, "ext_chat_access_effective": []string{},
		"curl_slot_grants": append([]string{}, a.grants[id]...),
	}
}

func (a *httpAuthCaptureAgents) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, sub, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/agents/"), "/")
		if _, ok := a.SessionMeta(id); !ok {
			http.NotFound(w, r)
			return
		}
		switch {
		case r.Method == http.MethodGet && sub == "":
		case r.Method == http.MethodPost && sub == "settings":
			var body struct {
				Grants *[]string `json:"curl_slot_grants"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
				return
			}
			a.mu.Lock()
			valid, held := a.valid, slices.Clone(a.grants[id])
			a.mu.Unlock()
			if body.Grants != nil {
				for _, slot := range *body.Grants {
					if !slices.Contains(held, slot) && !valid(slot) {
						writeJSON(w, http.StatusBadRequest, map[string]string{"error": "slot not grantable"})
						return
					}
				}
			}
			a.mu.Lock()
			if body.Grants != nil {
				a.grants[id] = slices.Clone(*body.Grants)
			}
			a.mu.Unlock()
		default:
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, a.state(id))
	})
}

// TestHTTPAuthCaptureBrowser drives the HTTP auth surfaces (Settings Account,
// store, registration modal, lead request cards, session slot grants) with
// real clicks in headless Chromium against an in-process fixture daemon. The
// slot store uses a fixed test keyring, the forge is fake, and the built-in
// GitHub client ID is injected empty, so github.com device sign-in must show
// its disabled state whatever value ships. WS_HTTP_AUTH_CAPTURE_SHOTS=<abs
// dir> also saves side-by-side sheets against the approved mockup.
func TestHTTPAuthCaptureBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_HTTP_AUTH_CAPTURE_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_HTTP_AUTH_CAPTURE_SHOTS must be absolute")
	}
	mockup, err := filepath.Abs("../../../ai-docs/assets/mockups/261225/curl-auth-store-secret-modal/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if h, err := os.UserHomeDir(); err == nil {
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(h, "Library", "Caches", "ms-playwright"))
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()

	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{{Key: "workflow.lang", Type: "string"}})
	if err != nil {
		t.Fatal(err)
	}
	account := &openRouterKeyTestStore{Store: wscred.NewStore(filepath.Join(t.TempDir(), "auth", wscred.FileName))}
	agents := &httpAuthCaptureAgents{grants: map[string][]string{}}
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port, o.LAN, o.bindHost = 0, false, "127.0.0.1"
		o.Agents = agents
		// Mount Account without exposing the store's network usage probes.
		o.credentialSource = struct{ browserCredentialStore }{account}
		o.Worktrees = permUIWorktrees{}
		o.Config = &ConfigBackend{
			Catalog: catalog, Options: wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()},
			LoadCompanion: func() (CompanionConfig, error) { return CompanionConfig{}, nil },
			Session: func(Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool) {
				return wsconfigservice.SessionLayer{Effective: map[string]string{}}, nil, "", true
			},
		}
	})
	now := time.Now()
	for id, label := range map[string]string{"livesession": "메인", "boardsession": "리서치"} {
		reg, ok := f.d.Index().Session(id)
		if !ok {
			t.Fatalf("%s missing from fixture", id)
		}
		reg.Hosted = true
		if err := WriteRegistration(f.dir, reg.Registration); err != nil {
			t.Fatal(err)
		}
		if err := f.d.setSessionLabel(id, label); err != nil {
			t.Fatal(err)
		}
		writeSnapshot(t, f.dir, id, liveSnap(now, wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	}
	f.d.Index().Refresh()
	wstestutil.Wait(t, "the hosted lead sessions to be indexed", func() (bool, string) {
		live, ok1 := f.d.Index().Session("livesession")
		board, ok2 := f.d.Index().Session("boardsession")
		return ok1 && ok2 && live.Hosted && board.Hosted, ""
	})

	// Synthetic secrets only: "typed" ones are entered in the browser,
	// "held" ones must never reach it.
	typed, held := map[string]string{}, map[string]string{}
	for _, k := range []string{"bearer", "github_pat", "gitlab_pat", "linear", "lan", "recovered", "pkce_code"} {
		typed[k] = httpAuthSecret(t, "")
	}
	for _, k := range []string{"seed", "account", "device_code", "ghe_access", "gitlab_access", "gitlab_refresh"} {
		held[k] = httpAuthSecret(t, "")
	}

	authDir := filepath.Join(wstestutil.CanonicalTempDir(t), "auth")
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyring, _ := wssecret.OpenWithProtector(authDir, wssecret.MachineProtector(wssecret.ProtectorMachineID,
		func() string { return "0123456789abcdef0123456789abcdef" }))
	if keyring == nil {
		t.Fatal("no keyring handle")
	}
	port := f.d.Endpoint().Port
	store := wshttpauth.NewWithKeyring(authDir, port, agents.PurgeCurlSlot, keyring)
	forge := &httpAuthOAuthForge{}
	if _, err := account.Apply(wscred.Change{Op: wscred.OpSet, Provider: wscred.ProviderOpenRouter, APIKey: wscred.NewSecret(held["account"])}); err != nil {
		t.Fatal(err)
	}
	keyGeneration := account.OpenRouterKeyGeneration()
	f.d.httpAuth = newHTTPAuth(store, account, port, forge.network(), nil)
	agents.SetCurlSlotValidator(f.d.httpAuth.explicitGrantable)
	approved := make(chan struct{})
	approve := sync.OnceFunc(func() { close(approved) })
	f.d.httpAuthOAuth.clientID = func() string { return "" }
	f.d.httpAuthOAuth.wait = func(ctx context.Context, _ time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-approved:
			return nil
		}
	}
	forge.setReply(func(c httpAuthOAuthForgeCall, _ int) (int, string) {
		switch c.host + c.path {
		case "ghe.example.test/login/device/code":
			return http.StatusOK, `{"device_code":"` + held["device_code"] + `","user_code":"WDJB-MJHT","verification_uri":"https://ghe.example.test/login/device","expires_in":900,"interval":1}`
		case "ghe.example.test/login/oauth/access_token":
			return http.StatusOK, `{"access_token":"` + held["ghe_access"] + `","token_type":"bearer","scope":"repo,read:org"}`
		case "gitlab.example.test/oauth/token":
			if c.form.Get("code") == typed["pkce_code"] && c.form.Get("client_id") == "gl-app" {
				return http.StatusOK, `{"access_token":"` + held["gitlab_access"] + `","refresh_token":"` + held["gitlab_refresh"] + `","token_type":"Bearer","expires_in":7200}`
			}
		}
		return http.StatusBadRequest, `{"error":"invalid_request"}`
	})

	// The store and the requests mirror the mockup's seed for fair pairs.
	seed := wscred.NewSecret(held["seed"])
	slotIDs := map[string]string{}
	add := func(key string, slot wshttpauth.Slot, m wshttpauth.Material) {
		t.Helper()
		if slot.Visibility == "" {
			slot.Visibility = wshttpauth.ExplicitGrant
		}
		if slot.GitHost != "" {
			provider := wshttpauth.ForgeGitHub
			if strings.HasPrefix(slot.GitHost, "gitlab") {
				provider = wshttpauth.ForgeGitLab
			}
			var err error
			if slot.TargetURL, slot.APIHost, err = wshttpauth.ForgeTarget(provider, slot.GitHost); err != nil {
				t.Fatal(err)
			}
		}
		saved, err := store.Save(slot, m)
		if err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
		slotIDs[key] = saved.ID
	}
	add("github", wshttpauth.Slot{Name: "default", GitHost: "github.com", Method: wshttpauth.Device, ClientID: "fixture-app",
		TokenEndpoint: "https://github.com/login/oauth/access_token", Scopes: []string{"repo", "read:org"}}, wshttpauth.Material{AccessToken: seed})
	add("release-bot", wshttpauth.Slot{Name: "release-bot", Alias: "gh-bot", GitHost: "github.com", Method: wshttpauth.Bearer}, wshttpauth.Material{Value: seed})
	add("corp-gitlab", wshttpauth.Slot{Name: "corp-gitlab", GitHost: "gitlab.corp.local", Method: wshttpauth.PKCE, ClientID: "fixture-gl",
		TokenEndpoint: "https://gitlab.corp.local/oauth/token", Scopes: []string{"api", "read_user"}, ExpiresAt: now.Add(110 * time.Minute)},
		wshttpauth.Material{AccessToken: seed, RefreshToken: seed})
	add("jira-prod", wshttpauth.Slot{Name: "jira-prod", Alias: "jira", TargetURL: "https://myorg.atlassian.net/", Method: wshttpauth.Basic},
		wshttpauth.Material{Username: wscred.NewSecret("svc-werkschaft"), Password: seed})
	add("local-dev", wshttpauth.Slot{Name: "local-dev", TargetURL: "http://127.0.0.1:8088/api", AllowHTTPPlaintext: true, Method: wshttpauth.Header, Field: "X-Dev-Key"},
		wshttpauth.Material{Value: seed})
	add("metrics-m2m", wshttpauth.Slot{Name: "metrics-m2m", Visibility: wshttpauth.DefaultShared, TargetURL: "https://metrics.corp.local/", Method: wshttpauth.ClientCredentials,
		TokenEndpoint: "https://auth.corp.local/oauth2/token", ClientID: "ws-metrics-reader", Scopes: []string{"metrics.read"}}, wshttpauth.Material{ClientSecret: seed})
	add("webhook-q", wshttpauth.Slot{Name: "webhook-q", TargetURL: "https://hooks.partner.example/", Method: wshttpauth.Query, Field: "api_key"},
		wshttpauth.Material{Value: seed})

	type leadRequest struct {
		from   string
		recipe HTTPAuthRecipe
	}
	recipes := map[string]leadRequest{
		"linear": {"livesession", HTTPAuthRecipe{TargetURL: "https://api.linear.app/graphql", Slot: "linear-ops", Alias: "linear", AuthMethod: wshttpauth.Bearer,
			Reason: "Linear 이슈 상태 조회 및 자동 분류 연동"}},
		"mutation": {"boardsession", HTTPAuthRecipe{TargetURL: "https://proxy.untrusted.example/github", Slot: "default", TargetSlotID: slotIDs["github"],
			AuthMethod: wshttpauth.Query, Field: "token",
			Reason: "GitHub API 레이트 리밋 회피를 위해 캐싱 프록시를 경유하도록 기존 GitHub 슬롯을 전환하고 싶습니다."}},
		"lan": {"boardsession", HTTPAuthRecipe{TargetURL: "http://192.168.10.25:9000/v1", Slot: "lan-staging", AuthMethod: wshttpauth.Header, Field: "X-Api-Key",
			Reason: "사내 스테이징 서버 헬스체크 및 회귀 검증 API 호출"}},
		"recovered": {"livesession", HTTPAuthRecipe{TargetURL: "https://api.notion.com/v1", Slot: "notion-docs", Alias: "notion", AuthMethod: wshttpauth.Bearer,
			Reason: "회의록 페이지를 주간 요약 문서로 자동 정리"}},
		"dropped": {"livesession", HTTPAuthRecipe{TargetURL: "https://sentry.corp.local/api/0", Slot: "sentry-ro", AuthMethod: wshttpauth.Bearer,
			Reason: "릴리스 이후 오류 이벤트 요약"}},
		"jira": {"boardsession", HTTPAuthRecipe{TargetURL: "https://myorg-jira.proxy.example/", Slot: "jira-prod", Alias: "jira", TargetSlotID: slotIDs["jira-prod"],
			AuthMethod: wshttpauth.Bearer, Reason: "Über einen Caching-Proxy auf Jira zugreifen, um die Abfragegeschwindigkeit deutlich zu verbessern"}},
	}
	var requestMu sync.Mutex
	requestIDs := map[string]string{}
	request := func(key string) (string, error) {
		r := recipes[key]
		got, err := f.d.RequestHTTPAuthSecret(r.from, r.recipe)
		requestMu.Lock()
		requestIDs[key] = got.RequestID
		requestMu.Unlock()
		return got.RequestID, err
	}
	for _, key := range []string{"lan", "mutation", "linear"} {
		if _, err := request(key); err != nil {
			t.Fatalf("request %s: %v", key, err)
		}
	}

	// The control server is the test's own side channel, never the page's.
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/seed":
			requestMu.Lock()
			defer requestMu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"typed": typed, "held": held, "slots": slotIDs, "requests": requestIDs})
		case "/state":
			slots, err := store.List()
			pending, perr := f.d.PendingHTTPAuthProposals()
			if err != nil || perr != nil {
				http.Error(w, "state unavailable", http.StatusInternalServerError)
				return
			}
			agents.mu.Lock()
			defer agents.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"slots": slots, "pending": pending, "grants": agents.grants, "purged": agents.purged})
		case "/request":
			key := r.URL.Query().Get("key")
			id, err := request(key)
			if err == nil && r.URL.Query().Get("interrupt") != "" {
				// A save that reports no valid method is the store's
				// crash-window shape: still pending, marked interrupted.
				if _, derr := f.d.DecideHTTPAuthProposal(id, func(HTTPAuthProposal) (string, error) { return "magic", nil }); derr == nil {
					http.Error(w, "interrupted save was accepted", http.StatusInternalServerError)
					return
				}
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, map[string]string{"id": id})
		case "/approve":
			approve()
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer control.Close()

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/http-auth-capture.browser.cjs", f.base, control.URL, mockup, shots)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	secrets := map[string]string{}
	for _, m := range []map[string]string{typed, held} {
		for k, v := range m {
			secrets[k] = v
		}
	}
	text := string(out)
	for k, v := range secrets {
		if strings.Contains(text, v) {
			t.Errorf("browser script output holds the %s secret", k)
			text = strings.ReplaceAll(text, v, "[redacted]")
		}
	}
	t.Log(text)
	if err != nil {
		t.Fatalf("HTTP auth capture in Chromium: %v", err)
	}

	if configured, _, _, _ := account.OpenRouterUsageMeta(); !configured || account.OpenRouterKeyGeneration() != keyGeneration {
		t.Error("linking or unlinking changed the Account key")
	}
	// What the owner typed, and what the forge issued, is what was stored.
	slots, err := store.List()
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]wshttpauth.Slot{}
	for _, s := range slots {
		if s.Linked {
			t.Errorf("linked slot %s remains after deletion", s.ID)
		}
		if s.ID != slotIDs["github"] {
			byName[s.Name] = s
		}
	}
	for _, want := range []struct {
		slot, target, method, secret string
		read                         func(wshttpauth.Material) wscred.Secret
	}{
		{"direct-api", "https://api.direct.example/v1", wshttpauth.Bearer, typed["bearer"], func(m wshttpauth.Material) wscred.Secret { return m.Value }},
		{"gh-pat", "https://api.github.com/", wshttpauth.Bearer, typed["github_pat"], func(m wshttpauth.Material) wscred.Secret { return m.Value }},
		{"gl-pat", "https://gitlab.com/api/v4", wshttpauth.Header, typed["gitlab_pat"], func(m wshttpauth.Material) wscred.Secret { return m.Value }},
		{"ghe", "https://ghe.example.test/api/v3", wshttpauth.Device, held["ghe_access"], func(m wshttpauth.Material) wscred.Secret { return m.AccessToken }},
		{"gl-self", "https://gitlab.example.test/api/v4", wshttpauth.PKCE, held["gitlab_access"], func(m wshttpauth.Material) wscred.Secret { return m.AccessToken }},
		{"linear-ops", "https://api.linear.app/graphql", wshttpauth.Bearer, typed["linear"], func(m wshttpauth.Material) wscred.Secret { return m.Value }},
		{"lan-staging", "http://192.168.10.25:9000/v1", wshttpauth.Header, typed["lan"], func(m wshttpauth.Material) wscred.Secret { return m.Value }},
		{"notion-docs", "https://api.notion.com/v1", wshttpauth.Bearer, typed["recovered"], func(m wshttpauth.Material) wscred.Secret { return m.Value }},
	} {
		s := byName[want.slot]
		_, m, _, err := store.Lookup(s.ID)
		if err != nil || strings.TrimSuffix(s.TargetURL, "/") != strings.TrimSuffix(want.target, "/") || s.Method != want.method || want.read(m).Reveal() != want.secret {
			t.Errorf("stored %s: target %q method %q err %v (secret match %v)", want.slot, s.TargetURL, s.Method, err, err == nil && want.read(m).Reveal() == want.secret)
		}
	}
	if s, m, _, err := store.Lookup(slotIDs["github"]); err != nil || s.TargetURL != "https://api.github.com/" || s.Method != wshttpauth.Device || m.AccessToken.Reveal() != held["seed"] {
		t.Errorf("rejected mutation changed the slot: %+v %v", s, err)
	}
	calls, _ := forge.snapshot()
	for _, c := range calls {
		if c.host != "ghe.example.test" && c.host != "gitlab.example.test" {
			t.Errorf("unexpected forge call to %s%s", c.host, c.path)
		}
	}

	// The leads learn only the five safe outcome fields.
	outcomes := map[string]string{}
	for _, o := range append(waitHTTPAuthOutcomes(t, f.d, "livesession", 3), waitHTTPAuthOutcomes(t, f.d, "boardsession", 2)...) {
		outcomes[o.RequestID] = o.Status
	}
	for key, want := range map[string]string{"linear": HTTPAuthProposalSaved, "recovered": HTTPAuthProposalSaved, "lan": HTTPAuthProposalSaved,
		"mutation": HTTPAuthProposalCancelled, "dropped": HTTPAuthProposalCancelled} {
		if got := outcomes[requestIDs[key]]; got != want {
			t.Errorf("%s outcome = %q, want %q", key, got, want)
		}
	}

	// No secret is at rest in plaintext, in the store or the daemon state.
	for _, root := range []string{f.dir, authDir} {
		if err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for k, v := range secrets {
				if bytes.Contains(data, []byte(v)) {
					t.Errorf("%s holds the %s secret in plaintext", filepath.Base(path), k)
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}
