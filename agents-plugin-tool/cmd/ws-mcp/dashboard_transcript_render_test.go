package main

import (
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// Before StartDaemon binds the daemon, the late-bound transcript host is an
// untyped nil, so hosted renders list no transcript.* instead of a
// (*wsdashboard.Daemon)(nil) that compares non-nil. Once bound, it is the
// daemon, and the runner hooks expose the same accessor.
func TestDaemonReadersTranscriptHostLateBinding(t *testing.T) {
	r := &daemonReaders{}
	if host := r.transcript(); host != nil {
		t.Fatalf("unbound daemon yielded a non-nil transcript host %#v", host)
	}
	d := &wsdashboard.Daemon{}
	r.live.Store(d)
	if host, ok := r.transcript().(*wsdashboard.Daemon); !ok || host != d {
		t.Fatalf("bound transcript host = %#v", r.transcript())
	}
	hooks := r.runnerHooks(nil, companionRunnerHooks{})
	if hooks.transcript == nil || hooks.transcript() != mcp.TranscriptHost(d) {
		t.Fatal("runner hooks do not late-bind the daemon's transcript host")
	}
}

// withConversation names the hosted connection's conversation for key and
// keeps a conversation the render already names.
func TestHostedRenderWithConversation(t *testing.T) {
	const key = "ws-key-for-render"
	if got := withConversation(mcp.HostedRender{}, key).Conversation; got != wsmailbox.ReplyID(key) {
		t.Fatalf("conversation = %q, want %q", got, wsmailbox.ReplyID(key))
	}
	if got := withConversation(mcp.HostedRender{Conversation: "explicit"}, key).Conversation; got != "explicit" {
		t.Fatalf("explicit conversation replaced: %q", got)
	}
	if got := withConversation(mcp.HostedRender{}, "").Conversation; got != "" {
		t.Fatalf("keyless render named a conversation: %q", got)
	}
}
