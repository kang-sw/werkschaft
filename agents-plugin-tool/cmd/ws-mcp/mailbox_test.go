package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// buildWsMCPMailboxTestBin builds the ws-mcp binary once for this file's
// mailbox CLI tests, mirroring the go-build-then-exec pattern main_test.go
// already uses for every other subcommand.
func buildWsMCPMailboxTestBin(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	bin := wsMCPTestBin(t)
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}
	return bin
}

// mailboxTestEnv returns an isolated WS_CONFIG_HOME/WS_CACHE_HOME env so a
// test's mailbox store/secret/listening-marker files never touch the real
// machine-global cache.
func mailboxTestEnv(t *testing.T) []string {
	t.Helper()
	return append(os.Environ(),
		"WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"),
		"WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"),
	)
}

// cacheHomeFromEnv extracts WS_CACHE_HOME from an env slice built by
// mailboxTestEnv, so an in-process helper (seeding via internal/wsmailbox
// directly, or resolving a marker path) reads/writes the exact same store
// files the subprocess under test uses.
func cacheHomeFromEnv(t *testing.T, env []string) string {
	t.Helper()
	return envValue(t, env, "WS_CACHE_HOME")
}

// configHomeFromEnv extracts WS_CONFIG_HOME from an env slice built by
// mailboxTestEnv: MachinePath (used to seed a machine-scope named inbox)
// resolves through wsconfig.GlobalPath, which is keyed on WS_CONFIG_HOME,
// not WS_CACHE_HOME — the two stores live under different roots.
func configHomeFromEnv(t *testing.T, env []string) string {
	t.Helper()
	return envValue(t, env, "WS_CONFIG_HOME")
}

// envValue returns the last entry for key, the one os/exec hands the
// subprocess when env repeats a key (mailboxTestEnv appends over os.Environ,
// which already carries TestMain's WS_CONFIG_HOME).
func envValue(t *testing.T, env []string, key string) string {
	t.Helper()
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], key+"="); ok {
			return v
		}
	}
	t.Fatalf("%s missing from test env", key)
	return ""
}

// seedNamedInbox seeds a machine-scope presence record (owned by ownerKey)
// plus one queued envelope for name, directly via internal/wsmailbox.
func seedNamedInbox(t *testing.T, env []string, name, ownerKey, content string) {
	t.Helper()
	t.Setenv("WS_CACHE_HOME", cacheHomeFromEnv(t, env))
	t.Setenv("WS_CONFIG_HOME", configHomeFromEnv(t, env))

	path, err := wsmailbox.MachinePath()
	if err != nil {
		t.Fatalf("MachinePath: %v", err)
	}
	if err := (wsmailbox.Paths{}).Store().WithLock(path, func(store *wsmailbox.StoreFile) error {
		store.Presence[name] = wsmailbox.Presence{Name: name, Scope: wsmailbox.ScopeMachine, Owner: ownerKey, LastSeen: "2026-09-13T00:00:00Z"}
		store.Queues = wsmailbox.AppendQueue(store.Queues, name, wsmailbox.Envelope{Content: content, SentAt: "2026-09-13T00:00:00Z"})
		return nil
	}); err != nil {
		t.Fatalf("seed named inbox: %v", err)
	}
}

// seedReplyMail deposits one envelope directly into sessionKey's reply-id
// queue via internal/wsmailbox, independent of the mailbox.send MCP tool
// (260913-feat-cross-session-mailbox-core, out of this ticket's scope) so
// this test only ever exercises the wait CLI under test.
func seedReplyMail(t *testing.T, env []string, sessionKey, content string) {
	t.Helper()
	t.Setenv("WS_CACHE_HOME", cacheHomeFromEnv(t, env))

	replyID := wsmailbox.ReplyID(sessionKey)
	if err := (wsmailbox.Paths{}).Store().WithReplyLock(func(store *wsmailbox.ReplyStore) error {
		store.Queues = wsmailbox.AppendQueue(store.Queues, replyID, wsmailbox.Envelope{Content: content, SentAt: "2026-09-13T00:00:00Z"})
		return nil
	}); err != nil {
		t.Fatalf("seed reply queue: %v", err)
	}
}

// seedBoardMessage holds one dashboard-page message in sessionKey's
// board-answer inbox, where the CLI under test derives it from the same
// cache root.
func seedBoardMessage(t *testing.T, env []string, sessionKey, text string) {
	t.Helper()
	t.Setenv("WS_CACHE_HOME", cacheHomeFromEnv(t, env))
	stateDir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatalf("wsdashboard.Dir: %v", err)
	}
	inbox := wsinbox.Dir(wsdashboard.SessionDir(stateDir, wsmailbox.ReplyID(sessionKey)))
	if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{Parts: []string{text}}, time.Now()); err != nil {
		t.Fatalf("seed inbox: %v", err)
	}
}

// seedBoardInterrupt writes an interrupt entry into sessionKey's board-answer
// inbox, taking back any held message, and returns the inbox directory.
func seedBoardInterrupt(t *testing.T, env []string, sessionKey string) string {
	t.Helper()
	t.Setenv("WS_CACHE_HOME", cacheHomeFromEnv(t, env))
	stateDir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatalf("wsdashboard.Dir: %v", err)
	}
	inbox := wsinbox.Dir(wsdashboard.SessionDir(stateDir, wsmailbox.ReplyID(sessionKey)))
	if _, _, err := wsinbox.Interrupt(inbox, time.Now()); err != nil {
		t.Fatalf("seed interrupt: %v", err)
	}
	return inbox
}

type mailboxWaitInterruptJSON struct {
	TimedOut  bool     `json:"timed_out"`
	Unread    int      `json:"unread"`
	Board     int      `json:"board"`
	Interrupt *int     `json:"interrupt"`
	Kinds     []string `json:"kinds"`
	Rearm     struct {
		Command string `json:"command"`
	} `json:"rearm"`
}
