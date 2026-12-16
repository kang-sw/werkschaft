package wsagent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/codexshard"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Only the physical app-server is synthetic here. Bind a virtual child to
// the worker's thread so its stdout supplies the fake holder's replay ring.
type steerPipeServer struct {
	in   *io.PipeWriter
	out  *io.PipeReader
	exit chan struct{}
}

func (s *steerPipeServer) PID() int                    { return 101 }
func (s *steerPipeServer) Stdin() io.WriteCloser       { return s.in }
func (s *steerPipeServer) Stdout() io.ReadCloser       { return s.out }
func (s *steerPipeServer) Stderr() io.ReadCloser       { return io.NopCloser(strings.NewReader("")) }
func (s *steerPipeServer) Wait() wsholdergo.ExitStatus { <-s.exit; return wsholdergo.ExitStatus{} }
func (s *steerPipeServer) SignalTree(string) error     { close(s.exit); return nil }
func (s *steerPipeServer) Close() error                { return nil }

func newSteerRoute(t *testing.T, home string, worker Record) func(string) string {
	t.Helper()
	input, stdin := io.Pipe()
	stdout, output := io.Pipe()
	server := &steerPipeServer{stdin, stdout, make(chan struct{})}
	host := codexshard.New(wsholdergo.StartFunc(func(context.Context, wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
		return server, nil
	}), home, io.Discard, "test")
	var pending sync.WaitGroup
	t.Cleanup(func() {
		if err := host.CloseHost(); err != nil {
			t.Error(err)
		}
		input.Close()
		output.Close()
		pending.Wait()
	})
	child, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: worker.HolderID, Env: []string{},
		Argv: []string{"codex", "app-server", "-c", "thread_unload_delay_secs=0"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Closing the host also releases an unfinished exchange on a failed wait.
	exchange := func(w io.Writer, r *bufio.Reader, frame string) string {
		t.Helper()
		var line string
		var err error
		done := make(chan struct{})
		pending.Add(1)
		go func() {
			defer pending.Done()
			defer close(done)
			if _, err = io.WriteString(w, frame+"\n"); err == nil {
				line, err = r.ReadString('\n')
			}
		}()
		wstestutil.WaitSignal(t, "Codex shard frame", done)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSuffix(line, "\n")
	}
	physical, virtual := bufio.NewReader(input), bufio.NewReader(child.Stdout())
	route := func(line string) string { return exchange(output, virtual, line) }
	request := func(method string, result any) {
		t.Helper()
		line := exchange(child.Stdin(), physical, jsonLine(map[string]any{"id": 1, "method": method}))
		var msg codexWire
		if json.Unmarshal([]byte(line), &msg) != nil || msg.Method != method || msg.ID == nil {
			t.Fatalf("missing routed %s", method)
		}
		reply := route(jsonLine(map[string]any{"id": msg.ID, "result": result}))
		if jsonAt([]byte(reply), "result") == nil {
			t.Fatalf("failed shard %s", method)
		}
	}
	request("initialize", map[string]any{})
	exchange(child.Stdin(), physical, codexSyntheticNotification("initialized", nil))
	request("thread/start", map[string]any{"thread": map[string]string{"id": worker.SessionID}})
	return route
}

type shardSteerFixture struct {
	*codexShardHarness
	worker  Record
	route   func(string) string
	secrets []string
	sent    []steeredReport
}

func newShardSteerFixture(t *testing.T, secrets ...string) *shardSteerFixture {
	t.Helper()
	f := newCodexShardHarness(t)
	// Stop fake delivery streams before the harness drain joins them.
	t.Cleanup(f.host.restart)
	w := f.startWorker()
	eventually(t, "worker mailbox watch", func() bool { return f.mail.watched(w.WSKey) })
	return &shardSteerFixture{codexShardHarness: f, worker: w, route: newSteerRoute(t, f.home, w), secrets: secrets}
}

// Every control answer arrives before the first echo. It must leave all
// submitted steers in the journal, including the one just answered.
func (f *shardSteerFixture) steer(body string) steeredReport {
	f.t.Helper()
	w, n := f.worker, len(f.sent)+1
	f.mail.deliverFrom(w.WSKey, leadParent.ReplyID, body)
	eventually(f.t, "worker steer answer", func() bool {
		rec, err := f.readRecord(w.ReplyID)
		return err == nil && rec.SteerAnswers >= n
	})
	calls := f.host.acpInputs(w.HolderID, "turn/steer")
	var req struct {
		ThreadID, ExpectedTurnID string
		Input                    []codexshard.UserMessagePart
	}
	if len(calls) != n || json.Unmarshal(calls[n-1], &req) != nil || req.ThreadID != w.SessionID ||
		req.ExpectedTurnID != "turn-"+w.HolderID || len(req.Input) != 1 || req.Input[0].Type != "text" {
		f.t.Fatalf("missing or incorrect turn/steer #%d", n)
	}
	f.sent = append(f.sent, steeredReport{Seq: n, Text: req.Input[0].Text})
	rec := f.pending(f.sent...)
	s := rec.Steered[n-1]
	if s.Mail != "(parent) "+body || !strings.HasSuffix(s.Text, s.Mail) {
		f.t.Fatalf("unexpected journaled mail %q or steer text %q", s.Mail, s.Text)
	}
	return s
}

func (f *shardSteerFixture) pending(want ...steeredReport) Record {
	f.t.Helper()
	w := f.worker
	codexApplied(f.t, f.leadHarness, w.ReplyID, w.HolderID)
	rec := f.record(w.ReplyID)
	if !rec.TurnOpen || rec.SteerAnswers != len(f.sent) || len(rec.Reports) != 0 || len(rec.Steered) != len(want) {
		f.t.Fatalf("open=%v answers=%d reports=%d pending=%d, want %d pending", rec.TurnOpen, rec.SteerAnswers, len(rec.Reports), len(rec.Steered), len(want))
	}
	for i, s := range rec.Steered {
		if s.Seq != want[i].Seq || s.Text != want[i].Text {
			f.t.Fatalf("pending entry %d = (%d, %q), want (%d, %q)", i, s.Seq, s.Text, want[i].Seq, want[i].Text)
		}
	}
	return rec
}

func (f *shardSteerFixture) echo(s steeredReport, itemID, visible string, parts ...codexshard.UserMessagePart) {
	f.t.Helper()
	if len(parts) == 0 {
		parts = []codexshard.UserMessagePart{{Type: "text", Text: s.Text}}
	}
	if got := codexshard.UserMessageText(parts); got != s.Text {
		f.t.Fatalf("pre-scrub echo %q differs from journal %q", got, s.Text)
	}
	w := f.worker
	line := f.route(codexSyntheticNotification("item/started", map[string]any{
		"threadId": w.SessionID, "turnId": "turn-" + w.HolderID,
		"item": map[string]any{"id": itemID, "type": "userMessage", "content": parts},
	}))
	var frame struct {
		Method string
		Params struct {
			Item        codexItem
			WSPreMaskID string `json:"wsPreMaskID"`
		}
	}
	wantID := fmt.Sprintf("%x", sha256.Sum256([]byte("ws-codexshard-premask-v1:"+s.Text)))
	if json.Unmarshal([]byte(line), &frame) != nil || frame.Method != "item/started" || frame.Params.Item.ID != itemID ||
		frame.Params.WSPreMaskID != wantID || codexshard.UserMessageText(frame.Params.Item.Content) != visible {
		f.t.Fatalf("incorrect routed text or pre-mask identity for %s", itemID)
	}
	for _, token := range f.secrets {
		if strings.Contains(line, token) {
			f.t.Fatalf("raw credential in routed frame for %s", itemID)
		}
	}
	f.host.out(w.HolderID, line)
	f.host.mu.Lock()
	defer f.host.mu.Unlock()
	found := false
	for _, event := range f.host.holders[w.HolderID].ring {
		data := string(event.Data)
		found = found || data == line+"\n"
		for _, token := range f.secrets {
			if strings.Contains(data, token) {
				f.t.Fatalf("raw credential in holder ring for %s", itemID)
			}
		}
	}
	if !found {
		f.t.Fatalf("holder ring did not retain routed frame for %s", itemID)
	}
}

func (f *shardSteerFixture) finish() {
	f.t.Helper()
	f.pending()
	w := f.worker
	f.endTurn(w, "")
	eventually(f.t, "worker completion report", func() bool { return len(f.mailLog.lead()) > 0 })
	// Settlement publishes the report before unsteer and kick. Wait for
	// the loop to finish the entire step before checking for a second turn.
	f.quiesce(w.ReplyID)
	rec := f.record(w.ReplyID)
	if rec.TurnOpen || len(rec.Steered) != 0 || len(rec.Reports) != 0 || len(rec.Mail) != 0 || rec.Drained != rec.Sends {
		f.t.Fatalf("worker reopened or retained work: open=%v pending=%d reports=%d mail=%d drained=%d/%d", rec.TurnOpen, len(rec.Steered), len(rec.Reports), len(rec.Mail), rec.Drained, rec.Sends)
	}
	if len(f.host.launches()) != 1 || f.host.opCount("spawn ") != 1 || f.host.opCount("launch ") != 0 ||
		len(f.host.acpInputs(w.HolderID, "turn/start")) != 1 || len(f.host.acpInputs(w.HolderID, "turn/steer")) != len(f.sent) {
		f.t.Fatalf("unexpected launch or repeated worker input: %v", f.host.opList())
	}
	assertSettledOpenTurnChild(f.t, f.leadHarness, f.mailLog, w.ReplyID, TurnDone, "done "+w.HolderID, "")
}

func TestCodexShardSteerBearer(t *testing.T) {
	f := newShardSteerFixture(t, "example-token")
	s := f.steer("Check the fixture Authorization: Bearer example-token")
	f.echo(s, "bearer", "(parent) Check the fixture [redacted]")
	f.finish()
}

func TestCodexShardSteerCollisions(t *testing.T) {
	f := newShardSteerFixture(t, "token-alpha", "token-beta")
	alpha := f.steer("Authorization: Bearer token-alpha")
	beta := f.steer("Authorization: Bearer token-beta")
	f.echo(beta, "beta", "(parent) [redacted]")
	f.pending(alpha)
	f.echo(alpha, "alpha", "(parent) [redacted]")
	f.finish()
}

func TestCodexShardSteerLiteralAndDuplicate(t *testing.T) {
	f := newShardSteerFixture(t, "token-B")
	literal := f.steer("[redacted]")
	bearer := f.steer("Authorization: Bearer token-B")
	f.echo(bearer, "bearer", literal.Text)
	f.pending(literal)
	// A fresh item ID bypasses mapper deduplication. A digest miss must
	// leave even a byte-for-byte match of the visible message untouched.
	f.echo(bearer, "duplicate", literal.Text)
	f.pending(literal)
	f.echo(literal, "literal", literal.Text)
	f.finish()
}

func TestCodexShardSteerMultipart(t *testing.T) {
	f := newShardSteerFixture(t, "token-parts")
	legend := " \t[senders: " + leadParent.ReplyID + " = Parent]"
	f.runner.conv(f.worker.ReplyID).do(func() {
		f.runner.opts.MailLegend = func(_ string, texts, senders []string) []string {
			return []string{" \t[senders: " + senders[0] + " = Parent]\n" + texts[0]}
		}
	})
	const first = "  눈 e\u0301\r\nline two"
	const whitespace = " \t "
	const last = "Authorization: Bearer token-parts  \t"
	const body = first + "\n" + whitespace + "\n" + last
	s := f.steer(body)
	if s.Text != legend+"\n(parent) "+body {
		t.Fatalf("prepared steer lost legend or changed bytes: %q", s.Text)
	}
	want := legend + "\n(parent) " + first + "\n" + whitespace + "\n[redacted]  \t"
	f.echo(s, "multipart", want,
		codexshard.UserMessagePart{Type: "text", Text: legend},
		codexshard.UserMessagePart{Type: "text"},
		codexshard.UserMessagePart{Type: "text", Text: "(parent) " + first},
		codexshard.UserMessagePart{Type: "image", Text: "ignored"},
		codexshard.UserMessagePart{Type: "text", Text: whitespace},
		codexshard.UserMessagePart{Type: "text", Text: last},
	)
	f.finish()
}

func TestCodexShardSteerAppliedEchoReplay(t *testing.T) {
	f := newShardSteerFixture(t, "token-repeat")
	const body = "Authorization: Bearer token-repeat"
	first := f.steer(body)
	second := f.steer(body)
	if first.Text != second.Text {
		t.Fatal("expected byte-identical steers")
	}
	f.echo(first, "first", "(parent) [redacted]")
	f.pending(second)

	f.runner.Close()
	f.host.restart()
	f.startRunner()
	waitRejoinedReplayFinished(t, f.leadHarness, f.worker.ReplyID, "applied steer echo replay")
	f.pending(second)

	f.echo(second, "second", "(parent) [redacted]")
	f.finish()
}

func TestCodexShardSteerReplay(t *testing.T) {
	f := newShardSteerFixture(t, "token-offline")
	other := f.steer("still pending")
	offline := f.steer("Authorization: Bearer token-offline")
	w := f.worker
	f.runner.Close()
	f.host.restart()
	f.echo(offline, "offline", "(parent) [redacted]")
	f.startRunner()
	waitRejoinedReplayFinished(t, f.leadHarness, w.ReplyID, "offline steer echo replay")
	rec := f.pending(other)
	if rec.HolderID != w.HolderID || rec.SessionID != w.SessionID || rec.HostPID != w.HostPID ||
		len(f.host.acpInputs(w.HolderID, "initialize")) != 1 || len(f.host.acpInputs(w.HolderID, "thread/resume")) != 0 {
		t.Fatal("worker was replaced or reopened during reattach")
	}
	f.echo(other, "remaining", other.Text)
	f.finish()
}
