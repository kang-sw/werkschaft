package werk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcpframe"
)

type rpcServer struct {
	t       *testing.T
	methods []string
	auth    string
	onCall  func(w http.ResponseWriter, params json.RawMessage)
}

func (s *rpcServer) handler(w http.ResponseWriter, r *http.Request) {
	s.auth = r.Header.Get("Authorization")
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	body, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(body, &req)
	s.methods = append(s.methods, req.Method)
	write := func(result string) {
		io.WriteString(w, `{"jsonrpc":"2.0","id":`+string(req.ID)+`,"result":`+result+`}`)
	}
	switch req.Method {
	case "initialize":
		write(`{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"ws-mcp"}}`)
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "tools/list":
		write(`{"tools":[{"name":"exec.shell","description":"run","inputSchema":{"type":"object"}}]}`)
	case "tools/call":
		if s.onCall != nil {
			s.onCall(w, req.Params)
			return
		}
		write(`{"content":[{"type":"text","text":"line1"},{"type":"text","text":"line2"}],"isError":false}`)
	}
}

func TestMCPHandshakeListAndCall(t *testing.T) {
	s := &rpcServer{t: t}
	srv := httptest.NewServer(http.HandlerFunc(s.handler))
	defer srv.Close()
	m := &MCP{URL: srv.URL, Token: "bearer-secret", Version: "1.0.0"}
	tools, err := m.ListTools(context.Background())
	if err != nil || len(tools) != 1 || tools[0].Name != "exec.shell" {
		t.Fatalf("tools = %v, %v", tools, err)
	}
	res, err := m.Call(context.Background(), "exec.shell", json.RawMessage(`{"cmd":"ls"}`))
	if err != nil || res.Text != "line1\nline2" || res.IsError {
		t.Fatalf("call = %+v, %v", res, err)
	}
	if got := strings.Join(s.methods, ","); got != "initialize,notifications/initialized,tools/list,tools/call" {
		t.Errorf("methods = %s", got)
	}
	if s.auth != "Bearer bearer-secret" {
		t.Errorf("authorization = %q", s.auth)
	}
	if strings.Contains(m.String(), "bearer-secret") {
		t.Error("the printed client shows its bearer")
	}
}

func TestMCPCallToolErrorAndRPCError(t *testing.T) {
	s := &rpcServer{t: t}
	srv := httptest.NewServer(http.HandlerFunc(s.handler))
	defer srv.Close()
	m := &MCP{URL: srv.URL, Token: "t"}
	s.onCall = func(w http.ResponseWriter, _ json.RawMessage) {
		io.WriteString(w, `{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"refused"}],"isError":true}}`)
	}
	res, err := m.Call(context.Background(), "exec.shell", nil)
	if err != nil || !res.IsError || res.Text != "refused" {
		t.Fatalf("tool error = %+v, %v", res, err)
	}
	s.onCall = func(w http.ResponseWriter, _ json.RawMessage) {
		io.WriteString(w, `{"jsonrpc":"2.0","id":3,"error":{"code":-32601,"message":"no such tool"}}`)
	}
	if _, err := m.Call(context.Background(), "nope", nil); err == nil || !strings.Contains(err.Error(), "no such tool") || errors.Is(err, ErrDeliveryUnknown) {
		t.Fatalf("rpc error = %v", err)
	}
}

func TestMCPRefusedTokenSaysSo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer srv.Close()
	m := &MCP{URL: srv.URL, Token: "t", ConnectWait: time.Millisecond}
	_, err := m.ListTools(context.Background())
	if err == nil || !strings.Contains(err.Error(), "refused the session token") {
		t.Fatalf("err = %v", err)
	}
}

// A call made while the daemon is replaced waits for it and runs once it is
// back, with no second handshake: the route serves a session from the token.
func TestMCPCallWaitsOutAnUnreachableDaemon(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	m := &MCP{URL: "http://" + addr, Token: "t", ConnectWait: 5 * time.Second}
	m.inited = true

	var calls atomic.Int32
	go func() {
		time.Sleep(400 * time.Millisecond)
		l2, err := net.Listen("tcp", addr)
		if err != nil {
			return
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"back"}]}}`)
		})}
		go srv.Serve(l2)
		time.AfterFunc(3*time.Second, func() { srv.Close() })
	}()
	res, err := m.Call(context.Background(), "exec.shell", nil)
	if err != nil || res.Text != "back" || calls.Load() != 1 {
		t.Fatalf("call = %+v, %v, server calls %d", res, err, calls.Load())
	}
}

// A connection that drops after the request was sent leaves delivery
// unknown: the client does not send the call again.
func TestMCPDroppedConnectionIsNotRetried(t *testing.T) {
	var seen atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Add(1)
		hj := w.(http.Hijacker)
		conn, _, _ := hj.Hijack()
		conn.Close()
	}))
	defer srv.Close()
	m := &MCP{URL: srv.URL, Token: "t"}
	m.inited = true
	_, err := m.Call(context.Background(), "exec.shell", nil)
	if !errors.Is(err, ErrDeliveryUnknown) {
		t.Fatalf("err = %v", err)
	}
	if seen.Load() != 1 {
		t.Errorf("the dropped call was sent %d times", seen.Load())
	}
}

func TestMCPCorrelatedCallDoesNotChangeArguments(t *testing.T) {
	captured := make(chan json.RawMessage, 1)
	server := &rpcServer{onCall: func(w http.ResponseWriter, params json.RawMessage) {
		captured <- params
		io.WriteString(w, `{"jsonrpc":"2.0","id":2,"result":{"content":[]}}`)
	}}
	endpoint := httptest.NewServer(http.HandlerFunc(server.handler))
	defer endpoint.Close()
	client := &MCP{URL: endpoint.URL, Token: "fixture"}
	if _, err := client.CallCorrelated(context.Background(), "fs.write", json.RawMessage(`{"path":"test","content":"data"}`), "call_fixture"); err != nil {
		t.Fatal(err)
	}
	var args struct {
		Arguments map[string]string `json:"arguments"`
		Meta      map[string]string `json:"_meta"`
	}
	if err := json.Unmarshal(<-captured, &args); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(args.Arguments, map[string]string{"path": "test", "content": "data"}) || args.Meta[mcpframe.ToolCallIDMeta] != "call_fixture" {
		t.Fatalf("call params = %+v", args)
	}
}

func TestMCPDoesNotFollowToolCallRedirect(t *testing.T) {
	var redirected atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirected.Store(true)
	}))
	defer target.Close()
	server := &rpcServer{onCall: func(w http.ResponseWriter, _ json.RawMessage) {
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
	}}
	endpoint := httptest.NewServer(http.HandlerFunc(server.handler))
	defer endpoint.Close()
	client := &MCP{URL: endpoint.URL, Token: "fixture"}
	if _, err := client.Call(context.Background(), "fs.write", nil); !errors.Is(err, ErrDeliveryUnknown) || redirected.Load() {
		t.Fatalf("call error = %v, followed redirect = %v", err, redirected.Load())
	}
}

func runPositiveRetryAfterCall(t *testing.T, onAttempt func(int32)) int32 {
	t.Helper()
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if onAttempt != nil {
			onAttempt(n)
		}
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"delayed-ok"}],"isError":false}}`)
	}))
	defer srv.Close()
	m := &MCP{URL: srv.URL, Token: "tok", ConnectWait: 3 * time.Second}
	m.inited = true
	res, err := m.Call(context.Background(), "tickets.query", nil)
	if err != nil {
		t.Fatalf("Call after positive Retry-After failed: %v", err)
	}
	if res.Text != "delayed-ok" || res.IsError {
		t.Fatalf("Call result = %+v, want delayed-ok", res)
	}
	return attempts.Load()
}

func TestMCPRetriesPreDispatch503WithRetryAfterAndFailsFastOn401(t *testing.T) {
	t.Run("retries_503_on_tools_call_and_succeeds_on_attempt_2", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := attempts.Add(1)
			if n == 1 {
				w.Header().Set("Retry-After", "0")
				http.Error(w, "service unavailable", http.StatusServiceUnavailable)
				return
			}
			io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"recovered"}],"isError":false}}`)
		}))
		defer srv.Close()
		m := &MCP{URL: srv.URL, Token: "tok", ConnectWait: 2 * time.Second}
		m.inited = true
		res, err := m.Call(context.Background(), "tickets.query", nil)
		if err != nil {
			t.Fatalf("Call after 503 retry failed: %v", err)
		}
		if res.Text != "recovered" || res.IsError {
			t.Fatalf("Call result = %+v, want recovered", res)
		}
		if got := attempts.Load(); got != 2 {
			t.Fatalf("attempts = %d, want 2 (1x 503 + 1x 200)", got)
		}
	})

	t.Run("retries_503_during_initialize_and_initialized_notification", func(t *testing.T) {
		var initAttempts, initedAttempts, callAttempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Method string          `json:"method"`
				ID     json.RawMessage `json:"id"`
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			if err := json.Unmarshal(body, &req); err != nil {
				t.Errorf("unmarshal request %q: %v", body, err)
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			switch req.Method {
			case "initialize":
				if initAttempts.Add(1) == 1 {
					w.Header().Set("Retry-After", "0")
					http.Error(w, "service unavailable", http.StatusServiceUnavailable)
					return
				}
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{}}`, req.ID)
			case "notifications/initialized":
				if initedAttempts.Add(1) == 1 {
					w.Header().Set("Retry-After", "0")
					http.Error(w, "service unavailable", http.StatusServiceUnavailable)
					return
				}
				w.WriteHeader(http.StatusAccepted)
			case "tools/call":
				callAttempts.Add(1)
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"content":[{"type":"text","text":"initialized-then-ok"}],"isError":false}}`, req.ID)
			default:
				t.Errorf("unexpected JSON-RPC method %q", req.Method)
				http.Error(w, "unexpected method", http.StatusBadRequest)
			}
		}))
		defer srv.Close()
		m := &MCP{URL: srv.URL, Token: "tok", ConnectWait: 3 * time.Second}
		res, err := m.Call(context.Background(), "tickets.query", nil)
		if err != nil {
			t.Fatalf("Call with uninitialized 503 retries failed: %v", err)
		}
		if res.Text != "initialized-then-ok" || res.IsError {
			t.Fatalf("Call result = %+v, want initialized-then-ok", res)
		}
		if initAttempts.Load() != 2 || initedAttempts.Load() != 2 || callAttempts.Load() != 1 {
			t.Fatalf("attempts initialize=%d initialized=%d call=%d, want 2 / 2 / 1",
				initAttempts.Load(), initedAttempts.Load(), callAttempts.Load())
		}
	})

	t.Run("retries_positive_retry_after_to_success", func(t *testing.T) {
		attempts := runPositiveRetryAfterCall(t, nil)
		if attempts != 2 {
			t.Fatalf("attempts = %d, want 2", attempts)
		}
	})

	t.Run("exhausted_503_does_not_fire_premature_extra_post", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)
			w.Header().Set("Retry-After", "1")
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		}))
		defer srv.Close()
		// ConnectWait (400ms) > base backoff (250ms) but < Retry-After (1s), so
		// stopping at 1 attempt proves Retry-After rather than 250ms governed the wait.
		m := &MCP{URL: srv.URL, Token: "tok", ConnectWait: 400 * time.Millisecond}
		m.inited = true
		_, err := m.Call(context.Background(), "tickets.query", nil)
		if !errors.Is(err, ErrNotDelivered) {
			t.Fatalf("exhausted 503 err = %v, want ErrNotDelivered", err)
		}
		if errors.Is(err, ErrDeliveryUnknown) {
			t.Fatalf("pre-dispatch 503 must not be classified as ErrDeliveryUnknown: %v", err)
		}
		if got := attempts.Load(); got != 1 {
			t.Fatalf("attempts = %d, want exact 1 (Retry-After 1s exceeds 400ms ConnectWait)", got)
		}
	})

	t.Run("overflow_retry_after_does_not_hammer_retries", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)
			w.Header().Set("Retry-After", "9223372037")
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		}))
		defer srv.Close()
		m := &MCP{URL: srv.URL, Token: "tok", ConnectWait: 500 * time.Millisecond}
		m.inited = true
		_, err := m.Call(context.Background(), "tickets.query", nil)
		if !errors.Is(err, ErrNotDelivered) {
			t.Fatalf("overflow Retry-After err = %v, want ErrNotDelivered", err)
		}
		if got := attempts.Load(); got != 1 {
			t.Fatalf("attempts = %d, want exact 1 (saturated Retry-After exceeds ConnectWait)", got)
		}
	})

	t.Run("fails_fast_on_401_without_retrying", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		}))
		defer srv.Close()
		m := &MCP{URL: srv.URL, Token: "tok", ConnectWait: 2 * time.Second}
		m.inited = true
		_, err := m.Call(context.Background(), "tickets.query", nil)
		if err == nil || !strings.Contains(err.Error(), "refused the session token (401)") {
			t.Fatalf("401 err = %v, want refused the session token (401)", err)
		}
		if got := attempts.Load(); got != 1 {
			t.Fatalf("401 attempts = %d, want 1 (no retry)", got)
		}
	})

	t.Run("parseMCPRetryAfter", func(t *testing.T) {
		base := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
		if d, ok := parseMCPRetryAfter("1", base); !ok || d != time.Second {
			t.Fatalf("parseMCPRetryAfter(1) = (%v, %v), want (1s, true)", d, ok)
		}
		if d, ok := parseMCPRetryAfter("0", base); ok || d != 0 {
			t.Fatalf("parseMCPRetryAfter(0) = (%v, %v), want (0, false)", d, ok)
		}
		if d, ok := parseMCPRetryAfter("-5", base); ok || d != 0 {
			t.Fatalf("parseMCPRetryAfter(-5) = (%v, %v), want (0, false)", d, ok)
		}
		if d, ok := parseMCPRetryAfter("-99999999999999999999", base); ok || d != 0 {
			t.Fatalf("parseMCPRetryAfter(-99999999999999999999) = (%v, %v), want (0, false)", d, ok)
		}
		if d, ok := parseMCPRetryAfter("9223372037", base); !ok || d != time.Duration(math.MaxInt64) {
			t.Fatalf("parseMCPRetryAfter(9223372037) = (%v, %v), want (MaxInt64, true)", d, ok)
		}
		if d, ok := parseMCPRetryAfter("99999999999999999999", base); !ok || d != time.Duration(math.MaxInt64) {
			t.Fatalf("parseMCPRetryAfter(99999999999999999999) = (%v, %v), want (MaxInt64, true)", d, ok)
		}
		if d, ok := parseMCPRetryAfter(base.Add(3*time.Second).Format(http.TimeFormat), base); !ok || d != 3*time.Second {
			t.Fatalf("parseMCPRetryAfter(HTTP-date) = (%v, %v), want (3s, true)", d, ok)
		}
		if d, ok := parseMCPRetryAfter(base.Add(-3*time.Second).Format(http.TimeFormat), base); ok || d != 0 {
			t.Fatalf("parseMCPRetryAfter(past HTTP-date) = (%v, %v), want (0, false)", d, ok)
		}
		if _, ok := parseMCPRetryAfter("", base); ok {
			t.Fatal("parseMCPRetryAfter(empty) unexpectedly succeeded")
		}
	})
}

func TestMCPDefaultClientDisablesKeepAliveAndRetriesAfterRestart(t *testing.T) {
	t.Run("default_transport_disables_keepalive_and_proxy_and_is_reused", func(t *testing.T) {
		m := &MCP{}
		c1 := m.client()
		c2 := m.client()
		if c1.Transport == nil || c1.Transport != c2.Transport {
			t.Fatalf("expected shared non-nil default transport, got %p and %p", c1.Transport, c2.Transport)
		}
		tr, ok := c1.Transport.(*http.Transport)
		if !ok {
			t.Fatalf("default transport = %T, want *http.Transport", c1.Transport)
		}
		if !tr.DisableKeepAlives {
			t.Fatal("default transport DisableKeepAlives = false, want true")
		}
		if tr.Proxy != nil {
			t.Fatal("default transport Proxy != nil, want nil")
		}

		custom := &http.Client{Transport: &http.Transport{}}
		mCustom := &MCP{HTTP: custom}
		if got := mCustom.client(); got.Transport != custom.Transport {
			t.Fatalf("custom m.HTTP transport not honored: got %p, want %p", got.Transport, custom.Transport)
		}
	})

	t.Run("honors_non_nil_default_client_transport_and_restores_default_on_nil", func(t *testing.T) {
		prev := http.DefaultClient
		t.Cleanup(func() { http.DefaultClient = prev })

		sentinelErr := errors.New("sentinel redirect")
		customTR := &http.Transport{}
		http.DefaultClient = &http.Client{
			Transport: customTR,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return sentinelErr
			},
		}

		c := (&MCP{}).client()
		if c.Transport != customTR {
			t.Fatalf("client Transport = %p, want custom DefaultClient.Transport %p", c.Transport, customTR)
		}
		if c.CheckRedirect == nil || !errors.Is(c.CheckRedirect(nil, nil), http.ErrUseLastResponse) {
			t.Fatal("client CheckRedirect did not enforce http.ErrUseLastResponse")
		}
		if !errors.Is(http.DefaultClient.CheckRedirect(nil, nil), sentinelErr) {
			t.Fatal("http.DefaultClient.CheckRedirect was mutated")
		}

		http.DefaultClient = prev
		if http.DefaultClient != nil && http.DefaultClient.Transport != nil {
			t.Fatalf("expected restored http.DefaultClient.Transport to be nil, got %T", http.DefaultClient.Transport)
		}
		restored := (&MCP{}).client()
		if restored.Transport != defaultMCPHTTPClient().Transport {
			t.Fatalf("restored transport = %p, want defaultMCPHTTPClient().Transport %p", restored.Transport, defaultMCPHTTPClient().Transport)
		}
		tr, ok := restored.Transport.(*http.Transport)
		if !ok {
			t.Fatalf("restored transport = %T, want *http.Transport", restored.Transport)
		}
		if !tr.DisableKeepAlives {
			t.Fatal("restored default transport DisableKeepAlives = false, want true")
		}
		if tr.Proxy != nil {
			t.Fatal("restored default transport Proxy != nil, want nil")
		}
	})

	t.Run("restarts_between_posts_dial_fresh_and_retry", func(t *testing.T) {
		ln1, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln1.Addr().String()
		srv1 := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"first"}]}}`)
		})}
		go srv1.Serve(ln1)

		m := &MCP{URL: "http://" + addr, Token: "t", ConnectWait: 100 * time.Millisecond}
		m.inited = true

		res1, err := m.Call(context.Background(), "exec.shell", nil)
		if err != nil || res1.Text != "first" {
			srv1.Close()
			t.Fatalf("first Call = %+v, %v", res1, err)
		}

		// Shut down the first server completely before the second POST.
		// With DisableKeepAlives: true, no idle socket remains in the pool,
		// so the next POST dials fresh and classifies refusal as ErrNotDelivered.
		srv1.Close()

		_, err = m.Call(context.Background(), "exec.shell", nil)
		if !errors.Is(err, ErrNotDelivered) {
			t.Fatalf("second Call while down err = %v, want ErrNotDelivered", err)
		}
		if errors.Is(err, ErrDeliveryUnknown) {
			t.Fatalf("second Call while down misclassified as ErrDeliveryUnknown: %v", err)
		}

		ln2, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		srv2 := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"second"}]}}`)
		})}
		defer srv2.Close()
		go srv2.Serve(ln2)

		m.ConnectWait = 5 * time.Second
		res2, err := m.Call(context.Background(), "exec.shell", nil)
		if err != nil || res2.Text != "second" {
			t.Fatalf("third Call after restart = %+v, %v", res2, err)
		}
	})
}
