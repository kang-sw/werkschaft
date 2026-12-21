package wsagent

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// authRefreshLead is a hosted lead over the in-process wsCompactBackend: the
// test writes every harness event itself, so each turn boundary, alert and
// background task count reaches the loop exactly when the test sends it.
type authRefreshLead struct {
	t     *testing.T
	r     *Runner
	b     *wsCompactBackend
	id    string
	mu    sync.Mutex
	notes map[string]int
}

// newAuthRefreshLead starts a Claude lead and settles its first turn.
func newAuthRefreshLead(t *testing.T, configure func(*Options)) *authRefreshLead {
	t.Helper()
	l := &authRefreshLead{t: t, notes: map[string]int{}}
	notify := func(replyID, _ string) {
		l.mu.Lock()
		l.notes[replyID]++
		l.mu.Unlock()
	}
	l.r, l.b, l.id = newWSCompactTestRunnerWith(t, t.TempDir(), BackendClaude, "", nil, configure, notify)
	settleWarmTurn(t, l.r, l.b, l.id, "auth-sess-1")
	return l
}

func (l *authRefreshLead) noted() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.notes[l.id]
}

// inLoop runs fn on the conversation's loop, between two of its steps.
func (l *authRefreshLead) inLoop(fn func(c *conv)) {
	l.t.Helper()
	c := l.r.conv(l.id)
	if c == nil {
		l.t.Fatalf("conversation %s is not open", l.id)
	}
	c.do(func() { fn(c) })
}

func (l *authRefreshLead) state() State {
	l.t.Helper()
	st, err := l.r.Get(l.id)
	if err != nil {
		l.t.Fatalf("Get: %v", err)
	}
	return st
}

func (l *authRefreshLead) starts() int {
	starts, _, _ := l.b.snapshot()
	return len(starts)
}

func (l *authRefreshLead) startGen() (gen uint64) {
	l.inLoop(func(c *conv) { gen = c.startCredGen })
	return gen
}

func (l *authRefreshLead) queued() (queued bool) {
	l.inLoop(func(c *conv) { queued = c.authRefreshQueued })
	return queued
}

func (l *authRefreshLead) turnOpen() (open bool) {
	l.inLoop(func(c *conv) { open = c.turn })
	return open
}

// emit writes events to the current process's stream. The latest process
// must be the live one: a stopped process's stream is closed.
func (l *authRefreshLead) emit(evs ...Event) {
	p := l.b.latest()
	for _, ev := range evs {
		p.events <- ev
	}
}

// startTurn sends text and opens the turn it starts on the current process.
func (l *authRefreshLead) startTurn(text string) {
	l.t.Helper()
	p := l.b.latest()
	before, _ := p.sent()
	if _, err := l.r.Send(l.id, text); err != nil {
		l.t.Fatalf("Send: %v", err)
	}
	eventually(l.t, "the turn's input", func() bool { sends, _ := p.sent(); return len(sends) == len(before)+1 })
	p.events <- Event{TurnStart: true}
	eventually(l.t, "the turn to open", l.turnOpen)
}

// endTurn ends the open turn. A restart the end decides runs in the same
// loop step, so once the turn reads closed every such decision is made.
func (l *authRefreshLead) endTurn(turnErr string) {
	l.t.Helper()
	l.emit(Event{TurnEnd: true, TurnError: turnErr})
	eventually(l.t, "the turn to end", func() bool { return !l.turnOpen() })
}

func (l *authRefreshLead) refresh(mode string, confirmed int) State {
	l.t.Helper()
	st, err := l.r.AuthRefresh(l.id, mode, confirmed)
	if err != nil {
		l.t.Fatalf("AuthRefresh(%s, %d): %v", mode, confirmed, err)
	}
	return st
}

// persisted is every byte the session keeps on disk: its metadata record
// and each file under its session directory.
func (l *authRefreshLead) persisted() string {
	l.t.Helper()
	var out strings.Builder
	if l.r.meta != nil {
		if snap, err := l.r.meta.Load(context.Background()); err == nil {
			if ar, ok := snap.Records[l.id]; ok {
				out.Write(ar.JSON)
			}
		}
	}
	dir := wsdashboard.SessionDir(l.r.opts.Dir, l.id)
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if raw, err := os.ReadFile(path); err == nil {
			out.Write(raw)
		}
		return nil
	})
	return out.String()
}

// TestAuthRefreshCredentialGenerationsPerSlot: a sign-in counts only for its
// own slot-capable, non-durable harness and normalized slot; Werk, durable
// registrations and unknown harnesses keep no generation. A conversation is
// credential-stale only while a live process started before its slot's
// latest sign-in.
func TestAuthRefreshCredentialGenerationsPerSlot(t *testing.T) {
	t.Parallel()
	plain := &Runner{opts: Options{Backends: map[string]BackendRegistration{}}}
	for _, harness := range []string{BackendClaude, BackendCodex, BackendAgy, "pi-rpc"} {
		if !plain.credSlotEligible(harness) {
			t.Fatalf("%s is a slot-capable harness", harness)
		}
	}
	for _, harness := range []string{BackendWerk, "", "unknown"} {
		if plain.credSlotEligible(harness) {
			t.Fatalf("%q is no slot-capable harness", harness)
		}
	}
	plain.AccountSignedIn(" "+BackendClaude+" ", "")
	plain.AccountSignedIn(BackendWerk, "")
	plain.AccountSignedIn("unknown", "default")
	if got := plain.slotCredGen(BackendClaude, "default"); got != 1 {
		t.Fatalf("claude default generation = %d, want 1", got)
	}
	if got := plain.slotCredGen(BackendClaude, " "); got != 1 {
		t.Fatalf("a blank slot is the default slot: generation %d", got)
	}
	if got := plain.slotCredGen(BackendClaude, "slot-b"); got != 0 {
		t.Fatalf("another slot's generation = %d", got)
	}
	if got := plain.slotCredGen(BackendCodex, "default"); got != 0 {
		t.Fatalf("another harness's generation = %d", got)
	}
	if got := plain.slotCredGen(BackendWerk, "default"); got != 0 || len(plain.credGen) != 1 {
		t.Fatalf("werk generation %d, generations %v", got, plain.credGen)
	}

	durable := &Runner{opts: Options{Backends: map[string]BackendRegistration{BackendClaude: {ProcessKind: ProcessDurable}}}}
	durable.AccountSignedIn(BackendClaude, "default")
	if durable.credSlotEligible(BackendClaude) || durable.slotCredGen(BackendClaude, "default") != 0 || len(durable.credGen) != 0 {
		t.Fatalf("a durable registration keeps no generation: %v", durable.credGen)
	}

	c := &conv{r: plain, rec: Record{Backend: BackendWerk}, proc: &wsCompactProc{}}
	if c.credentialStaleLocked() {
		t.Fatal("a werk session is never credential-stale")
	}
	c.rec.Backend = BackendClaude
	if !c.credentialStaleLocked() {
		t.Fatal("a live process started at generation 0 is stale at generation 1")
	}
	c.startCredGen = 1
	if c.credentialStaleLocked() {
		t.Fatal("a process started at the current generation is fresh")
	}
	c.startCredGen = 0
	c.proc = nil
	if c.credentialStaleLocked() {
		t.Fatal("a session without a process is not stale: its next start is fresh")
	}
	c.proc, c.closed = &wsCompactProc{}, true
	c.syncStateLocked()
	if c.credentialStaleLocked() {
		t.Fatal("a closed session is not stale")
	}
}

// TestAuthRefreshSignInMarksLiveLeadStale: a sign-in of the lead's own
// harness and slot marks its live process stale in its state and session
// meta and notifies its page; other harnesses, slots and Werk do not. A
// refresh records the new generation, and a cold start after a sign-in
// starts fresh.
func TestAuthRefreshSignInMarksLiveLeadStale(t *testing.T) {
	t.Parallel()
	l := newAuthRefreshLead(t, nil)
	if st := l.state(); st.CredentialStale || st.AuthRefreshQueued || l.startGen() != 0 {
		t.Fatalf("a fresh lead: %+v, start generation %d", st, l.startGen())
	}
	l.r.AccountSignedIn(BackendCodex, "default")
	l.r.AccountSignedIn(BackendClaude, "slot-other")
	l.r.AccountSignedIn(BackendWerk, "default")
	if st := l.state(); st.CredentialStale {
		t.Fatalf("an unrelated sign-in marked the lead stale: %+v", st)
	}

	before := l.noted()
	l.r.AccountSignedIn(BackendClaude, "default")
	if got := l.noted(); got <= before {
		t.Fatalf("the sign-in notified the stale lead's page %d times, before %d", got, before)
	}
	if st := l.state(); !st.CredentialStale || st.AuthRefreshQueued || !st.Process {
		t.Fatalf("after the lead's slot signed in: %+v", st)
	}
	if meta, ok := l.r.SessionMeta(l.id); !ok || !meta.CredentialStale || meta.AuthRefreshQueued {
		t.Fatalf("session meta = %+v (%v)", meta, ok)
	}
	if raw, err := json.Marshal(l.state()); err != nil || !strings.Contains(string(raw), `"credential_stale":true`) {
		t.Fatalf("the state view carries the stale flag: %s (%v)", raw, err)
	}

	st := l.refresh(authRefreshNow, 0)
	if l.starts() != 2 || st.CredentialStale || !st.Process || l.startGen() != 1 {
		t.Fatalf("refresh: starts %d, state %+v, start generation %d", l.starts(), st, l.startGen())
	}
	if meta, ok := l.r.SessionMeta(l.id); !ok || meta.CredentialStale {
		t.Fatalf("session meta after the refresh = %+v (%v)", meta, ok)
	}

	l.r.AccountSignedIn(BackendClaude, "")
	if !l.state().CredentialStale {
		t.Fatal("a second sign-in marks the refreshed process stale again")
	}
	stopConvProcess(t, l.r, l.id)
	if st := l.state(); st.CredentialStale || st.Process {
		t.Fatalf("a stopped lead is not stale: %+v", st)
	}
	l.r.AccountSignedIn(BackendClaude, "")
	if _, err := l.r.Send(l.id, "after the sign-ins"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the cold start", func() bool { return l.starts() == 3 && l.state().Process })
	if st := l.state(); st.CredentialStale || l.startGen() != 3 {
		t.Fatalf("a cold start records the current generation: %+v, start generation %d", st, l.startGen())
	}
}

// TestAuthRefreshStateStaysInMemory: the generations, the stale flag and a
// queued refresh never reach the session's record, snapshot or any other
// file it keeps, before or after the refresh.
func TestAuthRefreshStateStaysInMemory(t *testing.T) {
	t.Parallel()
	l := newAuthRefreshLead(t, nil)
	l.r.AccountSignedIn(BackendClaude, "default")
	l.startTurn("work")
	if st := l.refresh(authRefreshQueue, 0); !st.AuthRefreshQueued || !st.CredentialStale {
		t.Fatalf("queued: %+v", st)
	}
	keys := []string{"cred_gen", "credential_stale", "auth_refresh", "credgen", "authrefresh"}
	check := func(when string) {
		t.Helper()
		disk := l.persisted()
		if disk == "" {
			t.Fatalf("%s: the session keeps nothing on disk to check", when)
		}
		// Paths under t.TempDir carry the test's own name, which itself
		// spells "authrefresh"; drop it so only real keys can match.
		lower := strings.ReplaceAll(strings.ToLower(disk), strings.ToLower(t.Name()), "")
		for _, key := range keys {
			if strings.Contains(lower, key) {
				t.Fatalf("%s: persisted state names %q", when, key)
			}
		}
	}
	check("queued")
	l.endTurn("")
	eventually(t, "the queued refresh", func() bool { return l.starts() == 2 })
	check("refreshed")
}
