package wsext

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLifecycleTimingDefaults(t *testing.T) {
	cfg := DefaultTimingConfig()
	if cfg.InitializeTimeout != 30*time.Second {
		t.Fatalf("InitializeTimeout = %v, want 30s", cfg.InitializeTimeout)
	}
	if cfg.PingInterval != 30*time.Second || cfg.PingTimeout != 10*time.Second || cfg.PingMissLimit != 3 {
		t.Fatalf("ping defaults = (%v, %v, %d), want (30s, 10s, 3)", cfg.PingInterval, cfg.PingTimeout, cfg.PingMissLimit)
	}
	if cfg.ShutdownDrainWindow != 5*time.Second {
		t.Fatalf("ShutdownDrainWindow = %v, want 5s", cfg.ShutdownDrainWindow)
	}
	if cfg.OnDemandIdleStop != 10*time.Minute {
		t.Fatalf("OnDemandIdleStop = %v, want 10m", cfg.OnDemandIdleStop)
	}
	if cfg.CrashBackoffInitial != 1*time.Second || cfg.CrashBackoffMax != 60*time.Second || cfg.CrashGiveUpCount != 5 || cfg.CrashGiveUpWindow != 10*time.Minute {
		t.Fatalf("crash defaults = (%v, %v, %d, %v)", cfg.CrashBackoffInitial, cfg.CrashBackoffMax, cfg.CrashGiveUpCount, cfg.CrashGiveUpWindow)
	}
	if cfg.EphemeralTTL != 30*time.Second || MinEphemeralTTL != 1*time.Second || MaxEphemeralTTL != 5*time.Minute {
		t.Fatalf("ephemeral TTL defaults mismatch")
	}
	if cfg.BlobStagingTTL != 15*time.Minute {
		t.Fatalf("BlobStagingTTL = %v, want 15m", cfg.BlobStagingTTL)
	}
	if cfg.ReauthChallengeTimeout != 10*time.Minute {
		t.Fatalf("ReauthChallengeTimeout = %v, want 10m", cfg.ReauthChallengeTimeout)
	}

	wantBackoffs := []time.Duration{
		1 * time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		16 * time.Second,
		32 * time.Second,
		60 * time.Second,
		60 * time.Second,
	}
	for i, want := range wantBackoffs {
		if got := cfg.CrashBackoff(i + 1); got != want {
			t.Fatalf("CrashBackoff(%d) = %v, want %v", i+1, got, want)
		}
	}

	if got := ClampEphemeralTTL(0); got != 30*time.Second {
		t.Fatalf("ClampEphemeralTTL(0) = %v, want 30s", got)
	}
	if got := ClampEphemeralTTL(100); got != 1*time.Second {
		t.Fatalf("ClampEphemeralTTL(100) = %v, want 1s", got)
	}
	if got := ClampEphemeralTTL(9999999); got != 5*time.Minute {
		t.Fatalf("ClampEphemeralTTL(huge) = %v, want 5m", got)
	}
	if got := ClampEphemeralTTL(45000); got != 45*time.Second {
		t.Fatalf("ClampEphemeralTTL(45000) = %v, want 45s", got)
	}
}

func TestStandardizedErrorTaxonomy(t *testing.T) {
	cases := []ExtError{
		{Code: ErrCodeAuthExpired, ReauthRequired: true, Message: "token expired"},
		{Code: ErrCodeRateLimited, RetryAfterMs: 4200, Message: "slow down"},
		{Code: ErrCodePermissionDenied, Message: "no write access"},
		{Code: ErrCodeMessageTooLong, MaxTextBytes: 32768},
		{Code: ErrCodeAttachmentTooLarge, MaxAttachmentBytes: 26214400},
		{Code: ErrCodeConversationNotFound},
		{Code: ErrCodeNetworkTransient, RetryAfterMs: 1500},
	}
	for _, tc := range cases {
		rpcErr, err := NewExtRPCError(tc)
		if err != nil {
			t.Fatalf("NewExtRPCError(%s): %v", tc.Code, err)
		}
		parsed, ok := ParseExtError(rpcErr)
		if !ok {
			t.Fatalf("ParseExtError(%s) returned ok=false", tc.Code)
		}
		if parsed.Code != tc.Code ||
			parsed.ReauthRequired != tc.ReauthRequired ||
			parsed.RetryAfterMs != tc.RetryAfterMs ||
			parsed.MaxTextBytes != tc.MaxTextBytes ||
			parsed.MaxAttachmentBytes != tc.MaxAttachmentBytes {
			t.Fatalf("ParseExtError(%s) = %+v, want %+v", tc.Code, parsed, tc)
		}
	}
	if _, err := NewExtRPCError(ExtError{Code: ErrCodeRateLimited}); err == nil {
		t.Fatal("expected error for RATE_LIMITED without retry_after_ms")
	}
	if _, err := NewExtRPCError(ExtError{Code: "UNKNOWN_CODE"}); err == nil {
		t.Fatal("expected error for unknown error code")
	}
}

func TestTransportNDJSONFramingReservedAndBidirectional(t *testing.T) {
	hostInR, hostInW := io.Pipe()
	adapterOutR, adapterOutW := io.Pipe()

	notifCh := make(chan string, 4)
	tr := NewTransport(hostInW, adapterOutR, TransportOptions{
		HandleRequest: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			if method == MethodAuthSessionSave {
				return map[string]any{"saved": true}, nil
			}
			return nil, &RPCError{Code: JSONRPCMethodNotFound, Message: "Method not found"}
		},
		HandleNotification: func(method string, params json.RawMessage) {
			notifCh <- method
		},
	})
	defer tr.Close()

	// Simulated adapter goroutine speaking CRLF-delimited NDJSON.
	adapterDone := make(chan error, 1)
	go func() {
		defer adapterOutW.Close()
		dec := json.NewDecoder(hostInR)

		// 1. Read Host -> Ext ext/ping, while in-flight send an Ext -> Host
		//    auth/session_save + reserved ext/action + reserved host/event + unknown method!
		var req map[string]any
		if err := dec.Decode(&req); err != nil {
			adapterDone <- err
			return
		}
		if req["method"] != MethodExtPing {
			adapterDone <- errors.New("expected ext/ping")
			return
		}
		// Send notification with CRLF.
		_, _ = io.WriteString(adapterOutW, `{"jsonrpc":"2.0","method":"ext/status","params":{"state":"connected"}}`+"\r\n")
		// Send nested Ext -> Host request while ext/ping is still pending (tests non-deadlocking multiplexing).
		_, _ = io.WriteString(adapterOutW, `{"jsonrpc":"2.0","id":"s1","method":"auth/session_save","params":{"runtime_session":{"k":"v"}}}`+"\r\n")
		// Send reserved methods & unknown method.
		_, _ = io.WriteString(adapterOutW, `{"jsonrpc":"2.0","id":"r1","method":"ext/action","params":{}}`+"\n")
		_, _ = io.WriteString(adapterOutW, `{"jsonrpc":"2.0","id":"r2","method":"host/event","params":{}}`+"\n")
		_, _ = io.WriteString(adapterOutW, `{"jsonrpc":"2.0","id":"u1","method":"unknown/foo","params":{}}`+"\n")

		// Collect the 4 host responses (order may vary across concurrent handlers).
		got := map[string]map[string]any{}
		for i := 0; i < 4; i++ {
			var resp map[string]any
			if err := dec.Decode(&resp); err != nil {
				adapterDone <- err
				return
			}
			id, _ := resp["id"].(string)
			got[id] = resp
		}
		if res, ok := got["s1"]["result"].(map[string]any); !ok || res["saved"] != true {
			adapterDone <- errors.New("auth/session_save did not succeed")
			return
		}
		for _, rid := range []string{"r1", "r2", "u1"} {
			errObj, _ := got[rid]["error"].(map[string]any)
			if errObj == nil || int(errObj["code"].(float64)) != JSONRPCMethodNotFound {
				adapterDone <- errors.New("expected -32601 for " + rid)
				return
			}
		}

		// Now reply to the original ext/ping with CRLF.
		idNum := int(req["id"].(float64))
		respRaw, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      idNum,
			"result":  map[string]any{},
		})
		_, _ = adapterOutW.Write(append(respRaw, '\r', '\n'))
		adapterDone <- nil
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Host must refuse calling reserved stage-2 methods locally.
	if err := tr.Call(ctx, MethodExtAction, nil, nil); !errors.Is(err, ErrReservedMethod) {
		t.Fatalf("Call(ext/action) err = %v, want ErrReservedMethod", err)
	}
	if err := tr.Call(ctx, MethodHostEvent, nil, nil); !errors.Is(err, ErrReservedMethod) {
		t.Fatalf("Call(host/event) err = %v, want ErrReservedMethod", err)
	}

	// Bidirectional Call works with CRLF and concurrent inbound requests.
	var out map[string]any
	if err := tr.Call(ctx, MethodExtPing, map[string]any{}, &out); err != nil {
		t.Fatalf("Call(ext/ping): %v", err)
	}
	select {
	case m := <-notifCh:
		if m != MethodExtStatus {
			t.Fatalf("notification = %q, want ext/status", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ext/status notification")
	}
	if err := <-adapterDone; err != nil {
		t.Fatalf("adapter error: %v", err)
	}
}

func TestTransportEnforces4MiBFrameGuard(t *testing.T) {
	// 1. Outbound > MaxFrameBytes refused locally.
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	defer inR.Close()
	defer outW.Close()

	tr := NewTransport(inW, outR, TransportOptions{MaxFrameBytes: MaxFrameBytes})
	defer tr.Close()

	oversize := strings.Repeat("a", MaxFrameBytes)
	if err := tr.Call(context.Background(), MethodExtPing, map[string]string{"pad": oversize}, nil); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("oversize outbound Call err = %v, want ErrFrameTooLarge", err)
	}

	// 2. Inbound > MaxFrameBytes fails fast with ErrFrameTooLarge without waiting for newline.
	go func() {
		chunk := make([]byte, 64*1024)
		for i := range chunk {
			chunk[i] = 'x'
		}
		written := 0
		for written < MaxFrameBytes+128*1024 {
			n, err := outW.Write(chunk)
			written += n
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-tr.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("transport did not terminate on oversize inbound frame")
	}
	if !errors.Is(tr.Err(), ErrFrameTooLarge) {
		t.Fatalf("tr.Err() = %v, want ErrFrameTooLarge", tr.Err())
	}
}

func TestLaunchEnvAndTrustConsentGuard(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "adapter.py")
	if err := os.WriteFile(entry, []byte("print('hi')\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Missing trust consent is refused before spawning.
	_, err := buildAdapterCommand(PluginSpec{
		ID:                "demo-py",
		Dir:               dir,
		Runtime:           RuntimePython,
		Entrypoint:        "adapter.py",
		TrustConsentValid: false,
	}, DefaultNetworkConfig(), launchEnvOptions{})
	if !errors.Is(err, ErrTrustConsentRequired) {
		t.Fatalf("err = %v, want ErrTrustConsentRequired", err)
	}

	// Windows Python discovery falls back to py -3 when python3 is absent.
	exe, prefix, err := resolvePython("windows", func(string) string { return "" }, func(name string) (string, error) {
		if name == "py" {
			return `C:\Windows\py.exe`, nil
		}
		return "", errors.New("not found")
	}, func(string, []string) (bool, error) { return true, nil })
	if err != nil || exe != `C:\Windows\py.exe` || len(prefix) != 1 || prefix[0] != "-3" {
		t.Fatalf("ResolvePython(windows) = (%q, %v, %v), want py -3", exe, prefix, err)
	}

	// BuildAdapterEnv injects PYTHONUTF8, PYTHONUNBUFFERED, proxy & CA vars.
	netCfg := NetworkConfig{
		HTTPProxy:    "http://proxy.example.invalid:8080",
		HTTPSProxy:   "http://proxy.example.invalid:8443",
		NoProxy:      "localhost,127.0.0.1",
		CABundlePath: "/etc/ssl/custom-ca.pem",
		TLSVerify:    true,
	}
	env := BuildAdapterEnv([]string{"PATH=/usr/bin", "PYTHONUTF8=0"}, RuntimePython, netCfg, "linux")
	envMap := map[string]string{}
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			envMap[k] = v
		}
	}
	for k, want := range map[string]string{
		"PYTHONUTF8":          "1",
		"PYTHONUNBUFFERED":    "1",
		"HTTP_PROXY":          netCfg.HTTPProxy,
		"HTTPS_PROXY":         netCfg.HTTPSProxy,
		"NO_PROXY":            netCfg.NoProxy,
		"SSL_CERT_FILE":       netCfg.CABundlePath,
		"REQUESTS_CA_BUNDLE":  netCfg.CABundlePath,
		"NODE_EXTRA_CA_CERTS": netCfg.CABundlePath,
	} {
		if envMap[k] != want {
			t.Fatalf("env[%s] = %q, want %q", k, envMap[k], want)
		}
	}
}

// Model an OS pipe whose Close waits until the child is killed. Cancellation
// must return without waiting for either Write or Close to finish.
type stalledTransportInput struct {
	entered chan struct{}
	release chan struct{}
	closed  chan struct{}
	once    sync.Once
	writes  atomic.Int32
}

func (w *stalledTransportInput) Write(p []byte) (int, error) {
	w.writes.Add(1)
	close(w.entered)
	<-w.release
	return 0, io.ErrClosedPipe
}
func (w *stalledTransportInput) Close() error {
	w.once.Do(func() { close(w.closed) })
	<-w.release
	return nil
}

func TestTransportCallCancelsBlockedWrite(t *testing.T) {
	input := &stalledTransportInput{entered: make(chan struct{}), release: make(chan struct{}), closed: make(chan struct{})}
	outR, outW := io.Pipe()
	tr := NewTransport(input, outR, TransportOptions{})
	defer outR.Close()
	defer outW.Close()
	defer func() {
		close(input.release)
		_ = tr.Close()
		_ = outW.Close()
		wstestutil.WaitSignal(t, "transport reader stopped", tr.Done())
		wstestutil.Wait(t, "blocked writer released gate", func() (bool, string) {
			return len(tr.writeGate) == 0, "waiting for writer completion"
		})
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	var callErr error
	go func() { callErr = tr.Call(ctx, "test/blocked", nil, nil); close(done) }()
	wstestutil.WaitSignal(t, "stdin Write entered", input.entered)
	cancel()
	wstestutil.WaitSignal(t, "blocked Call canceled", done)
	if !errors.Is(callErr, context.Canceled) {
		t.Fatalf("Call error = %v", callErr)
	}
	wstestutil.WaitSignal(t, "cancellation closes stdin", input.closed)
	for i := 0; i < 16; i++ {
		canceled, stop := context.WithCancel(context.Background())
		stop()
		if err := tr.Call(canceled, "test/queued", nil, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("queued Call = %v", err)
		}
	}
	if got := input.writes.Load(); got != 1 {
		t.Fatalf("active writes = %d, want 1", got)
	}
	tr.pendingMu.Lock()
	pending := len(tr.pending)
	tr.pendingMu.Unlock()
	if pending != 0 {
		t.Fatalf("pending calls = %d", pending)
	}
}
