package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var errLossCrashed = errors.New("fixture: this daemon is gone")

// lossFixture drives one Claude conversation over a fake holder through a
// loss of its ws tools. The holders and the record outlive each runner.
type lossFixture struct {
	t          *testing.T
	h          *leadHarness
	got        *reports
	role       string
	id, holder string
	// store is the real parent mailbox; claimed is what was read from it.
	// Without one the harness records each parent mail.
	store   *wsmailbox.Store
	claimed []string
	// crashed is the record on disk when crashAt stopped the loop.
	crashed []byte
	// continuations counts every automatic continuation prompt written to any
	// holder (including holders later stopped/deleted by fakeHolders.Stop).
	continuations atomic.Int64
}

func newLossFixture(t *testing.T, role string, stored bool, edit ...func(*leadHarness)) *lossFixture {
	t.Helper()
	f := &lossFixture{t: t, role: role, got: &reports{}}
	if role == "lead" {
		f.h = newLeadHarness(t)
	} else {
		f.h, f.got = newWorkerRecoveryHarness(t, BackendClaude)
	}
	// Turn identity includes the start time, so the clock must move. It stays
	// within one minute, which is all an input envelope shows.
	base, ticks := time.Now().Truncate(time.Minute), atomic.Int64{}
	f.h.opts.Now = func() time.Time { return base.Add(time.Duration(ticks.Add(1)) * time.Millisecond) }
	if stored {
		store := admissionStore(t)
		f.store = &store
		f.h.opts.ChildMailStore = func() wsmailbox.Store { return store }
	}
	for _, fn := range edit {
		fn(f.h)
	}
	wantCont := wsToolLossContinuePrompt(role != "lead")
	prevOnInput := f.h.holders.onInput
	f.h.holders.onInput = func(id string, data []byte, eof bool) {
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			var d struct {
				Type    string `json:"type"`
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			}
			if json.Unmarshal([]byte(line), &d) == nil && d.Type == "user" && strings.HasPrefix(d.Message.Content, wantCont) {
				f.continuations.Add(1)
			}
		}
		if prevOnInput != nil {
			prevOnInput(id, data, eof)
		}
	}
	f.h.startAt(initToolsEndpoint)
	if role == "lead" {
		f.id, f.holder = f.h.runLead("one")
		f.h.holders.out(f.holder, stateLine(HarnessRunning), initLine("claude-s1", "auto"))
		f.h.sync(f.id, f.holder)
	} else {
		f.id, f.holder = spawnHeldRecoveryWorker(t, f.h, BackendClaude, "workdir-write")
	}
	f.h.holders.setControl("mcp_reconnect", "", "")
	f.h.holders.setControl("mcp_status", "", `{"mcpServers":[{"name":"ws","status":"connected"}]}`)
	return f
}

func (f *lossFixture) conv() *conv { return f.h.runner.conv(f.id) }

// lose makes a ws tool vanish from the running turn. The reconnect in the
// stream succeeds, which does not prove the tool table.
func (f *lossFixture) lose(holder string) {
	f.t.Helper()
	wsToolCall(f.h, holder, "lost-"+holder, true)
	waitForWSCheck(f.t, f.conv())
}

func endLines(uuid, text string) []string {
	if text == "" {
		return []string{resultLine(), stateLine(HarnessIdle)}
	}
	return []string{replyLine(uuid, text), resultLine(), stateLine(HarnessIdle)}
}

func startLines(role string) []string {
	return []string{stateLine(HarnessRunning), wsToolsInit(role, []string{"mcp__ws__do"})}
}

// end ends the turn on holder and waits until no step has work left.
func (f *lossFixture) end(holder string, lines ...string) {
	f.t.Helper()
	f.h.holders.out(holder, lines...)
	f.h.idle(f.id)
	f.settled()
}

// settled waits until the loop is idle with no server check left, then runs
// the heartbeat's own decisions, so an input it would send is already sent.
func (f *lossFixture) settled() {
	f.t.Helper()
	c := f.conv()
	if c == nil {
		return
	}
	wstestutil.Wait(f.t, "the server check to end", func() (bool, string) {
		busy := false
		c.do(func() { busy = c.mcpChecking || c.replaying })
		return !busy, "still checking"
	})
	c.do(c.heartbeat)
	f.h.quiesce(f.id)
}

// loseAndEnd holds a turn that lost its tools and returns the replacement
// holder on which the automatic continuation runs.
func (f *lossFixture) loseAndEnd() string {
	f.t.Helper()
	f.lose(f.holder)
	f.h.holders.out(f.holder, endLines("u1", "held result")...)
	return waitForWSContinuation(f.t, f.h, f.id, f.holder)
}

// mails are all parent mails so far.
func (f *lossFixture) mails() []string {
	f.t.Helper()
	if f.store == nil {
		var out []string
		for _, m := range f.got.list() {
			out = append(out, m.env.Content)
		}
		return out
	}
	if err := f.store.Update("parent-claim", func(tx *wsmailbox.Tx) error {
		mail, err := tx.ClaimQueue("", leadParent.ReplyID, false)
		for _, env := range mail {
			f.claimed = append(f.claimed, env.Content)
		}
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return f.claimed
}

// warned matches a mail that carries the daemon warning and every part;
// anything else in requireMails is the whole text of a mail.
type warned []string

func (f *lossFixture) requireMails(want ...any) {
	f.t.Helper()
	if f.role == "lead" {
		want = nil // a lead has no parent to mail
	}
	mails := f.mails()
	ok := len(mails) == len(want)
	for i := 0; ok && i < len(want); i++ {
		switch w := want[i].(type) {
		case string:
			ok = mails[i] == w
		case warned:
			ok = strings.Count(mails[i], wsToolLossWarningHeader) == 1
			for _, part := range w {
				ok = ok && strings.Contains(mails[i], part)
			}
		}
	}
	if !ok {
		f.t.Fatalf("parent mails = %q, want %q\nlog: %s", mails, want, f.h.log)
	}
}

func (f *lossFixture) requireInputs(holder string, want ...string) {
	f.t.Helper()
	if in := f.h.userInputs(holder); !slices.Equal(in, want) {
		f.t.Fatalf("inputs on %s = %q, want %q", holder, in, want)
	}
}

// requireDone checks that no recovery is left in the record.
func (f *lossFixture) requireDone() {
	f.t.Helper()
	if rec := f.h.record(f.id); rec.WSToolLoss != nil || rec.TurnOpen {
		f.t.Fatalf("recovery left open=%v entry=%+v\nlog: %s", rec.TurnOpen, rec.WSToolLoss, f.h.log)
	}
}

// continuationCount returns the number of automatic continuation prompts
// written to any process of the conversation, including stopped holders.
func (f *lossFixture) continuationCount() int {
	return int(f.continuations.Load())
}

// requireNoContinuation checks that no process of the conversation ever got
// the automatic prompt.
func (f *lossFixture) requireNoContinuation() {
	f.t.Helper()
	if got := f.continuationCount(); got != 0 {
		f.t.Fatalf("automatic continuation count = %d, want 0\nlog: %s", got, f.h.log)
	}
	for _, op := range f.h.holders.opList() {
		if holder, ok := strings.CutPrefix(op, "launch "); ok && slices.ContainsFunc(f.h.userInputs(holder), func(in string) bool {
			return strings.HasPrefix(in, wsToolLossContinuePrompt(f.role != "lead"))
		}) {
			f.t.Fatalf("automatic continuation on %s\nlog: %s", holder, f.h.log)
		}
	}
	if strings.Contains(f.h.log.String(), "continued once") {
		f.t.Fatalf("automatic continuation: %s", f.h.log)
	}
}

func (f *lossFixture) stage(want string) func() bool {
	return func() bool {
		wl := f.h.record(f.id).WSToolLoss
		return wl != nil && wl.Stage == want
	}
}

func atStage(stage string) func(Record) bool {
	return func(rec Record) bool { return rec.WSToolLoss != nil && rec.WSToolLoss.Stage == stage }
}

// crashAt ends the conversation's loop at the first record write that match
// accepts: before the write, or right after it when written is set. Nothing
// the loop does later reaches the record, as when the daemon died there.
func (f *lossFixture) crashAt(written bool, match func(Record) bool) {
	f.t.Helper()
	c := f.conv()
	var dead atomic.Bool
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.onPersistRecord = func(rec Record) error {
		if dead.Load() {
			return errLossCrashed
		}
		if !match(rec) {
			return nil
		}
		dead.Store(true)
		if written {
			if err := c.r.persistAgentRecord(c.dir, rec); err != nil {
				f.t.Errorf("write at the crash point: %v", err)
			}
		}
		raw, err := os.ReadFile(recordPath(wsdashboard.SessionDir(f.h.dir, f.id)))
		if err != nil {
			f.t.Errorf("read at the crash point: %v", err)
		}
		f.crashed = raw
		runtime.Goexit()
		return nil
	}
}

func (f *lossFixture) waitCrash(c *conv) {
	f.t.Helper()
	wait(f.t, "the daemon to stop at the crash point", c.done)
}

// reboot ends this daemon and starts the next over the same record and
// holders. down runs while no daemon does.
func (f *lossFixture) reboot(down func()) {
	f.t.Helper()
	f.stop()
	if down != nil {
		down()
	}
	f.boot()
}

func (f *lossFixture) stop() {
	f.t.Helper()
	f.h.runner.Close()
	if f.crashed != nil {
		// A shutdown is orderly where a crash is not: undo what it wrote.
		if err := os.WriteFile(recordPath(wsdashboard.SessionDir(f.h.dir, f.id)), f.crashed, 0o600); err != nil {
			f.t.Fatal(err)
		}
		f.crashed = nil
	}
	f.h.holders.restart()
}

func (f *lossFixture) boot() {
	f.t.Helper()
	f.h.startAt(initToolsEndpoint)
	f.t.Cleanup(f.h.holders.drain)
	wait(f.t, "the holders to rejoin", f.h.runner.rejoined)
}

// restartedContinuationInput is the automatic prompt as a restarted daemon
// first sends it: a worker's also carries its restart notice.
func restartedContinuationInput(role string) string {
	prompt := wsToolLossContinuePrompt(role != "lead")
	if role == "lead" {
		return prompt
	}
	return ambientWithDirective(prompt, restartApprovalDenial)
}

// waitForRestartedContinuation is waitForWSContinuation for a continuation
// that a restarted daemon sends.
func (f *lossFixture) waitForRestartedContinuation(prev string) string {
	f.t.Helper()
	var next string
	wstestutil.Wait(f.t, "automatic continuation running on the replacement", func() (bool, string) {
		rec := f.h.record(f.id)
		next = rec.HolderID
		ready := next != "" && next != prev && f.h.state(f.id).Status == StatusRunning &&
			rec.WSToolLoss != nil && rec.WSToolLoss.Stage == wsToolLossStageContinuing
		return ready, fmt.Sprintf("holder=%q entry=%+v log=%s", next, rec.WSToolLoss, f.h.log)
	})
	f.requireInputs(next, restartedContinuationInput(f.role))
	return next
}

func forBothRoles(t *testing.T, run func(t *testing.T, role string)) {
	for _, role := range []string{"worker", "lead"} {
		t.Run(role, func(t *testing.T) { run(t, role) })
	}
}

func TestWSToolLossPrompt(t *testing.T) {
	t.Parallel()
	worker, lead := wsToolLossContinuePrompt(true), wsToolLossContinuePrompt(false)
	for _, prompt := range []string{worker, lead} {
		if !strings.HasPrefix(prompt, "<system-reminder>\n[ws daemon] ") || !strings.HasSuffix(prompt, "\n</system-reminder>") {
			t.Errorf("prompt is not attributed to the daemon: %q", prompt)
		}
		// Downstream projects read this text: no path or ticket of this one.
		body := strings.TrimSuffix(prompt, "</system-reminder>")
		if regexp.MustCompile(`ai-docs|agents-plugin|#?\d{3,}|/`).MatchString(body) {
			t.Errorf("prompt names this repository: %q", prompt)
		}
	}
	if worker == lead {
		t.Error("a worker is told the same as a lead")
	}
	raw := jsonLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": lead}})
	_, evs := newClaudeAudit("s1").mapOwn([]byte(raw), time.Now())
	if len(evs) != 1 || evs[0].Kind != wsaudit.KindSystemReminder {
		t.Errorf("audit of the prompt = %+v, want one system reminder", evs)
	}
}

// The daemon's own input shows as its entry, never as the user's, both while
// it runs and after a restart reads the ring again.
func TestWSToolLossLeadShowsContinuation(t *testing.T) {
	t.Parallel()
	f := newLossFixture(t, "lead", false)
	second := f.loseAndEnd()
	requireEntry := func() {
		t.Helper()
		var wakes, users int
		for _, rec := range readConvRing(t, f.h.dir, f.id) {
			switch rec.Kind {
			case wslive.RingUser:
				users++
			case wslive.RingWake:
				wakes++
				if rec.Cause != "message" || rec.Source != wsToolLossWakeSource || rec.Caption == "" || rec.Text != wsToolLossContinuePrompt(false) {
					t.Fatalf("wake entry = %+v", rec.RingEntry)
				}
			}
		}
		if wakes != 1 || users != 1 {
			t.Fatalf("wake entries = %d, user entries = %d, want 1 and the first input alone", wakes, users)
		}
	}
	requireEntry()
	f.h.holders.out(second, startLines("lead")...)
	f.h.holders.out(second, jsonLine(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": wsToolLossContinuePrompt(false)}}))
	f.end(second, endLines("u2", "done")...)
	requireEntry()
	f.reboot(nil)
	f.settled()
	requireEntry()
}

// One lost turn is restarted and continued once, whichever way the loss
// showed, and only the continued turn reports.
func TestWSToolLossContinuesOnce(t *testing.T) {
	t.Parallel()
	for name, lose := range map[string]func(f *lossFixture){
		"reconnected in stream": func(f *lossFixture) { f.lose(f.holder) },
		"empty init after reconnect": func(f *lossFixture) {
			f.lose(f.holder)
			f.h.holders.out(f.holder, wsToolsInit(f.role, []string{}))
			f.h.sync(f.id, f.holder)
			waitForWSCheck(f.t, f.conv())
		},
	} {
		t.Run(name, func(t *testing.T) {
			forBothRoles(t, func(t *testing.T, role string) {
				f := newLossFixture(t, role, false)
				lose(f)
				f.h.holders.out(f.holder, endLines("u1", "held result")...)
				second := waitForWSContinuation(t, f.h, f.id, f.holder)
				f.requireMails()
				f.h.holders.out(second, startLines(role)...)
				f.end(second, endLines("u2", "complete report")...)
				f.requireMails("complete report")
				f.requireInputs(second, wsToolLossContinuePrompt(role == "worker"))
				f.requireDone()
				if n := f.h.holders.opCount("launch"); n != 2 {
					t.Fatalf("launches = %d, want 2", n)
				}
			})
		})
	}
}

// A ws failure that only the replay shows, with no missed wait recorded,
// counts as loss: the turn ran across a daemon restart.
func TestWSToolLossReplayOnly(t *testing.T) {
	t.Parallel()
	for _, ended := range []bool{false, true} {
		t.Run(fmt.Sprintf("ended=%t", ended), func(t *testing.T) {
			forBothRoles(t, func(t *testing.T, role string) {
				f := newLossFixture(t, role, false)
				f.reboot(func() {
					workerMCPFailure(f.h, f.holder)
					if ended {
						f.h.holders.out(f.holder, endLines("u1", "held result")...)
					}
				})
				if !ended {
					f.settled()
					if st := f.h.state(f.id); st.Status != StatusRunning || f.h.holders.opCount("stop") != 0 {
						t.Fatalf("open turn disturbed: %+v", st)
					}
					f.h.holders.out(f.holder, endLines("u1", "held result")...)
				}
				second := f.waitForRestartedContinuation(f.holder)
				f.requireMails()
				f.h.holders.out(second, startLines(role)...)
				f.end(second, endLines("u2", "complete report")...)
				f.requireMails("complete report")
				f.requireInputs(second, restartedContinuationInput(role))
				f.requireDone()
			})
		})
	}
}

func namedToolFailure(h *leadHarness, holder, tool string) {
	h.holders.out(holder,
		fmt.Sprintf(`{"type":"assistant","uuid":"named","message":{"id":"named","content":[{"type":"tool_use","id":"named","name":%q,"input":{}}]}}`, tool),
		fmt.Sprintf(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"named","is_error":true,"content":"No such tool available: %s"}]}}`, tool))
}

const quotingReply = "No such tool available: mcp__ws__do. The ws tools are missing."

func TestWSToolLossNotLost(t *testing.T) {
	t.Parallel()
	for name, turn := range map[string]func(f *lossFixture){
		"error quoting a missing tool": func(f *lossFixture) {
			wsToolResult(f.h, f.holder, "quoted", true, `Request failed: "No such tool available: mcp__ws__do"`)
		},
		"output quoting a missing tool": func(f *lossFixture) {
			wsToolResult(f.h, f.holder, "output", false, "No such tool available: mcp__ws__do")
		},
		"reply mentioning missing tools": func(f *lossFixture) {
			f.h.holders.out(f.holder, replyLine("u0", quotingReply))
		},
		"later success": func(f *lossFixture) {
			f.lose(f.holder)
			wsToolCall(f.h, f.holder, "restored", false)
		},
		"later success in replay": func(f *lossFixture) {
			f.reboot(func() {
				wsToolCall(f.h, f.holder, "lost", true)
				wsToolCall(f.h, f.holder, "restored", false)
			})
		},
		"ordinary error without a rejoin": func(f *lossFixture) { workerMCPFailure(f.h, f.holder) },
		"tool never offered": func(f *lossFixture) {
			f.h.holders.out(f.holder, wsToolsInit(f.role, []string{"mcp__ws__do"}))
			namedToolFailure(f.h, f.holder, "mcp__ws__no_such_tool")
		},
		"tool never offered in replay": func(f *lossFixture) {
			f.reboot(func() {
				f.h.holders.out(f.holder, wsToolsInit(f.role, []string{"mcp__ws__do"}))
				namedToolFailure(f.h, f.holder, "mcp__ws__no_such_tool")
			})
		},
		"another server": func(f *lossFixture) { namedToolFailure(f.h, f.holder, "mcp__other__do") },
		"another server in replay": func(f *lossFixture) {
			f.reboot(func() { namedToolFailure(f.h, f.holder, "mcp__other__do") })
		},
	} {
		t.Run(name, func(t *testing.T) {
			forBothRoles(t, func(t *testing.T, role string) {
				f := newLossFixture(t, role, false)
				turn(f)
				f.end(f.holder, endLines("u1", "own result")...)
				want := "own result"
				if name == "reply mentioning missing tools" {
					want = quotingReply + "\n\n" + want
				}
				f.requireMails(want)
				f.requireNoContinuation()
				f.requireDone()
				// Another server's loss has its own restart.
				if n := f.h.holders.opCount("launch"); n != 1 && !strings.HasPrefix(name, "another server") {
					t.Fatalf("launches = %d, want no restart", n)
				}
			})
		})
	}
}

// A success in a replay proves nothing about the live process: only the
// turn's own evidence is withdrawn, never the restart state.
func TestWSToolLossReplayedSuccessKeepsRestartState(t *testing.T) {
	t.Parallel()
	c := &conv{
		r:                &Runner{opts: Options{Backends: map[string]BackendRegistration{BackendClaude: {Lifecycle: builtinLifecycle(BackendClaude)}}}},
		rec:              Record{Backend: BackendClaude, Lead: true},
		mcpToolBroken:    map[string]bool{"ws": true},
		mcpToolRestarted: map[string]bool{"ws": true},
		mcpBroken:        []string{"ws"},
	}
	c.wsToolLoss.flag = true
	c.handle(Event{MCPToolsAvailable: "ws", Replay: true})
	if c.wsToolLoss.flag {
		t.Error("the turn's replayed success did not withdraw its loss")
	}
	if !c.mcpToolBroken["ws"] || !c.mcpToolRestarted["ws"] || !slices.Equal(c.mcpBroken, []string{"ws"}) {
		t.Errorf("replay changed the restart state: broken=%v restarted=%v servers=%v", c.mcpToolBroken, c.mcpToolRestarted, c.mcpBroken)
	}
}

var abortedResultLine = `{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_streaming","num_turns":1}`

func TestWSToolLossInterruptedLead(t *testing.T) {
	t.Parallel()
	for _, replayed := range []bool{false, true} {
		t.Run(fmt.Sprintf("replayed=%t", replayed), func(t *testing.T) {
			f := newLossFixture(t, "lead", false)
			lines := []string{abortedResultLine, stateLine(HarnessIdle)}
			if replayed {
				f.reboot(func() {
					wsToolCall(f.h, f.holder, "lost", true)
					f.h.holders.out(f.holder, lines...)
				})
				f.h.idle(f.id)
				f.settled()
			} else {
				f.lose(f.holder)
				f.end(f.holder, lines...)
			}
			f.requireNoContinuation()
			f.requireDone()
		})
	}
}

// A turn an earlier daemon settled stays settled, however often its records
// are replayed.
func TestWSToolLossSettledTurnReplayed(t *testing.T) {
	t.Parallel()
	forBothRoles(t, func(t *testing.T, role string) {
		f := newLossFixture(t, role, false)
		workerMCPFailure(f.h, f.holder)
		f.end(f.holder, endLines("u1", "own result")...)
		if rec, n := f.h.record(f.id), f.h.holders.records(f.holder); role == "lead" && rec.HolderSeq == 0 {
			t.Fatalf("no attach cursor saved for %d records", n)
		}
		for range 2 {
			f.reboot(nil)
			f.settled()
			f.requireMails("own result")
			f.requireNoContinuation()
			f.requireDone()
		}
		if n := f.h.holders.opCount("launch"); n != 1 {
			t.Fatalf("launches = %d, want 1", n)
		}
	})
}

func TestWSToolLossBoundPerBoot(t *testing.T) {
	t.Parallel()
	forBothRoles(t, func(t *testing.T, role string) {
		t.Run("same boot", func(t *testing.T) {
			f := newLossFixture(t, role, false)
			second := f.loseAndEnd()
			f.h.holders.out(second, stateLine(HarnessRunning))
			f.lose(second)
			f.end(second, endLines("u2", "partial")...)
			f.requireInputs(second, wsToolLossContinuePrompt(role == "worker"))
			f.requireMails(warned{"partial", "> held result"})
			f.requireDone()
		})
		t.Run("second boot", func(t *testing.T) {
			f := newLossFixture(t, role, false)
			second := f.loseAndEnd()
			f.h.holders.out(second, stateLine(HarnessRunning))
			f.h.sync(f.id, second)
			f.reboot(func() { wsToolCall(f.h, second, "lost-again", true) })
			f.h.holders.out(second, endLines("u2", "partial")...)
			third := f.waitForRestartedContinuation(second)
			f.requireMails()
			f.h.holders.out(third, startLines(role)...)
			f.end(third, endLines("u3", "complete report")...)
			f.requireMails("complete report")
			f.requireDone()
			if n := f.h.holders.opCount("launch"); n != 3 {
				t.Fatalf("launches = %d, want 3", n)
			}
		})
	})
}

// Input that arrives while the replacement starts takes the new process, and
// the held report goes out on its own.
func TestWSToolLossInputWins(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, role string }{
		{"user input", "lead"}, {"parent input", "worker"}, {"peer mail", "worker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mail := newPeekingMail()
			f := newLossFixture(t, tc.role, false, func(h *leadHarness) { h.opts.Mail = mail })
			key := f.h.record(f.id).WSKey
			runner := f.h.runner
			var spawned atomic.Bool
			f.h.holders.set(func() {
				f.h.holders.onSpawn = func(string, wsholder.SpawnSpec) {
					if !spawned.CompareAndSwap(false, true) {
						return
					}
					if tc.name == "peer mail" {
						mail.deliverFrom(key, "peer", "real input")
					} else if _, err := runner.Send(f.id, "real input"); err != nil {
						t.Errorf("send: %v", err)
					}
				}
			})
			f.lose(f.holder)
			f.h.holders.out(f.holder, endLines("u1", "held result")...)
			var second string
			wstestutil.Wait(t, "the real input on the replacement", func() (bool, string) {
				second = f.h.record(f.id).HolderID
				in := f.h.userInputs(second)
				return second != f.holder && len(in) == 1, fmt.Sprintf("holder=%s inputs=%q", second, in)
			})
			f.h.quiesce(f.id)
			f.requireNoContinuation()
			if in := f.h.userInputs(second); !strings.Contains(in[0], "real input") {
				t.Fatalf("inputs = %q", in)
			}
			f.requireMails(warned{"held result"})
			f.h.holders.out(second, startLines(tc.role)...)
			f.end(second, endLines("u2", "own result")...)
			f.requireMails(warned{"held result"}, "own result")
			f.requireDone()
		})
	}
}

func TestWSToolLossMailContent(t *testing.T) {
	t.Parallel()
	failed := `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"provider exploded","num_turns":1}`
	for _, tc := range []struct {
		name  string
		lines []string
		want  any
	}{
		{"own reply", endLines("u2", "complete report"), "complete report"},
		{"empty reply", endLines("", ""), "held result"},
		{"failed", []string{failed, stateLine(HarnessIdle)}, warned{"provider exploded", "> held result"}},
		{"interrupted", []string{abortedResultLine, stateLine(HarnessIdle)}, warned{"> held result"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLossFixture(t, "worker", false)
			second := f.loseAndEnd()
			f.h.holders.out(second, startLines("worker")...)
			f.end(second, tc.lines...)
			f.requireMails(tc.want)
			f.requireInputs(second, wsToolLossContinuePrompt(true))
			f.requireDone()
		})
	}
}

// Without a continuation the held report goes out with the warning.
func TestWSToolLossFallback(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, reason string
		bar          func(f *lossFixture)
	}{
		{"restart barred", "the process that lost its ws MCP tools was not restarted", func(f *lossFixture) {
			f.conv().do(func() { f.conv().mcpToolRestarted = map[string]bool{"ws": true} })
		}},
		{"failed start", "the process that lost its ws MCP tools was not restarted", func(f *lossFixture) {
			f.h.holders.set(func() { f.h.holders.spawnErr = errors.New("fixture: no process") })
		}},
		{"failed send", "continuation send failed: ", func(f *lossFixture) { f.h.holders.failInputs("user", 1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			forBothRoles(t, func(t *testing.T, role string) {
				f := newLossFixture(t, role, false)
				f.lose(f.holder)
				tc.bar(f)
				f.h.holders.out(f.holder, endLines("u1", "held result")...)
				want := ": " + tc.reason
				if role == "worker" {
					want = ": deliver the held turn report: " + tc.reason
				}
				wstestutil.Wait(t, "the held turn given up", func() (bool, string) {
					log := f.h.log.String()
					return strings.Contains(log, want) && f.h.record(f.id).WSToolLoss == nil, log
				})
				f.settled()
				f.requireMails(warned{"held result"})
				f.requireNoContinuation()
				f.requireDone()
				if role == "lead" && f.h.state(f.id).Error == "" {
					t.Fatal("a lead that was not continued shows no error")
				}
				if last := f.h.record(f.id).LastTurn; role == "worker" && (last == nil || last.Result.Status != TurnDone) {
					t.Fatalf("terminal stamp = %+v", last)
				}
			})
		})
	}
}

// No prompt reaches a process whose workflow mode is still being published.
func TestWSToolLossWaitsForStagedWorkflowMode(t *testing.T) {
	t.Parallel()
	forBothRoles(t, func(t *testing.T, role string) {
		f := newLossFixture(t, role, false)
		f.lose(f.holder)
		c := f.conv()
		c.do(func() { c.workflowModeStagedStamp = &stagedWorkflowModeStamp{} })
		f.h.holders.out(f.holder, endLines("u1", "held result")...)
		eventually(t, "the turn held", f.stage(wsToolLossStageHeld))
		f.settled()
		f.requireNoContinuation()
		f.requireMails()
		c.do(func() { c.workflowModeStagedStamp = nil })
		second := waitForWSContinuation(t, f.h, f.id, f.holder)
		f.h.holders.out(second, startLines(role)...)
		f.end(second, endLines("u2", "complete report")...)
		f.requireInputs(second, wsToolLossContinuePrompt(role == "worker"))
		f.requireMails("complete report")
	})
}

// The daemon dies at one step of a recovery; the next one finishes it with
// one prompt and one report.
func TestWSToolLossCrashBeforeContinuationSettles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		written bool
		stage   string
		// replaced: the crash left the replacement holder; prompted: that
		// holder already has the prompt.
		replaced, prompted bool
	}{
		{"held", true, wsToolLossStageHeld, false, false},
		{"attempt marked", true, wsToolLossStageAttempted, true, false},
		{"prompt accepted", false, wsToolLossStageContinuing, true, true},
		{"continuing", true, wsToolLossStageContinuing, true, true},
	} {
		for _, ended := range []bool{false, true} {
			if ended && !tc.prompted {
				continue
			}
			t.Run(fmt.Sprintf("%s/ended=%t", tc.name, ended), func(t *testing.T) {
				forBothRoles(t, func(t *testing.T, role string) {
					f := newLossFixture(t, role, true)
					f.lose(f.holder)
					c := f.conv()
					f.crashAt(tc.written, atStage(tc.stage))
					f.h.holders.out(f.holder, endLines("u1", "held result")...)
					f.waitCrash(c)
					f.stop()
					rec := f.h.record(f.id)
					if (rec.HolderID != f.holder) != tc.replaced {
						t.Fatalf("holder at the crash = %s", rec.HolderID)
					}
					next := rec.HolderID
					sent := wsToolLossContinuePrompt(role == "worker")
					if !tc.prompted {
						sent = restartedContinuationInput(role)
					}
					if tc.prompted {
						f.requireInputs(next, wsToolLossContinuePrompt(role == "worker"))
						f.h.holders.out(next, startLines(role)...)
						if ended {
							f.h.holders.out(next, endLines("u2", "complete report")...)
						}
					}
					f.boot()
					if !tc.prompted {
						wstestutil.Wait(t, "the continuation", func() (bool, string) {
							return f.stage(wsToolLossStageContinuing)(), f.h.log.String()
						})
						if !tc.replaced {
							next = f.h.record(f.id).HolderID
						}
						f.h.holders.out(next, startLines(role)...)
					}
					f.requireInputs(next, sent)
					if ended {
						f.h.idle(f.id)
						f.settled()
					} else {
						f.settled()
						f.requireMails()
						f.end(next, endLines("u2", "complete report")...)
					}
					// A worker that finished while no daemon ran sleeps by now,
					// and its process took the inputs it got with it.
					if !ended || role == "lead" {
						f.requireInputs(next, sent)
					}
					if tc.prompted && strings.Contains(f.h.log.String(), "continued once") {
						t.Fatalf("a second prompt went out\nlog: %s", f.h.log)
					}
					f.requireMails("complete report")
					f.requireDone()
					f.reboot(nil)
					f.settled()
					f.requireMails("complete report")
					f.requireDone()
				})
			})
		}
	}
}

// The held report is admitted, then the entry cleared, then the admission
// witness retired. A crash between any two steps sends nothing twice.
func TestWSToolLossCrashDuringDelivery(t *testing.T) {
	t.Parallel()
	cleared := func(rec Record) bool { return rec.WSToolLoss == nil && rec.LastTurn != nil }
	for _, tc := range []struct {
		name    string
		written bool
		match   func(Record) bool
		// admitted: the parent already had the mail at the crash.
		admitted, cleared bool
	}{
		{"before admission", true, atStage(wsToolLossStageDeliver), false, false},
		{"before clear", false, cleared, true, false},
		{"before finalize", true, cleared, true, true},
	} {
		for _, closing := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/close-after-report=%t", tc.name, closing), func(t *testing.T) {
				f := newLossFixture(t, "worker", true)
				f.lose(f.holder)
				c := f.conv()
				c.do(func() {
					c.mcpToolRestarted = map[string]bool{"ws": true}
					_ = c.update(func(rec *Record) { rec.CloseAfterReport = closing })
				})
				f.crashAt(tc.written, tc.match)
				key := f.h.runner.childTurnKey(f.h.record(f.id))
				f.h.holders.out(f.holder, endLines("u1", "held result")...)
				f.waitCrash(c)
				f.stop()
				if rec := f.h.record(f.id); (rec.WSToolLoss == nil) != tc.cleared {
					t.Fatalf("entry at the crash = %+v", rec.WSToolLoss)
				}
				requireAdmission(t, *f.store, key, tc.admitted)
				if tc.admitted {
					// The parent reads it before the next daemon starts.
					f.requireMails(warned{"held result"})
				}
				f.boot()
				eventually(t, "the recovery cleared", func() bool { return f.h.record(f.id).WSToolLoss == nil })
				if closing {
					eventually(t, "the child to close after its report", func() bool { return f.h.record(f.id).ClosedAt != "" })
				} else {
					f.settled()
				}
				f.requireMails(warned{"held result"})
				f.requireNoContinuation()
				requireAdmission(t, *f.store, key, false)
				if last := f.h.record(f.id).LastTurn; last == nil || last.Result.Status != TurnDone {
					t.Fatalf("terminal stamp = %+v", last)
				}
			})
		}
	}
}

func TestWSToolLossFallbackClosesAfterReport(t *testing.T) {
	t.Parallel()
	f := newLossFixture(t, "worker", true)
	f.lose(f.holder)
	c := f.conv()
	c.do(func() {
		c.mcpToolRestarted = map[string]bool{"ws": true}
		_ = c.update(func(rec *Record) { rec.CloseAfterReport = true })
	})
	f.h.holders.out(f.holder, endLines("u1", "held result")...)
	eventually(t, "the child to close after its report", func() bool { return f.h.record(f.id).ClosedAt != "" })
	f.requireMails(warned{"held result"})
}

// holdOpen holds the turn without letting the resolver decide it yet: a
// staged workflow mode delays it.
func (f *lossFixture) holdOpen() *conv {
	f.t.Helper()
	f.lose(f.holder)
	c := f.conv()
	c.do(func() { c.workflowModeStagedStamp = &stagedWorkflowModeStamp{} })
	f.h.holders.out(f.holder, endLines("u1", "held result")...)
	eventually(f.t, "the turn held", f.stage(wsToolLossStageHeld))
	f.h.quiesce(f.id)
	return c
}

// A real input that starts a turn of its own releases the held report in the
// same checkpoint. A crash right after it still delivers the report, first.
func TestWSToolLossCrashAfterRealInput(t *testing.T) {
	t.Parallel()
	f := newLossFixture(t, "worker", true)
	f.lose(f.holder)
	c, runner := f.conv(), f.h.runner
	var spawned atomic.Bool
	f.h.holders.set(func() {
		f.h.holders.onSpawn = func(string, wsholder.SpawnSpec) {
			if spawned.CompareAndSwap(false, true) {
				if _, err := runner.Send(f.id, "real input"); err != nil {
					t.Errorf("send: %v", err)
				}
			}
		}
	})
	f.crashAt(true, atStage(wsToolLossStageDeliver))
	f.h.holders.out(f.holder, endLines("u1", "held result")...)
	f.waitCrash(c)
	f.requireMails()
	var second string
	f.reboot(func() {
		second = f.h.record(f.id).HolderID
		if in := f.h.userInputs(second); second == f.holder || len(in) != 1 || !strings.Contains(in[0], "real input") {
			t.Fatalf("inputs on %s at the crash = %q", second, in)
		}
		f.h.holders.out(second, startLines("worker")...)
	})
	eventually(t, "the held report", func() bool { return len(f.mails()) == 1 })
	f.requireMails(warned{"held result"})
	f.end(second, endLines("u2", "own result")...)
	f.requireMails(warned{"held result"}, "own result")
	f.requireNoContinuation()
	f.requireDone()
}

func TestWSToolLossWithoutProcessAtStartup(t *testing.T) {
	t.Parallel()
	forBothRoles(t, func(t *testing.T, role string) {
		f := newLossFixture(t, role, true)
		f.lose(f.holder)
		c := f.conv()
		f.crashAt(true, atStage(wsToolLossStageHeld))
		f.h.holders.out(f.holder, endLines("u1", "held result")...)
		f.waitCrash(c)
		f.reboot(func() { f.h.holders.vanish(f.holder) })
		eventually(t, "the held turn given up", func() bool { return f.h.record(f.id).WSToolLoss == nil })
		f.settled()
		f.requireMails(warned{"held result"})
		f.requireNoContinuation()
		f.requireDone()
	})
}

// An older daemon keeps the entry it does not know, and may run turns past
// it. Their own reports are the news then, not the held one.
func TestWSToolLossStaleEntryDropped(t *testing.T) {
	t.Parallel()
	forBothRoles(t, func(t *testing.T, role string) {
		f := newLossFixture(t, role, true)
		f.lose(f.holder)
		c := f.conv()
		f.crashAt(true, atStage(wsToolLossStageHeld))
		f.h.holders.out(f.holder, endLines("u1", "held result")...)
		f.waitCrash(c)
		f.reboot(func() {
			f.h.editRecord(f.id, func(rec map[string]any) {
				rec["last_turn_started_at"] = f.h.opts.Now().UnixMilli()
				rec["turn_start_seq"] = f.h.holders.records(f.holder)
				rec["holder_seq"] = f.h.holders.records(f.holder)
			})
		})
		eventually(t, "the stale entry dropped", func() bool { return f.h.record(f.id).WSToolLoss == nil })
		f.settled()
		if !strings.Contains(f.h.log.String(), "stale lost ws tools recovery") {
			t.Fatalf("no log line: %s", f.h.log)
		}
		f.requireMails()
		f.requireNoContinuation()
	})
}

func TestWSToolLossDeliveryKeepsNewerStamp(t *testing.T) {
	t.Parallel()
	f := newLossFixture(t, "worker", true)
	f.lose(f.holder)
	c := f.conv()
	c.do(func() { c.mcpToolRestarted = map[string]bool{"ws": true} })
	f.crashAt(true, atStage(wsToolLossStageDeliver))
	f.h.holders.out(f.holder, endLines("u1", "held result")...)
	f.waitCrash(c)
	f.reboot(func() {
		f.h.editRecord(f.id, func(rec map[string]any) {
			rec["last_turn"] = map[string]any{"mark": 99, "result": map[string]any{"status": TurnFailed}}
		})
		if last := f.h.record(f.id).LastTurn; last == nil || last.Mark != 99 {
			t.Fatalf("edited stamp = %+v", last)
		}
	})
	eventually(t, "the held report delivered", func() bool { return f.h.record(f.id).WSToolLoss == nil })
	f.settled()
	f.requireMails(warned{"held result"})
	if last := f.h.record(f.id).LastTurn; last == nil || last.Mark != 99 || last.Result.Status != TurnFailed {
		t.Fatalf("newer stamp overwritten: %+v", last)
	}
}

func TestWSToolLossClosedWhileHeld(t *testing.T) {
	t.Parallel()
	f := newLossFixture(t, "worker", true)
	f.holdOpen()
	if _, err := f.h.runner.CloseConversation(f.id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the conversation to close", func() bool { return f.h.record(f.id).ClosedAt != "" })
	f.requireMails(warned{"held result"})
	f.requireNoContinuation()
	if rec := f.h.record(f.id); rec.WSToolLoss != nil {
		t.Fatalf("closed with entry %+v", rec.WSToolLoss)
	}
}

// A lead's own continuation after a compaction is the outage's one
// continuation when it runs on a new process.
func TestWSToolLossAdoptsCompactionContinuation(t *testing.T) {
	t.Parallel()
	f := newLossFixture(t, "lead", false)
	c := f.holdOpen()
	c.do(func() {
		if err := c.retireHolder(); err != nil {
			t.Errorf("retire: %v", err)
		}
		c.workflowModeStagedStamp = nil
		c.compactResume, c.compactNote = true, "summary of the work"
		if err := c.startProcess(); err != nil {
			t.Errorf("start: %v", err)
		}
		c.kick()
	})
	wstestutil.Wait(t, "the compaction continuation adopted", func() (bool, string) {
		return f.stage(wsToolLossStageContinuing)(), fmt.Sprintf("entry=%+v log=%s", f.h.record(f.id).WSToolLoss, f.h.log)
	})
	second := f.h.holder(f.id)
	f.h.holders.out(second, startLines("lead")...)
	f.end(second, endLines("u2", "done")...)
	if in := f.h.userInputs(second); second == f.holder || len(in) != 1 || !strings.Contains(in[0], "summary of the work") {
		t.Fatalf("inputs on %s = %q, want the compaction's continuation alone", second, in)
	}
	f.requireNoContinuation()
	f.requireDone()
}

// A continuation entry whose turn is over with nothing left to settle it is
// ended by the heartbeat.
func TestWSToolLossExpiresOrphanedContinuation(t *testing.T) {
	t.Parallel()
	forBothRoles(t, func(t *testing.T, role string) {
		f := newLossFixture(t, role, true)
		f.lose(f.holder)
		c := f.conv()
		f.crashAt(true, atStage(wsToolLossStageContinuing))
		f.h.holders.out(f.holder, endLines("u1", "held result")...)
		f.waitCrash(c)
		f.reboot(func() {
			f.h.editRecord(f.id, func(rec map[string]any) { delete(rec, "turn_open") })
		})
		eventually(t, "the orphaned continuation ended", func() bool { return f.h.record(f.id).WSToolLoss == nil })
		f.settled()
		f.requireMails(warned{"held result"})
		f.requireDone()
	})
}

func TestRecordWSToolLossT0RoundTrip(t *testing.T) {
	t.Parallel()
	if raw := string(mustJSON(t, Record{ReplyID: "r"})); strings.Contains(raw, "ws_tool_loss") {
		t.Fatalf("empty member was written: %s", raw)
	}
	want := &WSToolLossRecovery{
		BootID: "boot", Stage: wsToolLossStageContinuing,
		Turn:             WSToolLossTurn{HolderID: "h1", StartSeq: 4, StartedAt: 50},
		ContinuationTurn: &WSToolLossTurn{HolderID: "h2", StartSeq: 1, StartedAt: 60},
		AttemptHolderID:  "h2", AttemptAfterSeq: 1, AttemptStartedAt: 60,
		Mail: &WSToolLossMail{Key: "k", Body: "held\nresult", Target: "parent", Mark: 3},
	}
	seed := Record{ReplyID: "r", Backend: BackendClaude, WSToolLoss: want}
	var same Record
	if err := json.Unmarshal(mustJSON(t, seed), &same); err != nil || !reflect.DeepEqual(same.WSToolLoss, want) {
		t.Fatalf("round trip = %+v, %v", same.WSToolLoss, err)
	}
	// A daemon that does not know the member keeps it through its own write.
	var old preSidecarRecord
	if err := json.Unmarshal(mustJSON(t, seed), &old); err != nil {
		t.Fatal(err)
	}
	old.Label = "edited by the older daemon"
	var next Record
	if err := json.Unmarshal(mustJSON(t, old), &next); err != nil || next.Label != old.Label || !reflect.DeepEqual(next.WSToolLoss, want) {
		t.Fatalf("after an older write = %+v, %v", next.WSToolLoss, err)
	}
	clone := cloneWSToolLoss(want)
	clone.Mail.Body, clone.ContinuationTurn.StartSeq = "changed", 9
	if want.Mail.Body != "held\nresult" || want.ContinuationTurn.StartSeq != 1 {
		t.Fatal("a clone shares its members with the entry it came from")
	}
}

// An interrupt before the automatic continuation cancels it for good.
func TestWSToolLossInterruptWhileHeld(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{wsToolLossStageHeld, wsToolLossStageAttempted} {
		t.Run(stage, func(t *testing.T) {
			forBothRoles(t, func(t *testing.T, role string) {
				f := newLossFixture(t, role, false)
				c := f.holdOpen()
				if stage == wsToolLossStageAttempted {
					c.do(func() {
						_ = c.update(func(rec *Record) {
							wl := cloneWSToolLoss(rec.WSToolLoss)
							wl.Stage, wl.AttemptHolderID, wl.AttemptAfterSeq = stage, rec.HolderID, c.seq
							rec.WSToolLoss = wl
						})
					})
				}
				if _, _, err := f.h.runner.Interrupt(f.id); err != nil {
					t.Fatal(err)
				}
				c.do(func() { c.workflowModeStagedStamp = nil })
				f.settled()
				f.settled()
				f.requireNoContinuation()
				f.requireDone()
				f.requireMails(warned{"held result"})
				if msg := f.h.state(f.id).Error; role == "lead" && msg != "" {
					t.Fatalf("the interrupt left an error: %q", msg)
				}
			})
		})
	}
}

func TestWSToolLossInternalTurnPreservesRecovery(t *testing.T) {
	t.Parallel()
	for _, interrupted := range []bool{false, true} {
		t.Run(map[bool]string{false: "restarts", true: "interrupts"}[interrupted], func(t *testing.T) {
			f := newLossFixture(t, "lead", true)
			c := f.holdOpen()
			c.do(func() {
				c.workflowModeStagedStamp = nil
				c.compactInternalTurn = true
				if err := c.sendStandalonePrompt(false, func() error { return c.proc.Send("advisory") }); err != nil {
					t.Errorf("internal prompt: %v", err)
				}
				c.beginTurn(false)
			})
			if f.h.record(f.id).WSToolLoss == nil {
				t.Fatal("internal turn cleared the pending recovery")
			}
			internalHolder := f.h.record(f.id).HolderID
			if interrupted {
				if _, _, err := f.h.runner.Interrupt(f.id); err != nil {
					t.Fatal(err)
				}
				f.settled()
				f.requireNoContinuation()
				f.requireDone()
				if msg := f.h.state(f.id).Error; msg != "" {
					t.Fatalf("internal interrupt left an error: %q", msg)
				}
				return
			}
			f.h.holders.out(internalHolder, endLines("", "")...)
			f.settled()
			var second string
			wstestutil.Wait(t, "automatic continuation running on the replacement", func() (bool, string) {
				rec := f.h.record(f.id)
				second = rec.HolderID
				return second != "" && second != f.holder && f.h.state(f.id).Status == StatusRunning &&
						rec.WSToolLoss != nil && rec.WSToolLoss.Stage == wsToolLossStageContinuing,
					fmt.Sprintf("holder=%q entry=%+v", second, rec.WSToolLoss)
			})
			f.requireInputs(second, "advisory", wsToolLossContinuePrompt(false))
			f.h.holders.out(second, startLines("lead")...)
			f.end(second, endLines("u2", "done")...)
			f.requireDone()
			count := 0
			for _, op := range f.h.holders.opList() {
				if holder, ok := strings.CutPrefix(op, "launch "); ok {
					for _, input := range f.h.userInputs(holder) {
						if input == wsToolLossContinuePrompt(false) {
							count++
						}
					}
				}
			}
			if count != 1 {
				t.Fatalf("automatic continuation count = %d, want 1", count)
			}
		})
	}
}

func TestWSToolLossInterruptRetiredSummaryCancelsRecovery(t *testing.T) {
	t.Parallel()
	forBothRoles(t, func(t *testing.T, role string) {
		f := newLossFixture(t, role, false)
		c := f.holdOpen()
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		p := &pendingRotation{retired: true, cancel: cancel, done: make(chan struct{})}
		c.do(func() {
			c.summaryPending = p
			c.wrapHold = false
		})
		if _, _, err := f.h.runner.Interrupt(f.id); err != nil {
			t.Fatal(err)
		}
		if context.Cause(ctx) != errSummaryInterrupted {
			t.Fatalf("summary cause = %v, want %v", context.Cause(ctx), errSummaryInterrupted)
		}
		if rec := f.h.record(f.id); rec.WSToolLoss != nil {
			t.Fatalf("interrupt retained recovery: %+v", rec.WSToolLoss)
		}
		if role == "lead" && f.h.state(f.id).Error != "" {
			t.Fatalf("lead interrupt left an error: %q", f.h.state(f.id).Error)
		}
		if role == "worker" {
			f.requireMails(warned{"held result"})
		}
		c.do(func() {
			p.finish(errSummaryInterrupted, false)
			c.summaryPending = nil
			c.kick()
		})
		f.reboot(nil)
		f.settled()
		f.requireNoContinuation()
		f.requireDone()
		for _, rec := range readConvRing(t, f.h.dir, f.id) {
			if rec.Kind == wslive.RingWake {
				t.Fatalf("interrupted recovery emitted continuation wake: %+v", rec.RingEntry)
			}
		}
		if role == "worker" {
			f.requireMails(warned{"held result"})
		}
	})
}

func TestWSToolLossStopWhileHeld(t *testing.T) {
	t.Parallel()
	f := newLossFixture(t, "worker", false)
	c := f.holdOpen()
	if _, err := f.h.runner.Stop(f.id); err != nil {
		t.Fatal(err)
	}
	c.do(func() { c.workflowModeStagedStamp = nil })
	f.settled()
	eventually(t, "the held turn given up", func() bool { return f.h.record(f.id).WSToolLoss == nil })
	f.settled()
	f.requireMails(warned{"held result"})
	f.requireNoContinuation()
	f.requireDone()
}

// A result the parent was already sent is not held when a restart replays its
// turn, whatever the replay shows about the tools.
func TestWSToolLossAdmittedTurnNotHeld(t *testing.T) {
	t.Parallel()
	f := newLossFixture(t, "worker", true)
	workerMCPFailure(f.h, f.holder)
	c := f.conv()
	f.crashAt(false, func(rec Record) bool { return !rec.TurnOpen && rec.LastTurn != nil })
	key := f.h.runner.childTurnKey(f.h.record(f.id))
	f.h.holders.out(f.holder, endLines("u1", "own result")...)
	f.waitCrash(c)
	f.stop()
	requireAdmission(t, *f.store, key, true)
	f.requireMails("own result")
	f.boot()
	eventually(t, "the replayed turn settled", func() bool { return !f.h.record(f.id).TurnOpen })
	f.settled()
	f.requireMails("own result")
	f.requireNoContinuation()
	f.requireDone()
}

// An older daemon can settle the continuation and keep the entry: its own
// report is out, so the held one is dropped.
func TestWSToolLossSettledContinuationDropped(t *testing.T) {
	t.Parallel()
	f := newLossFixture(t, "worker", true)
	f.lose(f.holder)
	c := f.conv()
	f.crashAt(true, atStage(wsToolLossStageContinuing))
	f.h.holders.out(f.holder, endLines("u1", "held result")...)
	f.waitCrash(c)
	f.reboot(func() {
		mark := f.h.record(f.id).WSToolLoss.Mail.Mark
		f.h.editRecord(f.id, func(rec map[string]any) {
			delete(rec, "turn_open")
			rec["last_turn"] = map[string]any{"mark": mark, "result": map[string]any{"status": TurnDone}}
		})
	})
	eventually(t, "the settled entry cleared", func() bool { return f.h.record(f.id).WSToolLoss == nil })
	f.settled()
	f.requireMails()
	if !strings.Contains(f.h.log.String(), "continuation already settled") {
		t.Fatalf("no log line: %s", f.h.log)
	}
}

func TestWSToolLossRefusedCloseKeepsRecovery(t *testing.T) {
	t.Parallel()
	f := newLossFixture(t, "worker", true)
	second := f.loseAndEnd()
	c := f.conv()
	var closed bool
	c.do(func() { closed = c.closeIf(func() bool { return false }) })
	if closed || !f.stage(wsToolLossStageContinuing)() {
		t.Fatalf("closed=%v entry=%+v", closed, f.h.record(f.id).WSToolLoss)
	}
	f.requireMails()
	f.h.holders.out(second, startLines("worker")...)
	f.end(second, endLines("u2", "complete report")...)
	f.requireMails("complete report")
	f.requireDone()
}

func TestWSToolLossNativeCompactCommandPreservesRecovery(t *testing.T) {
	t.Parallel()
	f := newLossFixture(t, "lead", false, func(h *leadHarness) {
		resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
		if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		NotifyCompactionConfigChanged()
	})
	c := f.holdOpen()
	liveHolder := f.h.record(f.id).HolderID
	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, f.h.opts.Now()); err != nil {
		t.Fatal(err)
	}
	c.do(func() {
		c.workflowModeStagedStamp = nil
		c.kick()
	})
	wstestutil.Wait(t, "native /compact sent on held lead", func() (bool, string) {
		inputs := f.h.userInputs(liveHolder)
		return len(inputs) >= 1 && inputs[len(inputs)-1] == "/compact", fmt.Sprintf("inputs=%q", inputs)
	})
	if wl := f.h.record(f.id).WSToolLoss; wl == nil || wl.Stage != wsToolLossStageHeld {
		t.Fatalf("native /compact cleared or changed pending recovery: %+v", wl)
	}
	lines := append([]string{
		`{"type":"system","subtype":"status","status":"compacting"}`,
		`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual"}}`,
	}, endLines("", "")...)
	f.h.holders.out(liveHolder, lines...)
	var second string
	wstestutil.Wait(t, "automatic continuation running on the replacement", func() (bool, string) {
		rec := f.h.record(f.id)
		second = rec.HolderID
		return second != "" && second != f.holder && f.h.state(f.id).Status == StatusRunning &&
				rec.WSToolLoss != nil && rec.WSToolLoss.Stage == wsToolLossStageContinuing,
			fmt.Sprintf("holder=%q entry=%+v", second, rec.WSToolLoss)
	})
	f.requireInputs(second, "/compact", wsToolLossContinuePrompt(false))
	f.h.holders.out(second, startLines("lead")...)
	f.end(second, endLines("u2", "done")...)
	f.requireDone()
	count := 0
	for _, op := range f.h.holders.opList() {
		if holder, ok := strings.CutPrefix(op, "launch "); ok {
			for _, input := range f.h.userInputs(holder) {
				if input == wsToolLossContinuePrompt(false) {
					count++
				}
			}
		}
	}
	if count != 1 {
		t.Fatalf("automatic continuation count = %d, want 1", count)
	}
}

func TestWSToolLossHarnessCompactingPreservesRecovery(t *testing.T) {
	t.Parallel()
	for _, stopped := range []bool{false, true} {
		t.Run(map[bool]string{false: "restarts", true: "stop"}[stopped], func(t *testing.T) {
			f := newLossFixture(t, "lead", false, func(h *leadHarness) {
				resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
				if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
					t.Fatal(err)
				}
				NotifyCompactionConfigChanged()
			})
			c := f.holdOpen()
			liveHolder := f.h.record(f.id).HolderID
			f.h.holders.out(liveHolder, `{"type":"system","subtype":"status","status":"compacting"}`)
			wstestutil.Wait(t, "harness compacting active", func() (bool, string) {
				st := f.h.state(f.id)
				return st.Status == StatusRunning && st.Compacting, fmt.Sprintf("status=%s compacting=%v", st.Status, st.Compacting)
			})
			if wl := f.h.record(f.id).WSToolLoss; wl == nil || wl.Stage != wsToolLossStageHeld {
				t.Fatalf("harness compacting cleared pending recovery: %+v", wl)
			}
			c.do(func() { c.workflowModeStagedStamp = nil })
			if stopped {
				if _, err := f.h.runner.Stop(f.id); err != nil {
					t.Fatal(err)
				}
				f.settled()
				eventually(t, "pending recovery cleared on stop", func() bool { return f.h.record(f.id).WSToolLoss == nil })
				f.settled()
				f.requireNoContinuation()
				f.requireDone()
				return
			}
			lines := append([]string{
				`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto"}}`,
			}, endLines("", "")...)
			f.h.holders.out(liveHolder, lines...)
			var second string
			wstestutil.Wait(t, "automatic continuation running on the replacement", func() (bool, string) {
				rec := f.h.record(f.id)
				second = rec.HolderID
				return second != "" && second != f.holder && f.h.state(f.id).Status == StatusRunning &&
						rec.WSToolLoss != nil && rec.WSToolLoss.Stage == wsToolLossStageContinuing,
					fmt.Sprintf("holder=%q entry=%+v", second, rec.WSToolLoss)
			})
			f.requireInputs(second, wsToolLossContinuePrompt(false))
			f.h.holders.out(second, startLines("lead")...)
			f.end(second, endLines("u2", "done")...)
			f.requireDone()
			count := 0
			for _, op := range f.h.holders.opList() {
				if holder, ok := strings.CutPrefix(op, "launch "); ok {
					for _, input := range f.h.userInputs(holder) {
						if input == wsToolLossContinuePrompt(false) {
							count++
						}
					}
				}
			}
			if count != 1 {
				t.Fatalf("automatic continuation count = %d, want 1", count)
			}
		})
	}
}

func TestWSToolLossStopRetiredSummaryCancelsRecovery(t *testing.T) {
	t.Parallel()
	forBothRoles(t, func(t *testing.T, role string) {
		f := newLossFixture(t, role, false)
		c := f.holdOpen()
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		p := &pendingRotation{retired: true, cancel: cancel, done: make(chan struct{})}
		c.do(func() {
			if c.proc != nil {
				_ = c.proc.Close()
				c.proc = nil
			}
			c.summaryPending = p
			c.wrapHold = false
		})
		if _, err := f.h.runner.Stop(f.id); err != nil {
			t.Fatal(err)
		}
		if context.Cause(ctx) != errSummaryInterrupted {
			t.Fatalf("summary cause = %v, want %v", context.Cause(ctx), errSummaryInterrupted)
		}
		if rec := f.h.record(f.id); rec.WSToolLoss != nil {
			t.Fatalf("stop retained recovery: %+v", rec.WSToolLoss)
		}
		if role == "lead" && f.h.state(f.id).Error != "" {
			t.Fatalf("lead stop left an error: %q", f.h.state(f.id).Error)
		}
		if role == "worker" {
			f.requireMails(warned{"held result"})
		}
		c.do(func() {
			p.finish(errSummaryInterrupted, false)
			c.summaryPending = nil
			c.kick()
		})
		f.reboot(nil)
		f.settled()
		f.requireNoContinuation()
		f.requireDone()
		for _, rec := range readConvRing(t, f.h.dir, f.id) {
			if rec.Kind == wslive.RingWake {
				t.Fatalf("stopped recovery emitted continuation wake: %+v", rec.RingEntry)
			}
		}
		if role == "worker" {
			f.requireMails(warned{"held result"})
		}
	})
}

func setNativeCompactionModes(t *testing.T, h *leadHarness) {
	t.Helper()
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	for _, key := range []string{
		wsconfig.ItemCompactionLeadMode + "." + BackendClaude,
		wsconfig.ItemCompactionWorkerMode + "." + BackendClaude,
	} {
		if err := resolver.Set(key, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	NotifyCompactionConfigChanged()
}

func TestWSToolLossNativeCompactReloadPreservesRecovery(t *testing.T) {
	t.Parallel()
	for _, after := range []bool{false, true} {
		when := map[bool]string{false: "during_reload", true: "after_reload"}[after]
		t.Run("worker/harness_compacting/"+when, func(t *testing.T) {
			f := newLossFixture(t, "worker", true, func(h *leadHarness) {
				setNativeCompactionModes(t, h)
			})
			c := f.holdOpen()
			liveHolder := f.h.record(f.id).HolderID
			f.h.holders.out(liveHolder, `{"type":"system","subtype":"status","status":"compacting"}`)
			wstestutil.Wait(t, "worker harness compacting active", func() (bool, string) {
				st := f.h.state(f.id)
				return st.Status == StatusRunning && st.Compacting, fmt.Sprintf("status=%s compacting=%v", st.Status, st.Compacting)
			})
			if wl := f.h.record(f.id).WSToolLoss; wl == nil || wl.Stage != wsToolLossStageHeld || wl.ContinuationTurn == nil {
				t.Fatalf("worker harness compacting entry = %+v, want held with ContinuationTurn", wl)
			}
			compactEnd := append([]string{
				`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto"}}`,
			}, endLines("", "")...)
			if after {
				f.h.holders.out(liveHolder, compactEnd...)
				wstestutil.Wait(t, "worker harness compacting settled while held", func() (bool, string) {
					st := f.h.state(f.id)
					return !st.Compacting && st.Status != StatusRunning, fmt.Sprintf("status=%s compacting=%v", st.Status, st.Compacting)
				})
				f.requireMails()
				f.reboot(nil)
			} else {
				_ = c
				f.reboot(nil)
				if wl := f.h.record(f.id).WSToolLoss; wl == nil || wl.Stage != wsToolLossStageHeld {
					t.Fatalf("reload during worker harness compacting dropped entry: %+v", wl)
				}
				f.h.holders.out(liveHolder, compactEnd...)
			}
			var second string
			wstestutil.Wait(t, "automatic continuation running after reload", func() (bool, string) {
				rec := f.h.record(f.id)
				second = rec.HolderID
				return second != "" && second != f.holder && f.h.state(f.id).Status == StatusRunning &&
						rec.WSToolLoss != nil && rec.WSToolLoss.Stage == wsToolLossStageContinuing,
					fmt.Sprintf("holder=%q entry=%+v", second, rec.WSToolLoss)
			})
			f.requireMails()
			f.h.holders.out(second, startLines("worker")...)
			f.end(second, endLines("u2", "recovered after reload")...)
			f.requireMails("recovered after reload")
			f.requireDone()
			if got := f.continuationCount(); got != 1 {
				t.Fatalf("automatic continuation count = %d, want 1", got)
			}
		})

		forBothRoles(t, func(t *testing.T, role string) {
			t.Run("typed_compact/"+when, func(t *testing.T) {
				f := newLossFixture(t, role, role == "worker", func(h *leadHarness) {
					setNativeCompactionModes(t, h)
				})
				c := f.holdOpen()
				liveHolder := f.h.record(f.id).HolderID
				if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, f.h.opts.Now()); err != nil {
					t.Fatal(err)
				}
				c.do(func() {
					c.workflowModeStagedStamp = nil
					c.kick()
				})
				wstestutil.Wait(t, "native /compact sent on held "+role, func() (bool, string) {
					inputs := f.h.userInputs(liveHolder)
					return len(inputs) >= 1 && inputs[len(inputs)-1] == "/compact", fmt.Sprintf("inputs=%q", inputs)
				})
				if wl := f.h.record(f.id).WSToolLoss; wl == nil || wl.Stage != wsToolLossStageHeld || wl.ContinuationTurn == nil {
					t.Fatalf("native /compact entry = %+v, want held with ContinuationTurn", wl)
				}
				f.h.holders.out(liveHolder, `{"type":"system","subtype":"status","status":"compacting"}`)
				wstestutil.Wait(t, "native /compact compacting active on "+role, func() (bool, string) {
					st := f.h.state(f.id)
					return st.Status == StatusRunning && st.Compacting, fmt.Sprintf("status=%s compacting=%v", st.Status, st.Compacting)
				})
				compactEnd := append([]string{
					`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual"}}`,
				}, endLines("", "")...)
				if after {
					c.do(func() { c.workflowModeStagedStamp = &stagedWorkflowModeStamp{} })
					f.h.holders.out(liveHolder, compactEnd...)
					wstestutil.Wait(t, "native /compact finished while held", func() (bool, string) {
						st := f.h.state(f.id)
						return !st.Compacting && st.Status != StatusRunning, fmt.Sprintf("status=%s compacting=%v", st.Status, st.Compacting)
					})
					if role == "worker" {
						f.requireMails()
					}
					f.reboot(nil)
				} else {
					f.reboot(nil)
					if wl := f.h.record(f.id).WSToolLoss; wl == nil || wl.Stage != wsToolLossStageHeld {
						t.Fatalf("reload during native /compact dropped entry: %+v", wl)
					}
					f.h.holders.out(liveHolder, compactEnd...)
				}
				var second string
				wstestutil.Wait(t, "automatic continuation running after typed /compact reload", func() (bool, string) {
					rec := f.h.record(f.id)
					second = rec.HolderID
					return second != "" && second != f.holder && f.h.state(f.id).Status == StatusRunning &&
							rec.WSToolLoss != nil && rec.WSToolLoss.Stage == wsToolLossStageContinuing,
						fmt.Sprintf("holder=%q entry=%+v", second, rec.WSToolLoss)
				})
				if role == "worker" {
					f.requireMails()
				}
				f.h.holders.out(second, startLines(role)...)
				f.end(second, endLines("u2", "recovered after reload")...)
				if role == "worker" {
					f.requireMails("recovered after reload")
				}
				f.requireDone()
				if got := f.continuationCount(); got != 1 {
					t.Fatalf("automatic continuation count = %d, want 1", got)
				}
			})
		})
	}
}

func TestWSToolLossContinuingInternalCompactionClearsOnce(t *testing.T) {
	t.Parallel()
	t.Run("mid_turn_compacting_and_reload", func(t *testing.T) {
		f := newLossFixture(t, "worker", true, func(h *leadHarness) {
			setNativeCompactionModes(t, h)
		})
		second := f.loseAndEnd()
		mailMark := f.h.record(f.id).WSToolLoss.Mail.Mark
		f.h.holders.out(second, startLines("worker")...)
		f.h.holders.out(second,
			`{"type":"system","subtype":"status","status":"compacting"}`,
			`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto"}}`,
		)
		f.h.sync(f.id, second)
		f.reboot(nil)
		if wl := f.h.record(f.id).WSToolLoss; wl == nil || wl.Stage != wsToolLossStageContinuing {
			t.Fatalf("continuing entry lost across compaction reload: %+v", wl)
		}
		f.requireMails()
		f.end(second, endLines("u2", "recovered report")...)
		f.requireMails("recovered report")
		f.requireDone()
		if lt := f.h.record(f.id).LastTurn; lt == nil || lt.Mark < mailMark {
			t.Fatalf("LastTurn = %+v, want Mark >= %d", lt, mailMark)
		}
		if got := f.continuationCount(); got != 1 {
			t.Fatalf("automatic continuation count = %d, want 1", got)
		}
	})
	t.Run("internal_turn_start_then_older_daemon_settles", func(t *testing.T) {
		f := newLossFixture(t, "worker", true, func(h *leadHarness) {
			setNativeCompactionModes(t, h)
		})
		second := f.loseAndEnd()
		c := f.conv()
		var mailMark uint64
		c.do(func() {
			mailMark = c.rec.WSToolLoss.Mail.Mark
			_ = c.update(func(rec *Record) {
				rec.LastTurnStartedAt = f.h.opts.Now().UnixMilli()
				rec.setTurnStartSeq(max(c.seq, c.lineOpen) + 1)
				noteWSToolLossInternalTurnStart(rec)
			})
		})
		if wl := f.h.record(f.id).WSToolLoss; wl == nil || wl.Stage != wsToolLossStageContinuing {
			t.Fatalf("continuing entry after internal compaction = %+v", wl)
		}
		// Simulate an older daemon settling the continuation (LastTurn.Mark >= Mail.Mark)
		// without knowing about ws_tool_loss; reopening must clear without a second mail.
		f.reboot(func() {
			f.h.editRecord(f.id, func(rec map[string]any) {
				delete(rec, "turn_open")
				rec["last_turn"] = map[string]any{"mark": mailMark, "result": map[string]any{"status": TurnDone}}
			})
		})
		eventually(t, "settled continuation cleared after internal compaction", func() bool { return f.h.record(f.id).WSToolLoss == nil })
		f.settled()
		f.requireMails()
		_ = second
	})
}

func TestWSToolLossGenuineSteerPromotesInternalTurn(t *testing.T) {
	t.Parallel()
	f := newLossFixture(t, "worker", true)
	c := f.holdOpen()
	c.do(func() {
		c.compactInternalTurn = true
		c.noteGenuineSteer()
	})
	f.settled()
	f.requireMails(warned{"held result"})
	if wl := f.h.record(f.id).WSToolLoss; wl != nil {
		t.Fatalf("genuine steer promoting internal turn retained recovery: %+v", wl)
	}
}

func TestClaudeMCPMissingToolAnswer(t *testing.T) {
	t.Parallel()
	const name = "mcp__ws__do"
	for text, want := range map[string]bool{
		"No such tool available":              true,
		"No such tool available: mcp__ws__do": true,
		"<tool_use_error>Error: No such tool available: mcp__ws__do</tool_use_error>":                  true,
		"<tool_use_error>Error: No such tool available: mcp__ws__do. It is disabled.</tool_use_error>": true,
		"No such tool available: mcp__ws__done":                                                        false,
		"No such tool available: mcp__ws__exec_shell":                                                  false,
		`Request failed: "No such tool available: mcp__ws__do"`:                                        false,
		"<tool_use_error>Error: Connection closed</tool_use_error>":                                    false,
	} {
		if got := isClaudeMissingToolError(text, name); got != want {
			t.Errorf("isClaudeMissingToolError(%q) = %v, want %v", text, got, want)
		}
	}
}
