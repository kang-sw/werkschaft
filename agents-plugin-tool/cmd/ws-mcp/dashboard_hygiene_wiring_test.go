package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// hygienePoked reports whether the scheduler holds an untaken poke for replyID.
// The scheduler never starts here, so a poke stays.
func hygienePoked(n *mcp.WhiteboardNudges, replyID string) bool {
	return reflect.ValueOf(n).Elem().FieldByName("hygienePending").MapIndex(reflect.ValueOf(replyID)).IsValid()
}

// The runner exists before the scheduler, so its two wakeup callbacks reach the
// scheduler late; the board stores' hygiene notification is installed with them.
func TestDaemonHygieneWiring(t *testing.T) {
	hello := cliHello(t)
	for _, name := range []string{"WS_CACHE_HOME", "WS_CONFIG_HOME", "WS_MCP_PROJECT_ROOT", "WS_RSRC_ROOT", "WS_MCP_NO_DASHBOARD", "WS_MCP_CONFIG_MANIFESTS"} {
		t.Setenv(name, hello.Env[name])
	}
	dir := filepath.Join(hello.Env["WS_CACHE_HOME"], "dashboard")
	boards := mcp.NewWhiteboardStores(dir, io.Discard)
	records, sessions, readers := newDaemonReaders(boards)
	hooks := readers.runnerHooks(records, companionRunnerHooks{})
	runner := newAgentRunnerWithHooks(dir, io.Discard, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, hooks, nil, boards, nil, nil, nil, nil, sessions.Notes)
	nudges := mcp.NewWhiteboardNudges(dir, runner, io.Discard, boards)
	wstestutil.CloseBeforeTempDir(t, func() error {
		runner.Close()
		nudges.Close()
		return errors.Join(boards.Close(), records.Close())
	})
	opts := reflect.ValueOf(runner).Elem().FieldByName("opts")
	for name, hook := range map[string]any{"LeadWakeNotice": hooks.leadWakeNotice, "OnLeadWoken": hooks.onLeadWoken} {
		if got := opts.FieldByName(name); got.IsNil() || got.Pointer() != reflect.ValueOf(hook).Pointer() {
			t.Fatalf("runner option %s does not call the daemon's hook", name)
		}
	}

	hooks.onLeadWoken("early-lead")
	if notice, err := hooks.leadWakeNotice("early-lead", time.Now()); err != nil || notice.Text != "" {
		t.Fatalf("before binding: notice=%+v err=%v", notice, err)
	}
	readers.bindNudges(nudges, records, dir)
	if hygienePoked(nudges, "early-lead") {
		t.Fatal("a call before binding reached the scheduler")
	}
	hooks.onLeadWoken("woken-lead")
	if !hygienePoked(nudges, "woken-lead") {
		t.Fatal("a woken lead does not poke the scheduler")
	}

	host := &proxyHost{sessionRecords: records, boards: boards, dir: dir, logw: io.Discard}
	hello.Mode = wsdashboard.ProxyModeMCP
	session, err := host.Accept(hello)
	if err != nil {
		t.Fatal(err)
	}
	server := session.(*proxyMCPSession).server
	defer server.Close()
	client, pipe := net.Pipe()
	done := make(chan struct{})
	go func() { defer close(done); defer pipe.Close(); _ = server.ServeStdio(context.Background(), pipe, pipe) }()
	defer func() { _ = client.Close(); <-done }()
	conn := &hostedConn{t: t, conn: client, r: bufio.NewReader(client)}
	key := conn.login(hello.Cwd)
	conn.tool("whiteboard.update", map[string]any{"session_key": key, "commands": `<wb:topic name="Work"><wb:log>started</wb:log><wb:add class="check"><wb:title>Verify</wb:title></wb:add></wb:topic>`})
	id := wsmailbox.ReplyID(key)
	if hygienePoked(nudges, id) {
		t.Fatal("an ordinary board write poked hygiene")
	}
	if _, ok, err := sessions.SetBoardHold(wsdashboard.Registration{ReplyID: id, Project: hello.Cwd}, 1, true); err != nil || !ok {
		t.Fatalf("SetBoardHold: ok=%v err=%v", ok, err)
	}
	if !hygienePoked(nudges, id) {
		t.Fatal("a hold does not poke the scheduler")
	}
	// The notice now comes from the scheduler: this board was just written.
	if notice, err := hooks.leadWakeNotice(id, time.Now()); err != nil || notice.Text != "" {
		t.Fatalf("fresh board: notice=%+v err=%v", notice, err)
	}
}
