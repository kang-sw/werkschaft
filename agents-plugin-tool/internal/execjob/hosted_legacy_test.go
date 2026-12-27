package execjob

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/textreader"
)

// TestLiveTokenHostedLegacy: the legacy readers of a hosted job mask its output
// at its length and keep its offsets.
func TestLiveTokenHostedLegacy(t *testing.T) {
	token, digest := liveValue("legacy"), liveValue("digest")
	fx := newLiveHostedFixture(t, liveLookup(token))
	root := fx.exitDir
	body := "first\nkey " + token + " " + digest + "\nlast\n"
	at := len("first\nkey ")
	want := stars(body, at, at+64)
	line := want[len("first\n") : len(want)-len("\nlast\n")]
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Legacy: true, Async: true, Root: root, Tool: "exec.shell", Command: "send " + token, Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	// The value arrives in two writes.
	fx.holders.out(v.HolderID, "stdout", body[:at+30])
	fx.holders.out(v.HolderID, "stdout", body[at+30:])
	fx.holders.out(v.HolderID, "stderr", body)
	fx.holders.exit(v.HolderID, 0)

	ended, err := fx.h.Get("lead", v.ID)
	if err != nil {
		t.Fatal(err)
	}
	response := fx.h.LegacyResponse(ended, true)
	result, ok := fx.h.LegacyResult(context.Background(), root, v.ID, 0)
	if !ok {
		t.Fatal("no legacy result")
	}
	status, ok := fx.h.LegacyStatus(root, v.ID)
	if !ok {
		t.Fatal("no legacy status")
	}
	wantHidden(t, "status", fmt.Sprintf("%+v", status), token)
	for what, r := range map[string]Response{"response": response, "result": result} {
		wantLive(t, what+" stdout", r.Stdout, want)
		wantLive(t, what+" stderr", r.Stderr, want)
	}
	for _, stream := range []string{"stdout", "stderr"} {
		tail, _, err := fx.h.LegacyTail(root, v.ID, stream, 2)
		if err != nil {
			t.Fatal(err)
		}
		wantLive(t, stream+" tail", tail.Text, want[len("first\n"):])
		for k := 1; k < 64; k++ {
			cut := int64(at + k)
			head, _, err := fx.h.LegacyRead(root, v.ID, stream, 0, cut)
			if err != nil {
				t.Fatal(err)
			}
			rest, _, err := fx.h.LegacyRead(root, v.ID, stream, cut, 4000)
			if err != nil {
				t.Fatal(err)
			}
			wantLive(t, stream+" read before", head.Text, want[:cut])
			wantLive(t, stream+" read after", rest.Text, want[cut:])
			if head.NextOffset != cut || rest.Offset != cut || rest.NextOffset != int64(len(body)) {
				t.Errorf("%s offsets = %d, %d, %d", stream, head.NextOffset, rest.Offset, rest.NextOffset)
			}
		}
		// The pattern matches the raw line; the answer is masked.
		grep, _, err := fx.h.LegacyGrep(root, v.ID, stream, token, 1, 1, 10, false)
		if err != nil {
			t.Fatal(err)
		}
		wantLiveGrep(t, stream, grep.Matches, line)
		grep, _, err = fx.h.LegacyGrep(root, v.ID, stream, "last", 1, 0, 10, false)
		if err != nil || len(grep.Matches) != 1 || len(grep.Matches[0].Before) != 1 {
			t.Fatalf("grep context = %d matches, %v", len(grep.Matches), err)
		}
		wantLive(t, stream+" grep context", grep.Matches[0].Before[0], line)
	}
}

func wantLiveGrep(t *testing.T, what string, matches []textreader.GrepMatch, line string) {
	t.Helper()
	if len(matches) != 1 || matches[0].Line != 2 || len(matches[0].Before) != 1 || len(matches[0].After) != 1 {
		t.Fatalf("%s grep found %d matches", what, len(matches))
	}
	wantLive(t, what+" grep", matches[0].Text, line)
}

// TestLiveTokenFileBackedStore: the file-backed jobs' readers mask their output
// at its length, also where a read or the growing file cuts the value. The
// files stay raw.
func TestLiveTokenFileBackedStore(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	res, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "ok"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	key := waitLaunchTerminal(t, root, res).ExecKey
	token, digest := liveValue("file"), liveValue("digest")
	st := Store{LiveTokens: liveLookup(token)}
	body := "first\nkey " + token + " " + digest + "\nlast\n"
	at := len("first\nkey ")
	want := stars(body, at, at+64)
	line := want[len("first\n") : len(want)-len("\nlast\n")]
	write := func(stream, text string) string {
		t.Helper()
		path, _, err := st.streamPath(root, key, stream)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("stderr", body)
	path := write("stdout", body)

	result, err := st.Result(root, key)
	if err != nil {
		t.Fatal(err)
	}
	wantLive(t, "result stdout", result.Stdout, want)
	wantLive(t, "result stderr", result.Stderr, want)
	tail, err := st.Tail(root, key, "stdout", 2)
	if err != nil {
		t.Fatal(err)
	}
	wantLive(t, "tail", tail.Text, want[len("first\n"):])
	for k := 1; k < 64; k++ {
		cut := int64(at + k)
		head, err := st.Read(root, key, "stdout", 0, cut)
		if err != nil {
			t.Fatal(err)
		}
		rest, err := st.Read(root, key, "stdout", cut, 4000)
		if err != nil {
			t.Fatal(err)
		}
		one, err := st.Read(root, key, "stdout", cut, 1)
		if err != nil {
			t.Fatal(err)
		}
		wantLive(t, "read before", head.Text, want[:cut])
		wantLive(t, "read after", rest.Text, want[cut:])
		wantLive(t, "read inside", one.Text, "*")
		if head.NextOffset != cut || rest.Offset != cut || rest.NextOffset != int64(len(body)) || one.NextOffset != cut+1 {
			t.Errorf("offsets = %d, %d, %d, %d", head.NextOffset, rest.Offset, rest.NextOffset, one.NextOffset)
		}
	}
	grep, err := st.Grep(root, key, "stdout", token, 1, 1, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	wantLiveGrep(t, "stdout", grep.Matches, line)
	kept, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wantLive(t, "file", string(kept), body)

	// The file ends inside the value.
	for k := 1; k < 64; k++ {
		write("stdout", body[:at+k])
		grown := edgeStars(body[:at+k], at, at+k)
		tail, err := st.Tail(root, key, "stdout", 5)
		if err != nil {
			t.Fatal(err)
		}
		wantLive(t, "growing tail", tail.Text, grown+"\n") // Tail ends the last line.
		read, err := st.Read(root, key, "stdout", 0, 4000)
		if err != nil {
			t.Fatal(err)
		}
		wantLive(t, "growing read", read.Text, grown)
	}

	// Without a lookup nothing is masked.
	write("stdout", body)
	plain, err := Tail(root, key, "stdout", 5)
	if err != nil {
		t.Fatal(err)
	}
	wantLive(t, "no lookup", plain.Text, body)
}

// TestLiveTokenFileBackedLaunchError: a file-backed launch that cannot start
// its program answers with the path masked, with or without its output, and
// records the raw error.
func TestLiveTokenFileBackedLaunchError(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	token, digest := liveValue("file launch"), liveValue("digest")
	program := filepath.Join(t.TempDir(), token, digest)
	st := Store{LiveTokens: liveLookup(token)}
	res, err := st.Launch(LaunchOptions{Root: root, Cmd: program})
	if err != nil {
		t.Fatal(err)
	}
	status, err := st.Status(root, res.ExecKey)
	if err != nil {
		t.Fatal(err)
	}
	result, err := st.Result(root, res.ExecKey)
	if err != nil {
		t.Fatal(err)
	}
	for what, r := range map[string]Response{"launch": res, "status": status, "result": result} {
		if r.Status != stateFailed {
			t.Errorf("%s status = %q", what, r.Status)
		}
		wantHidden(t, what, r.Error, token, "***", digest)
	}
	rec, err := st.Load(root, res.ExecKey)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.Error, token) {
		t.Errorf("record error = %q", rec.Error)
	}
}
