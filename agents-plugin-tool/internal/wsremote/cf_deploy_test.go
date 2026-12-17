package wsremote

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type cfTestStore struct {
	mu           sync.Mutex
	cfg          ServeConfig
	pending      []string
	promotions   int
	failPending  bool
	failPromote  bool
	meta         CFDeployMetadata
	failMetadata bool
}

func (s *cfTestStore) HostIdentity() HostIdentity { return HostIdentity{HostID: "host_test"} }
func (s *cfTestStore) ServeConfig() ServeConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}
func (s *cfTestStore) SetPendingHostToken(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failPending {
		return errors.New("private store failure")
	}
	s.cfg.PendingHostToken = token
	s.pending = append(s.pending, token)
	return nil
}
func (s *cfTestStore) PromotePendingHostToken(kind TransportKind, relay string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failPromote {
		return errors.New("private store failure")
	}
	s.cfg.TransportKind, s.cfg.RelayURL = kind, relay
	s.cfg.HostID = "host_test"
	s.cfg.HostToken, s.cfg.PendingHostToken = s.cfg.PendingHostToken, ""
	if kind == TransportCFOAuth {
		s.meta.PendingRelayURL = ""
		s.meta.CFOwnedDevices = true
	}
	s.promotions++
	return nil
}

func (s *cfTestStore) CFDeployMetadata() CFDeployMetadata {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meta
}
func (s *cfTestStore) SetCFDeployMetadata(meta CFDeployMetadata) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failMetadata {
		return errors.New("private metadata failure")
	}
	s.meta = meta
	return nil
}
func (s *cfTestStore) ClearCFDeployMetadata() error {
	return s.SetCFDeployMetadata(CFDeployMetadata{})
}

type cfTestCall struct {
	spec  CommandSpec
	input string
}
type cfTestCommands struct {
	mu      sync.Mutex
	store   *cfTestStore
	missing string
	calls   []cfTestCall
	hook    func(context.Context, CommandSpec, func(string)) error
}

func (c *cfTestCommands) LookPath(name string) (string, error) {
	if name == c.missing {
		return "", exec.ErrNotFound
	}
	return name, nil
}
func (c *cfTestCommands) Run(ctx context.Context, spec CommandSpec, output func(string)) error {
	var input string
	if spec.Stdin != nil {
		b, err := io.ReadAll(spec.Stdin)
		if err != nil {
			return err
		}
		input = string(b)
	}
	record := spec
	record.Args = append([]string(nil), spec.Args...)
	record.Env = append([]string(nil), spec.Env...)
	record.Stdin = nil
	c.mu.Lock()
	c.calls = append(c.calls, cfTestCall{spec: record, input: input})
	c.mu.Unlock()
	if c.hook != nil {
		if err := c.hook(ctx, spec, output); err != nil {
			return err
		}
	}
	switch spec.Args[2] {
	case "login":
		output("Open https://dash.cloudflare.com/oauth2/auth?state=fallback-state\n")
	case "deploy":
		if c.store.ServeConfig().PendingHostToken == "" {
			return errors.New("pending token not persisted before deploy")
		}
		output("Published https://" + filepath.Base(spec.Dir) + ".example.workers.dev\n")
	case "secret":
		if input != c.store.ServeConfig().PendingHostToken+"\n" {
			return errors.New("incorrect secret stdin")
		}
		output(input) // Even a misbehaving command's secret echo stays private.
	case "delete":
	default:
		return errors.New("unexpected command")
	}
	return nil
}
func (c *cfTestCommands) snapshot() []cfTestCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]cfTestCall(nil), c.calls...)
}

type cfTestRoundTripper func(*http.Request) (*http.Response, error)

func (f cfTestRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func cfTestSetup(t *testing.T, authStatus int) (*CFDeployRunner, *cfTestStore, *cfTestCommands, *atomic.Int32) {
	t.Helper()
	store := &cfTestStore{cfg: ServeConfig{HostID: "host_test", HostToken: "previous-active-token", RelayURL: "https://previous.example.workers.dev"}}
	commands := &cfTestCommands{store: store}
	var checked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/v1/health":
			if req.Header.Get("Authorization") != "" {
				t.Error("public health leaked host credential")
			}
			io.WriteString(w, `{"status":"ok","protocol":"ws-remote-relay/v1"}`)
		case "/v1/hosts/host_test/slots":
			if req.Header.Get("Authorization") != "Bearer "+store.ServeConfig().PendingHostToken {
				t.Error("host verification did not use pending token")
			}
			checked.Add(1)
			w.WriteHeader(authStatus)
			io.WriteString(w, `{"slots":[]}`)
		default:
			t.Errorf("unexpected relay route %s", req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: cfTestRoundTripper(func(req *http.Request) (*http.Response, error) {
		copyReq := req.Clone(req.Context())
		copyURL := *req.URL
		copyURL.Scheme, copyURL.Host = target.Scheme, target.Host
		copyReq.URL = &copyURL
		return server.Client().Transport.RoundTrip(copyReq)
	})}
	runner := NewCFDeployRunner(CFDeployOptions{Store: store, WorkDir: t.TempDir(), Commands: commands, HTTPClient: client})
	now := time.Unix(0, 0)
	runner.opts.Now = func() time.Time { return now }
	runner.opts.Sleep = func(ctx context.Context, d time.Duration) error { now = now.Add(d); return ctx.Err() }
	t.Cleanup(func() { runner.Close() })
	return runner, store, commands, &checked
}

func cfTestFinished(t *testing.T, runner *CFDeployRunner) CFDeployStatus {
	t.Helper()
	wstestutil.Wait(t, "deploy job joined", func() (bool, string) {
		runner.mu.Lock()
		defer runner.mu.Unlock()
		return runner.done == nil, fmt.Sprintf("state=%s step=%s", runner.status.State, runner.status.Step)
	})
	return runner.Status()
}

func cfTestStart(t *testing.T, runner *CFDeployRunner, account string) CFDeployStatus {
	t.Helper()
	initial, err := runner.Start(account)
	if err != nil {
		t.Fatal(err)
	}
	if initial.State != DeployRunning || initial.JobID == "" {
		t.Fatalf("bad initial status: %+v", initial)
	}
	return cfTestFinished(t, runner)
}

func TestCFDeployHappyAndSecretIsolation(t *testing.T) {
	r, store, commands, checked := cfTestSetup(t, http.StatusOK)
	var progressMu sync.Mutex
	var progress []CFDeployStatus
	r.opts.OnProgress = func(s CFDeployStatus) {
		progressMu.Lock()
		progress = append(progress, s)
		if (s.Step != DeployOAuth || s.State != DeployRunning) && s.OAuthURL != "" {
			t.Error("OAuth URL survived OAuth step")
		}
		progressMu.Unlock()
	}
	connected := make(chan struct{})
	r.opts.OnConnect = func(ctx context.Context, cfg ServeConfig) error {
		if ctx.Err() != nil || cfg.HostToken == "" || cfg.PendingHostToken != "" || cfg.TransportKind != TransportCFOAuth {
			return errors.New("unpromoted config")
		}
		close(connected)
		return nil
	}
	status := cfTestStart(t, r, "abc123")
	wstestutil.WaitSignal(t, "verified relay connected", connected)
	if status.State != DeploySucceeded || checked.Load() != 1 {
		t.Fatalf("status=%+v authenticated checks=%d", status, checked.Load())
	}
	worker := CFWorkerName("host_test")
	if status.WorkerName != worker || status.WorkerURL != "https://"+worker+".example.workers.dev" {
		t.Fatalf("wrong worker: %+v", status)
	}
	if status.OAuthURL != "" {
		t.Fatalf("stale OAuth fallback: %+v", status)
	}
	cfg := store.ServeConfig()
	raw, err := base64.RawURLEncoding.DecodeString(cfg.HostToken)
	if err != nil || len(raw) != 32 {
		t.Fatal("HOST_TOKEN is not unpadded base64url of 32 random bytes")
	}
	calls := commands.snapshot()
	if len(calls) != 3 {
		t.Fatalf("calls=%d", len(calls))
	}
	for _, call := range calls {
		if call.spec.Name != "npx" || call.spec.Dir != filepath.Join(r.opts.WorkDir, worker) {
			t.Fatalf("unexpected command: %+v", call.spec)
		}
		if strings.Contains(strings.Join(append(call.spec.Args, call.spec.Env...), " "), cfg.HostToken) {
			t.Fatal("secret in args or environment")
		}
	}
	if !reflect.DeepEqual(calls[2].spec.Args, []string{"--yes", "wrangler", "secret", "put", "HOST_TOKEN"}) || calls[2].input != cfg.HostToken+"\n" {
		t.Fatal("secret was not passed exclusively through stdin")
	}
	for _, call := range calls[1:] {
		if !strings.Contains(strings.Join(call.spec.Env, "\n"), "CI=1") || !strings.Contains(strings.Join(call.spec.Env, "\n"), "CLOUDFLARE_ACCOUNT_ID=abc123") {
			t.Fatal("deploy was not noninteractive with selected account")
		}
	}
	data, err := os.ReadFile(filepath.Join(calls[0].spec.Dir, "wrangler.toml"))
	if err != nil || !strings.HasPrefix(string(data), `name = "`+worker+`"`) {
		t.Fatalf("template name: %s / %v", data, err)
	}
	for _, path := range []string{"package.json", "src/worker.js"} {
		if _, err := os.Stat(filepath.Join(calls[0].spec.Dir, path)); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"test", "node_modules"} {
		if _, err := os.Stat(filepath.Join(calls[0].spec.Dir, path)); !os.IsNotExist(err) {
			t.Fatalf("staged excluded path %s: %v", path, err)
		}
	}
	progressMu.Lock()
	encoded, _ := json.Marshal(progress)
	progressMu.Unlock()
	if strings.Contains(string(encoded), cfg.HostToken) {
		t.Fatal("secret appeared in progress")
	}
	if r.Cancel() {
		t.Fatal("completed job was cancellable")
	}
}

func TestCFWorkerNameSafeAndStable(t *testing.T) {
	for _, id := range []string{"host_test", "PC/한글 [::1] !", "", strings.Repeat("x", 1024)} {
		sum := sha256.Sum256([]byte(id))
		want := "ws-remote-relay-" + hex.EncodeToString(sum[:4])
		if got := CFWorkerName(id); got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	if CFWorkerName("pc-one") == CFWorkerName("pc-two") {
		t.Fatal("different hosts share a worker")
	}
}

func TestCFDeployAuthFailureRetainsActiveConfig(t *testing.T) {
	r, store, _, checked := cfTestSetup(t, http.StatusUnauthorized)
	before := store.ServeConfig()
	connected := false
	r.opts.OnConnect = func(context.Context, ServeConfig) error { connected = true; return nil }
	status := cfTestStart(t, r, "")
	if status.State != DeployFailed || status.Error.Code != DeployErrorFailed || status.Step != DeployVerify || checked.Load() != 26 {
		t.Fatalf("unexpected auth failure: %+v", status)
	}
	after := store.ServeConfig()
	if connected || store.promotions != 0 || after.HostToken != before.HostToken || after.RelayURL != before.RelayURL || after.PendingHostToken == "" {
		t.Fatal("unverified config was activated or pending retry credential lost")
	}
}

func TestCFDeployMissingToolchain(t *testing.T) {
	for _, tool := range []string{"node", "npx"} {
		t.Run(tool, func(t *testing.T) {
			r, store, commands, _ := cfTestSetup(t, http.StatusOK)
			commands.missing = tool
			status := cfTestStart(t, r, "")
			if status.Error == nil || status.Error.Code != DeployMissingNodeToolchain || len(commands.snapshot()) != 0 || store.ServeConfig().PendingHostToken != "" {
				t.Fatalf("bad preflight: %+v", status)
			}
			entries, err := os.ReadDir(r.opts.WorkDir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("missing toolchain staged files: %v %v", entries, err)
			}
		})
	}
}

func TestCFDeployAccountSelectionAndRetry(t *testing.T) {
	r, store, commands, _ := cfTestSetup(t, http.StatusOK)
	const first = "0123456789abcdef0123456789abcdef"
	const second = "fedcba9876543210fedcba9876543210"
	commands.hook = func(ctx context.Context, spec CommandSpec, output func(string)) error {
		if spec.Args[2] == "deploy" && !strings.Contains(strings.Join(spec.Env, "\n"), "CLOUDFLARE_ACCOUNT_ID="+second) {
			output("More than one account available. Set CLOUDFLARE_ACCOUNT_ID.\n- First (" + first + ")\n- Second (" + second + ")\n")
			return errors.New("private command diagnostic")
		}
		return nil
	}
	failed := cfTestStart(t, r, "")
	if failed.Error.Code != DeployMultipleAccountsSelect || len(failed.Error.Accounts) != 2 || failed.Error.Accounts[1].ID != second {
		t.Fatalf("account parse: %+v", failed.Error)
	}
	failed.Error.Accounts[0].Name = "mutated caller copy"
	if r.Status().Error.Accounts[0].Name != "First" {
		t.Fatal("status exposes mutable account data")
	}
	status := cfTestStart(t, r, second)
	if status.State != DeploySucceeded || status.JobID == failed.JobID || status.WorkerName != failed.WorkerName || len(store.pending) != 2 || store.pending[0] == store.pending[1] {
		t.Fatalf("retry not idempotent: %+v", status)
	}
}

func TestCFDeployAccountOutputFormats(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	for _, row := range []string{"- Team (" + id + ")", "│ Team │ " + id + " │", "`Team`: `" + id + "`"} {
		err := classifyCFError(DeployWorker, "Multiple accounts available\n"+row)
		if len(err.Accounts) != 1 || err.Accounts[0].ID != id || err.Accounts[0].Name != "Team" {
			t.Fatalf("account row %q: %+v", row, err.Accounts)
		}
	}
}

func TestCFDeploySubdomainRequired(t *testing.T) {
	r, store, commands, _ := cfTestSetup(t, http.StatusOK)
	commands.hook = func(ctx context.Context, spec CommandSpec, output func(string)) error {
		if spec.Args[2] == "deploy" {
			output("You need to register a workers.dev subdomain before publishing.\n")
			return errors.New("exit 1")
		}
		return nil
	}
	status := cfTestStart(t, r, "")
	if status.Error.Code != DeploySubdomainRequired || !strings.Contains(status.Error.Message, "https://dash.cloudflare.com/") || store.promotions != 0 {
		t.Fatalf("subdomain: %+v", status)
	}
}

func TestCFDeployPartialSecretFailureRetry(t *testing.T) {
	r, store, commands, _ := cfTestSetup(t, http.StatusOK)
	first := true
	commands.hook = func(ctx context.Context, spec CommandSpec, output func(string)) error {
		if spec.Args[2] == "secret" && first {
			first = false
			token := store.ServeConfig().PendingHostToken
			output("echo: " + token)
			return errors.New("failure: " + token)
		}
		return nil
	}
	failed := cfTestStart(t, r, "")
	pending := store.ServeConfig().PendingHostToken
	encoded, _ := json.Marshal(failed)
	if failed.Error.Code != DeployErrorFailed || failed.Step != DeploySecret || strings.Contains(string(encoded), pending) || strings.Contains(failed.Error.Error(), pending) || store.promotions != 0 {
		t.Fatalf("secret failure leaked or promoted: %+v", failed)
	}
	status := cfTestStart(t, r, "")
	if status.State != DeploySucceeded || store.ServeConfig().HostToken == pending || store.promotions != 1 || status.WorkerURL != failed.WorkerURL {
		t.Fatalf("partial retry: %+v", status)
	}
}

func TestCFDeployCancelJoinsAndSingleFlight(t *testing.T) {
	for _, closeRunner := range []bool{false, true} {
		t.Run(fmt.Sprintf("close=%v", closeRunner), func(t *testing.T) {
			r, store, commands, _ := cfTestSetup(t, http.StatusOK)
			entered, joined := make(chan struct{}), make(chan struct{})
			commands.hook = func(ctx context.Context, spec CommandSpec, output func(string)) error {
				if spec.Args[2] != "login" {
					return errors.New("unexpected command after cancellation")
				}
				output("Open https://dash.cloudflare.com/oauth2/auth?state=cancel\n")
				close(entered)
				<-ctx.Done()
				close(joined)
				return ctx.Err()
			}
			if _, err := r.Start(""); err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "OAuth command entered", entered)
			if _, err := r.Start(""); !errors.Is(err, ErrDeployRunning) {
				t.Fatalf("second Start: %v", err)
			}
			if r.Status().OAuthURL == "" {
				t.Fatal("no live OAuth progress")
			}
			if closeRunner {
				if err := r.Close(); err != nil {
					t.Fatal(err)
				}
			} else if !r.Cancel() {
				t.Fatal("Cancel returned false")
			}
			select {
			case <-joined:
			default:
				t.Fatal("cancellation returned before process joined")
			}
			status := r.Status()
			if status.State != DeployCancelled || status.Error.Code != DeployErrorCancelled || store.promotions != 0 || store.ServeConfig().PendingHostToken != "" {
				t.Fatalf("cancellation: %+v", status)
			}
			if closeRunner {
				if _, err := r.Start(""); !errors.Is(err, ErrClosed) {
					t.Fatalf("closed runner restarted: %v", err)
				}
			}
		})
	}
}

func TestCFDeployOAuthTimeoutJoined(t *testing.T) {
	r, store, commands, _ := cfTestSetup(t, http.StatusOK)
	joined := make(chan struct{})
	commands.hook = func(ctx context.Context, spec CommandSpec, output func(string)) error {
		if _, ok := ctx.Deadline(); !ok {
			return errors.New("OAuth command has no timeout")
		}
		// The fake process models a timed-out, already reaped process. No wall
		// clock delay is needed to exercise timeout classification and retry.
		close(joined)
		return context.DeadlineExceeded
	}
	status := cfTestStart(t, r, "")
	select {
	case <-joined:
	default:
		t.Fatal("timed out command not joined")
	}
	if status.State != DeployFailed || status.Error.Code != DeployOAuthTimeout || store.promotions != 0 {
		t.Fatalf("timeout: %+v", status)
	}
}

func TestCFDeployStoreFailureDoesNotActivate(t *testing.T) {
	for _, stage := range []string{"pending", "promote"} {
		t.Run(stage, func(t *testing.T) {
			r, store, commands, _ := cfTestSetup(t, http.StatusOK)
			store.failPending, store.failPromote = stage == "pending", stage == "promote"
			status := cfTestStart(t, r, "")
			if status.Error.Code != DeployErrorFailed || store.ServeConfig().HostToken != "previous-active-token" || store.promotions != 0 {
				t.Fatalf("store failure: %+v", status)
			}
			if stage == "pending" && len(commands.snapshot()) != 1 {
				t.Fatal("deployed without durable pending credential")
			}
		})
	}
}

// This subprocess fixture deliberately stays alive, including a grandchild
// holding an independent socket, until process-tree cancellation or cleanup.
func TestCFCommandProcessHelper(t *testing.T) {
	switch os.Getenv("CF_DEPLOY_PROCESS_HELPER") {
	case "parent":
		cmd := exec.Command(os.Args[0], "-test.run=^TestCFCommandProcessHelper$")
		cmd.Env = append(os.Environ(), "CF_DEPLOY_PROCESS_HELPER=child")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			os.Exit(2)
		}
		os.Exit(0)
	case "child":
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(2)
		}
		fmt.Println("CF_CHILD_SOCKET=" + listener.Addr().String())
		conn, err := listener.Accept()
		if err != nil {
			os.Exit(2)
		}
		fmt.Fprintln(conn, "ready")
		io.Copy(io.Discard, conn)
		conn.Close()
		listener.Close()
		os.Exit(0)
	}
}

func TestCFCommandCancellationKillsProcessTree(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	joined := make(chan struct{})
	address := make(chan string, 1)
	var output string
	var runErr error
	go func() {
		defer close(joined)
		runErr = (cfCommandRunner{}).Run(ctx, CommandSpec{
			Name: os.Args[0], Args: []string{"-test.run=^TestCFCommandProcessHelper$"},
			Env: []string{"CF_DEPLOY_PROCESS_HELPER=parent"},
		}, func(chunk string) {
			output += chunk
			if strings.Contains(output, "\n") {
				line, _, _ := strings.Cut(output, "\n")
				if value, ok := strings.CutPrefix(line, "CF_CHILD_SOCKET="); ok {
					select {
					case address <- strings.TrimSpace(value):
					default:
					}
				}
			}
		})
	}()
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "subprocess fixture joined", joined) })
	var childAddress string
	deadline := wstestutil.Deadline(t, 0)
	// A helper budget bounds socket setup; the fixture signal proves the child
	// actually started before cancellation is requested.
	wstestutil.Wait(t, "grandchild socket announced", func() (bool, string) {
		select {
		case childAddress = <-address:
			return true, childAddress
		case <-joined:
			return false, fmt.Sprintf("command exited early: %v", runErr)
		default:
			return false, "waiting for child address"
		}
	})
	dialer := net.Dialer{Deadline: deadline}
	conn, err := dialer.DialContext(ctx, "tcp", childAddress)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetReadDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("child handshake %q: %v", line, err)
	}
	cancel()
	wstestutil.WaitSignal(t, "cancelled parent command joined", joined)
	if !errors.Is(runErr, context.Canceled) {
		t.Fatalf("Run cancellation: %v", runErr)
	}
	if err := conn.SetReadDeadline(wstestutil.Deadline(t, 0)); err != nil {
		t.Fatal(err)
	}
	var b [1]byte
	_, err = conn.Read(b[:])
	if err == nil {
		t.Fatal("grandchild still sends data after cancellation")
	}
	if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("grandchild socket stayed open after cancellation")
	}
}

func TestCFDeployPropagation(t *testing.T) {
	for _, mode := range []string{"transient", "exhaustion", "network", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			r, store, _, _ := cfTestSetup(t, http.StatusOK)
			var attempts int
			var delays []time.Duration
			sleep := r.opts.Sleep
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r.opts.Sleep = func(ctx context.Context, d time.Duration) error {
				delays = append(delays, d)
				if mode == "cancel" {
					cancel()
					return ctx.Err()
				}
				return sleep(ctx, d)
			}
			r.opts.HTTPClient = &http.Client{Transport: cfTestRoundTripper(func(req *http.Request) (*http.Response, error) {
				status, body := 200, `{"status":"ok","protocol":"ws-remote-relay/v1"}`
				if strings.Contains(req.URL.Path, "/slots") {
					attempts++
					if mode == "network" || mode == "cancel" {
						return nil, errors.New("TLS/DNS Bearer private-token")
					}
					if mode == "exhaustion" || attempts == 1 {
						status, body = 503, `{"error":{"code":"unconfigured","message":"Bearer private-token","detail":{"Authorization":"secret"}}}`
					}
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})}
			message := r.verifyPropagation(ctx, "https://relay.example.workers.dev", "host_test", "private-token")
			if mode == "transient" {
				if message != "" || attempts != 2 || fmt.Sprint(delays) != "[1s]" {
					t.Fatalf("attempts=%d delays=%v message=%s", attempts, delays, message)
				}
				return
			}
			if mode == "cancel" {
				if attempts != 1 {
					t.Fatalf("attempts=%d", attempts)
				}
			} else {
				var elapsed time.Duration
				for i, delay := range delays {
					elapsed += delay
					if delay != time.Duration(min(i+1, 5))*time.Second {
						t.Fatalf("unexpected backoff %v", delays)
					}
				}
				if attempts != 26 || elapsed != 120*time.Second {
					t.Fatalf("attempts=%d delays=%v", attempts, delays)
				}
			}
			if mode == "exhaustion" && !strings.Contains(message, "health 200 ok; auth 503 unconfigured") {
				t.Fatal(message)
			}
			if mode != "exhaustion" && !strings.Contains(message, "network_or_protocol_error") {
				t.Fatal(message)
			}
			for _, private := range []string{"Bearer", "private-token", "Authorization"} {
				if strings.Contains(message, private) {
					t.Fatal("unsafe diagnostic")
				}
			}
			if store.promotions != 0 {
				t.Fatal("promoted failed verification")
			}
		})
	}
}

func TestCFDeployOAuthURLLifecycle(t *testing.T) {
	for _, state := range []DeployState{DeployRunning, DeploySucceeded, DeployFailed, DeployCancelled} {
		for _, step := range []DeployStep{DeployWorker, DeploySecret, DeployVerify, DeployConnect, DeployOAuth} {
			r := NewCFDeployRunner(CFDeployOptions{})
			r.status = CFDeployStatus{State: DeployRunning, Step: DeployOAuth, OAuthURL: "https://dash.cloudflare.com/oauth"}
			r.progress(func(s *CFDeployStatus) { s.State, s.Step = state, step })
			want := state == DeployRunning && step == DeployOAuth
			if (r.Status().OAuthURL != "") != want {
				t.Fatalf("OAuth URL at %s/%s", state, step)
			}
		}
	}
}

func TestCFVerifyBudgetAndProbeDeadlines(t *testing.T) {
	for _, budget := range []time.Duration{120 * time.Second, 12 * time.Second} {
		t.Run(budget.String(), func(t *testing.T) {
			store := &cfTestStore{}
			start := time.Unix(0, 0)
			now := start
			var probes int
			var details []CFDeployStatus
			r := NewCFDeployRunner(CFDeployOptions{Store: store, VerifyBudget: budget,
				Now:        func() time.Time { return now },
				Sleep:      func(ctx context.Context, d time.Duration) error { now = now.Add(d); return ctx.Err() },
				OnProgress: func(s CFDeployStatus) { details = append(details, s) },
				HTTPClient: &http.Client{Transport: cfTestRoundTripper(func(req *http.Request) (*http.Response, error) {
					deadline, ok := req.Context().Deadline()
					cap := min(15*time.Second, budget-now.Sub(start))
					remaining := time.Until(deadline)
					if !ok || remaining <= 0 || remaining > cap || remaining < cap-time.Second {
						t.Errorf("probe timeout=%v cap=%v deadline=%v", remaining, cap, ok)
					}
					if req.URL.Path == "/v1/health" {
						probes++
						if budget < 60*time.Second || now.Sub(start) < 60*time.Second {
							return nil, &net.DNSError{Err: "private-token", Name: "secret-query"}
						}
						return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
							`{"status":"ok","protocol":"ws-remote-relay/v1"}`)), Header: make(http.Header)}, nil
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"slots":[]}`)), Header: make(http.Header)}, nil
				})},
			})
			defer r.Close()
			message := r.verifyPropagation(context.Background(), "https://worker.example", "host", "private-token")
			if budget == 120*time.Second {
				if message != "" || now.Sub(start) != 60*time.Second || probes != 15 {
					t.Fatalf("elapsed=%v probes=%d message=%s", now.Sub(start), probes, message)
				}
			} else if message == "" || now.Sub(start) != budget || !strings.Contains(message, "dns_lookup_failed") {
				t.Fatalf("elapsed=%v message=%s", now.Sub(start), message)
			}
			if len(details) == 0 || details[0].LastProbeDetail == "" {
				t.Fatal("failed probe did not emit live detail")
			}
			encoded, _ := json.Marshal(details)
			for _, private := range []string{"private-token", "secret-query"} {
				if strings.Contains(message+string(encoded), private) {
					t.Fatal("verification reflected transport secrets")
				}
			}
		})
	}
}

func TestCFVerifyPendingAsyncCancelAndRetry(t *testing.T) {
	store := &cfTestStore{cfg: ServeConfig{PendingHostToken: "pending-private"}, meta: CFDeployMetadata{
		WorkerName: "persisted-worker", AccountID: "persisted-account", PendingRelayURL: "https://persisted.example.workers.dev"}}
	entered := make(chan struct{})
	var once sync.Once
	var cancelProbe atomic.Bool
	cancelProbe.Store(true)
	var progressMu sync.Mutex
	var progress []CFDeployStatus
	r := NewCFDeployRunner(CFDeployOptions{Store: store, WorkDir: t.TempDir(),
		Commands: &cfTestCommands{store: store, missing: "node"},
		OnProgress: func(s CFDeployStatus) {
			progressMu.Lock()
			progress = append(progress, s)
			progressMu.Unlock()
		},
		HTTPClient: &http.Client{Transport: cfTestRoundTripper(func(req *http.Request) (*http.Response, error) {
			if cancelProbe.Load() {
				once.Do(func() { close(entered) })
				<-req.Context().Done()
				return nil, req.Context().Err()
			}
			body := `{"status":"ok","protocol":"ws-remote-relay/v1"}`
			if strings.HasSuffix(req.URL.Path, "/slots") {
				if req.Header.Get("Authorization") != "Bearer pending-private" {
					t.Error("verify did not use pending token")
				}
				body = `{"slots":[]}`
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
		})},
	})
	defer r.Close()
	initial, err := r.VerifyPending()
	if err != nil || initial.State != DeployRunning || initial.Step != DeployVerify || !initial.CanVerifyOnly || initial.WorkerName != "persisted-worker" || initial.WorkerURL != store.CFDeployMetadata().PendingRelayURL {
		t.Fatalf("initial=%+v err=%v", initial, err)
	}
	wstestutil.WaitSignal(t, "verify probe entered", entered)
	if _, err := r.VerifyPending(); !errors.Is(err, ErrDeployRunning) {
		t.Fatalf("concurrent verify=%v", err)
	}
	if _, err := r.TryBeginOperation(); !errors.Is(err, ErrDeployRunning) {
		t.Fatalf("concurrent disconnect=%v", err)
	}
	if err := r.Teardown(context.Background(), "", nil); !errors.Is(err, ErrDeployRunning) {
		t.Fatalf("concurrent teardown=%v", err)
	}
	if !r.Cancel() || r.Status().State != DeployCancelled || !r.CanVerifyOnly() {
		t.Fatal("cancellation lost pending retry or did not join")
	}
	if store.ServeConfig().PendingHostToken != "pending-private" || store.CFDeployMetadata().PendingRelayURL == "" {
		t.Fatal("cancellation changed pending credentials")
	}
	cancelProbe.Store(false)
	if _, err := r.VerifyPending(); err != nil {
		t.Fatal(err)
	}
	final := cfTestFinished(t, r)
	if final.State != DeploySucceeded || final.Step != DeployConnect || final.CanVerifyOnly || store.promotions != 1 || !store.CFDeployMetadata().CFOwnedDevices {
		t.Fatalf("retry=%+v", final)
	}
	if _, err := r.VerifyPending(); !errors.Is(err, ErrNoPendingDeploy) {
		t.Fatalf("verified pending=%v", err)
	}
	progressMu.Lock()
	defer progressMu.Unlock()
	for _, s := range progress {
		if s.Step != DeployVerify && s.Step != DeployConnect {
			t.Fatalf("verify invoked deployment step %s", s.Step)
		}
	}
	encoded, _ := json.Marshal(progress)
	if strings.Contains(string(encoded), "pending-private") {
		t.Fatal("pending token leaked in progress")
	}
}

func TestCFVerifyPendingGuards(t *testing.T) {
	for _, missing := range []string{"token", "url", "invalid"} {
		t.Run(missing, func(t *testing.T) {
			store := &cfTestStore{cfg: ServeConfig{PendingHostToken: "private"}, meta: CFDeployMetadata{PendingRelayURL: "https://worker.example"}}
			switch missing {
			case "token":
				store.cfg.PendingHostToken = ""
			case "url":
				store.meta.PendingRelayURL = ""
			case "invalid":
				store.meta.PendingRelayURL += "?token=private"
			}
			r := NewCFDeployRunner(CFDeployOptions{Store: store})
			defer r.Close()
			_, err := r.VerifyPending()
			if missing == "invalid" {
				var step *DeployStepError
				if !errors.As(err, &step) || strings.Contains(r.Status().WorkerURL, "private") {
					t.Fatalf("invalid URL guard=%v", err)
				}
			} else if !errors.Is(err, ErrNoPendingDeploy) {
				t.Fatalf("missing pending guard=%v", err)
			}
			release, err := r.TryBeginOperation()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.VerifyPending(); !errors.Is(err, ErrDeployRunning) {
				t.Fatalf("busy must precede missing guard: %v", err)
			}
			release()
			release() // release is idempotent.
		})
	}
}

func TestCFTeardownOutcomesAndOrdering(t *testing.T) {
	const account = "0123456789abcdef0123456789abcdef"
	cases := []struct {
		name, output string
		cmdErr       error
		want         DeployErrorCode
	}{
		{name: "success"},
		{name: "missing", output: "code: 10007 Worker not found", cmdErr: errors.New("exit 1")},
		{name: "script-missing", output: "script_not_found", cmdErr: errors.New("exit 1")},
		{name: "cf-api-404", output: "A request to the Cloudflare API (/accounts/" + account + "/workers/scripts/persisted-worker) failed (404)", cmdErr: errors.New("exit 1")},
		{name: "worker-does-not-exist", output: "This Worker does not exist on your account.", cmdErr: errors.New("exit 1")},
		{name: "npm-e404-rejected", output: "npm error code E404\nnpm error 404 Not Found - GET https://registry.npmjs.org/wrangler - Not found", cmdErr: errors.New("exit 1"), want: DeployErrorTeardownFailed},
		{name: "command-not-found-rejected", output: "sh: 1: wrangler: command not found", cmdErr: errors.New("exit 1"), want: DeployErrorTeardownFailed},
		{name: "echoed-cli-not-found-rejected", output: "npx --yes wrangler delete --force --name persisted-worker: not found", cmdErr: errors.New("exit 1"), want: DeployErrorTeardownFailed},
		{name: "config-enoent-rejected", output: "Error: ENOENT: no such file or directory, open '/tmp/persisted-worker/wrangler.toml'", cmdErr: errors.New("exit 1"), want: DeployErrorTeardownFailed},
		{name: "config-missing-rejected", output: "Config file /tmp/persisted-worker/wrangler.toml does not exist", cmdErr: errors.New("exit 1"), want: DeployErrorTeardownFailed},
		{name: "generic-http-404-rejected", output: "HTTP 404", cmdErr: errors.New("exit 1"), want: DeployErrorTeardownFailed},
		{name: "proxy-404-rejected", output: "404 Not Found - GET https://proxy.example/unrelated", cmdErr: errors.New("exit 1"), want: DeployErrorTeardownFailed},
		{name: "auth-precedes-missing", output: "not authenticated; Worker not found 10007", cmdErr: errors.New("private-token"), want: DeployErrorAuthRequired},
		{name: "auth-code", output: `{"code":10000,"message":"404"}`, cmdErr: errors.New("exit 1"), want: DeployErrorAuthRequired},
		{name: "auth-9109", output: "code: 9109 invalid access token 10007", cmdErr: errors.New("exit 1"), want: DeployErrorAuthRequired},
		{name: "accounts-precede-missing", output: "Multiple accounts available; subdomain required; not found 404\n- Team (" + account + ")", cmdErr: errors.New("exit 1"), want: DeployMultipleAccountsSelect},
		{name: "failed", output: "private-token Authorization HOST_TOKEN ?secret=credential", cmdErr: errors.New("private-token"), want: DeployErrorTeardownFailed},
		{name: "timeout-precedes-missing", output: "10007", cmdErr: context.DeadlineExceeded, want: DeployErrorTeardownFailed},
		{name: "cancel-precedes-missing", output: "10007", cmdErr: context.Canceled, want: DeployErrorCancelled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workDir := t.TempDir()
			worker := "persisted-worker"
			target := filepath.Join(workDir, worker)
			if err := os.MkdirAll(target, 0700); err != nil {
				t.Fatal(err)
			}
			neighbor := filepath.Join(workDir, "other")
			if err := os.WriteFile(neighbor, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			store := &cfTestStore{cfg: ServeConfig{TransportKind: TransportCFOAuth, RelayURL: "https://worker.example", HostToken: "active", PendingHostToken: "pending"},
				meta: CFDeployMetadata{WorkerName: worker, AccountID: account, PendingRelayURL: "https://pending.example", CFOwnedDevices: true}}
			before, beforeMeta := store.ServeConfig(), store.CFDeployMetadata()
			deleted := false
			commands := &cfTestCommands{store: store}
			commands.hook = func(ctx context.Context, spec CommandSpec, consume func(string)) error {
				if !reflect.DeepEqual(spec.Args, []string{"--yes", "wrangler", "delete", "--force", "--name", worker}) || spec.Dir != target {
					t.Errorf("unexpected delete invocation: %+v", spec)
				}
				if !reflect.DeepEqual(spec.Env, []string{"CI=1", "CLOUDFLARE_ACCOUNT_ID=" + account}) {
					t.Errorf("unexpected delete env: %v", spec.Env)
				}
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > 60*time.Second || time.Until(deadline) < 59*time.Second {
					t.Error("delete did not use bounded 60-second timeout")
				}
				if deleted || store.ServeConfig() != before || store.CFDeployMetadata() != beforeMeta {
					t.Error("local cleanup preceded remote deletion")
				}
				if _, err := os.Stat(target); err != nil {
					t.Error("staged directory removed before delete")
				}
				consume(tc.output)
				return tc.cmdErr
			}
			r := NewCFDeployRunner(CFDeployOptions{Store: store, WorkDir: workDir, Commands: commands})
			defer r.Close()
			if !r.HasStagedWorker() {
				t.Fatal("startup missed staged worker")
			}
			r.status = CFDeployStatus{State: DeployFailed, WorkerURL: "https://stale.example", CanVerifyOnly: true, LastProbeDetail: "stale", Error: &DeployStepError{Code: DeployErrorFailed}}
			err := r.Teardown(context.Background(), "", func(context.Context) error {
				deleted = true
				return store.ClearCFDeployMetadata()
			})
			if tc.want != "" {
				var step *DeployStepError
				if !errors.As(err, &step) || step.Code != tc.want {
					t.Fatalf("error=%v want=%s", err, tc.want)
				}
				if tc.want == DeployMultipleAccountsSelect && (len(step.Accounts) != 1 || step.Accounts[0].ID != account) {
					t.Fatalf("accounts=%v", step.Accounts)
				}
				if deleted || store.ServeConfig() != before || store.CFDeployMetadata() != beforeMeta || !r.HasStagedWorker() {
					t.Fatal("failed delete mutated local state")
				}
				if _, err := os.Stat(target); err != nil {
					t.Fatal("failed delete removed stage")
				}
				for _, secret := range []string{"private-token", "Authorization", "HOST_TOKEN", "?secret"} {
					if strings.Contains(err.Error(), secret) {
						t.Fatal("delete reflected secret output")
					}
				}
			} else {
				if err != nil || !deleted || r.HasStagedWorker() {
					t.Fatalf("delete=%v callback=%v staged=%v", err, deleted, r.HasStagedWorker())
				}
				if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatalf("stage remains: %v", err)
				}
				status := r.Status()
				if status.State != DeployIdle || status.WorkerURL != "" || status.CanVerifyOnly || status.LastProbeDetail != "" || status.Error != nil {
					t.Fatalf("stale status=%+v", status)
				}
				if _, err := os.Stat(neighbor); err != nil {
					t.Fatal("deleted neighbor")
				}
			}
		})
	}
}

func TestCFTeardownSafetyAndSingleFlight(t *testing.T) {
	for _, worker := range []string{"..", ".", "../sibling", "nested/worker", "nested\\worker", "-worker", strings.Repeat("x", 64)} {
		t.Run(worker, func(t *testing.T) {
			store := &cfTestStore{meta: CFDeployMetadata{WorkerName: worker}}
			cmd := &cfTestCommands{store: store}
			r := NewCFDeployRunner(CFDeployOptions{Store: store, WorkDir: t.TempDir(), Commands: cmd})
			defer r.Close()
			if err := r.Teardown(context.Background(), "", nil); err == nil || len(cmd.snapshot()) != 0 || store.CFDeployMetadata().WorkerName != worker {
				t.Fatal("unsafe worker reached CLI or mutated metadata")
			}
		})
	}
	store := &cfTestStore{}
	dir := t.TempDir()
	cmd := &cfTestCommands{store: store}
	entered := make(chan struct{})
	cmd.hook = func(ctx context.Context, spec CommandSpec, consume func(string)) error {
		if spec.Dir != dir || !strings.Contains(strings.Join(spec.Env, " "), "CLOUDFLARE_ACCOUNT_ID=explicit-account") {
			t.Error("missing stage did not fall back to WorkDir and explicit account")
		}
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}
	r := NewCFDeployRunner(CFDeployOptions{Store: store, WorkDir: dir, Commands: cmd})
	defer r.Close()
	result := make(chan error, 1)
	go func() { result <- r.Teardown(context.Background(), "explicit-account", nil) }()
	wstestutil.WaitSignal(t, "delete command entered", entered)
	if _, err := r.Start(""); !errors.Is(err, ErrDeployRunning) {
		t.Fatalf("start while deleting=%v", err)
	}
	if _, err := r.VerifyPending(); !errors.Is(err, ErrDeployRunning) {
		t.Fatalf("verify while deleting=%v", err)
	}
	if _, err := r.TryBeginOperation(); !errors.Is(err, ErrDeployRunning) {
		t.Fatalf("disconnect while deleting=%v", err)
	}
	if !r.Cancel() {
		t.Fatal("delete not cancellable")
	}
	var step *DeployStepError
	if err := transportValue(t, result); !errors.As(err, &step) || step.Code != DeployErrorCancelled {
		t.Fatalf("cancel=%v", err)
	}
}

func TestCFPropagationDiagnosticVocabulary(t *testing.T) {
	const secret = "private-token"
	for _, tc := range []struct {
		code string
		err  error
		body string
	}{
		{"dns_lookup_failed", &net.DNSError{Err: secret, Name: secret}, ""},
		{"tls_handshake_failed", &tls.CertificateVerificationError{Err: errors.New(secret)}, ""},
		{"tls_handshake_failed", x509.UnknownAuthorityError{Cert: &x509.Certificate{}}, ""},
		{"connection_refused", fmt.Errorf("%s: %w", secret, syscall.ECONNREFUSED), ""},
		{"timeout", &net.DNSError{Err: secret, Name: secret, IsTimeout: true}, ""},
		{"decode_error", nil, `{"status":`},
		{"decode_error", nil, `{"status":"ok","protocol":"private-token"}`},
		{"network_or_protocol_error", errors.New("Authorization Bearer " + secret), ""},
	} {
		t.Run(tc.code+"/"+fmt.Sprintf("%T", tc.err), func(t *testing.T) {
			now := time.Unix(0, 0)
			var progress []CFDeployStatus
			r := NewCFDeployRunner(CFDeployOptions{VerifyBudget: time.Second,
				Now:        func() time.Time { return now },
				Sleep:      func(ctx context.Context, d time.Duration) error { now = now.Add(d); return ctx.Err() },
				OnProgress: func(s CFDeployStatus) { progress = append(progress, s) },
				HTTPClient: &http.Client{Transport: cfTestRoundTripper(func(*http.Request) (*http.Response, error) {
					if tc.err != nil {
						return nil, tc.err
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body)), Header: make(http.Header)}, nil
				})},
			})
			defer r.Close()
			message := r.verifyPropagation(context.Background(), "https://worker.example", "host", secret)
			encoded, _ := json.Marshal(progress)
			if !strings.Contains(message, tc.code) || len(progress) != 1 || progress[0].LastProbeDetail == "" {
				t.Fatalf("message=%s progress=%v", message, progress)
			}
			for _, s := range []string{secret, "Authorization", "Bearer"} {
				if strings.Contains(message+string(encoded), s) {
					t.Fatal("probe diagnostic leaked credentials")
				}
			}
		})
	}
}

func TestCFStagedWorkerStatusIsCached(t *testing.T) {
	store := &cfTestStore{meta: CFDeployMetadata{WorkerName: "cached-worker"}}
	root := t.TempDir()
	target := filepath.Join(root, "cached-worker")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	r := NewCFDeployRunner(CFDeployOptions{Store: store, WorkDir: root})
	defer r.Close()
	if !r.HasStagedWorker() {
		t.Fatal("startup did not seed staged cache")
	}
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if !r.HasStagedWorker() {
			t.Fatal("status reread staged directory")
		}
		_ = r.Status()
	}
}

func TestRemoteNilError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"deploy nil", (*DeployStepError)(nil), "<nil>"},
		{"api nil", (*APIError)(nil), "<nil>"},
		{"contract nil", (*Error)(nil), "<nil>"},
		{"deploy zero", &DeployStepError{}, ": "},
		{"api zero", &APIError{}, ": "},
		{"contract zero", &Error{}, "wsremote: : "},
		{"deploy populated", &DeployStepError{Code: "failed", Message: "deploy failed"}, "failed: deploy failed"},
		{"api populated", &APIError{Code: "unauthorized", Message: "access denied"}, "unauthorized: access denied"},
		{"contract populated", &Error{Code: InvalidRequest, Detail: "missing input"}, "wsremote: invalid_request: missing input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Call directly: fmt recovers nil-receiver panics and hides the fault.
			if got := tc.err.Error(); got != tc.want {
				t.Fatalf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
	for _, parent := range []any{CFDeployStatus{}, TransportHealth{}} {
		for _, got := range []string{fmt.Sprint(parent), fmt.Sprintf("%+v", parent)} {
			if !strings.Contains(got, "<nil>") || strings.Contains(got, "PANIC") {
				t.Fatalf("zero-value parent formatting = %q", got)
			}
		}
	}
}
