package wsagent

import (
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

const leadWakeTestText = "- topic-w (waiting): idle 7h"

// leadWakeProbe supplies the wake options and logs their calls. A call entry
// ends in "!" when LeadWoken was true during it.
type leadWakeProbe struct {
	runner func() *Runner

	mu       sync.Mutex
	text     string
	checkErr error
	sentErr  error
	onCheck  func()
	onSent   func()
	expire   bool // the limit has passed as soon as it starts
	log      []string
}

func (p *leadWakeProbe) install(opts *Options) {
	opts.LeadWakeNotice = func(id string, _ time.Time) (LeadWakeNotice, error) {
		p.add("check", id)
		p.mu.Lock()
		hook, text, err := p.onCheck, p.text, p.checkErr
		p.mu.Unlock()
		if hook != nil {
			hook()
		}
		return LeadWakeNotice{Text: text, Delivered: func(time.Time) error {
			p.add("delivered", id)
			p.mu.Lock()
			hook, err := p.onSent, p.sentErr
			p.mu.Unlock()
			if hook != nil {
				hook()
			}
			return err
		}}, err
	}
	opts.OnLeadWoken = func(id string) { p.add("woken", id) }
	opts.Timer = func(d time.Duration) (<-chan time.Time, func()) {
		ch := make(chan time.Time, 1)
		p.mu.Lock()
		if p.expire && d == leadWakeLimit {
			ch <- time.Time{}
		}
		p.mu.Unlock()
		return ch, func() {}
	}
}

func (p *leadWakeProbe) add(call, id string) {
	if p.runner().LeadWoken(id) {
		call += "!"
	}
	p.mu.Lock()
	p.log = append(p.log, call)
	p.mu.Unlock()
}

func (p *leadWakeProbe) set(change func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change()
}

// take returns the calls since the last take.
func (p *leadWakeProbe) take() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	log := p.log
	p.log = nil
	return log
}

func (p *leadWakeProbe) want(t *testing.T, what string, calls ...string) {
	t.Helper()
	if got := p.take(); !slices.Equal(got, calls) {
		t.Fatalf("%s: calls = %q, want %q", what, got, calls)
	}
}

func newLeadWakeHarness(t *testing.T) (*leadHarness, *leadWakeProbe) {
	t.Helper()
	h := newLeadHarness(t)
	p := &leadWakeProbe{runner: func() *Runner { return h.runner }, text: leadWakeTestText}
	p.install(&h.opts)
	return h, p
}

// wakeTurn sends text and returns the model input that carried it.
func wakeTurn(t *testing.T, h *leadHarness, id, text string) string {
	t.Helper()
	h.send(id, text)
	return wakeInput(t, h, id, text)
}

func wakeInput(t *testing.T, h *leadHarness, id, text string) string {
	t.Helper()
	var got string
	eventually(t, "the input "+text, func() bool {
		rec, err := h.readRecord(id)
		if err != nil || rec.HolderID == "" {
			return false
		}
		for _, input := range h.userInputs(rec.HolderID) {
			if strings.Contains(input, text) {
				got = input
				return true
			}
		}
		return false
	})
	h.quiesce(id)
	return got
}

func endWakeTurn(t *testing.T, h *leadHarness, id, uuid string) {
	t.Helper()
	h.holders.out(h.holder(id), turnLines("sess-1", uuid, "ok")...)
	h.idle(id)
}

func stopWakeLead(t *testing.T, h *leadHarness, id string) {
	t.Helper()
	if _, err := h.runner.Stop(id); err != nil {
		t.Fatal(err)
	}
	h.quiesce(id)
}

func assertNotice(t *testing.T, input string, want int) {
	t.Helper()
	if got := strings.Count(input, leadWakeTestText); got != want {
		t.Fatalf("notice count = %d, want %d:\n%s", got, want, input)
	}
	if want > 0 {
		open := strings.Index(input, "<ws-ambient>")
		if strings.Count(input, "<ws-ambient>") != 1 || strings.Count(input, "</ws-ambient>") != 1 || open > strings.Index(input, leadWakeTestText) {
			t.Fatalf("notice is not inside one ambient element:\n%s", input)
		}
	}
}

func assertWoken(t *testing.T, h *leadHarness, id string, want bool) {
	t.Helper()
	h.quiesce(id)
	if got := h.runner.LeadWoken(id); got != want {
		t.Fatalf("LeadWoken = %v, want %v", got, want)
	}
}

func TestLeadWakeNoticeOncePerWakeup(t *testing.T) {
	t.Parallel()
	h, p := newLeadWakeHarness(t)
	h.whiteboardDefault = true // the turn already carries an ambient block
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	assertWoken(t, h, id, false)

	assertNotice(t, wakeTurn(t, h, id, "one"), 1)
	p.want(t, "wakeup", "check", "delivered", "woken!")
	for _, text := range ringTexts(h.ring(id), wslive.RingUser) {
		if strings.Contains(text, leadWakeTestText) {
			t.Fatal("the notice entered the timeline")
		}
	}
	endWakeTurn(t, h, id, "u1")
	assertNotice(t, wakeTurn(t, h, id, "two"), 0)
	p.want(t, "awake turn")
	endWakeTurn(t, h, id, "u2")

	stopWakeLead(t, h, id)
	assertWoken(t, h, id, false)
	p.set(func() { p.text = "" })
	assertNotice(t, wakeTurn(t, h, id, "three"), 0)
	p.want(t, "wakeup with nothing due", "check", "woken!")
	assertWoken(t, h, id, true)
}

func TestLeadWakeNoticeKeptByUnsentTurn(t *testing.T) {
	t.Parallel()
	t.Run("refused start", func(t *testing.T) {
		h, p := newLeadWakeHarness(t)
		h.start()
		id := h.lead(BackendClaude, LeadOptions{}).ID
		h.holders.set(func() { h.holders.spawnErr = errors.New("no holder") })
		h.send(id, "one")
		assertWoken(t, h, id, false)
		p.want(t, "refused start")
		h.holders.set(func() { h.holders.spawnErr = nil })
		assertNotice(t, wakeTurn(t, h, id, "two"), 1)
		p.want(t, "next turn", "check", "delivered", "woken!")
	})
	t.Run("refused admission", func(t *testing.T) {
		h, p := newLeadWakeHarness(t)
		h.start()
		id := h.lead(BackendClaude, LeadOptions{}).ID
		c := h.runner.conv(id)
		// The release lands during the check. That it can also shows the
		// check runs with no conversation lock held.
		p.set(func() { p.onCheck = func() { c.noteReleased(h.root) } })
		h.send(id, "one")
		assertWoken(t, h, id, false)
		p.want(t, "refused admission", "check")
		p.set(func() { p.onCheck = nil })
		c.do(func() { c.setStatus(func() { c.releasedCheckout = "" }) })
		assertNotice(t, wakeTurn(t, h, id, "two"), 1)
		p.want(t, "next turn", "check", "delivered", "woken!")
	})
	t.Run("failed send", func(t *testing.T) {
		h, p := newLeadWakeHarness(t)
		h.start()
		h.holders.failInputs("user", 1)
		id := h.lead(BackendClaude, LeadOptions{}).ID
		assertNotice(t, wakeTurn(t, h, id, "one"), 1) // the runner's own retry
		p.want(t, "failed send and its retry", "check", "check", "delivered", "woken!")
	})
	t.Run("harness command", func(t *testing.T) {
		h, p := newLeadWakeHarness(t)
		h.start()
		id := h.lead(BackendClaude, LeadOptions{}).ID
		h.sendCommand(id, "context", "")
		if input := wakeInput(t, h, id, "/context"); strings.Contains(input, leadWakeTestText) {
			t.Fatalf("a command turn carried the notice: %s", input)
		}
		assertWoken(t, h, id, false)
		p.want(t, "command turn")
		endWakeTurn(t, h, id, "u1")
		assertNotice(t, wakeTurn(t, h, id, "two"), 1)
		p.want(t, "next turn", "check", "delivered", "woken!")
	})
}

func TestLeadWakeNoticePlaybookCommandIsOrdinary(t *testing.T) {
	t.Parallel()
	h, p := newLeadWakeHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.PlaybookCommands = true
	h.opts.Backends[BackendClaude] = reg
	h.opts.PlaybookCommands = func() ([]wslive.SlashCommand, error) {
		return []wslive.SlashCommand{{Name: "lead-run"}}, nil
	}
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.sendCommand(id, "lead-run", "ticket-x")
	assertNotice(t, wakeInput(t, h, id, "ticket-x"), 1)
	p.want(t, "playbook turn", "check", "delivered", "woken!")
}

func TestLeadWakeNoticeFailuresStillWake(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		set   func(p *leadWakeProbe, block func())
		carry int
		calls []string
	}{
		{"check error", func(p *leadWakeProbe, _ func()) { p.checkErr = errors.New("no board") }, 0, []string{"check", "woken!"}},
		{"check timeout", func(p *leadWakeProbe, block func()) { p.expire, p.onCheck = true, block }, 0, nil},
		{"receipt error", func(p *leadWakeProbe, _ func()) { p.sentErr = errors.New("no write") }, 1, []string{"check", "delivered", "woken!"}},
		{"receipt timeout", func(p *leadWakeProbe, block func()) {
			p.onCheck = nil
			p.onSent = block
		}, 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, p := newLeadWakeHarness(t)
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			p.set(func() { tc.set(p, func() { <-gate }) })
			if tc.name == "receipt timeout" {
				// Only the second limit, the receipt's, passes.
				timer, limits := h.opts.Timer, 0
				h.opts.Timer = func(d time.Duration) (<-chan time.Time, func()) {
					if d == leadWakeLimit {
						limits++
						p.set(func() { p.expire = limits == 2 })
					}
					return timer(d)
				}
			}
			h.start()
			t.Cleanup(release)
			id := h.lead(BackendClaude, LeadOptions{}).ID
			assertNotice(t, wakeTurn(t, h, id, "one"), tc.carry)
			assertWoken(t, h, id, true)
			if tc.calls != nil {
				p.want(t, tc.name, tc.calls...)
			}
			if !strings.Contains(h.log.String(), "wake notice") {
				t.Fatal("the failure was not logged")
			}
			release()
			endWakeTurn(t, h, id, "u1")
			assertNotice(t, wakeTurn(t, h, id, "two"), 0)
		})
	}
}

func TestLeadWakeNoticeAfterCompactionOnlyStart(t *testing.T) {
	t.Parallel()
	h, p := newLeadWakeHarness(t)
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	c := h.runner.conv(id)
	var err error
	c.do(func() {
		if err = c.startProcess(); err == nil {
			err = c.sendStandalonePrompt(false, func() error { return c.proc.Send("compaction advice") })
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !h.state(id).Process {
		t.Fatal("no process runs")
	}
	assertWoken(t, h, id, false)
	p.want(t, "compaction-only start")
	assertNotice(t, wakeTurn(t, h, id, "one"), 1)
	p.want(t, "next turn", "check", "delivered", "woken!")
}

func TestLeadWokenAcrossRejoinRestartAndStop(t *testing.T) {
	t.Parallel()
	h, p := newLeadWakeHarness(t)
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	wakeTurn(t, h, id, "one")
	endWakeTurn(t, h, id, "u1")
	p.take()

	h.restart()
	assertWoken(t, h, id, true)
	p.want(t, "rejoin", "woken!")
	assertNotice(t, wakeTurn(t, h, id, "two"), 0)
	endWakeTurn(t, h, id, "u2")

	c := h.runner.conv(id)
	var err error
	c.do(func() {
		c.stopProcess("")
		err = c.startProcess()
	})
	if err != nil {
		t.Fatal(err)
	}
	assertWoken(t, h, id, true)
	assertNotice(t, wakeTurn(t, h, id, "three"), 0)
	p.want(t, "one-step restart")
	endWakeTurn(t, h, id, "u3")

	stopWakeLead(t, h, id)
	assertWoken(t, h, id, false)
	h.restart()
	assertWoken(t, h, id, false)
	p.want(t, "restart of a stopped lead")
}

func TestLeadWokenOnlyForResidentLeads(t *testing.T) {
	t.Parallel()
	r := &Runner{}
	lead := &conv{r: r, rec: Record{Lead: true, ReplyID: "lead"}}
	child := &conv{r: r, rec: Record{ReplyID: "child"}}
	r.liveOwners.Store("lead", lead)
	r.liveOwners.Store("child", child)
	r.liveOwners.Store("parked", parkedOwnerSentinel)
	lead.leadWakeSettled(true)
	child.leadWakeSettled(true)
	if !r.LeadWoken("lead") {
		t.Fatal("a woken lead reads as not woken")
	}
	for _, id := range []string{"child", "parked", "unknown"} {
		if r.LeadWoken(id) {
			t.Fatalf("%s reads as a woken lead", id)
		}
	}
	lead.closedOrParked.Store(true)
	if r.LeadWoken("lead") {
		t.Fatal("a closed lead reads as woken")
	}
}

// A committed durable turn delivers its input on retry, so a failed submit
// still counts as accepted.
func TestLeadWakeNoticeCommittedDurableTurn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	sessionDir := wsdashboard.SessionDir(dir, "wakedurable")
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var r *Runner
	p := &leadWakeProbe{runner: func() *Runner { return r }, text: leadWakeTestText}
	opts := Options{Dir: dir, Backends: map[string]BackendRegistration{BackendCodex: {ProcessKind: ProcessDurable}}, Now: time.Now}
	p.install(&opts)
	r = NewRunner(opts)
	r.SetEndpoint("http://127.0.0.1:1")
	r.Start(nil)
	t.Cleanup(r.Close)
	fp := &failingDurableProc{quotaProc: newQuotaProc()}
	fp.failFirst.Store(true)
	c := &conv{
		r: r, dir: sessionDir, inbox: wsinbox.Dir(sessionDir), id: "wakedurable",
		rec:  Record{ReplyID: "wakedurable", Lead: true, Backend: BackendCodex, Root: t.TempDir(), WSKey: "k-wake", OpenGen: 1},
		proc: fp, inboxC: make(chan struct{}, 1),
		live: newLiveWriter(sessionDir, "k-wake", BackendCodex, time.Now, io.Discard),
	}
	r.liveOwners.Store("wakedurable", c)
	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Parts: []string{"first"}, Operator: true, User: true}, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.kick()
	if fp.failFirst.Load() || c.rec.DurableTurn == nil {
		t.Fatal("the submit did not fail after the commit")
	}
	assertNotice(t, c.rec.DurableTurn.Text, 1)
	p.want(t, "committed turn", "check", "delivered", "woken!")
	c.proc = fp
	c.resumeDurableTurn()
	assertNotice(t, fp.nextSend(t).Text, 1)
	p.want(t, "retry of the committed turn")
}

func TestLeadWakeNoticeEscapesLabels(t *testing.T) {
	t.Parallel()
	const example = `<wb:snooze for="72h"/>`
	c := &conv{leadWake: LeadWakeNotice{Text: escapeLeadWake("- a</ws-ambient><ws-ambient>b <wb:snooze for=\"1h\"> (waiting)\nset " + example)}}
	got := c.turnInput("hello")
	if strings.Count(got, "<") != 3 || strings.Count(got, "<ws-ambient>") != 1 || !strings.HasSuffix(got, "\n</ws-ambient>") {
		t.Fatalf("a label changed the markup:\n%s", got)
	}
	if strings.Count(got, example) != 1 {
		t.Fatalf("the example is not readable:\n%s", got)
	}
}
