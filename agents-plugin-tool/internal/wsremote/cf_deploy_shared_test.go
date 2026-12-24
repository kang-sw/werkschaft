package wsremote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	cfremoterelay "github.com/kang-sw/devenv/deploy/cf-remote-relay"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
)

const sharedTestURL = "https://ws-remote-relay.example.workers.dev"

type sharedTestCommands struct {
	mu          sync.Mutex
	calls       []cfTestCall
	exists      atomic.Bool
	token       atomic.Value
	probeOutput string
	probeErr    error
	failSecret  atomic.Bool
}

func (*sharedTestCommands) LookPath(s string) (string, error) { return s, nil }
func (c *sharedTestCommands) Run(ctx context.Context, s CommandSpec, out func(string)) error {
	input := ""
	if s.Stdin != nil {
		b, err := io.ReadAll(s.Stdin)
		if err != nil {
			return err
		}
		input = string(b)
	}
	record := s
	record.Stdin = nil
	c.mu.Lock()
	c.calls = append(c.calls, cfTestCall{spec: record, input: input})
	c.mu.Unlock()
	switch strings.Join(s.Args[2:], " ") {
	case "login":
		out("Open https://dash.cloudflare.com/oauth2/auth?state=public")
	case "triggers deploy":
		if c.probeErr != nil {
			out(c.probeOutput)
			return c.probeErr
		}
		if !c.exists.Load() {
			out("Cloudflare API /workers/scripts/ws-remote-relay [code: 10007] script_not_found")
			return errors.New("absent")
		}
		out("Deployed triggers\n  " + sharedTestURL + "\n")
	case "deploy":
		if filepath.Base(s.Dir) != SharedCFWorkerName {
			return errors.New("wrong worker")
		}
		c.exists.Store(true)
		out("Uploaded ws-remote-relay\nPublished " + sharedTestURL + "\n")
	case "secret put ACCOUNT_BOOTSTRAP_TOKEN":
		if c.failSecret.Swap(false) {
			return errors.New("secret failed")
		}
		if !strings.HasSuffix(input, "\n") || len(strings.TrimSpace(input)) != 43 {
			return errors.New("invalid secret stdin")
		}
		c.token.Store(strings.TrimSpace(input))
		out(input) // Misbehaving CLI output must remain private.
	case "delete --force --name ws-remote-relay":
		c.exists.Store(false)
	default:
		return errors.New("unexpected shared command")
	}
	return ctx.Err()
}
func (c *sharedTestCommands) count(prefix string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, call := range c.calls {
		if strings.HasPrefix(strings.Join(call.spec.Args[2:], " "), prefix) {
			n++
		}
	}
	return n
}

type sharedTestFixture struct {
	runner         *CFDeployRunner
	manager        *AccountManager
	store          *BridgeStore
	commands       *sharedTestCommands
	server         *httptest.Server
	version        atomic.Int32
	healths        atomic.Int32
	bootstrapCalls atomic.Int32
	rejectFirst    atomic.Bool
	failBootstrap  atomic.Bool
	flipClaim      atomic.Bool
	sleeps         atomic.Int32
}

func sharedTestSetup(t *testing.T, exists, claimed, known bool) *sharedTestFixture {
	t.Helper()
	f := &sharedTestFixture{store: testBridgeStore(t), commands: &sharedTestCommands{}}
	f.commands.exists.Store(exists)
	f.commands.token.Store("")
	f.version.Store(BundledRelayVersion)
	relay, err := wsremoterelay.NewServer(wsremoterelay.Config{AccountBootstrapToken: "bootstrap-secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = relay.Close() })
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/health" {
			n := f.healths.Add(1)
			if !f.commands.exists.Load() {
				w.WriteHeader(404)
				return
			}
			rec := httptest.NewRecorder()
			relay.ServeHTTP(rec, r)
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Error(err)
				return
			}
			body["relay_version"] = f.version.Load()
			if f.flipClaim.Load() && n >= 2 {
				body["account_claimed"] = true
			}
			_ = json.NewEncoder(w).Encode(body)
			return
		}
		if r.URL.Path == "/v1/account/bootstrap" {
			n := f.bootstrapCalls.Add(1)
			if f.failBootstrap.Load() {
				w.WriteHeader(500)
				_, _ = io.WriteString(w, `{"error":"store_error"}`)
				return
			}
			if f.rejectFirst.Load() && n == 1 {
				w.WriteHeader(401)
				_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
				return
			}
			token := f.commands.token.Load().(string)
			if token != "" {
				if r.Header.Get("Authorization") != "Bearer "+token {
					w.WriteHeader(401)
					_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
					return
				}
				r = r.Clone(r.Context())
				r.Header.Set("Authorization", "Bearer bootstrap-secret")
			}
		}
		relay.ServeHTTP(w, r)
	}))
	t.Cleanup(f.server.Close)
	target, _ := url.Parse(f.server.URL)
	client := &http.Client{Transport: cfTestRoundTripper(func(r *http.Request) (*http.Response, error) {
		copyReq := r.Clone(r.Context())
		u := *r.URL
		u.Scheme, u.Host = target.Scheme, target.Host
		copyReq.URL = &u
		return http.DefaultTransport.RoundTrip(copyReq)
	})}
	if claimed {
		owner := accountTestManager(t, testBridgeStore(t), nil)
		if err := owner.Bootstrap(context.Background(), f.server.URL, "bootstrap-secret", "existing host"); err != nil {
			t.Fatal(err)
		}
		f.bootstrapCalls.Store(0)
	}
	if known {
		cfg := f.store.ServeConfig()
		cfg.RelayURL = "https://ws-remote-relay-12345678.example.workers.dev"
		if err := f.store.SetServeConfig(cfg); err != nil {
			t.Fatal(err)
		}
	}
	var nowMu sync.Mutex
	now := time.Unix(0, 0)
	nowFn := func() time.Time { nowMu.Lock(); defer nowMu.Unlock(); return now }
	sleep := func(ctx context.Context, d time.Duration) error {
		f.sleeps.Add(1)
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
		return ctx.Err()
	}
	f.manager, err = NewAccountManager(AccountOptions{Store: f.store, HTTPClient: client, Now: nowFn, Sleep: sleep})
	if err != nil {
		t.Fatal(err)
	}
	f.runner = NewCFDeployRunner(CFDeployOptions{Store: f.store, WorkDir: t.TempDir(), Commands: f.commands, HTTPClient: client, Now: nowFn, Sleep: sleep})
	t.Cleanup(func() { _ = f.runner.Close() })
	return f
}
func (f *sharedTestFixture) start(t *testing.T, finish bool) CFDeployStatus {
	t.Helper()
	initial, err := f.runner.StartShared("", "shared test", f.manager, finish)
	if err != nil {
		t.Fatal(err)
	}
	if initial.State != DeployRunning || initial.JobID == "" || initial.WorkerName != SharedCFWorkerName {
		t.Fatalf("initial=%+v", initial)
	}
	return cfTestFinished(t, f.runner)
}
func TestCFSharedExistingAndVersionPolicy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version int
		uploads int
		known   bool
	}{
		{"equal_known", BundledRelayVersion, 0, true},
		{"equal_probe", BundledRelayVersion, 0, false},
		{"newer_bundle", BundledRelayVersion - 1, 1, true},
		{"older_bundle", BundledRelayVersion + 1, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := sharedTestSetup(t, true, true, tc.known)
			f.version.Store(int32(tc.version))
			status := f.start(t, false)
			if status.State != DeploySucceeded {
				t.Fatalf("status=%+v", status)
			}
			if f.commands.count("secret") != 0 || f.commands.count("deploy") != tc.uploads {
				t.Fatalf("secret=%d uploads=%d", f.commands.count("secret"), f.commands.count("deploy"))
			}
			if f.manager.Status().State != "enrolling" || len(f.manager.Status().SAS) != 6 {
				t.Fatalf("account=%+v", f.manager.Status())
			}
			if tc.known && f.commands.count("triggers") != 0 {
				t.Fatal("known healthy relay invoked CLI discovery")
			}
			if !tc.known && f.commands.count("triggers") != 1 {
				t.Fatal("missing triggers discovery")
			}
			staged, err := os.ReadFile(filepath.Join(f.runner.opts.WorkDir, SharedCFWorkerName, "wrangler.toml"))
			if err != nil || !strings.HasPrefix(string(staged), `name = "ws-remote-relay"`) {
				t.Fatalf("staged name: %v", err)
			}
		})
	}
}
func TestCFSharedFreshBootstrapAndBackoff(t *testing.T) {
	f := sharedTestSetup(t, false, false, false)
	f.rejectFirst.Store(true)
	var mu sync.Mutex
	var steps []DeployStep
	f.runner.opts.OnProgress = func(s CFDeployStatus) { mu.Lock(); steps = append(steps, s.Step); mu.Unlock() }
	status := f.start(t, false)
	if status.State != DeploySucceeded {
		t.Fatalf("status=%+v", status)
	}
	if f.commands.count("deploy") != 1 || f.commands.count("secret put ACCOUNT_BOOTSTRAP_TOKEN") != 1 || f.commands.count("secret put HOST_TOKEN") != 0 {
		t.Fatal("fresh deployment command counts incorrect")
	}
	if f.bootstrapCalls.Load() != 2 || f.sleeps.Load() != 1 {
		t.Fatalf("bootstrap=%d sleeps=%d", f.bootstrapCalls.Load(), f.sleeps.Load())
	}
	if f.manager.Status().State != "member" || f.store.accountState().BootstrapToken != "" {
		t.Fatal("bootstrap did not finish")
	}
	public, _ := json.Marshal(status)
	token := f.commands.token.Load().(string)
	if token == "" || strings.Contains(string(public), token) {
		t.Fatal("secret output leaked")
	}
	mu.Lock()
	defer mu.Unlock()
	for _, want := range []DeployStep{DeployProbe, DeployUpload, DeploySecret, DeployBootstrap} {
		found := false
		for _, step := range steps {
			if step == want {
				found = true
			}
		}
		if !found {
			t.Errorf("missing progress step %s", want)
		}
	}
}
func TestCFSharedUnclaimedFinishSetupAndRetry(t *testing.T) {
	f := sharedTestSetup(t, true, false, true)
	status := f.start(t, false)
	if status.State != DeployFailed || status.Error == nil || status.Error.Code != "finish_setup_needed" {
		t.Fatalf("status=%+v", status)
	}
	if f.commands.count("secret") != 0 || f.manager.Status().State != "unclaimed" {
		t.Fatal("unclaimed directory silently claimed")
	}
	f.failBootstrap.Store(true)
	status = f.start(t, true)
	if status.State != DeployFailed || f.commands.count("secret") != 1 {
		t.Fatalf("finish status=%+v secret=%d", status, f.commands.count("secret"))
	}
	before := f.store.accountState()
	if before.BootstrapToken == "" || before.RootPub == "" {
		t.Fatal("bootstrap retry credential not persisted")
	}
	f.failBootstrap.Store(false)
	status = f.start(t, false)
	if status.State != DeploySucceeded || f.commands.count("secret") != 1 {
		t.Fatalf("retry rotated secret: %+v writes=%d", status, f.commands.count("secret"))
	}
	if f.manager.Status().AccountID != before.AccountID {
		t.Fatal("retry changed account")
	}
}
func TestCFSharedClaimRecheckNeverWritesSecret(t *testing.T) {
	f := sharedTestSetup(t, true, false, true)
	f.flipClaim.Store(true)
	// The health race is at the secret boundary. Returning a claimed-but-empty
	// identity makes Enroll fail closed, proving secret put was skipped even when
	// enrollment cannot complete.
	status := f.start(t, true)
	if f.healths.Load() < 2 || f.commands.count("secret") != 0 || status.State != DeployFailed {
		t.Fatalf("healths=%d secrets=%d status=%+v", f.healths.Load(), f.commands.count("secret"), status)
	}
}
func TestCFSharedAmbiguousProbeFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name, output string
		err          error
	}{
		{"auth", "Authentication failed", errors.New("auth")},
		{"missing_url", "Deployed triggers successfully", nil},
		{"npm404", "npm error code E404 registry.npmjs.org", errors.New("fetch")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := sharedTestSetup(t, true, false, false)
			if tc.err == nil {
				// A successful command with no URL needs a dedicated runner wrapper.
				f.commands.probeErr = errors.New("fixture intercept")
				f.commands.probeOutput = tc.output
				f.runner.opts.Commands = sharedProbeSuccess{f.commands}
			} else {
				f.commands.probeErr = tc.err
				f.commands.probeOutput = tc.output
			}
			status := f.start(t, false)
			if status.State != DeployFailed || status.Error.Code != "shared_probe_failed" {
				t.Fatalf("status=%+v", status)
			}
			if f.commands.count("deploy") != 0 || f.commands.count("secret") != 0 {
				t.Fatal("ambiguous probe mutated Worker")
			}
		})
	}
}

type sharedProbeSuccess struct{ *sharedTestCommands }

func (c sharedProbeSuccess) Run(ctx context.Context, s CommandSpec, out func(string)) error {
	if strings.Join(s.Args[2:], " ") == "triggers deploy" {
		out(c.probeOutput)
		return nil
	}
	return c.sharedTestCommands.Run(ctx, s, out)
}
func TestCFSharedTeardownAndExplicitDelete(t *testing.T) {
	ctx := context.Background()
	for _, member := range []bool{false, true} {
		t.Run(fmt.Sprint("member_", member), func(t *testing.T) {
			server := accountTestRelay(t, "", nil)
			owner := accountTestManager(t, testBridgeStore(t), nil)
			if err := owner.Bootstrap(ctx, server.URL, "bootstrap-secret", "owner"); err != nil {
				t.Fatal(err)
			}
			f := newBridgeTestFixture(t, true)
			commands := &sharedTestCommands{}
			f.opts.CFDeploy = CFDeployOptions{Commands: commands, WorkDir: t.TempDir(), Sleep: func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }}
			f.start()
			if err := f.bridge.Account().Enroll(ctx, server.URL, "leaving host"); err != nil {
				t.Fatal(err)
			}
			if member {
				nonApprover := false
				accountTestApprove(t, owner, f.bridge.Account(), &nonApprover)
				if err := f.bridge.Account().Sync(ctx); err != nil {
					t.Fatal(err)
				}
				_, err := f.bridge.TeardownCFWorker(ctx, "")
				var needs *AccountLeaveError
				if !errors.As(err, &needs) {
					t.Fatalf("nonapprover teardown=%v", err)
				}
			}
			if _, err := f.bridge.TeardownCFWorker(ctx, "", true); err != nil {
				t.Fatal(err)
			}
			if commands.count("delete") != 0 || f.bridge.Account().Status().State != "none" {
				t.Fatal("shared teardown deleted Worker")
			}
		})
	}
	f := sharedTestSetup(t, true, true, true)
	if err := f.store.SetCFDeployMetadata(CFDeployMetadata{WorkerName: SharedCFWorkerName}); err != nil {
		t.Fatal(err)
	}
	if err := f.runner.Teardown(ctx, "", nil); !errors.Is(err, ErrSharedConfirmationRequired) {
		t.Fatalf("legacy bypass=%v", err)
	}
	for _, confirm := range []string{"", "yes", "WS-remote-relay"} {
		if err := f.runner.DeleteSharedWorker(ctx, "", confirm); !errors.Is(err, ErrSharedConfirmationRequired) {
			t.Fatalf("confirm=%q err=%v", confirm, err)
		}
	}
	if f.commands.count("delete") != 0 {
		t.Fatal("delete ran without confirmation")
	}
	if err := f.runner.DeleteSharedWorker(ctx, "", SharedCFWorkerName); err != nil {
		t.Fatal(err)
	}
	if f.commands.count("delete") != 1 {
		t.Fatal("explicit shared deletion not invoked")
	}
}
func TestCFSharedBundledVersionAndNoTriggerTemplate(t *testing.T) {
	source, err := cfremoterelay.TemplateFS.ReadFile("src/worker.js")
	if err != nil {
		t.Fatal(err)
	}
	matches := regexp.MustCompile(`relay_version:\s*(\d+)`).FindSubmatch(source)
	if len(matches) != 2 {
		t.Fatal("template relay_version not found")
	}
	version, err := strconv.Atoi(string(matches[1]))
	if err != nil || version != BundledRelayVersion {
		t.Fatalf("template=%d bundled=%d error=%v", version, BundledRelayVersion, err)
	}
	config, err := cfremoterelay.TemplateFS.ReadFile("wrangler.toml")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(config), "[triggers]") || strings.Contains(string(config), "crons") {
		t.Fatal("triggers deploy discovery requires a template without cron triggers")
	}
}

func TestCFSharedRestartsBeforeBootstrapAndRecoversLostClaim(t *testing.T) {
	t.Run("secret_written_before_identity", func(t *testing.T) {
		f := sharedTestSetup(t, true, false, true)
		token := "persisted-bootstrap-secret"
		f.commands.token.Store(token)
		if err := f.manager.stageSharedBootstrap(sharedTestURL, token); err != nil {
			t.Fatal(err)
		}
		if err := f.manager.markSharedBootstrapInstalled(token); err != nil {
			t.Fatal(err)
		}
		status := f.start(t, false)
		if status.State != DeploySucceeded || f.commands.count("secret") != 0 || f.manager.Status().State != "member" {
			t.Fatalf("restart status=%+v secret writes=%d", status, f.commands.count("secret"))
		}
	})
	t.Run("lost_claim_response", func(t *testing.T) {
		f := sharedTestSetup(t, false, false, false)
		upstream := f.manager.opts.HTTPClient.Transport
		var lost atomic.Bool
		f.manager.opts.HTTPClient = &http.Client{Transport: cfTestRoundTripper(func(req *http.Request) (*http.Response, error) {
			resp, err := upstream.RoundTrip(req)
			if err == nil && req.URL.Path == "/v1/account/bootstrap" && !lost.Swap(true) {
				_ = resp.Body.Close()
				return nil, errors.New("lost response")
			}
			return resp, err
		})}
		status := f.start(t, false)
		if status.State != DeployFailed || f.store.accountState().BootstrapToken == "" {
			t.Fatal("lost claim not retained for recovery")
		}
		status = f.start(t, false)
		if status.State != DeploySucceeded || f.commands.count("secret") != 1 || f.manager.Status().State != "member" {
			t.Fatalf("lost claim recovery=%+v", status)
		}
	})
}
func TestCFSharedFinishOnClaimedNeverWritesSecret(t *testing.T) {
	f := sharedTestSetup(t, true, true, true)
	status := f.start(t, true)
	if status.State != DeploySucceeded || f.commands.count("secret") != 0 || f.commands.count("deploy") != 0 {
		t.Fatalf("claimed finish=%+v", status)
	}
}

func TestCFSharedDeleteKeepsItsCloudflareAccountSelection(t *testing.T) {
	f := sharedTestSetup(t, true, true, true)
	if err := f.store.SetCFDeployMetadata(CFDeployMetadata{AccountID: "legacy-account"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runner.StartShared("shared-account", "shared test", f.manager, false); err != nil {
		t.Fatal(err)
	}
	if status := cfTestFinished(t, f.runner); status.State != DeploySucceeded {
		t.Fatalf("start=%+v", status)
	}
	if err := f.runner.DeleteSharedWorker(context.Background(), "", SharedCFWorkerName); err != nil {
		t.Fatal(err)
	}
	f.commands.mu.Lock()
	call := f.commands.calls[len(f.commands.calls)-1]
	f.commands.mu.Unlock()
	if !strings.Contains(strings.Join(call.spec.Env, ";"), "CLOUDFLARE_ACCOUNT_ID=shared-account") {
		t.Fatal("shared deletion reused legacy CF account")
	}
	if f.store.CFDeployMetadata().AccountID != "legacy-account" {
		t.Fatal("legacy metadata overwritten")
	}
	// After restart no legacy account selection may leak into shared deletion;
	// Wrangler must resolve its signed-in account or refuse an ambiguous choice.
	restarted := NewCFDeployRunner(f.runner.opts)
	defer restarted.Close()
	if err := restarted.DeleteSharedWorker(context.Background(), "", SharedCFWorkerName); err != nil {
		t.Fatal(err)
	}
	f.commands.mu.Lock()
	call = f.commands.calls[len(f.commands.calls)-1]
	f.commands.mu.Unlock()
	for _, env := range call.spec.Env {
		if strings.Contains(env, "legacy-account") {
			t.Fatal("legacy CF account borrowed after restart")
		}
	}
}

func reopenAccountFixStore(t *testing.T, s *BridgeStore) *BridgeStore {
	t.Helper()
	var seq int
	var name, path string
	if err := s.conn.QueryRowContext(context.Background(), "PRAGMA database_list").Scan(&seq, &name, &path); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	return next
}

func TestCFSharedStagedSecretRetry(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(strconv.FormatBool(restart), func(t *testing.T) {
			f := sharedTestSetup(t, false, false, false)
			f.commands.failSecret.Store(true)
			if status := f.start(t, false); status.State != DeployFailed {
				t.Fatalf("first=%+v", status)
			}
			token := f.store.accountState().BootstrapToken
			if token == "" || f.store.accountState().BootstrapInstalled {
				t.Fatal("staging not retained")
			}
			if restart {
				f.store = reopenAccountFixStore(t, f.store)
				f.manager.opts.Store = f.store
				f.runner.opts.Store = f.store
			}
			if status := f.start(t, true); status.State != DeploySucceeded {
				t.Fatalf("retry=%+v", status)
			}
			f.commands.mu.Lock()
			defer f.commands.mu.Unlock()
			writes := 0
			for _, call := range f.commands.calls {
				if strings.HasPrefix(strings.Join(call.spec.Args[2:], " "), "secret ") {
					writes++
					if strings.TrimSpace(call.input) != token {
						t.Fatal("retry changed token")
					}
				}
			}
			if writes != 2 {
				t.Fatalf("writes=%d", writes)
			}
		})
	}
}
func TestCFSharedStagedRetryClaimLost(t *testing.T) {
	f := sharedTestSetup(t, true, true, true)
	if err := f.manager.stageSharedBootstrap(sharedTestURL, strings.Repeat("x", 43)); err != nil {
		t.Fatal(err)
	}
	if status := f.start(t, true); status.State != DeploySucceeded {
		t.Fatalf("retry=%+v", status)
	}
	if f.commands.count("secret") != 0 || f.manager.Status().State != "enrolling" {
		t.Fatal("claimed retry wrote secret")
	}
}
