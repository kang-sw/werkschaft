package wsagent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	envCodexProbeFake = "TEST_CODEX_PROBE_FAKE"
	envCodexProbeAddr = "TEST_CODEX_PROBE_ADDR"
	envCodexProbeMode = "TEST_CODEX_PROBE_MODE"
)

type codexProbeTestEvent struct {
	Kind        string   `json:"kind"`
	Args        []string `json:"args,omitempty"`
	Method      string   `json:"method,omitempty"`
	ID          string   `json:"id,omitempty"`
	CodexHome   string   `json:"codex_home,omitempty"`
	HasMCPToken bool     `json:"has_mcp_token,omitempty"`
	SawEOF      bool     `json:"saw_eof,omitempty"`
}

func init() {
	if os.Getenv(envCodexProbeFake) != "1" {
		return
	}
	runCodexProbeTestChild()
	os.Exit(0)
}

func codexProbeChildNotify(ev codexProbeTestEvent) {
	addr := strings.TrimSpace(os.Getenv(envCodexProbeAddr))
	if addr == "" {
		return
	}
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		os.Exit(91)
	}
	defer conn.Close()
	_ = json.NewEncoder(conn).Encode(ev)
	// Acknowledgement orders separate connections by child emission, even
	// when the server schedules their handlers in a different order.
	var buf [1]byte
	_, _ = conn.Read(buf[:])
}

func runCodexProbeTestChild() {
	mode := os.Getenv(envCodexProbeMode)
	codexProbeChildNotify(codexProbeTestEvent{
		Kind:        "started",
		Args:        append([]string(nil), os.Args[1:]...),
		CodexHome:   os.Getenv("CODEX_HOME"),
		HasMCPToken: os.Getenv(EnvMCPSessionToken) != "",
	})

	if mode == "hang_init" {
		// Drain stdin and stay blocked without responding until killed by parent cancel/timeout.
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
		}
		select {}
	}

	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	initializedSent := false

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal([]byte(line), &req) != nil {
			continue
		}
		id := rawString(req.ID)
		codexProbeChildNotify(codexProbeTestEvent{
			Kind:   "rpc",
			Method: req.Method,
			ID:     id,
		})

		switch req.Method {
		case "initialize":
			if mode == "init_error" {
				fmt.Printf(`{"id":%s,"error":{"code":-32001,"message":"init failed"}}`+"\n", string(req.ID))
				continue
			}
			if mode == "notify_and_req" {
				// Emit a notification and a server-initiated request before answering initialize.
				fmt.Println(`{"method":"codex/notification","params":{"ok":true}}`)
				fmt.Println(`{"id":"srv-1","method":"account/read","params":{}}`)
				if !sc.Scan() {
					return
				}
				codexProbeChildNotify(codexProbeTestEvent{Kind: "declined_server_req", Method: sc.Text()})
			}
			fmt.Printf(`{"id":%s,"result":{"userAgent":"codex-fake/1.0"}}`+"\n", string(req.ID))

		case "initialized":
			initializedSent = true

		case "model/list":
			if !initializedSent {
				fmt.Printf(`{"id":%s,"error":{"code":-32600,"message":"initialized required before model/list"}}`+"\n", string(req.ID))
				continue
			}
			if mode == "hold_models" {
				codexProbeChildNotify(codexProbeTestEvent{Kind: "gate_models"})
			}
			switch mode {
			case "models_error":
				fmt.Printf(`{"id":%s,"error":{"code":-32002,"message":"model/list upstream error"}}`+"\n", string(req.ID))
			case "empty_models":
				fmt.Printf(`{"id":%s,"result":{"data":[{"model":"hidden-only","hidden":true}]}}`+"\n", string(req.ID))
			case "by_home":
				modelID := "codex-default"
				if strings.HasSuffix(os.Getenv("CODEX_HOME"), "homeB") {
					modelID = "codex-b-only"
				} else if strings.HasSuffix(os.Getenv("CODEX_HOME"), "homeA") {
					modelID = "codex-a-only"
				}
				fmt.Printf(`{"id":%s,"result":{"data":[{"model":%q,"hidden":false,"supportedReasoningEfforts":[{"reasoningEffort":"medium"}]}]}}`+"\n", string(req.ID), modelID)
			default:
				fmt.Printf(`{"id":%s,"result":{"data":[{"model":"gpt-5.3-codex","hidden":false,"supportedReasoningEfforts":[]},{"model":"invalid model id","hidden":false,"supportedReasoningEfforts":[{"reasoningEffort":"high"}]},{"model":"hidden-preview","hidden":true,"supportedReasoningEfforts":[{"reasoningEffort":"xhigh"}]},{"model":"gpt-5.3-codex","hidden":false,"supportedReasoningEfforts":[{"reasoningEffort":"high"},{"reasoningEffort":"low"}]},{"model":"gpt-5-mini","hidden":false,"supportedReasoningEfforts":[{"reasoningEffort":"none"}]}]}}`+"\n", string(req.ID))
			}

		case "thread/start", "turn/start":
			codexProbeChildNotify(codexProbeTestEvent{Kind: "unexpected_chat", Method: req.Method})
		}
	}

	codexProbeChildNotify(codexProbeTestEvent{Kind: "exited", SawEOF: true})
}

type codexProbeTestServer struct {
	addr   string
	ln     net.Listener
	mu     sync.Mutex
	events []codexProbeTestEvent
	evCh   chan codexProbeTestEvent
	gates  map[string][]chan struct{}
}

func startCodexProbeTestServer(t *testing.T) *codexProbeTestServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen fake codex server: %v", err)
	}
	s := &codexProbeTestServer{
		addr:  ln.Addr().String(),
		ln:    ln,
		evCh:  make(chan codexProbeTestEvent, 64),
		gates: map[string][]chan struct{}{},
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				var ev codexProbeTestEvent
				if json.NewDecoder(c).Decode(&ev) == nil {
					var holdCh chan struct{}
					s.mu.Lock()
					s.events = append(s.events, ev)
					if chs := s.gates[ev.Kind]; len(chs) > 0 {
						holdCh = chs[0]
						s.gates[ev.Kind] = chs[1:]
					}
					s.mu.Unlock()
					s.evCh <- ev
					if holdCh != nil {
						<-holdCh
					}
					_, _ = c.Write([]byte{'1'})
				}
			}(conn)
		}
	}()
	t.Cleanup(func() {
		s.mu.Lock()
		for _, chs := range s.gates {
			for _, ch := range chs {
				close(ch)
			}
		}
		clear(s.gates)
		s.mu.Unlock()
		_ = ln.Close()
		wg.Wait()
	})
	return s
}

func (s *codexProbeTestServer) holdNext(kind string) chan struct{} {
	ch := make(chan struct{})
	s.mu.Lock()
	s.gates[kind] = append(s.gates[kind], ch)
	s.mu.Unlock()
	return ch
}

func (s *codexProbeTestServer) waitEvent(t *testing.T, kind string) codexProbeTestEvent {
	t.Helper()
	deadline := wstestutil.Deadline(t, 0)
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for {
		select {
		case ev := <-s.evCh:
			if ev.Kind == kind {
				return ev
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for fake codex event %q", kind)
			return codexProbeTestEvent{}
		}
	}
}

func waitCodexProbeResult[T any](t *testing.T, ch <-chan T, desc string) T {
	t.Helper()
	deadline := wstestutil.Deadline(t, 0)
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case v := <-ch:
		return v
	case <-timer.C:
		t.Fatalf("timed out waiting for %s", desc)
		var zero T
		return zero
	}
}

func (s *codexProbeTestServer) startedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, ev := range s.events {
		if ev.Kind == "started" {
			n++
		}
	}
	return n
}

func (s *codexProbeTestServer) allEvents() []codexProbeTestEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]codexProbeTestEvent(nil), s.events...)
}

func writeValidCodexAuth(t *testing.T, home string) {
	t.Helper()
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	authPath := filepath.Join(home, "auth.json")
	if err := os.WriteFile(authPath, []byte(`{"tokens":{"access_token":"tok-secret-value"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fakeCodexCommand(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	return exe
}

func TestCodexModelProbeAuthAndBinaryGuards(t *testing.T) {
	clearCodexSessionChoices("")
	t.Cleanup(func() { clearCodexSessionChoices("") })

	srv := startCodexProbeTestServer(t)
	t.Setenv(envCodexProbeFake, "1")
	t.Setenv(envCodexProbeAddr, srv.addr)

	backend := CodexBackend{Command: fakeCodexCommand(t)}

	t.Run("missing_auth_json_never_spawns", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "no-auth")
		models, efforts, err := backend.hostedChoicesForHomeContext(context.Background(), home)
		if err != nil || models != nil || efforts != nil {
			t.Fatalf("got (%v, %v, %v), want (nil, nil, nil)", models, efforts, err)
		}
		if srv.startedCount() != 0 {
			t.Fatalf("started %d times without auth.json, want 0", srv.startedCount())
		}
	})

	t.Run("corrupt_auth_json_never_spawns", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "corrupt-auth")
		if err := os.MkdirAll(home, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(`{corrupt`), 0o600); err != nil {
			t.Fatal(err)
		}
		models, efforts, err := backend.hostedChoicesForHomeContext(context.Background(), home)
		if err != nil || models != nil || efforts != nil {
			t.Fatalf("got (%v, %v, %v), want (nil, nil, nil)", models, efforts, err)
		}
		if srv.startedCount() != 0 {
			t.Fatalf("started %d times with corrupt auth.json, want 0", srv.startedCount())
		}
	})

	t.Run("empty_auth_json_never_spawns", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "empty-auth")
		if err := os.MkdirAll(home, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(`{"tokens":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		models, efforts, err := backend.hostedChoicesForHomeContext(context.Background(), home)
		if err != nil || models != nil || efforts != nil {
			t.Fatalf("got (%v, %v, %v), want (nil, nil, nil)", models, efforts, err)
		}
		if srv.startedCount() != 0 {
			t.Fatalf("started %d times with empty auth.json, want 0", srv.startedCount())
		}
	})

	t.Run("invalid_cache_without_auth_keeps_error_without_spawning", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "broken-cache")
		if err := os.MkdirAll(home, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "models_cache.json"), []byte(`{"models":[]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		_, _, err := backend.hostedChoicesForHomeContext(context.Background(), home)
		if err == nil {
			t.Fatal("expected error for empty models_cache.json without auth")
		}
		if srv.startedCount() != 0 {
			t.Fatalf("started %d times without auth.json, want 0", srv.startedCount())
		}
	})

	t.Run("missing_binary_never_spawns", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "valid-auth-missing-bin")
		writeValidCodexAuth(t, home)
		missingBackend := CodexBackend{Command: filepath.Join(t.TempDir(), "does-not-exist-codex")}
		models, efforts, err := missingBackend.hostedChoicesForHomeContext(context.Background(), home)
		if err != nil || models != nil || efforts != nil {
			t.Fatalf("got (%v, %v, %v), want (nil, nil, nil)", models, efforts, err)
		}
		if srv.startedCount() != 0 {
			t.Fatalf("started %d times with missing binary, want 0", srv.startedCount())
		}
	})
}

func TestCodexModelProbeHandshakeAndWireContract(t *testing.T) {
	clearCodexSessionChoices("")
	t.Cleanup(func() { clearCodexSessionChoices("") })

	srv := startCodexProbeTestServer(t)
	home := filepath.Join(t.TempDir(), "codex-home")
	writeValidCodexAuth(t, home)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[mcp_servers.demo]\ncommand = \"echo\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv(envCodexProbeFake, "1")
	t.Setenv(envCodexProbeAddr, srv.addr)
	t.Setenv(envCodexProbeMode, "notify_and_req")
	t.Setenv(EnvMCPSessionToken, "parent-secret-token")

	backend := CodexBackend{
		Command:          fakeCodexCommand(t),
		ResolveCodexHome: func() string { return home },
	}
	models, efforts, err := backend.Choices(context.Background())
	if err != nil {
		t.Fatalf("Choices failed: %v", err)
	}
	if len(models) != 2 || models[0].ID != "gpt-5.3-codex" || models[1].ID != "gpt-5-mini" {
		t.Fatalf("unexpected models: %+v", models)
	}
	if models[0].Thinking == nil || !*models[0].Thinking {
		t.Fatalf("expected Thinking=true for %+v", models[0])
	}
	if !slices.Equal(efforts, []string{"none", "low", "high"}) {
		t.Fatalf("efforts = %v, want canonical [none low high]", efforts)
	}

	exited := srv.waitEvent(t, "exited")
	if !exited.SawEOF {
		t.Fatalf("expected clean EOF exit, got %+v", exited)
	}

	events := srv.allEvents()
	var started *codexProbeTestEvent
	var methods []string
	sawDecline := false
	for i := range events {
		switch events[i].Kind {
		case "started":
			started = &events[i]
		case "rpc":
			methods = append(methods, events[i].Method)
		case "declined_server_req":
			sawDecline = strings.Contains(events[i].Method, `"srv-1"`) && strings.Contains(events[i].Method, `-32601`)
		case "unexpected_chat":
			t.Fatalf("unexpected chat RPC sent during probe: %s", events[i].Method)
		}
	}
	if started == nil {
		t.Fatal("missing started event")
	}
	if started.CodexHome != filepath.Clean(home) {
		t.Fatalf("child CODEX_HOME = %q, want %q", started.CodexHome, filepath.Clean(home))
	}
	if started.HasMCPToken {
		t.Fatal("probe child must not inherit WS_MCP_SESSION_TOKEN")
	}
	for _, wantArg := range []string{"app-server", "features.apps=false", "features.plugins=false", "mcp_servers.demo.enabled=false"} {
		if !slices.Contains(started.Args, wantArg) {
			t.Fatalf("missing arg %q in %v", wantArg, started.Args)
		}
	}
	if !sawDecline {
		t.Fatal("expected unexpected server request to be declined with -32601")
	}
	if !slices.Equal(methods, []string{"initialize", "initialized", "model/list"}) {
		t.Fatalf("handshake methods = %v, want [initialize initialized model/list]", methods)
	}
}

func TestCodexModelProbePrecedenceAndWrappers(t *testing.T) {
	clearCodexSessionChoices("")
	t.Cleanup(func() { clearCodexSessionChoices("") })

	srv := startCodexProbeTestServer(t)
	home := filepath.Join(t.TempDir(), "codex-precedence")
	writeValidCodexAuth(t, home)

	t.Setenv(envCodexProbeFake, "1")
	t.Setenv(envCodexProbeAddr, srv.addr)

	backend := CodexBackend{
		Command:          fakeCodexCommand(t),
		ResolveCodexHome: func() string { return home },
	}

	// 1. models_cache.json with >=1 visible model beats probing.
	if err := os.WriteFile(filepath.Join(home, "models_cache.json"), []byte(`{"models":[{"slug":"cached-m1","visibility":"list","supported_reasoning_levels":[{"effort":"medium"}]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	models, efforts, err := backend.hostedChoices()
	if err != nil || len(models) != 1 || models[0].ID != "cached-m1" || !slices.Equal(efforts, []string{"medium"}) {
		t.Fatalf("cache precedence failed: (%v, %v, %v)", models, efforts, err)
	}
	if srv.startedCount() != 0 {
		t.Fatalf("expected 0 spawns when models_cache.json valid, got %d", srv.startedCount())
	}

	// 2. Live session choices beat models_cache.json and probing.
	codexModelsForHome(home, json.RawMessage(`{"data":[{"model":"live-m1","supportedReasoningEfforts":[{"reasoningEffort":"high"}]}]}`))
	models, efforts, err = backend.hostedChoicesForHome(home)
	if err != nil || len(models) != 1 || models[0].ID != "live-m1" || !slices.Equal(efforts, []string{"high"}) {
		t.Fatalf("session precedence failed: (%v, %v, %v)", models, efforts, err)
	}
	if srv.startedCount() != 0 {
		t.Fatalf("expected 0 spawns when live session choices valid, got %d", srv.startedCount())
	}

	// 3. Clearing session choices and replacing models_cache.json with empty list triggers probe via wrapper.
	clearCodexSessionChoices(home)
	if err := os.WriteFile(filepath.Join(home, "models_cache.json"), []byte(`{"models":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	models, _, err = backend.hostedChoicesForHome(home)
	if err != nil || len(models) != 2 || models[0].ID != "gpt-5.3-codex" {
		t.Fatalf("fallback probe failed: (%v, %v)", models, err)
	}
	if srv.startedCount() != 1 {
		t.Fatalf("expected 1 probe spawn, got %d", srv.startedCount())
	}
}

func TestCodexModelProbeCacheTTLNegativeClearAndBinaryGeneration(t *testing.T) {
	clearCodexSessionChoices("")
	now := time.Unix(1700000000, 0)
	prevNow := codexProbeNow
	codexProbeNow = func() time.Time { return now }
	t.Cleanup(func() {
		codexProbeNow = prevNow
		clearCodexSessionChoices("")
	})

	srv := startCodexProbeTestServer(t)
	homeA := filepath.Join(t.TempDir(), "homeA")
	homeB := filepath.Join(t.TempDir(), "homeB")
	writeValidCodexAuth(t, homeA)
	writeValidCodexAuth(t, homeB)

	t.Setenv(envCodexProbeFake, "1")
	t.Setenv(envCodexProbeAddr, srv.addr)
	t.Setenv(envCodexProbeMode, "by_home")

	backend := CodexBackend{Command: fakeCodexCommand(t)}

	// Initial probe populates cache for homeA and homeB separately.
	mA, _, err := backend.hostedChoicesForHomeContext(context.Background(), homeA)
	if err != nil || len(mA) != 1 || mA[0].ID != "codex-a-only" {
		t.Fatalf("homeA probe = (%v, %v)", mA, err)
	}
	mB, _, err := backend.hostedChoicesForHomeContext(context.Background(), homeB)
	if err != nil || len(mB) != 1 || mB[0].ID != "codex-b-only" {
		t.Fatalf("homeB probe = (%v, %v)", mB, err)
	}
	if srv.startedCount() != 2 {
		t.Fatalf("started = %d, want 2", srv.startedCount())
	}

	// Within choicesTTL, no respawn occurs.
	now = now.Add(choicesTTL - time.Second)
	if _, _, err := backend.hostedChoicesForHomeContext(context.Background(), homeA); err != nil {
		t.Fatal(err)
	}
	if srv.startedCount() != 2 {
		t.Fatalf("expected cache hit within choicesTTL, started = %d", srv.startedCount())
	}

	// Binary generation change invalidates probe cache even within TTL.
	InvalidateHarnessBinaries()
	if _, _, err := backend.hostedChoicesForHomeContext(context.Background(), homeA); err != nil {
		t.Fatal(err)
	}
	if srv.startedCount() != 3 {
		t.Fatalf("expected re-probe after InvalidateHarnessBinaries, started = %d", srv.startedCount())
	}

	// Passing choicesTTL expires entry.
	now = now.Add(choicesTTL + time.Second)
	if _, _, err := backend.hostedChoicesForHomeContext(context.Background(), homeA); err != nil {
		t.Fatal(err)
	}
	if srv.startedCount() != 4 {
		t.Fatalf("expected re-probe after choicesTTL expiry, started = %d", srv.startedCount())
	}

	// Negative error cache respects choicesFailTTL, bypassed immediately by clearCodexSessionChoices.
	clearCodexSessionChoices(homeA)
	t.Setenv(envCodexProbeMode, "models_error")
	if _, _, err := backend.hostedChoicesForHomeContext(context.Background(), homeA); err == nil {
		t.Fatal("expected error from failing model/list")
	}
	if srv.startedCount() != 5 {
		t.Fatalf("started = %d, want 5", srv.startedCount())
	}
	now = now.Add(choicesFailTTL - time.Second)
	if _, _, err := backend.hostedChoicesForHomeContext(context.Background(), homeA); err == nil {
		t.Fatal("expected cached negative error within choicesFailTTL")
	}
	if srv.startedCount() != 5 {
		t.Fatalf("negative cache should prevent respawn within fail TTL, started = %d", srv.startedCount())
	}

	// Refresh/sign-in clear resets negative probe cache for immediate retry.
	t.Setenv(envCodexProbeMode, "by_home")
	clearCodexSessionChoices("")
	mA, _, err = backend.hostedChoicesForHomeContext(context.Background(), homeA)
	if err != nil || len(mA) != 1 || mA[0].ID != "codex-a-only" {
		t.Fatalf("expected immediate recovery after clearCodexSessionChoices(\"\"): (%v, %v)", mA, err)
	}
	if srv.startedCount() != 6 {
		t.Fatalf("started = %d, want 6", srv.startedCount())
	}

	// Empty visible models triggers negative cache and recovers after fail TTL.
	clearCodexSessionChoices(homeB)
	t.Setenv(envCodexProbeMode, "empty_models")
	if _, _, err := backend.hostedChoicesForHomeContext(context.Background(), homeB); err == nil {
		t.Fatal("expected error when model/list returns no visible models")
	}
	if srv.startedCount() != 7 {
		t.Fatalf("started = %d, want 7", srv.startedCount())
	}
	now = now.Add(choicesFailTTL + time.Second)
	t.Setenv(envCodexProbeMode, "by_home")
	mB, _, err = backend.hostedChoicesForHomeContext(context.Background(), homeB)
	if err != nil || len(mB) != 1 || mB[0].ID != "codex-b-only" {
		t.Fatalf("expected recovery after choicesFailTTL: (%v, %v)", mB, err)
	}
	if srv.startedCount() != 8 {
		t.Fatalf("started = %d, want 8", srv.startedCount())
	}
}

func TestCodexModelProbeSingleFlightAndCancellation(t *testing.T) {
	clearCodexSessionChoices("")
	t.Cleanup(func() { clearCodexSessionChoices("") })

	srv := startCodexProbeTestServer(t)
	home := filepath.Join(t.TempDir(), "codex-singleflight")
	writeValidCodexAuth(t, home)

	t.Setenv(envCodexProbeFake, "1")
	t.Setenv(envCodexProbeAddr, srv.addr)
	t.Setenv(envCodexProbeMode, "hold_models")

	backend := CodexBackend{Command: fakeCodexCommand(t)}

	t.Run("shared_flight_and_partial_waiter_cancel", func(t *testing.T) {
		clearCodexSessionChoices(home)
		gate := srv.holdNext("gate_models")
		gateReleased := false
		defer func() {
			if !gateReleased {
				close(gate)
			}
		}()

		type result struct {
			models []ModelChoice
			err    error
		}
		ctxA, cancelA := context.WithCancel(context.Background())
		defer cancelA()
		resA := make(chan result, 1)
		resB := make(chan result, 1)

		go func() {
			m, _, err := backend.hostedChoicesForHomeContext(ctxA, home)
			resA <- result{models: m, err: err}
		}()
		// Wait until child reaches model/list gate, then join with caller B.
		srv.waitEvent(t, "gate_models")

		go func() {
			m, _, err := backend.hostedChoicesForHomeContext(context.Background(), home)
			resB <- result{models: m, err: err}
		}()
		// Cancel caller A while caller B is still waiting; verify flight stays alive.
		wstestutil.Wait(t, "second single-flight waiter registration", func() (bool, string) {
			codexProbeCache.mu.Lock()
			defer codexProbeCache.mu.Unlock()
			n := 0
			for _, f := range codexProbeCache.inflight {
				if f.waiters > n {
					n = f.waiters
				}
			}
			return n >= 2, fmt.Sprintf("waiters=%d", n)
		})

		cancelA()
		gotA := waitCodexProbeResult(t, resA, "cancelled single-flight waiter")
		if !errors.Is(gotA.err, context.Canceled) {
			t.Fatalf("caller A err = %v, want context.Canceled", gotA.err)
		}

		gateReleased = true
		close(gate)
		gotB := waitCodexProbeResult(t, resB, "surviving single-flight waiter")
		if gotB.err != nil || len(gotB.models) != 2 {
			t.Fatalf("caller B got (%v, %v), want 2 models", gotB.models, gotB.err)
		}
		if srv.startedCount() != 1 {
			t.Fatalf("started %d processes for shared flight, want 1", srv.startedCount())
		}
	})

	t.Run("last_waiter_cancel_kills_process_without_negative_cache", func(t *testing.T) {
		clearCodexSessionChoices(home)
		t.Setenv(envCodexProbeMode, "hang_init")

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			_, _, err := backend.hostedChoicesForHomeContext(ctx, home)
			errCh <- err
		}()

		srv.waitEvent(t, "started")
		cancel()
		err := waitCodexProbeResult(t, errCh, "last-waiter cancellation return")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}

		// Cancellation must not poison the negative cache for the next attempt.
		t.Setenv(envCodexProbeMode, "")
		models, _, err := backend.hostedChoicesForHomeContext(context.Background(), home)
		if err != nil || len(models) != 2 {
			t.Fatalf("expected recovery after caller cancel, got (%v, %v)", models, err)
		}
	})

	t.Run("invalidation_during_inflight_cancels_and_retries_with_fresh_generation", func(t *testing.T) {
		// Regression: clear(home) followed by clear("") must advance a single
		// monotonic clearSeq, kill/suppress the stale in-flight probe, and let
		// a live waiter retry cleanly against the current generation.
		clearCodexSessionChoices(home)
		t.Setenv(envCodexProbeMode, "hold_models")
		gate := srv.holdNext("gate_models")
		gateClosed := false
		defer func() {
			if !gateClosed {
				close(gate)
			}
		}()

		beforeStarts := srv.startedCount()
		type res struct {
			models []ModelChoice
			err    error
		}
		resCh := make(chan res, 1)
		go func() {
			m, _, err := backend.hostedChoicesForHomeContext(context.Background(), home)
			resCh <- res{models: m, err: err}
		}()
		srv.waitEvent(t, "gate_models")

		// Switch server mode so the post-invalidation retry gets updated default models,
		// then invalidate while keeping the caller context alive.
		t.Setenv(envCodexProbeMode, "")
		clearCodexSessionChoices("")

		got := waitCodexProbeResult(t, resCh, "waiter retry after invalidation")
		gateClosed = true
		close(gate)

		if got.err != nil || len(got.models) != 2 || got.models[0].ID != "gpt-5.3-codex" {
			t.Fatalf("waiter after invalidation got (%v, %v), want 2 fresh models", got.models, got.err)
		}
		if srv.startedCount() != beforeStarts+2 {
			t.Fatalf("startedCount = %d, want %d (invalidated child + retry child)", srv.startedCount(), beforeStarts+2)
		}
	})
}

func TestCodexModelProbeTimeout(t *testing.T) {
	clearCodexSessionChoices("")
	prevTimeout := codexModelProbeTimeout
	// Include race-instrumented child startup in the CI-aware failure budget.
	// This success path waits out the whole budget (hang_init), so it keeps the
	// legacy 5s (15s on CI) scaled budget instead of the 1m/3m positive-wait
	// default; frozen in the testwait baseline until a fake-clock migration.
	codexModelProbeTimeout = time.Until(wstestutil.Deadline(t, 5*time.Second))
	t.Cleanup(func() {
		codexModelProbeTimeout = prevTimeout
		clearCodexSessionChoices("")
	})

	srv := startCodexProbeTestServer(t)
	home := filepath.Join(t.TempDir(), "codex-timeout")
	writeValidCodexAuth(t, home)

	t.Setenv(envCodexProbeFake, "1")
	t.Setenv(envCodexProbeAddr, srv.addr)
	t.Setenv(envCodexProbeMode, "hang_init")

	backend := CodexBackend{Command: fakeCodexCommand(t)}
	_, _, err := backend.hostedChoicesForHomeContext(context.Background(), home)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if srv.startedCount() != 1 {
		t.Fatalf("started = %d, want 1", srv.startedCount())
	}
}

func TestCodexResolvedBinaryExists(t *testing.T) {
	// Stale process PATH contains no binaries; resolved directory still finds bare/node commands.
	t.Setenv("PATH", t.TempDir())
	binDir := t.TempDir()
	unwrappedNode := filepath.Join(binDir, "node.exe")
	if err := os.WriteFile(unwrappedNode, []byte("stub"), 0o700); err != nil {
		t.Fatal(err)
	}
	bareTool := filepath.Join(binDir, "custom-codex")
	if err := os.WriteFile(bareTool, []byte("stub"), 0o700); err != nil {
		t.Fatal(err)
	}

	resolved := wsexec.ResolveResult{
		Path:                filepath.Join(binDir, "codex.cmd"),
		Source:              wsexec.BinarySourceRegistryPath,
		RegistryPathEntries: []string{binDir},
	}
	if !codexResolvedBinaryExists(unwrappedNode, resolved) {
		t.Fatalf("expected unwrapped node path %q to exist", unwrappedNode)
	}
	if !codexResolvedBinaryExists("custom-codex", resolved) {
		t.Fatal("expected bare command inside harnessBinaryEnvironment PATH to be found despite empty process PATH")
	}
	if codexResolvedBinaryExists("missing-codex", resolved) {
		t.Fatal("expected missing bare command to report false")
	}
	if codexResolvedBinaryExists(filepath.Join(binDir, "missing-node.exe"), resolved) {
		t.Fatal("expected missing path-qualified binary to report false")
	}
}
