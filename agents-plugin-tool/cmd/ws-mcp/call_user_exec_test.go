package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestComposerWakeAndCompactionAdapters(t *testing.T) {
	boom := errors.New("admission failed")
	for _, tc := range []struct {
		name string
		out  wsagent.CompletionOutcome
		want wsdashboard.ComposerWake
		err  error
	}{
		{"accepted", wsagent.CompletionAccepted, wsdashboard.ComposerWakeAccepted, nil},
		{"duplicate", wsagent.CompletionDuplicate, wsdashboard.ComposerWakeDuplicate, nil},
		{"deferred", wsagent.CompletionDeferred, wsdashboard.ComposerWakeDeferred, nil},
		{"suppressed", wsagent.CompletionSuppressed, wsdashboard.ComposerWakeSuppressed, nil},
		{"unknown", 99, wsdashboard.ComposerWakeSuppressed, nil},
		{"error", wsagent.CompletionAccepted, wsdashboard.ComposerWakeSuppressed, boom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &composerRunnerFake{completion: tc.out, completionErr: tc.err, count: 4, resident: true}
			c := composerExec{runner: r}
			const event = "exec:job-id:alert-exit"
			got, err := c.Wake("lead", 7, event, "result")
			if got != tc.want || !errors.Is(err, tc.err) {
				t.Fatalf("Wake = %v, %v", got, err)
			}
			if len(r.admitted) != 1 || r.admitted[0] != (composerAdmission{"lead", 7, event, "result"}) {
				t.Fatal(r.admitted)
			}
			if n, ok := c.CompactionCount("lead"); n != 4 || !ok {
				t.Fatal(n, ok)
			}
			r.count, r.resident = 0, false
			if n, ok := c.CompactionCount("lead"); n != 0 || ok {
				t.Fatal(n, ok)
			}
		})
	}
	entry := wsinbox.Entry{EventID: "exec:job-id:alert-exit", Parts: []string{"result"}}
	if id, ok := entry.ExecNotice(); id != "job-id" || !ok {
		t.Fatal(id, ok)
	}
	if block, ok := wsinbox.ParseExecBlock(entry.Text()); !ok || block.ID != "job-id" || block.Body != "result" || strings.Contains(entry.Text(), "<ws:user") {
		t.Fatal(entry.Text())
	}
}

func TestExecHostedNoticeEnrichment(t *testing.T) {
	f := newAlarmE2E(t)
	owner, err := f.runner.ExecOwner(f.id)
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		name, event  string
		hook, enrich bool
	}{
		{"exit", "exec:job:exit", true, true},
		{"stopped", "exec:job:stopped-by-user", true, true},
		{"other-prefix", "mail:job:exit", true, false},
		{"other-suffix", "exec:job:alert-exit", true, false},
		{"empty-id", "exec::exit", true, false},
		{"missing-suffix", "exec:job", true, false},
		{"extra-suffix", "exec:job:exit:extra", true, false},
		{"nil", "exec:job:exit", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := strings.ReplaceAll(tc.event, "job", fmt.Sprintf("job-%d", i))
			const original = "[ws exec] raw result\nsecond line"
			calls := 0
			s := execSessions{r: f.runner}
			if tc.hook {
				s.notice = func(id, execID, text string) string {
					calls++
					if id != f.id || execID != fmt.Sprintf("job-%d", i) || text != original {
						t.Errorf("notice args %q %q %q", id, execID, text)
					}
					return "enriched\n" + text
				}
			}
			out, err := s.Notify(f.id, owner.Gen, event, original)
			if err != nil || out != execjob.NoticeAccepted {
				t.Fatal(out, err)
			}
			wantCalls, want := 0, original
			if tc.enrich {
				wantCalls, want = 1, "enriched\n"+original
			}
			if calls != wantCalls {
				t.Fatalf("notice calls %d, want %d", calls, wantCalls)
			}
			alarmE2EReceive(t, "completion wake", f.busy)
			text := alarmE2EReceive(t, "admitted text", f.sends)
			if block, ok := wsinbox.ParseExecBlock(text); ok {
				if block.Body != want {
					t.Fatalf("admitted %q, want %q", block.Body, want)
				}
			} else if !strings.Contains(text, want) {
				t.Fatalf("admitted %q, want %q", text, want)
			}
			f.finish("done", true)
		})
	}
}

// A self-exec child waits on a socket so conversion and completion ordering
// use explicit events, independent of process startup or scheduler speed.
func TestComposerAlertExecPayload(t *testing.T) {
	addr := os.Getenv("COMPOSER_ALERT_GATE")
	if addr == "" {
		return
	}
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		os.Exit(91)
	}
	_, err = io.Copy(io.Discard, conn)
	if err != nil {
		os.Exit(92)
	}
	fmt.Println("alert-command-result")
	os.Exit(0)
}

func composerAlertGate(t *testing.T) (line, address string, release func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	conn := make(chan net.Conn, 1)
	go func() {
		c, _ := listener.Accept()
		conn <- c
	}()
	var once sync.Once
	release = func() {
		once.Do(func() {
			c := alarmE2EReceive(t, "exec child gate", conn)
			_ = listener.Close()
			if c != nil {
				_ = c.Close()
			}
		})
	}
	t.Cleanup(func() { _ = listener.Close(); release() })
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return "exec '" + strings.ReplaceAll(binary, "'", "'\\''") + "' -test.run='^TestComposerAlertExecPayload$'", listener.Addr().String(), release
}

func TestComposerCallUserConvertedCompletion(t *testing.T) {
	for _, mode := range []string{"same", "compacted", "nonresident", "conversion-race", "restart", "ordinary", "standing", "refused-receipt"} {
		t.Run(mode, func(t *testing.T) {
			skipWithoutPOSIXShell(t)
			f := newAlarmE2E(t)
			line, address, release := composerAlertGate(t)
			target, err := f.runner.ComposerTarget(f.id)
			if err != nil {
				t.Fatal(err)
			}
			target.Environ = append(target.Environ, "COMPOSER_ALERT_GATE="+address)
			r := &composerRunnerFake{target: target, count: 3, resident: true}
			c := &composerExec{runner: r}
			f.daemon.SetComposerExec(c)
			history := f.host.history.Load()
			isAlert := mode != "ordinary" && mode != "standing"
			alertID := "converted-call-user"
			if isAlert {
				result, err := f.daemon.DispatchUserAlert(context.Background(), wsdashboard.UserAlert{AlertID: alertID, ReplyID: f.id, Title: "Check result", Message: "Inspect command result", Command: &wsalerthistory.Command{Label: "Run", Line: line}})
				if err != nil {
					t.Fatal(err)
				}
				alertID = result.AlertID
				if _, err := history.ClaimCommand(alertID); err != nil {
					t.Fatal(err)
				}
			}
			var noticeMu sync.Mutex
			var raw, enriched []string
			sessions := execSessions{r: f.runner, notice: func(owner, execID, text string) string {
				h := f.host.history.Load()
				before := h.Ops()
				got := f.daemon.AlertExecNotice(owner, execID, text)
				if h.Ops() != before {
					t.Error("notice enrichment touched storage")
				}
				noticeMu.Lock()
				raw, enriched = append(raw, text), append(enriched, got)
				noticeMu.Unlock()
				return got
			}}
			state := t.TempDir()
			d := openHostedExecDaemonWith(t, state, time.Minute, sessions)
			t.Cleanup(func() { d.stopAll(); d.close() })
			c.hosted = d.hosted
			converted := 0
			var convertedID string
			req := wsdashboard.ComposerLaunch{ReplyID: f.id, Gen: target.Owner.Gen, Root: target.Root, Line: line, Window: time.Millisecond}
			if isAlert {
				req.OnConvert = func(execID string) {
					converted++
					convertedID = execID
					before := history.Ops()
					if _, err := history.UpdateCommandExec(alertID, execID); err != nil {
						t.Error(err)
					}
					if history.Ops() != before {
						t.Error("conversion touched storage")
					}
				}
			}
			if mode == "refused-receipt" {
				r.handErr = errors.New("refused receipt")
			}
			r.onHand = func(execID string) {
				if len(r.admitted) != 0 {
					t.Error("wake at conversion")
				}
				if isAlert {
					entry, ok := history.CommandByExec(execID)
					if converted != 1 || convertedID != execID || !ok || entry.AlertID != alertID {
						t.Error("receipt preceded conversion publication")
					}
				}
				noticeMu.Lock()
				n := len(enriched)
				noticeMu.Unlock()
				if n != 0 {
					t.Error("completion admitted at conversion")
				}
				if mode == "conversion-race" {
					release()
					wstestutil.Wait(t, "child ended inside conversion callback", func() (bool, string) {
						v, err := d.hosted.Get(f.id, execID)
						return err == nil && v.Terminal(), v.State
					})
				}
			}
			var job wsdashboard.ComposerJob
			if mode == "ordinary" {
				launch, err := execjob.ShellLaunch(f.id, "exec.shell", target.Root, "", line, target.Environ, nil)
				if err != nil {
					t.Fatal(err)
				}
				launch.Async, launch.UserApproved = true, true
				v, err := d.hosted.Launch(context.Background(), make(chan struct{}), launch)
				if err != nil {
					t.Fatal(err)
				}
				job = composerJob(v)
			} else {
				job, err = c.Launch(context.Background(), make(chan struct{}), req)
				if err != nil || !job.Async {
					t.Fatalf("launch %+v: %v", job, err)
				}
			}
			if isAlert && (converted != 1 || convertedID != job.ExecID) {
				t.Fatalf("OnConvert %d %q, job %q", converted, convertedID, job.ExecID)
			}
			if !isAlert && converted != 0 {
				t.Fatal("non-alert conversion hook")
			}
			wantHands := 1
			if mode == "ordinary" || mode == "refused-receipt" {
				wantHands = 0
			}
			if len(r.hands) != wantHands || len(r.admitted) != 0 {
				t.Fatalf("conversion receipts %v, wakes %v", r.hands, r.admitted)
			}
			if mode == "compacted" || mode == "nonresident" {
				r.mu.Lock()
				if mode == "compacted" {
					r.count++
				} else {
					r.resident = false
				}
				r.mu.Unlock()
			}
			if mode == "restart" {
				// Only history reopens: the surviving holder/job keeps its owner
				// and generation. Conversion's exec id was never persisted.
				if err := history.Close(); err != nil {
					t.Fatal(err)
				}
				history, err = wsalerthistory.Open(filepath.Join(f.dir, wsalerthistory.StoreName))
				if err != nil {
					t.Fatal(err)
				}
				f.host.history.Store(history)
				f.daemon.SetAlertHistory(history)
				entry, ok := history.Lookup(alertID)
				if !ok || entry.Command.Status != "lost" || entry.Command.ExecID != "" {
					t.Fatalf("reopened entry %+v", entry)
				}
			}
			release()
			alarmE2EReceive(t, "completion wakes lead", f.busy)
			text := alarmE2EReceive(t, "completion reaches harness", f.sends)
			noticeMu.Lock()
			if len(raw) != 1 || len(enriched) != 1 {
				t.Fatalf("notices raw=%v enriched=%v", raw, enriched)
			}
			original, notice := raw[0], enriched[0]
			noticeMu.Unlock()
			if !isAlert || mode == "restart" {
				if notice != original {
					t.Fatalf("ordinary notice changed: %q -> %q", original, notice)
				}
			} else {
				outside := mode == "compacted" || mode == "nonresident"
				if !strings.HasPrefix(notice, "[ws call_user]") || strings.Contains(notice, "Your original request") != outside {
					t.Fatal(notice)
				}
				if outside && (!strings.Contains(notice, "title: Check result") || !strings.Contains(notice, "message: Inspect command result")) {
					t.Fatal(notice)
				}
			}
			block, ok := wsinbox.ParseExecBlock(text)
			if !ok || block.ID != job.ExecID || block.Body != notice || !strings.Contains(notice, "alert-command-result") {
				t.Fatalf("harness notice %q, raw %q", text, notice)
			}
			rec, ok := f.runner.RecordByReplyID(f.id)
			if !ok || len(rec.AcceptedEvents) != 1 || rec.AcceptedEvents[0] != "exec:"+job.ExecID+":exit" {
				t.Fatalf("admitted events %v", rec.AcceptedEvents)
			}
			if out, err := sessions.Notify(f.id, target.Owner.Gen, rec.AcceptedEvents[0], original); err != nil || out != execjob.NoticeDuplicate {
				t.Fatal("replay", out, err)
			}
			f.finish("completion handled", true)
		})
	}
}

func TestComposerCallUserShortWakeEnvelope(t *testing.T) {
	f := newAlarmE2E(t)
	owner, err := f.runner.ExecOwner(f.id)
	if err != nil {
		t.Fatal(err)
	}
	c := composerExec{runner: f.runner}
	const eventID = "exec:short-job:alert-exit"
	const notice = "[ws call_user] short command completed"
	if out, err := c.Wake(f.id, owner.Gen, eventID, notice); out != wsdashboard.ComposerWakeAccepted || err != nil {
		t.Fatal(out, err)
	}
	alarmE2EReceive(t, "short completion wake", f.busy)
	text := alarmE2EReceive(t, "short completion envelope", f.sends)
	if block, ok := wsinbox.ParseExecBlock(text); !ok || block.ID != "short-job" || block.Body != notice {
		t.Fatal(text)
	}
	f.finish("handled", true)
	rows, err := wslive.ReadRing(f.ring)
	if err != nil {
		t.Fatal(err)
	}
	wakes := 0
	for _, row := range rows {
		if row.RingEntry.Kind == wslive.KindUser && strings.Contains(row.RingEntry.Text, notice) {
			t.Fatal("notice attributed to user", row.RingEntry)
		}
		if row.RingEntry.Kind == wslive.KindWake && row.RingEntry.Cause == "background_exit" && row.RingEntry.Source == "short-job" {
			wakes++
		}
	}
	if wakes != 1 {
		t.Fatalf("background_exit rows %d", wakes)
	}
	if out, err := c.Wake(f.id, owner.Gen, eventID, notice); out != wsdashboard.ComposerWakeDuplicate || err != nil {
		t.Fatal(out, err)
	}
}
