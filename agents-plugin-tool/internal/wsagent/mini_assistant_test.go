package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type miniFixture struct {
	h       *leadHarness
	r       *Runner
	store   *wsmeta.Store
	manager *MiniManager
	claude  *switchTestBackend
	codex   *switchTestBackend
}

func miniResolver(_ context.Context, explicit, lead, key string) (MiniResolvedTier, error) {
	if key == "" {
		return MiniResolvedTier{}, errors.New("missing owning lead key")
	}
	harness := explicit
	if harness == "" {
		harness = lead
	}
	if harness != "claude" && harness != "codex" {
		return MiniResolvedTier{}, fmt.Errorf("%s is not configured", harness)
	}
	return MiniResolvedTier{Harness: harness, Model: harness + "-small", Effort: "low"}, nil
}
func newMiniFixture(t *testing.T) *miniFixture {
	t.Helper()
	h := newLeadHarness(t)
	h.opts.heartbeat = time.Hour
	h.opts.LiveHost = &summarySnapshotHost{}
	f := &miniFixture{h: h, claude: &switchTestBackend{}, codex: &switchTestBackend{}}
	regs := BuiltinBackendRegistrations()
	a, b := regs[BackendClaude], regs[BackendCodex]
	a.Backend, b.Backend = f.claude, f.codex
	h.opts.Backends = map[string]BackendRegistration{BackendClaude: a, BackendCodex: b}
	store, snap := openCutoverTestMeta(t, h.dir)
	f.store = store
	f.start(t, snap)
	return f
}
func (f *miniFixture) start(t *testing.T, snap *wsmeta.Snapshot) {
	t.Helper()
	f.r = NewRunner(f.h.opts)
	f.r.SetMeta(f.store, snap)
	f.r.Start(nil)
	t.Cleanup(f.r.Close)
	f.manager = NewMiniManager(f.r, f.store, miniResolver)
	if err := f.manager.LoadFromSnapshot(snap); err != nil {
		t.Fatal(err)
	}
}
func (f *miniFixture) lead(t *testing.T, backend string) string {
	t.Helper()
	st, err := f.r.CreateLead(backend, f.h.root, LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return st.ID
}
func (f *miniFixture) ensure(t *testing.T, lead string) MiniState {
	t.Helper()
	st, err := f.manager.Ensure(context.Background(), lead)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestMiniSystemPromptWsViewPreference(t *testing.T) {
	t.Parallel()
	prompt := miniSystemPrompt("lead-reply")
	for _, want := range []string{
		"<ws:view>",
		"<v:article>",
		"<v:beat>",
		"<v:card>",
		"<v:kv>",
		"<v:callout>",
		"<v:compare>",
		"<v:mermaid>",
		"<v:chart>",
		"data.values",
		"<v:deep>",
		"Ctrl+Space",
		"brief 1–2 line answers plain text",
		"column 0 outside code fences",
		"<script>",
		"<iframe>",
		`ws/convention.read(name: "ws-view")`,
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("mini prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestMiniEnsureRefreshesPersistedPrompt(t *testing.T) {
	t.Parallel()
	f := newMiniFixture(t)
	owner := f.lead(t, BackendClaude)
	state := f.ensure(t, owner)
	mini := f.r.resident(state.MiniReplyID)
	if mini == nil {
		t.Fatalf("mini conversation is not resident")
	}
	if err := mini.update(func(rec *Record) { rec.CompanionSystemPrompt = "stale mini prompt" }); err != nil {
		t.Fatalf("seed stale prompt: %v", err)
	}
	if _, err := f.manager.Ensure(context.Background(), owner); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	rec := miniRecord(t, f.r, state.MiniReplyID)
	want := miniSystemPrompt(owner)
	if rec.CompanionSystemPrompt != want {
		t.Fatalf("Ensure did not refresh mini prompt:\nwant %q\ngot  %q", want, rec.CompanionSystemPrompt)
	}
}

func miniRecord(t *testing.T, r *Runner, id string) Record {
	t.Helper()
	rec, ok := r.memoryRecordOf(id)
	if !ok {
		t.Fatalf("no record %s", id)
	}
	return rec
}
func miniRing(t *testing.T, f *miniFixture, id string) string {
	t.Helper()
	recs := chatRecords(t, wslive.RingDir(wsdashboard.SessionDir(f.h.dir, id)))
	var text strings.Builder
	for _, r := range recs {
		text.WriteString(r.Text)
		text.WriteByte('\n')
	}
	return text.String()
}
func (f *miniFixture) send(t *testing.T, lead, text string, b *switchTestBackend) *wsCompactProc {
	t.Helper()
	st, err := f.manager.Send(context.Background(), lead, text)
	if err != nil {
		t.Fatal(err)
	}
	var p *wsCompactProc
	wstestutil.Wait(t, "mini turn dispatched", func() (bool, string) {
		p = b.latest()
		if p == nil {
			return false, "no process"
		}
		sends, _ := p.sent()
		return len(sends) > 0, fmt.Sprint(len(sends))
	})
	rec := miniRecord(t, f.r, st.MiniReplyID)
	if rec.Parent != nil {
		t.Fatalf("mini entered child reporting: %+v", rec.Parent)
	}
	return p
}
func settleMini(t *testing.T, r *Runner, id string, p *wsCompactProc, text string) {
	t.Helper()
	p.events <- Event{SessionID: "native-mini"}
	p.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: text, Final: true}}
	p.events <- Event{TurnEnd: true}
	wstestutil.Wait(t, "mini settled", func() (bool, string) {
		c := r.conv(id)
		st := c.memoryState()
		return st.Status == StatusIdle && c.record().SessionID == "native-mini", string(st.Status)
	})
}

func TestMiniConcurrentEnsureAndIndependentLeadState(t *testing.T) {
	t.Parallel()
	f := newMiniFixture(t)
	a, b := f.lead(t, BackendClaude), f.lead(t, BackendCodex)
	const count = 16
	ids := make(chan string, count)
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, err := f.manager.Ensure(context.Background(), a)
			ids <- st.MiniReplyID
			errs <- err
		}()
	}
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var id string
	for got := range ids {
		if id != "" && got != id {
			t.Fatalf("duplicate minis %s %s", id, got)
		}
		id = got
	}
	second := f.ensure(t, b)
	if id == "" || second.MiniReplyID == id || len(f.r.CompanionSessions(CompanionRoleMiniAssistant)) != 2 {
		t.Fatal("lead isolation")
	}
	for _, pair := range [][2]string{{a, id}, {b, second.MiniReplyID}} {
		rec := miniRecord(t, f.r, pair[1])
		reg := registration(rec, f.r.opts.Now())
		if !rec.Lead || rec.Parent != nil || rec.CompanionRole != CompanionRoleMiniAssistant || rec.MiniOwnerReplyID != pair[0] || rec.WhiteboardOnly || rec.Listed || !strings.HasPrefix(rec.WSKey, CompanionRoleMiniAssistant+"-key-") || !reg.Hosted || !reg.Unlisted || reg.Agent {
			t.Fatalf("mini invariants: %+v / %+v", rec, reg)
		}
		if owner, ok := f.manager.MiniOwnerOf("id:" + rec.ReplyID); !ok || owner != pair[0] {
			t.Fatal("owner lookup")
		}
	}
	if len(f.r.List()) != 2 {
		t.Fatalf("mini leaked into roster: %+v", f.r.List())
	}
	if err := f.manager.VerifyMiniOwnership(a, second.MiniReplyID); err == nil {
		t.Fatal("cross-lead ownership accepted")
	}
	if _, err := f.manager.Ensure(context.Background(), id); err == nil {
		t.Fatal("mini can own a mini")
	}
	if !f.manager.IsMiniSession(id) || f.manager.IsMiniSession(a) {
		t.Fatal("mini identity")
	}
}

func TestSwitchMiniBackendRefusalKeepsFencedMini(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newMiniFixture(t)
	a := f.lead(t, BackendClaude)
	mini := f.ensure(t, a)
	old := f.send(t, a, "first turn", f.claude)
	settleMini(t, f.r, mini.MiniReplyID, old, "done")

	// The child exits but its acknowledgement is pending, so the record keeps
	// naming the holder until the next start retires it.
	old.setStopErr(wsholder.ErrExitAckPending)
	before := miniRecord(t, f.r, mini.MiniReplyID)
	if before.HolderID == "" {
		t.Fatalf("mini has no holder: %+v", before)
	}
	if _, err := f.manager.SetHarness(ctx, a, BackendCodex, "", "codex-mini", "medium"); !errors.Is(err, errHolderNotEnded) {
		t.Fatalf("SetHarness = %v, want errHolderNotEnded", err)
	}
	after := miniRecord(t, f.r, mini.MiniReplyID)
	if after.HolderID != before.HolderID {
		t.Fatalf("refused switch dropped the holder fence: %q -> %q", before.HolderID, after.HolderID)
	}
	if after.ReplyID != before.ReplyID || after.WSKey != before.WSKey || after.Backend != before.Backend || after.Model != before.Model || after.Effort != before.Effort || after.SessionID != before.SessionID {
		t.Fatalf("refused switch changed the mini: before %+v, after %+v", before, after)
	}

	if _, err := f.manager.SetHarness(ctx, a, "", "", "", ""); err != nil {
		t.Fatalf("restore previous settings: %v", err)
	}
	if _, err := f.manager.Send(ctx, a, "second turn"); err != nil {
		t.Fatal(err)
	}
	var next *wsCompactProc
	wstestutil.Wait(t, "second turn dispatched to a new process", func() (bool, string) {
		next = f.claude.latest()
		if next == old {
			return false, "still the old process"
		}
		sends, _ := next.sent()
		return strings.Contains(strings.Join(sends, "\n"), "second turn"), fmt.Sprint(sends)
	})
	settleMini(t, f.r, mini.MiniReplyID, next, "done again")
	if got := miniRecord(t, f.r, mini.MiniReplyID).HolderID; got == before.HolderID {
		t.Fatalf("old holder %q was not retired", got)
	}
	st, err := f.manager.SetHarness(ctx, a, BackendCodex, "", "codex-mini", "medium")
	if err != nil {
		t.Fatalf("switch after the old holder was retired: %v", err)
	}
	if rec := miniRecord(t, f.r, mini.MiniReplyID); st.MiniReplyID != mini.MiniReplyID || rec.Backend != BackendCodex || rec.HolderID != "" {
		t.Fatalf("switched mini: %+v / %+v", st, rec)
	}
}

func TestMiniHarnessPrecedenceSwitchHistoryAndStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newMiniFixture(t)
	a, b := f.lead(t, BackendClaude), f.lead(t, BackendCodex)
	first := f.ensure(t, a)
	second := f.ensure(t, b)
	if first.Resolved.Harness != BackendClaude || first.Resolved.Model != "claude-small" || second.Resolved.Harness != BackendCodex {
		t.Fatal("lead -> small precedence")
	}
	rec := miniRecord(t, f.r, first.MiniReplyID)
	c := f.r.conv(first.MiniReplyID)
	slot := c.live.currentSlot()
	p := f.send(t, a, "alpha-private", f.claude)
	settleMini(t, f.r, first.MiniReplyID, p, "alpha answer")
	p2 := f.send(t, b, "beta-private", f.codex)
	settleMini(t, f.r, second.MiniReplyID, p2, "beta answer")
	if _, err := f.manager.SetHarness(ctx, a, BackendClaude, "", "claude-other-small", "low"); err != nil {
		t.Fatal(err)
	}
	if miniRecord(t, f.r, first.MiniReplyID).SessionID != "native-mini" {
		t.Fatal("same-harness model change discarded compatible resume ID")
	}
	before := miniRing(t, f, first.MiniReplyID)
	st, err := f.manager.SetHarness(ctx, a, BackendCodex, "", "codex-mini", "medium")
	if err != nil {
		t.Fatal(err)
	}
	after := miniRecord(t, f.r, st.MiniReplyID)
	if st.MiniReplyID != first.MiniReplyID || rec.WSKey != after.WSKey || after.SessionID != "" || c != f.r.conv(st.MiniReplyID) || c.live.currentSlot() != slot {
		t.Fatal("switch replaced identity/slot or retained foreign resume ID")
	}
	if after.Backend != BackendCodex || after.Model != "codex-mini" || after.Effort != "medium" || st.ExplicitHarness != BackendCodex {
		t.Fatalf("explicit selection: %+v / %+v", st, after)
	}
	if !strings.Contains(miniRing(t, f, first.MiniReplyID), "alpha-private") || !strings.Contains(before, "alpha answer") {
		t.Fatal("history lost")
	}
	if strings.Contains(miniRing(t, f, first.MiniReplyID), "beta-private") || strings.Contains(miniRing(t, f, second.MiniReplyID), "alpha-private") {
		t.Fatal("history crossed owners")
	}
	persisted, err := f.store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var unavailable *MiniUnavailableError
	if _, err := f.manager.SetHarness(ctx, a, "unconfigured", "", "", " "); !errors.As(err, &unavailable) || unavailable.Harness != "unconfigured" {
		t.Fatalf("unavailable = %v", err)
	}
	snap, err := f.store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.MiniAssistants[a] != persisted.MiniAssistants[a] || miniRecord(t, f.r, first.MiniReplyID).Backend != BackendCodex {
		t.Fatal("unavailable choice clobbered valid state")
	}
	st, err = f.manager.SetHarness(ctx, a, "", "ignored", "ignored", "ignored")
	if err != nil || st.Resolved.Harness != BackendClaude || st.ExplicitHarness != "" || st.ExplicitModel != "" || st.MiniReplyID != first.MiniReplyID {
		t.Fatalf("reset to lead: %+v %v", st, err)
	}
	p = f.send(t, a, "cancel me", f.claude)
	wstestutil.Wait(t, "mini active", func() (bool, string) {
		st, err := f.manager.State(ctx, a)
		return err == nil && st.Active, fmt.Sprintf("active=%t err=%v", st.Active, err)
	})
	if err := f.manager.Stop(ctx, a); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if !closed {
		t.Fatal("hosted cancellation did not close active process")
	}
	st, err = f.manager.State(ctx, a)
	if err != nil || st.Active || st.Running {
		t.Fatalf("stop state %+v %v", st, err)
	}
	if miniRecord(t, f.r, second.MiniReplyID).Backend != BackendCodex {
		t.Fatal("other lead's harness changed")
	}
	if err := f.manager.Stop(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.Stop(ctx, f.lead(t, BackendClaude)); err != nil {
		t.Fatal(err)
	}
	ar, ok, err := f.store.Record(ctx, first.MiniReplyID)
	if err != nil || !ok || ar.Deltas == 0 {
		t.Fatalf("mini changes did not use record delta: %+v %v", ar, err)
	}
}

func TestMiniHarnessExplicitPiAliasCanonicalizesAndGuards(t *testing.T) {
	ctx := context.Background()
	f := newMiniFixture(t)
	piReg := BuiltinBackendRegistrations()[BackendPiRPC]
	piReg.Backend = &switchTestBackend{}
	f.r.opts.Backends[BackendPiRPC] = piReg

	var seen [][2]string
	rejectPi := false
	f.manager.resolve = func(_ context.Context, explicit, lead, _ string) (MiniResolvedTier, error) {
		seen = append(seen, [2]string{explicit, lead})
		switch {
		case explicit == BackendPiRPC:
			if rejectPi {
				return MiniResolvedTier{}, &MiniUnavailableError{Code: "mini_harness_unavailable", Harness: BackendPiRPC, Message: "pi-rpc unavailable"}
			}
			return MiniResolvedTier{Harness: BackendPiRPC, Model: "pi-rpc-small", Effort: "low"}, nil
		case explicit == "" && lead == BackendClaude:
			return MiniResolvedTier{Harness: BackendClaude, Model: "claude-small", Effort: "low"}, nil
		case explicit == "" && lead == BackendPi:
			return MiniResolvedTier{Harness: BackendPi, Model: "legacy-pi-small"}, nil
		case explicit == BackendPi:
			return MiniResolvedTier{Harness: BackendPi, Model: "legacy-pi-small"}, nil
		default:
			return MiniResolvedTier{}, &MiniUnavailableError{Code: "mini_harness_unavailable", Harness: explicit, Message: "unsupported selector"}
		}
	}

	lead := f.lead(t, BackendClaude)
	st, err := f.manager.SetHarness(ctx, lead, BackendPi, "", "", "")
	if err != nil {
		t.Fatalf("SetHarness pi = %+v, %v", st, err)
	}
	if st.ExplicitHarness != BackendPiRPC || st.Resolved.Harness != BackendPiRPC || st.Resolved.Model != "pi-rpc-small" {
		t.Fatalf("SetHarness pi state = %+v, want canonical pi-rpc", st)
	}
	if len(seen) == 0 || seen[len(seen)-1] != [2]string{BackendPiRPC, BackendClaude} {
		t.Fatalf("resolver saw %v, want explicit canonical pi-rpc with claude lead", seen)
	}
	snap, err := f.store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rec := snap.MiniAssistants[lead]; rec.ExplicitHarness != BackendPiRPC {
		t.Fatalf("persisted mini record = %+v, want pi-rpc explicit harness", rec)
	}

	// Validation failure leaves persisted state untouched.
	rejectPi = true
	other := f.lead(t, BackendClaude)
	if _, err := f.manager.SetHarness(ctx, other, BackendPi, "", "", ""); err == nil {
		t.Fatal("unavailable canonical pi-rpc was accepted")
	}
	after, err := f.store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := after.MiniAssistants[other]; ok {
		t.Fatalf("failed validation persisted %+v", after.MiniAssistants[other])
	}
	if rec := after.MiniAssistants[lead]; rec.ExplicitHarness != BackendPiRPC {
		t.Fatalf("failed validation changed prior record: %+v", rec)
	}
	rejectPi = false
	// The explicit alias only handles the bare harness selection: a dotted
	// selector is not expanded into a mini token and is rejected by validation.
	if _, err := f.manager.SetHarness(ctx, other, "pi.medium", "", "", ""); err == nil {
		t.Fatal("dotted mini harness selector was accepted")
	}

	// Stored and inferred context keep their raw legacy spelling; a resolved
	// legacy pi backend is guarded instead of activated.
	seen = nil
	if _, err := f.manager.resolved(ctx, Record{Backend: BackendClaude, WSKey: "key"}, wsmeta.MiniAssistantRecord{ExplicitHarness: BackendPi}); err == nil {
		t.Fatal("resolved legacy pi backend was activated")
	}
	if len(seen) == 0 || seen[len(seen)-1] != [2]string{BackendPi, BackendClaude} {
		t.Fatalf("stored pi selector reached resolver as %v, want unaliased pi", seen)
	}
	var unavailable *MiniUnavailableError
	if _, err := f.manager.resolved(ctx, Record{Backend: BackendPi, WSKey: "key"}, wsmeta.MiniAssistantRecord{}); !errors.As(err, &unavailable) {
		t.Fatalf("inferred legacy pi backend err = %v, want MiniUnavailableError", err)
	}
	if len(seen) == 0 || seen[len(seen)-1] != [2]string{"", BackendPi} {
		t.Fatalf("inferred pi context reached resolver as %v, want unaliased lead pi", seen)
	}
}

func TestMiniRestartRecoveryAndMissingMapping(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newMiniFixture(t)
	a, b := f.lead(t, BackendClaude), f.lead(t, BackendCodex)
	if _, err := f.manager.SetHarness(ctx, a, BackendCodex, "", "codex-small", "low"); err != nil {
		t.Fatal(err)
	}
	one, two := f.ensure(t, a), f.ensure(t, b)
	p := f.send(t, a, "restart-private", f.codex)
	settleMini(t, f.r, one.MiniReplyID, p, "persisted answer")
	f.r.Close()
	if err := f.store.DeleteMiniAssistant(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := wsmeta.Open(f.h.dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	f.store = store
	snap, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.start(t, snap)
	if got := f.ensure(t, a); got.MiniReplyID != one.MiniReplyID || got.ExplicitHarness != BackendCodex {
		t.Fatalf("restart identity/selection: %+v", got)
	}
	if got := f.ensure(t, b); got.MiniReplyID != two.MiniReplyID {
		t.Fatalf("missing table row recovery: %+v", got)
	}
	if !strings.Contains(miniRing(t, f, one.MiniReplyID), "restart-private") {
		t.Fatal("restart history lost")
	}
	bad := *snap
	bad.MiniAssistants = map[string]wsmeta.MiniAssistantRecord{a: {LeadReplyID: a, MiniReplyID: two.MiniReplyID}}
	foreign := NewMiniManager(f.r, store, miniResolver)
	if err := foreign.LoadFromSnapshot(&bad); err == nil {
		t.Fatal("foreign recovery accepted")
	}
	if _, err := foreign.Ensure(ctx, a); err == nil {
		t.Fatal("foreign mapping hijacked")
	}
	if err := foreign.Stop(ctx, a); err == nil {
		t.Fatal("foreign stop accepted")
	}
	if err := foreign.CloseForLead(ctx, a); err == nil {
		t.Fatal("foreign close accepted")
	}
	if _, err := f.r.CloseConversation(a); err != nil {
		t.Fatal(err)
	}
	if err := f.manager.CloseForLead(ctx, a); err != nil {
		t.Fatal(err)
	}
	if miniRecord(t, f.r, one.MiniReplyID).ClosedAt == "" {
		t.Fatal("owner close retained mini")
	}
	if !f.manager.IsMiniSession(one.MiniReplyID) {
		t.Fatal("closed mini lost privacy marker")
	}
	snap, err = store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.MiniAssistants[a]; ok {
		t.Fatal("close retained mapping")
	}
}

func TestMiniUnavailableAndStateHasZeroFileOperations(t *testing.T) {
	// FileIOCounters is process-global; sibling fixtures can retain background
	// writers. Isolate the complete regression without relaxing its I/O guard.
	const isolated = "WS_TEST_MINI_IO_ISOLATED"
	if os.Getenv(isolated) != "1" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "-test.timeout=90s", "-test.run=^TestMiniUnavailableAndStateHasZeroFileOperations$", "-test.v")
		cmd.WaitDelay = 5 * time.Second
		cmd.Env = append(os.Environ(), isolated+"=1")
		out, err := cmd.CombinedOutput()
		t.Logf("isolated mini I/O test:\n%s", out)
		if err != nil {
			t.Fatalf("isolated mini I/O test: %v", err)
		}
		return
	}
	ctx := context.Background()
	f := newMiniFixture(t)
	a := f.lead(t, BackendClaude)
	noResolver := NewMiniManager(f.r, f.store, nil)
	st, err := noResolver.State(ctx, a)
	if err != nil || st.Unavailable == nil || st.Unavailable.Harness != BackendClaude {
		t.Fatalf("unavailable state %+v %v", st, err)
	}
	var unavailable *MiniUnavailableError
	if _, err := noResolver.Ensure(ctx, a); !errors.As(err, &unavailable) {
		t.Fatalf("missing resolver: %v", err)
	}
	if len(f.r.CompanionSessions(CompanionRoleMiniAssistant)) != 0 {
		t.Fatal("unavailable resolver created mini")
	}
	if _, err := f.manager.SetHarness(ctx, a, BackendCodex, "", "", " "); err == nil {
		t.Fatal("invalid effort accepted")
	}
	if _, err := f.manager.SetHarness(ctx, a, BackendCodex, "", "", ""); err != nil {
		t.Fatal(err)
	}
	snap, err := f.store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	recovered := NewMiniManager(f.r, f.store, miniResolver)
	if err := recovered.LoadFromSnapshot(snap); err != nil {
		t.Fatal(err)
	}
	st, err = recovered.State(ctx, a)
	if err != nil || st.MiniReplyID != "" || st.ExplicitHarness != BackendCodex {
		t.Fatalf("choice before creation %+v %v", st, err)
	}
	first := f.ensure(t, a)
	// Drain initial loop work before counting this read-only user action.
	f.r.conv(first.MiniReplyID).do(func() {})
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := 0; i < 100; i++ {
		if _, err := f.manager.State(ctx, a); err != nil {
			t.Fatal(err)
		}
		if err := f.manager.VerifyMiniOwnership(a, first.MiniReplyID); err != nil {
			t.Fatal(err)
		}
		f.manager.IsMiniSession(first.MiniReplyID)
		f.manager.MiniOwnerOf(first.MiniReplyID)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("metadata reads touched files: %d", delta)
	}
	t.Log("State + ownership guards: 100 queries, 0 wrapper file operations (Linux fixture; no Windows syscall measurement)")
}

func TestMiniDifferentLeadsDoNotWaitOnResolver(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newMiniFixture(t)
	a, b := f.lead(t, BackendClaude), f.lead(t, BackendCodex)
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	f.manager.resolve = func(ctx context.Context, explicit, lead, key string) (MiniResolvedTier, error) {
		if key == miniRecord(t, f.r, a).WSKey {
			once.Do(func() { close(entered) })
			<-release
		}
		return miniResolver(ctx, explicit, lead, key)
	}
	var firstErr error
	go func() { defer close(finished); _, firstErr = f.manager.Ensure(ctx, a) }()
	// Cleanup unblocks and joins the worker even when an assertion fails.
	defer func() { close(release); wstestutil.WaitSignal(t, "first ensure complete", finished) }()
	wstestutil.WaitSignal(t, "first lead in resolver", entered)
	done := make(chan struct{})
	var second MiniState
	var secondErr error
	go func() { defer close(done); second, secondErr = f.manager.Ensure(ctx, b) }()
	wstestutil.WaitSignal(t, "independent second lead complete", done)
	if secondErr != nil || second.MiniReplyID == "" {
		t.Fatalf("second ensure %+v %v", second, secondErr)
	}
	// firstErr is read after the deferred join in a following callback.
	t.Cleanup(func() {
		if firstErr != nil {
			t.Errorf("first ensure: %v", firstErr)
		}
	})
}

func TestMiniRecordT0JSONAndColdProjection(t *testing.T) {
	t.Parallel()
	original := Record{Lead: true, ReplyID: "mini", CompanionRole: CompanionRoleMiniAssistant, MiniOwnerReplyID: "owner"}
	raw, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the pre-field Record decoder's reflection-driven known/unknown
	// split and overlay, retaining the new owner through an old writer's edit.
	typ := reflect.TypeOf(Record{})
	var fields []reflect.StructField
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if field.IsExported() && field.Name != "MiniOwnerReplyID" {
			fields = append(fields, field)
		}
	}
	legacy := reflect.New(reflect.StructOf(fields)).Interface()
	if err := json.Unmarshal(raw, legacy); err != nil {
		t.Fatal(err)
	}
	var unknown map[string]json.RawMessage
	if err := json.Unmarshal(raw, &unknown); err != nil {
		t.Fatal(err)
	}
	for _, field := range fields {
		delete(unknown, stringTagName(field))
	}
	reflect.ValueOf(legacy).Elem().FieldByName("Label").SetString("old edit")
	known, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	var overlay map[string]json.RawMessage
	if err := json.Unmarshal(known, &overlay); err != nil {
		t.Fatal(err)
	}
	for k, v := range unknown {
		overlay[k] = v
	}
	out, err := json.Marshal(overlay)
	if err != nil {
		t.Fatal(err)
	}
	var reopened Record
	if err := json.Unmarshal(out, &reopened); err != nil {
		t.Fatal(err)
	}
	if reopened.MiniOwnerReplyID != "owner" || reopened.Label != "old edit" {
		t.Fatalf("old writer lost owner: %s", out)
	}
	reopened.MiniOwnerReplyID = ""
	out, err = json.Marshal(reopened)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "mini_owner_reply_id") {
		t.Fatalf("omitempty failed: %s", out)
	}
	r := NewRunner(Options{})
	r.mu.Lock()
	r.indexClosedLocked(original, closedState(original))
	summary := r.closedIndex[original.ReplyID].record()
	r.mu.Unlock()
	if summary.MiniOwnerReplyID != "owner" {
		t.Fatal("cold summary lost owner")
	}
	if durableHistoryProjection(original).MiniOwnerReplyID != "owner" {
		t.Fatal("durable projection lost owner")
	}
}

type miniCanonicalKeys struct {
	fakeLeadKeys
	root string
}

func (k *miniCanonicalKeys) LeadRoot(string) (string, error) { return k.root, nil }

func TestMiniPreservesOwnerCwdAtCanonicalKeyRoot(t *testing.T) {
	t.Parallel()
	f := newMiniFixture(t)
	f.r.opts.LeadKeys = &miniCanonicalKeys{root: f.h.root}
	lead := f.lead(t, BackendClaude)
	cwd := t.TempDir()
	if _, err := f.r.act(lead, func(c *conv) error { return c.update(func(rec *Record) { rec.Cwd = cwd }) }); err != nil {
		t.Fatal(err)
	}
	mini := f.ensure(t, lead)
	rec := miniRecord(t, f.r, mini.MiniReplyID)
	if rec.Root != f.h.root || rec.Cwd != cwd || rec.workDir() != cwd {
		t.Fatalf("lost owning lead context: %+v", rec)
	}
}

func TestMiniUnavailableNilError(t *testing.T) {
	var nilError *MiniUnavailableError
	// Call directly: fmt recovers nil-receiver panics and hides the fault.
	if got := nilError.Error(); got != "<nil>" {
		t.Fatalf("nil Error() = %q", got)
	}
	for _, message := range []string{"", "operation unavailable"} {
		if got := (&MiniUnavailableError{Message: message}).Error(); got != message {
			t.Fatalf("Error() = %q, want %q", got, message)
		}
	}
	for _, got := range []string{fmt.Sprint(MiniState{}), fmt.Sprintf("%+v", MiniState{})} {
		if !strings.Contains(got, "<nil>") || strings.Contains(got, "PANIC") {
			t.Fatalf("zero-value parent formatting = %q", got)
		}
	}
}
