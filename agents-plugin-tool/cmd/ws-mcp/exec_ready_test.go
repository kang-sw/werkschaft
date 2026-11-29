package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// execReadyTools are the exec tools a cutover session lists, however the
// harness spells their separator.
var execReadyTools = []string{"exec_run", "exec_shell", "exec_stop", "exec_tail", "exec_list", "exec_write"}

// listTools runs initialize and tools/list on a session accepted for hello
// and returns the listed names (separators normalised) once it answers.
func listTools(t *testing.T, f *callerBindingFixture, hello wsdashboard.ProxyHello) <-chan []string {
	t.Helper()
	server := f.accept(t, hello)
	out := make(chan []string, 1)
	go func() {
		const reqs = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"claude-code","version":"2.1.326"}}}` + "\n" +
			`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}` + "\n"
		var buf bytes.Buffer
		_ = server.ServeStdio(context.Background(), strings.NewReader(reqs), &buf)
		var names []string
		for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
			var resp struct {
				ID     int `json:"id"`
				Result struct {
					Tools []struct {
						Name string `json:"name"`
					} `json:"tools"`
				} `json:"result"`
			}
			if json.Unmarshal([]byte(line), &resp) == nil && resp.ID == 2 {
				for _, tool := range resp.Result.Tools {
					names = append(names, strings.ReplaceAll(tool.Name, ".", "_"))
				}
			}
		}
		out <- names
	}()
	return out
}

func execReadyFixture(t *testing.T) (*callerBindingFixture, wsdashboard.ProxyHello) {
	f := newCallerBindingFixture(t)
	hello := f.hello
	hello.Harness, hello.Conversation, hello.ExecCutover = "claude", f.worker, "claude"
	return f, hello
}

func requireExecTools(t *testing.T, names []string) {
	t.Helper()
	for _, want := range execReadyTools {
		if !slices.Contains(names, want) {
			t.Fatalf("tool list %v lacks %s", names, want)
		}
	}
}

func TestCutoverConnectionsFirstToolListWaitsForHostedExec(t *testing.T) {
	f, hello := execReadyFixture(t)
	ready := make(chan struct{})
	f.host.execReady = ready
	listed := listTools(t, f, hello)
	select {
	case names := <-listed:
		t.Fatalf("the cutover tool list answered before the hosted exec bound: %v", names)
	case <-time.After(200 * time.Millisecond):
	}
	f.host.exec.Store(&execjob.Hosted{})
	close(ready)
	select {
	case names := <-listed:
		requireExecTools(t, names)
	case <-time.After(5 * time.Second):
		t.Fatal("the cutover tool list never answered after the hosted exec bound")
	}
}

func TestNonCutoverAndConversationlessConnectionsNeverWaitForHostedExec(t *testing.T) {
	f, cutover := execReadyFixture(t)
	f.host.execReady = make(chan struct{}) // never closed
	for name, hello := range map[string]wsdashboard.ProxyHello{
		"no cutover": func() wsdashboard.ProxyHello { h := cutover; h.ExecCutover = ""; return h }(),
		"no conversation": func() wsdashboard.ProxyHello {
			h := cutover
			h.Conversation = ""
			return h
		}(),
	} {
		select {
		case names := <-listTools(t, f, hello):
			for _, tool := range execReadyTools {
				if slices.Contains(names, tool) {
					t.Fatalf("%s: lists %s without a bound hosted exec", name, tool)
				}
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: the tool list waited for the hosted exec", name)
		}
	}
}

func TestExecForWaitBounds(t *testing.T) {
	within := func(what string, limit time.Duration, fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { fn(); close(done) }()
		select {
		case <-done:
		case <-time.After(limit):
			t.Fatalf("%s did not return within %v", what, limit)
		}
	}
	t.Run("bound fast path ignores an open gate", func(t *testing.T) {
		h := &proxyHost{execReady: make(chan struct{})}
		want := &execjob.Hosted{}
		h.exec.Store(want)
		within("bound lookup", time.Second, func() {
			if h.execFor(true, "c")() != want {
				t.Error("did not return the bound exec")
			}
		})
	})
	t.Run("a settled failure returns at once", func(t *testing.T) {
		ready := make(chan struct{})
		close(ready)
		h := &proxyHost{execReady: ready}
		within("failed-store lookup", time.Second, func() {
			if h.execFor(true, "c")() != nil {
				t.Error("returned an exec for a failed store")
			}
		})
	})
	t.Run("an unsettled gate stops waiting at the deadline", func(t *testing.T) {
		old := execReadyWait
		execReadyWait = 5 * time.Millisecond
		t.Cleanup(func() { execReadyWait = old })
		var logged bytes.Buffer
		h := &proxyHost{execReady: make(chan struct{}), logw: &logged}
		lookup := h.execFor(true, "conv-7")
		var calls atomic.Int32
		within("timed-out lookups", 2*time.Second, func() {
			for range 3 {
				if lookup() != nil {
					t.Error("returned an exec nobody bound")
				}
				calls.Add(1)
			}
		})
		if calls.Load() != 3 {
			t.Fatalf("lookups = %d", calls.Load())
		}
		if got := logged.String(); strings.Count(got, "conv-7") != 1 || !strings.Contains(got, "hosted exec not ready") {
			t.Fatalf("timeout log = %q, want one line naming the conversation", got)
		}
	})
	t.Run("no gate or no cutover never waits", func(t *testing.T) {
		within("ungated lookups", time.Second, func() {
			_ = (&proxyHost{}).execFor(true, "c")()
			_ = (&proxyHost{execReady: make(chan struct{})}).execFor(false, "c")()
		})
	})
}
