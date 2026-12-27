package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// liveExecValue is a synthetic credential, or a digest no lookup knows.
func liveExecValue(seed string) string {
	sum := sha256.Sum256([]byte("synthetic mcp exec " + seed))
	return hex.EncodeToString(sum[:])
}

func liveExecLookup(values ...string) wsredact.LiveLookup {
	snapshot := wsredact.NewLiveTokens(values, nil, nil)
	return func() *wsredact.LiveTokens { return snapshot }
}

// liveExecHolders starts nothing: each child writes output and runs on until
// it is stopped.
type liveExecHolders struct {
	workerExecHolders
	hosted *execjob.Hosted
	output string

	idMu sync.Mutex
	n    int
}

func (h *liveExecHolders) LaunchWith(wsholder.LaunchSpec) (string, error) {
	h.idMu.Lock()
	defer h.idMu.Unlock()
	h.n++
	return fmt.Sprintf("synthetic-%d", h.n), nil
}

func (h *liveExecHolders) Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	_, _ = h.workerExecHolders.Spawn(id, spec) // Records the spec.
	h.hosted.HolderEvent(id, wsholder.Event{Event: "output", Seq: 1, Stream: "stdout", Data: []byte(h.output)})
	return wsholder.ChildStatus{State: "running", PID: 123}, nil
}

func (h *liveExecHolders) Stop(id string) error {
	sig := 15
	h.hosted.HolderEvent(id, wsholder.Event{Event: "exit", Seq: 2, Signal: &sig})
	return nil
}

// newLiveExecServer is a server bound to a conversation whose jobs run on
// holders, with token live in the server and its jobs.
func newLiveExecServer(t *testing.T, holders *liveExecHolders, token string) (*Server, string) {
	t.Helper()
	setupMailboxTestEnv(t)
	root := t.TempDir()
	mustWrite(t, root, "README.md", "x\n")
	initGit(t, root)
	opts := ServerOptions{Root: root, Version: "test", Harness: "codex", Env: parallelTestEnv(t), LiveTokens: liveExecLookup(token)}
	if holders != nil {
		state := t.TempDir()
		store, err := execjob.OpenHostedStore(filepath.Join(state, "jobs.db"))
		if err != nil {
			t.Fatal(err)
		}
		hosted, err := execjob.NewHosted(execjob.HostedOptions{Holders: holders, Store: store, Sessions: &execTestSessions{seen: map[string]bool{}},
			ExitDir: filepath.Join(state, "exits"), Window: time.Hour, LiveTokens: opts.LiveTokens})
		if err != nil {
			t.Fatal(err)
		}
		holders.hosted = hosted
		hosted.Start()
		t.Cleanup(func() { _ = hosted.Close() })
		opts.Conversation, opts.ExecCutover, opts.Exec = "synthetic", "codex", func() *execjob.Hosted { return hosted }
	}
	s := NewServerWithOptions(opts)
	t.Cleanup(func() { s.Close() })
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	return s, key
}

func liveExecCall(t *testing.T, s *Server, key, tool string, args map[string]any) string {
	t.Helper()
	text, bad := callExecTool(t, s, key, tool, args)
	if bad {
		t.Fatalf("%s: %s", tool, text)
	}
	return text
}

// wantLiveReply checks that a reply shows no part of token and each want.
func wantLiveReply(t *testing.T, what, text, token string, want ...string) {
	t.Helper()
	for at := 0; at+16 <= len(token); at += 8 {
		if strings.Contains(text, token[at:at+16]) {
			t.Errorf("%s shows a part of the value:\n%s", what, text)
			break
		}
	}
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, text)
		}
	}
}

// TestLiveTokenHostedExecReplies: every exec reply about a hosted job masks the
// value in its command and output and keeps the digest beside it, while the
// holder gets the raw command.
func TestLiveTokenHostedExecReplies(t *testing.T) {
	token, digest := liveExecValue("command"), liveExecValue("digest")
	output := "first\ngot " + token + " " + digest + "\nlast\n"
	masked := strings.ReplaceAll(output, token, strings.Repeat("*", 64))
	line := strings.Split(masked, "\n")[1]
	at := strings.Index(output, token)
	holders := &liveExecHolders{output: output}
	s, key := newLiveExecServer(t, holders, token)
	for _, tc := range []struct {
		name, tool string
		args       map[string]any
		command    string
	}{
		{"argv", "exec.run", map[string]any{"exe": "/bin/fake", "args": []string{"X: " + token, digest}, "async": true}, `command: /bin/fake "X: ***" ` + digest + "\n"},
		{"shell", "exec.shell", map[string]any{"cmd": "send " + token + " " + digest, "async": true}, "command: send *** " + digest + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			launched := liveExecCall(t, s, key, tc.tool, tc.args)
			wantLiveReply(t, "launch", launched, token, tc.command)
			specs := holders.take()
			if len(specs) != 1 || !strings.Contains(strings.Join(specs[0].Argv, "\n"), token) {
				t.Fatalf("the holder did not get the raw command (%d spawns)", len(specs))
			}
			_, id, _ := strings.Cut(launched, "exec_id: ")
			id, _, _ = strings.Cut(id, "\n")

			wantLiveReply(t, "tail", liveExecCall(t, s, key, "exec.tail", map[string]any{"exec_id": id}), token, tc.command, masked)
			wantLiveReply(t, "search", liveExecCall(t, s, key, "exec.tail", map[string]any{"exec_id": id, "pattern": "last", "context_lines": 1}), token, tc.command, "2- "+line+"\n", "3: last\n")
			// The pattern sees the raw bytes; the reply shows them masked.
			wantLiveReply(t, "search by the value's shape", liveExecCall(t, s, key, "exec.tail", map[string]any{"exec_id": id, "pattern": "got [0-9a-f]{64} "}), token, "2: "+line+"\n")
			for _, k := range []int{1, 20, 63} {
				wantLiveReply(t, "read inside the value", liveExecCall(t, s, key, "exec.tail", map[string]any{"exec_id": id, "from_byte": at + k}), token,
					fmt.Sprintf("[%d, %d)", at+k, len(output)), "\n"+masked[at+k:])
			}
			wantLiveReply(t, "list", liveExecCall(t, s, key, "exec.list", nil), token, id)
			wantLiveReply(t, "stop", liveExecCall(t, s, key, "exec.stop", map[string]any{"exec_id": id}), token, tc.command)
		})
	}
}

// TestLiveTokenHostedExecListCut: exec.list masks a command before it cuts it,
// so no part of a value across the cut stays.
func TestLiveTokenHostedExecListCut(t *testing.T) {
	token, digest := liveExecValue("list"), liveExecValue("digest")
	holders := &liveExecHolders{output: "x\n"}
	s, key := newLiveExecServer(t, holders, token)
	var want []string
	for _, before := range []int{5, 15, 16, 17, 48, 63, 76, 77, 78, 79} {
		pad := "c" + strings.Repeat("z", before-2) + " "
		for _, tool := range []string{"exec.shell", "exec.run"} {
			args := map[string]any{"cmd": pad + token + " " + digest, "async": true}
			shown := pad + "*** " + digest
			if tool == "exec.run" {
				args = map[string]any{"exe": "/bin/fake", "args": []string{strings.TrimSpace(pad), token, digest}, "async": true}
				shown = "/bin/fake " + shown
			}
			liveExecCall(t, s, key, tool, args)
			if len(shown) > 80 {
				shown = shown[:79] + "…"
			}
			want = append(want, shown)
		}
	}
	list := liveExecCall(t, s, key, "exec.list", nil)
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(list), "\n") {
		if _, command, ok := strings.Cut(line, " bytes  "); ok {
			got = append(got, command)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("listed commands:\n got %q\nwant %q", got, want)
	}
	if strings.Contains(list, token[:4]) && !strings.Contains(digest, token[:4]) {
		t.Errorf("the list shows the start of the value:\n%s", list)
	}
}

// TestLiveTokenFileBackedExecTools: the file-backed exec tools, used without a
// daemon, mask the output they read.
func TestLiveTokenFileBackedExecTools(t *testing.T) {
	token, digest := liveExecValue("file"), liveExecValue("digest")
	s, key := newLiveExecServer(t, nil, token)
	mask := strings.Repeat("*", 64)
	output := "'" + mask + "' '" + digest + "'\n"
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"exec.spawn", map[string]any{"cmd": "git", "args": []string{"rev-parse", "--sq-quote", token, digest}}},
		{"exec.shell", map[string]any{"command": "git rev-parse --sq-quote " + token + " " + digest}},
	} {
		launched := liveExecCall(t, s, key, tc.tool, tc.args)
		wantLiveReply(t, tc.tool, launched, token)
		id := lineValue(t, execKeyLine, launched)
		wantLiveReply(t, tc.tool+" result", liveExecCall(t, s, key, "exec.result", map[string]any{"exec_key": id, "timeout_seconds": 60}), token, output)
		wantLiveReply(t, tc.tool+" status", liveExecCall(t, s, key, "exec.status", map[string]any{"exec_key": id}), token)
		wantLiveReply(t, tc.tool+" tail", liveExecCall(t, s, key, "exec.raw.tail", map[string]any{"exec_key": id}), token, mask, digest)
		wantLiveReply(t, tc.tool+" read", liveExecCall(t, s, key, "exec.raw.read", map[string]any{"exec_key": id, "offset": 10}), token, mask[10:], digest)
		wantLiveReply(t, tc.tool+" grep", liveExecCall(t, s, key, "exec.raw.grep", map[string]any{"exec_key": id, "pattern": digest}), token, mask, digest)
	}
}
