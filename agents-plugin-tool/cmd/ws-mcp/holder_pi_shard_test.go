package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHolderShardAdapterParsing(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		kind, flag, want string
		valid            bool
	}{
		{"shard", "", "agy", true},
		{"shard", "--shard-adapter=framed", "framed", true},
		{"shard", "--shard-adapter=", "", false},
		{"shard", "--shard-adapter=unknown", "", false},
		{"core", "--shard-adapter=framed", "", false},
		{"pty", "--shard-adapter=framed", "", false},
	} {
		args := []string{"serve", "--kind=" + tc.kind, "--cache-dir=" + root}
		if tc.kind == "shard" {
			args = append(args, "--instance-id="+strings.Repeat("a", 32))
		}
		if tc.flag != "" {
			args = append(args, tc.flag)
		}
		o, code, err := parseHolder(args, io.Discard)
		if tc.valid {
			if err != nil || code != 0 || o.shardAdapter != tc.want {
				t.Errorf("%v: adapter=%q, code=%d, err=%v", args, o.shardAdapter, code, err)
			}
		} else if err == nil || code != 2 || !strings.Contains(err.Error(), "--shard-adapter") {
			t.Errorf("%v: code=%d, err=%v", args, code, err)
		}
	}
}

// Run before TestMain replaces the host's account home and inherited identity.
// The fake uses the same two arguments as the bundled runtime.
func init() {
	if len(os.Args) == 3 && os.Args[2] == "--mux" && os.Getenv("HOLDER_MUX_FIXTURE") == "1" {
		os.Exit(runHolderMuxFixture())
	}
}

func runHolderMuxFixture() int {
	root := filepath.Dir(os.Args[1])
	cwd, err := os.Getwd()
	if err != nil || cwd != filepath.Join(root, "holders-go", "shards") || os.Args[1] != filepath.Join(root, "pi-mux-host.mjs") || os.Getenv("PI_CODING_AGENT_DIR") != filepath.Join(root, "slot") {
		return 11
	}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(strings.ToUpper(entry), "=")
		if strings.HasPrefix(key, "WS_HOSTED_SESSION") || strings.HasPrefix(key, "WS_MCP_") || key == "PI_OFFLINE" || strings.Contains(entry, "fixture-secret-") {
			return 12
		}
	}
	sessions := map[string]string{}
	var closing, peer string
	out := json.NewEncoder(os.Stdout)
	emit := func(id, line string) {
		_ = out.Encode(map[string]string{"vchild": id, "stream": "stdout", "line": line})
	}
	dispose := func(id string) {
		delete(sessions, id)
		_ = out.Encode(map[string]any{"vchild": id, "stream": "exit", "code": 0})
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var frame struct{ VChild, Stream, Line string }
		if json.Unmarshal(sc.Bytes(), &frame) != nil || frame.VChild == "" {
			return 13
		}
		id := frame.VChild
		switch frame.Stream {
		case "open":
			var open struct {
				Type, Cwd, AgentDir string
				MCP                 struct{ Token, URL string }
			}
			if sessions[id] != "" || json.Unmarshal([]byte(frame.Line), &open) != nil {
				return 14
			}
			name := filepath.Base(open.Cwd)
			if open.Type != "open" || open.Cwd != filepath.Join(root, name) || open.AgentDir != os.Getenv("PI_CODING_AGENT_DIR") || open.MCP.Token != "fixture-secret-"+name || open.MCP.URL != "https://invalid.test/"+name {
				return 15
			}
			sessions[id] = name
			if name == "peer" {
				peer = id
			}
		case "stdin":
			if sessions[id] == "" {
				return 16
			}
			switch frame.Line {
			case `{"type":"get_state"}`:
				emit(id, "state-"+sessions[id])
			case "release":
				if id != peer || closing == "" {
					return 17
				}
				dispose(closing)
				closing = ""
			default:
				var probe struct {
					Type   string `json:"type"`
					Marker string `json:"marker"`
				}
				if json.Unmarshal([]byte(frame.Line), &probe) != nil || probe.Type != "get_state" || probe.Marker == "" {
					return 18
				}
				emit(id, "state-"+sessions[id]+"-"+probe.Marker)
			}
		case "close":
			if id == peer {
				dispose(id)
				continue
			}
			if sessions[id] == "" || closing != "" || peer == "" {
				return 19
			}
			closing = id
			emit(peer, "closing-"+sessions[id])
		default:
			return 20
		}
	}
	return 0
}

func TestHolderPiShardDispatchReplayAndDisposal(t *testing.T) {
	identity, err := wsholdergo.HashExecutable(buildHolderShardTestBin(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := wstestutil.CanonicalTempDir(t)
	manager, err := wsholdergo.NewManager(wsholdergo.EnsureOptions{CacheDir: root, Executable: identity})
	if err != nil {
		t.Fatal(err)
	}
	const fixedValidInstanceID = "0123456789abcdef0123456789abcdef"
	shardManager, err := manager.ShardManagerFor(fixedValidInstanceID, wsholdergo.ShardAdapterFramed)
	if err != nil {
		t.Fatal(err)
	}
	discovery := wsholdergo.DiscoveryOptions{CacheDir: root, Kind: "shard"}
	wstestutil.CloseBeforeTempDir(t, func() error {
		closeErr := errors.Join(shardManager.Close(), manager.Close())
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		entries, err := wsholdergo.Discover(ctx, discovery)
		if err != nil {
			return errors.Join(closeErr, err)
		}
		for _, e := range entries {
			c, err := wsholdergo.Attach(ctx, e.Record)
			if err != nil {
				return errors.Join(closeErr, err)
			}
			zero := int64(0)
			_, err = c.Shutdown(ctx, wsholdergo.ShutdownOptions{GraceMS: &zero})
			c.Close()
			if err != nil {
				closeErr = errors.Join(closeErr, err)
			}
		}
		return closeErr
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	slot := filepath.Join(root, "slot")
	if err := os.Mkdir(slot, 0700); err != nil {
		t.Fatal(err)
	}
	launchClient, err := shardManager.Ensure(ctx)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"first", "stalled", "peer"}
	var pid int
	for _, name := range names {
		cwd := filepath.Join(root, name)
		if err := os.Mkdir(cwd, 0700); err != nil {
			t.Fatal(err)
		}
		session := json.RawMessage(fmt.Sprintf(`{"kind":"lead","name":%q}`, name))
		id, err := launchClient.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		st, err := launchClient.Spawn(ctx, wsholdergo.SpawnSpec{
			ChildID: id, Kind: "lead", Session: session,
			Cwd: cwd, Mode: "pipe", Argv: []string{exe, filepath.Join(root, "pi-mux-host.mjs"), "--mux"},
			Env: []string{
				"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"), "HOLDER_MUX_FIXTURE=1",
				"PI_CODING_AGENT_DIR=" + slot, "WS_MCP_TOKEN=inherited-" + name,
				"WS_HOSTED_SESSION=" + name, "WS_HOSTED_SESSION_ROW=" + name, "PI_OFFLINE=1",
			},
		})
		if err != nil || st.PID <= 0 || pid != 0 && pid != st.PID {
			t.Fatalf("%s host pid=%d, prior=%d, err=%v", name, st.PID, pid, err)
		}
		pid = st.PID
		open, err := json.Marshal(map[string]any{
			"type": "open", "cwd": cwd, "agentDir": slot, "args": []string{"--mode", "rpc", "-e", "builtin:ws-bridge"},
			"mcp": map[string]string{"url": "https://invalid.test/" + name, "token": "fixture-secret-" + name},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := launchClient.Stdin(ctx, id, st.AttachmentEpoch, append(open, []byte("\n{\"type\":\"get_state\"}\n")...), false); err != nil {
			t.Fatal(err)
		}
	}

	entries, err := wsholdergo.Discover(ctx, discovery)
	if err != nil || len(entries) != 1 || !entries[0].Authenticated {
		t.Fatalf("shard discovery count=%d err=%v", len(entries), err)
	}
	client, err := wsholdergo.Attach(ctx, entries[0].Record)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	// Establish that every response is retained before dropping the old hub.
	ids := map[string]string{}
	wstestutil.Wait(t, "one retained reply per private session", func() (bool, string) {
		inv, err := client.List(ctx, wsholdergo.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range inv.Children {
			var session struct{ Name string }
			if json.Unmarshal(st.Session, &session) != nil || strings.Contains(string(st.Session), "fixture-secret-") || st.Exit != nil || st.PID != pid || st.NextSeq > 2 || st.Totals.Stderr != 0 {
				t.Fatal("unexpected session metadata, output or exit")
			}
			if st.NextSeq == 2 {
				ids[session.Name] = st.ChildID
			}
		}
		return len(ids) == len(names), fmt.Sprintf("ready=%d", len(ids))
	})
	if err := shardManager.Close(); err != nil {
		t.Fatal(err)
	}

	next := func(name, op, line string) wsholdergo.Event {
		t.Helper()
		for {
			select {
			case ev, ok := <-client.Events():
				if !ok {
					t.Fatalf("holder disconnected: %v", client.Err())
				}
				if ev.Op == "replay_done" {
					continue
				}
				if ev.ChildID != ids[name] || ev.Op != op || op == "output" && (ev.Stream != "stdout" || string(ev.Data) != line+"\n") {
					t.Fatalf("expected %s %s, got %s on %s", name, op, ev.Op, ev.Stream)
				}
				return ev
			case <-ctx.Done():
				t.Fatalf("waiting for %s %s: %v", name, op, ctx.Err())
			}
		}
	}
	epochs := map[string]uint64{}
	for _, name := range names {
		wstestutil.Wait(t, "orphan released "+name, func() (bool, string) {
			fence, err := client.AttachOrphan(ctx, ids[name], 1)
			var wire *wsholdergo.Error
			if errors.As(err, &wire) && wire.Code == "detached" {
				return false, "old hub still attached"
			}
			if err != nil {
				t.Fatal(err)
			}
			epochs[name] = fence.AttachmentEpoch
			return true, "attached"
		})
		if ev := next(name, "output", "state-"+name); ev.Seq != 1 {
			t.Fatalf("unexpected replay sequence %d", ev.Seq)
		}
	}

	for i := len(names); i < 8; i++ {
		if _, err := client.Reserve(ctx); err != nil {
			t.Fatal(err)
		}
	}
	refuse := func(code string) {
		t.Helper()
		_, err := client.Reserve(ctx)
		var wire *wsholdergo.Error
		if !errors.As(err, &wire) || !wire.PreAdmission || wire.Code != code {
			t.Fatalf("reserve error=%v, want %s before admission", err, code)
		}
	}
	signal := func(name string) {
		t.Helper()
		if err := client.Signal(ctx, ids[name], epochs[name], "KILL"); err != nil {
			t.Fatal(err)
		}
		next("peer", "output", "closing-"+name)
	}
	send := func(line string) {
		t.Helper()
		if _, err := client.Stdin(ctx, ids["peer"], epochs["peer"], []byte(line+"\n"), false); err != nil {
			t.Fatal(err)
		}
	}

	// The sibling's marker proves the host received close but has not disposed
	// the session. Its slot stays occupied until the exit frame arrives.
	signal("first")
	refuse("capacity")
	send("release")
	if ev := next("first", "exit", ""); ev.Exit == nil || ev.Exit.Signal != "KILL" || ev.Exit.Reason != "" {
		t.Fatal("missing confirmed signal exit")
	}
	if _, err := client.Reserve(ctx); err != nil {
		t.Fatalf("reservation after disposal: %v", err)
	}

	signal("stalled")
	// Stop's TERM and KILL budgets both expire without SDK disposal. The
	// original attachment must remain live and retryable behind the fence.
	err = client.Stop(ctx, ids["stalled"], epochs["stalled"])
	var wire *wsholdergo.Error
	if !errors.As(err, &wire) || wire.Code != "cleanup_pending" {
		t.Fatalf("unconfirmed stop: %v", err)
	}
	st, err := client.Status(ctx, ids["stalled"])
	if err != nil || st.Exit != nil || st.PID != pid || st.State == "exited" {
		t.Fatalf("unconfirmed child state=%q pid=%d exit=%v err=%v", st.State, st.PID, st.Exit, err)
	}
	refuse("draining")
	send(`{"type":"get_state"}`)
	next("peer", "output", "state-peer")
	send("release")
	if ev := next("stalled", "exit", ""); ev.Exit == nil || ev.Exit.Signal != "KILL" || ev.Exit.Reason != "" {
		t.Fatal("missing late disposal confirmation")
	}
	if err := client.Stop(ctx, ids["stalled"], epochs["stalled"]); err != nil {
		t.Fatalf("retry stop after disposal: %v", err)
	}
	refuse("draining")
	if _, err := client.Stdin(ctx, ids["peer"], epochs["peer"], nil, true); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "drained shard retires after final sibling closes", client.Done())
	wstestutil.Wait(t, "shard owner and discovery released", func() (bool, string) {
		files, err := os.ReadDir(filepath.Join(root, "holders-go", "shards"))
		if err != nil {
			return os.IsNotExist(err), err.Error()
		}
		for _, file := range files {
			if strings.HasSuffix(file.Name(), ".owner.lock") || strings.HasSuffix(file.Name(), ".json") {
				return false, file.Name()
			}
		}
		return true, "retired"
	})
}
