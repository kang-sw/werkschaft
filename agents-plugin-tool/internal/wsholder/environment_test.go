package wsholder

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSpawnRequestScrubsDaemonLifetime(t *testing.T) {
	t.Setenv("WS_MCP_DAEMON_JOB_LIFETIME", "1")
	t.Setenv("WS_CHILD_ENV_KEEP", "kept")
	for _, env := range []map[string]string{nil, {"WS_MCP_DAEMON_JOB_LIFETIME": "1", "WS_CHILD_ENV_KEEP": "kept"}, {}} {
		local, remote := net.Pipe()
		t.Cleanup(func() { _ = remote.Close() })
		c := &Client{conn: local, waiters: map[int64]chan reply{}, done: make(chan struct{})}
		go c.read(bufio.NewReader(local), 0)
		received := make(chan map[string]any, 1)
		go func() {
			var req map[string]any
			if json.NewDecoder(remote).Decode(&req) == nil {
				received <- req
				_ = json.NewEncoder(remote).Encode(map[string]any{"reply": req["id"], "ok": true, "child": map[string]any{"state": "running"}})
			}
		}()
		_, err := c.Spawn(SpawnSpec{Argv: []string{"fixture"}, Mode: "pipe", Env: env})
		c.Close()
		<-c.Done()
		if err != nil {
			t.Fatal(err)
		}
		req := <-received
		got, ok := req["env"].(map[string]any)
		if !ok {
			t.Fatalf("no explicit environment: %#v", req)
		}
		if _, ok := got["WS_MCP_DAEMON_JOB_LIFETIME"]; ok {
			t.Fatal(got)
		}
		if env == nil || len(env) > 0 {
			if got["WS_CHILD_ENV_KEEP"] != "kept" {
				t.Fatal(got)
			}
		} else if len(got) != 0 {
			t.Fatal(got)
		}
	}
	if os.Getenv("WS_MCP_DAEMON_JOB_LIFETIME") != "1" {
		t.Fatal("changed daemon environment")
	}
}

// os.Environ on Windows carries hidden "=C:=C:\dir" entries; they are not
// variables and must not reach the holder as an empty name.
func TestSpawnEnvironmentDropsHiddenDriveEntries(t *testing.T) {
	base := []string{"=C:=C:\\work", "Ws_Mcp_Daemon_Job_Lifetime=1", "KEEP=a=b"}
	got := spawnEnvironment(base, nil, true)
	if len(got) != 1 || got["KEEP"] != "a=b" {
		t.Fatalf("windows base environment = %#v", got)
	}
	got = spawnEnvironment(base, nil, false)
	if _, ok := got[""]; ok || got["Ws_Mcp_Daemon_Job_Lifetime"] != "1" || got["KEEP"] != "a=b" {
		t.Fatalf("posix base environment = %#v", got)
	}
}

func TestHolderStartScrubsDaemonLifetime(t *testing.T) {
	t.Setenv("WS_MCP_DAEMON_JOB_LIFETIME", "1")
	t.Setenv("WS_CHILD_ENV_KEEP", "kept")
	// A missing executable lets us inspect the actual start command without
	// launching a second test binary or relying on a platform shell.
	cmd, err := startDetached(filepath.Join(t.TempDir(), "missing-holder"), nil, "", false)
	if err == nil {
		t.Fatal("missing executable started")
	}
	kept := false
	for _, entry := range cmd.Env {
		if strings.HasPrefix(strings.ToUpper(entry), "WS_MCP_DAEMON_JOB_LIFETIME=") {
			t.Fatal(cmd.Env)
		}
		kept = kept || entry == "WS_CHILD_ENV_KEEP=kept"
	}
	if !kept {
		t.Fatal("lost unrelated environment")
	}
	if os.Getenv("WS_MCP_DAEMON_JOB_LIFETIME") != "1" {
		t.Fatal("changed daemon environment")
	}
}

func TestSpawnEnvironmentScrubsInheritedGoTmp(t *testing.T) {
	const job = "/tmp/ws-gotmp-0123456789ab/exec_a"
	const user = "/tmp/user-gotmp"
	for _, tc := range []struct {
		name  string
		base  []string
		env   map[string]string
		value string // "" means absent
	}{
		{"nil env drops job value", []string{"GOTMPDIR=" + job}, nil, ""},
		{"nil env keeps user value", []string{"GOTMPDIR=" + user}, nil, user},
		{"explicit env keeps job value", []string{"GOTMPDIR=" + user}, map[string]string{"GOTMPDIR": job}, job},
	} {
		if got := spawnEnvironment(tc.base, tc.env, false)["GOTMPDIR"]; got != tc.value {
			t.Errorf("%s: GOTMPDIR = %q, want %q", tc.name, got, tc.value)
		}
	}

	// The holder process itself starts from the daemon's environment.
	missing := filepath.Join(t.TempDir(), "missing-holder")
	for value, kept := range map[string]bool{job: false, user: true} {
		t.Setenv("GOTMPDIR", value)
		cmd, err := startDetached(missing, nil, "", false)
		if err == nil {
			t.Fatal("missing executable started")
		}
		// A nil Env would make os/exec inherit the unscrubbed environment.
		if cmd.Env == nil || slices.Contains(cmd.Env, "GOTMPDIR="+value) != kept {
			t.Errorf("holder start with %q: kept, want %t", value, kept)
		}
	}
}
