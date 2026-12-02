package wsremote

import (
	"bufio"
	"context"
	"crypto/sha256"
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
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type cfTestStore struct {
	mu          sync.Mutex
	cfg         ServeConfig
	pending     []string
	promotions  int
	failPending bool
	failPromote bool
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
	s.promotions++
	return nil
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
		return runner.done == nil, fmt.Sprint(runner.status)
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
	if status.State != DeployFailed || status.Error.Code != DeployErrorFailed || status.Step != DeployVerify || checked.Load() != 12 {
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
				if attempts != 12 || fmt.Sprint(delays) != "[1s 2s 3s 4s 5s 5s 5s 5s 5s 5s 5s]" {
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
