package mcp

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Every value here is synthetic, and no failure message prints one.

// liveSurfaceLeak reports whether text holds the value or any 12 digits of it,
// which is what a cut through an unmasked value would leave.
func liveSurfaceLeak(text, value string) bool {
	for from := 0; from+12 <= len(value); from++ {
		if strings.Contains(text, value[from:from+12]) {
			return true
		}
	}
	return false
}

// A do preview masks the value before its 512-byte cap, so the cut leaves no
// piece of it. The older credential rules still apply with and without a
// lookup, and without one the bare value is ordinary text.
func TestLiveTokenDoPreviewMasksBeforeTheCap(t *testing.T) {
	token, digest := liveExecValue("preview"), liveExecValue("digest")
	known := &Server{liveTokens: liveExecLookup(token)}
	for _, before := range []int{0, 440, 470, 500, 508, 600} {
		pad := strings.Repeat("p ", before/2)
		got := known.doPreview(pad+token+" tail", "")
		if liveSurfaceLeak(got, token) {
			t.Errorf("%d bytes before the value: the preview holds a piece of it", before)
		}
		if len(got) > 512 {
			t.Errorf("%d bytes before the value: the preview is %d bytes", before, len(got))
		}
		if before <= 500 && !strings.Contains(got, pad+wsredact.Mask) {
			t.Errorf("%d bytes before the value: the preview does not show the mask in its place", before)
		}
	}
	plain := "digest " + digest + " Authorization: Bearer synthetic-bearer-credential"
	bare := (&Server{}).doPreview(plain, "")
	if got := known.doPreview(plain, ""); got != bare {
		t.Error("the lookup changes a preview that holds no live value")
	}
	if !strings.Contains(bare, digest) || strings.Contains(bare, "synthetic-bearer-credential") || !strings.Contains(bare, "[REDACTED]") {
		t.Error("the preview's own rules changed")
	}
	if got := (&Server{}).doPreview(token, ""); got != token {
		t.Error("a server without a lookup changes a bare digest")
	}
}

func TestLiveTokenDoSanitizeDiagnosticsAndRawReturns(t *testing.T) {
	t.Parallel()
	token, digest := liveExecValue("do-sanitize"), liveExecValue("digest")
	raw := "answer " + token + " digest " + digest
	masked := strings.ReplaceAll(raw, token, wsredact.Mask)
	checkMasked := func(t *testing.T, text string) {
		t.Helper()
		if liveSurfaceLeak(text, token) {
			t.Error("the diagnostic surface holds a piece of the live value")
		}
		if !strings.Contains(text, masked) {
			t.Error("the diagnostic surface lost the answer, mask or unrelated digest")
		}
	}
	t.Run("diagnostic", func(t *testing.T) {
		t.Parallel()
		s, key := newParallelDoTestServer(t)
		s.liveTokens = liveExecLookup(token)
		resp := runDoArgs(t, s, key, map[string]any{
			"code":  `throw new Error(ws.blob("R"));`,
			"blobs": map[string]any{"R": raw},
		})
		if !responseIsError(resp) {
			t.Fatal("the thrown error did not produce a diagnostic")
		}
		checkMasked(t, doResponseText(resp))
	})
	t.Run("preview_and_trace", func(t *testing.T) {
		t.Parallel()
		s, key := newParallelDoTestServer(t)
		s.liveTokens = liveExecLookup(token)
		s.conversation, s.execCutover = "bound", wsagent.BackendWerk
		s.fileWrites = &FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityWorkdirWrite}
		var previews []string
		s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
			if ev.Subkind == "fs.read" && ev.Kind == wsaudit.KindToolResult {
				previews = append(previews, ev.Out)
			}
			return nil
		})
		writeDoFixture(t, s, "live.txt", raw)
		resp := runDoArgs(t, s, key, map[string]any{
			"code":  `ws.fs.read({path: "live.txt", format: "json"}); return 1;`,
			"trace": true,
		})
		if responseIsError(resp) {
			t.Fatal("the preview and trace invocation failed")
		}
		if len(previews) != 1 {
			t.Fatalf("got %d result previews, want 1", len(previews))
		}
		checkMasked(t, previews[0])
		_, trace, ok := strings.Cut(doResponseText(resp), "\n\n--- trace (1 calls, ")
		if !ok || !strings.Contains(trace, "fs.read ok") {
			t.Fatal("the successful call trace is missing")
		}
		checkMasked(t, trace)
	})
	t.Run("return", func(t *testing.T) {
		t.Parallel()
		s, key := newParallelDoTestServer(t)
		s.liveTokens = liveExecLookup(token)
		resp := runDoArgs(t, s, key, map[string]any{
			"code":  `return ws.blob("R");`,
			"blobs": map[string]any{"R": raw},
		})
		// Guard doValue's verbose failure paths so even a regression cannot print the token.
		if responseIsError(resp) || !json.Valid([]byte(doResponseText(resp))) {
			t.Fatal("the raw return is not a successful JSON value")
		}
		if doValue(t, resp) != raw {
			t.Error("the script's successful return changed")
		}
	})
	t.Run("spill", func(t *testing.T) {
		t.Parallel()
		s, key, dir := doSpillServer(t, "livetokendospill")
		s.liveTokens = liveExecLookup(token)
		writeDoFixture(t, s, "live.txt", raw)
		value := strings.Repeat(raw+"\n", 200)
		resp := runDoArgs(t, s, key, map[string]any{
			"code":  `ws.fs.read({path: "live.txt", format: "json"}); return ws.blob("R");`,
			"trace": true,
			"blobs": map[string]any{"R": value},
		})
		text := doResponseText(resp)
		nudge, trace, ok := strings.Cut(text, "\n\n--- trace (1 calls, ")
		m := doSpillNudge.FindStringSubmatch(nudge)
		if responseIsError(resp) || !ok || m == nil || filepath.Dir(m[3]) != dir {
			t.Fatal("the spill response or trace is missing")
		}
		if liveSurfaceLeak(text, token) || !strings.Contains(trace, "fs.read ok") {
			t.Error("the spill response leaks the live value or lost its call trace")
		}
		checkMasked(t, trace)
		data, err := os.ReadFile(m[3])
		if err != nil {
			t.Fatal("could not read the fixture spill file")
		}
		if string(data) != value {
			t.Error("the spill file is not byte-exact, including the live value")
		}
	})
}

// liveMailFiles is every byte the mailbox and state roots hold.
func liveMailFiles(t *testing.T) string {
	t.Helper()
	var all strings.Builder
	if err := filepath.WalkDir(os.Getenv("WS_CACHE_HOME"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(path)
		all.Write(raw)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return all.String()
}

// Mail is masked before it is queued, single or fanned out: the queue on disk,
// the received copies, the titles and both histories hold only the mask. Only
// the sending server knows the value, so nothing masks it later.
func TestLiveTokenMailIsStoredMasked(t *testing.T) {
	token, digest := liveExecValue("mail"), liveExecValue("digest")
	body := "title " + token + " " + digest + "\nbody " + token + " " + digest
	masked := strings.ReplaceAll(body, token, wsredact.Mask)
	for _, fanOut := range []bool{false, true} {
		name := "single"
		if fanOut {
			name = "fan-out"
		}
		t.Run(name, func(t *testing.T) {
			f := newFanOutFixture(t)
			f.sender.liveTokens = liveExecLookup(token)
			args := map[string]any{"to": "alice@worktree", "content": body}
			receivers := []struct {
				name string
				srv  *Server
				key  string
			}{{"alice", f.alice, f.aliceKey}}
			if fanOut {
				args["to"], args["cc"], args["bcc"] = []any{"alice@worktree"}, []any{"bob@worktree"}, []any{"carol@worktree"}
				receivers = append(receivers, struct {
					name string
					srv  *Server
					key  string
				}{"bob", f.bob, f.bobKey}, struct {
					name string
					srv  *Server
					key  string
				}{"carol", f.carol, f.carolKey})
			}
			if liveSurfaceLeak(callToolWithKey(t, f.sender, 10, f.workerKey, "mailbox.send", args), token) {
				t.Error("the receipt shows the live value")
			}
			stored := liveMailFiles(t)
			if liveSurfaceLeak(stored, token) {
				t.Error("the live value is on disk before the mail is read")
			}
			if !strings.Contains(stored, digest) {
				t.Error("the unrelated digest is not on disk")
			}
			check := func(who string, got string) {
				t.Helper()
				if liveSurfaceLeak(got, token) || !strings.HasSuffix(got, masked) {
					t.Errorf("%s: the body is not the original with only the live value masked", who)
				}
			}
			for i, r := range receivers {
				envelopes := recvEnvelopes(t, r.srv, 20+i, r.key)
				if len(envelopes) != 1 {
					t.Fatalf("%s received %d copies, want 1", r.name, len(envelopes))
				}
				check(r.name, envelopes[0].Content)
				hist := historyJSON(t, r.srv, 30+i, r.key, map[string]any{"body": true})
				if len(hist) != 1 || hist[0].Body == nil {
					t.Fatalf("%s history holds %d entries, want 1 with a body", r.name, len(hist))
				}
				check(r.name+" history", *hist[0].Body)
				if liveSurfaceLeak(hist[0].Title, token) {
					t.Errorf("%s: the title shows the live value", r.name)
				}
			}
			sent := historyJSON(t, f.sender, 40, f.workerKey, map[string]any{"body": true})
			if len(sent) != len(receivers) {
				t.Fatalf("sender history holds %d entries, want %d", len(sent), len(receivers))
			}
			for _, h := range sent {
				if h.Body == nil {
					t.Fatal("a sent entry has no body")
				}
				check("sender history", *h.Body)
			}
			if liveSurfaceLeak(liveMailFiles(t), token) {
				t.Error("the live value is on disk after the mail is read")
			}
		})
	}
}

// liveEchoHolders starts nothing: each child writes its last argument and
// exits.
type liveEchoHolders struct{ liveExecHolders }

func (h *liveEchoHolders) Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	_, _ = h.workerExecHolders.Spawn(id, spec) // Records the spec.
	code := 0
	h.hosted.HolderEvent(id, wsholder.Event{Event: "output", Seq: 1, Stream: "stdout", Data: []byte(spec.Argv[len(spec.Argv)-1])})
	h.hosted.HolderEvent(id, wsholder.Event{Event: "exit", Seq: 2, ExitCode: &code})
	return wsholder.ChildStatus{State: "running", PID: 123}, nil
}

// A script hands a ws/curl answer that carries the value on to a job. The job
// gets the raw text; its reply, the script's previews and the audit rows show
// the value masked beside the digest. The curl rows stay metadata only.
func TestLiveTokenCurlAnswerThroughDoAndExec(t *testing.T) {
	token, digest := liveExecValue("curl"), liveExecValue("digest")
	s, key := newLiveExecServer(t, &liveExecHolders{}, token)
	holders, state := &liveEchoHolders{}, t.TempDir()
	store, err := execjob.OpenHostedStore(filepath.Join(state, "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	hosted, err := execjob.NewHosted(execjob.HostedOptions{Holders: holders, Store: store, Sessions: &execTestSessions{seen: map[string]bool{}},
		ExitDir: filepath.Join(state, "exits"), Window: time.Hour, LiveTokens: s.liveTokens})
	if err != nil {
		t.Fatal(err)
	}
	holders.hosted = hosted
	hosted.Start()
	t.Cleanup(func() { _ = hosted.Close() })
	body := "answer " + token + " " + digest
	host := &curlTestHost{
		result: wsdashboard.CurlResponse{Status: 200, StatusText: "OK", Body: body, Bytes: int64(len(body))},
		audit:  wsdashboard.CurlAudit{Method: "GET", Host: "example.test", Path: "/clean", RespBytes: int64(len(body))},
	}
	reader := newTestRecordReader(wsagent.Record{ReplyID: s.conversation, Lead: true, Backend: wsagent.BackendCodex, CurlAccess: true})
	s.exec, s.recordReader, s.curlHost, s.curlAccessReader = func() *execjob.Hosted { return hosted }, reader, host, host
	s.fileWrites = &wsfs.FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityWorkdirWrite}
	var mu sync.Mutex
	var events []wsaudit.Envelope
	s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, ev)
		return nil
	})

	resp := s.callTool(context.Background(), doRequest(json.RawMessage("1"), "do", map[string]any{"session_key": key, "trace": true,
		"code": `const r = ws.curl({url: "https://example.test/clean"}); return ws.exec.run({exe: "/bin/fake", args: [r.body]});`}, nil))
	text := doResponseText(resp)
	if resp.Error != nil || responseIsError(resp) {
		t.Fatal(strings.ReplaceAll(text, token, "<value>"))
	}
	if host.calls != 1 {
		t.Fatalf("curl calls = %d, want 1", host.calls)
	}
	specs := holders.take()
	if len(specs) != 1 || specs[0].Argv[len(specs[0].Argv)-1] != body {
		t.Fatalf("the job did not get the raw answer (%d spawns)", len(specs))
	}
	reply, trace, traced := strings.Cut(text, "--- trace (")
	if liveSurfaceLeak(reply, token) || !strings.Contains(reply, "answer "+strings.Repeat("*", len(token))+" "+digest) {
		t.Error("the job's reply is not the answer with only the live value masked")
	}
	if !traced || liveSurfaceLeak(trace, token) {
		t.Error("the trace is missing or shows the live value")
	}

	mu.Lock()
	defer mu.Unlock()
	curls, runs := 0, 0
	for _, ev := range events {
		if liveSurfaceLeak(ev.In+ev.Out, token) {
			t.Errorf("the %s %s row shows the live value", ev.Subkind, ev.Kind)
		}
		switch ev.Subkind {
		case curlTool:
			curls++
			if ev.In != "" || ev.Out != "" || ev.Meta["host"] != "example.test" {
				t.Errorf("the curl %s row is not metadata only", ev.Kind)
			}
		case "exec.run":
			runs++
			if ev.Kind == wsaudit.KindToolCall && !strings.Contains(ev.In, "answer "+wsredact.Mask+" "+digest) {
				t.Error("the job's input preview is not the arguments with only the live value masked")
			}
			if ev.Kind == wsaudit.KindToolResult && !strings.Contains(ev.Out, wsredact.Mask+" "+digest) {
				t.Error("the job's output preview lost the mask or the unrelated digest")
			}
		}
	}
	if curls != 2 || runs != 2 {
		t.Errorf("audit rows: %d curl, %d exec.run, want 2 of each", curls, runs)
	}
}
