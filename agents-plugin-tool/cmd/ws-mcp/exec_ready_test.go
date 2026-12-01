package main

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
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
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "tool listing stopped", done)
	})
	go func() {
		defer close(done)
		const reqs = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"claude-code","version":"2.1.326"}}}` + "\n" +
			`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}` + "\n"
		var buf bytes.Buffer
		_ = server.ServeStdio(ctx, strings.NewReader(reqs), &buf)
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

func TestCutoverConnectionsToolListWaitsForASettledBinding(t *testing.T) {
	f, hello := execReadyFixture(t)
	ready := make(chan struct{})
	f.host.execReady = ready
	// Always settle the gate before joining listTools, including on failure.
	settled := false
	defer func() {
		if !settled {
			close(ready)
		}
	}()
	listed := listTools(t, f, hello)
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	// An unbuffered send can complete only when the production lookup is
	// receiving at its readiness boundary. No scheduler observation window.
	select {
	case ready <- struct{}{}:
		close(ready)
		settled = true
	case names := <-listed:
		t.Fatalf("tool list returned before readiness: %v", names)
	case <-timer.C:
		t.Fatal("tool lookup did not reach its readiness gate")
	}
	names := receiveExecTools(t, listed)
	for _, tool := range execReadyTools {
		if slices.Contains(names, tool) {
			t.Fatalf("failed binding listed %s", tool)
		}
	}
}

func TestCutoverConnectionsFirstToolListWaitsForHostedExec(t *testing.T) {
	f, hello := execReadyFixture(t)
	ready := make(chan struct{})
	f.host.execReady = ready
	defer closeReadyOnFailure(ready)()
	listed := listTools(t, f, hello)
	// execFor has no test callback between its fast-path load and gate
	// receive. These tests are serial and only this host has a live lookup.
	// Observe its request handler parked in that select before binding, so
	// the wake must reload the valid exec.
	buf := make([]byte, 64<<10)
	wstestutil.Wait(t, "first tool list waits inside execFor", func() (bool, string) {
		var n int
		for {
			n = runtime.Stack(buf, true)
			if n < len(buf) {
				break
			}
			buf = make([]byte, 2*len(buf))
		}
		for _, stack := range strings.Split(string(buf[:n]), "\n\n") {
			frames := strings.Split(stack, "\n")
			if len(frames) > 1 && strings.Contains(frames[0], "[select]") &&
				strings.Contains(frames[1], ".execFor.func") {
				return true, "listing waits on readiness gate"
			}
		}
		return false, "listing has not reached the gate select"
	})
	f.host.exec.Store(&execjob.Hosted{})
	close(ready)
	requireExecTools(t, receiveExecTools(t, listed))
}

// closeReadyOnFailure releases a gate before listTools cleanup joins its
// goroutine; a successful test has already closed it.
func closeReadyOnFailure(ready chan struct{}) func() {
	return func() {
		select {
		case <-ready:
		default:
			close(ready)
		}
	}
}

func receiveExecTools(t *testing.T, listed <-chan []string) []string {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case names := <-listed:
		return names
	case <-timer.C:
		t.Fatal("tool listing did not complete")
	}
	return nil
}

func TestNonCutoverAndConversationlessConnectionsNeverWaitForHostedExec(t *testing.T) {
	f, cutover := execReadyFixture(t)
	ready := make(chan struct{})
	f.host.execReady = ready // stays open throughout the assertions
	defer close(ready)
	for name, hello := range map[string]wsdashboard.ProxyHello{
		"no cutover": func() wsdashboard.ProxyHello { h := cutover; h.ExecCutover = ""; return h }(),
		"no conversation": func() wsdashboard.ProxyHello {
			h := cutover
			h.Conversation = ""
			return h
		}(),
	} {
		names := receiveExecTools(t, listTools(t, f, hello))
		for _, tool := range execReadyTools {
			if slices.Contains(names, tool) {
				t.Fatalf("%s: lists %s without a bound hosted exec", name, tool)
			}
		}
	}
}

func TestExecForWaitBounds(t *testing.T) {
	within := func(t *testing.T, what string, fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { fn(); close(done) }()
		t.Cleanup(func() { wstestutil.WaitSignal(t, what+" cleanup", done) })
		wstestutil.WaitSignal(t, what, done)
	}
	t.Run("bound fast path ignores an open gate", func(t *testing.T) {
		ready := make(chan struct{})
		h := &proxyHost{execReady: ready}
		defer close(ready)
		want := &execjob.Hosted{}
		h.exec.Store(want)
		within(t, "bound lookup", func() {
			if h.execFor(true, "c")() != want {
				t.Error("did not return the bound exec")
			}
		})
	})
	t.Run("a settled failure returns at once", func(t *testing.T) {
		ready := make(chan struct{})
		close(ready)
		h := &proxyHost{execReady: ready}
		within(t, "failed-store lookup", func() {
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
		ready := make(chan struct{})
		h := &proxyHost{execReady: ready, logw: &logged}
		defer close(ready)
		lookup := h.execFor(true, "conv-7")
		var calls atomic.Int32
		within(t, "timed-out lookups", func() {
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
		ready := make(chan struct{})
		h := &proxyHost{execReady: ready}
		defer close(ready)
		within(t, "ungated lookups", func() {
			_ = (&proxyHost{}).execFor(true, "c")()
			_ = h.execFor(false, "c")()
		})
	})
}
