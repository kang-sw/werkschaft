package wsagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const boardReplacementBase = BoardSidecarPromptBase("executor-v1\x00grammar-v1")

type boardReplacementFixture struct {
	harness  *leadHarness
	r        *Runner
	db       *wsmeta.Store
	board    string
	lead     *conv
	childKey string
	child    *conv
	base     BoardSidecarPromptBase
}

func newBoardReplacementFixture(t *testing.T, mutateChild func(*Record)) *boardReplacementFixture {
	t.Helper()
	h := newLeadHarness(t)
	db, _ := openCutoverTestMeta(t, h.dir)
	f := &boardReplacementFixture{harness: h, db: db, board: "board-owner", childKey: "board-child", base: boardReplacementBase}
	leadID := wsmailbox.ReplyID(f.board)
	lead := Record{SchemaVersion: 1, Root: h.root, Lead: true, ReplyID: leadID, WSKey: f.board,
		Backend: BackendClaude, Profile: LeadProfileClaude, CreatedAt: "2026-12-20T00:00:00Z",
		BoardSidecarEnabled:      true,
		BoardSidecarKey:          f.childKey,
		BoardSidecarPromptDigest: f.base.BoundTo(f.childKey)}
	child := recoveryChild(h, f.board, f.childKey)
	if mutateChild != nil {
		mutateChild(&child)
	}
	raw := map[string][]byte{leadID: sidecarRow(t, lead), child.ReplyID: sidecarRow(t, child)}
	snap := seedSQLiteRecords(t, db, raw)
	f.r = startRunnerOverStore(t, h.opts, db, snap)
	if f.lead = f.r.resident(leadID); f.lead == nil {
		t.Fatal("seeded lead is not resident")
	}
	got, err := f.r.open(child.ReplyID)
	if err != nil {
		t.Fatalf("open predecessor: %v", err)
	}
	f.child = got
	f.settleChild()
	// canKick stays false until the holder scan lands; the scan completion
	// wake itself must then drain before the predecessor reads idle.
	wstestutil.Wait(t, "holder scan done", func() (bool, string) {
		return f.r.scanDone(), "scan not done"
	})
	f.settleChild()
	wstestutil.Wait(t, "startup wakes drained", func() (bool, string) {
		return len(f.child.mailC) == 0 && len(f.child.inboxC) == 0,
			fmt.Sprintf("mailC=%d inboxC=%d", len(f.child.mailC), len(f.child.inboxC))
	})
	f.settleChild()
	return f
}

// manualChild registers an unbound sidecar record as a resident
// conversation. Seeding it instead would let startup close the unbound
// sidecar before the test could use it. runLoop drains c.reqs so the
// serialized c.do admission steps of Reserve execute.
func (f *boardReplacementFixture) manualChild(t *testing.T, key string, runLoop bool) *conv {
	t.Helper()
	rec := recoveryChild(f.harness, f.board, key)
	dir := wsdashboard.SessionDir(f.r.opts.Dir, rec.ReplyID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	c := &conv{
		r: f.r, rec: rec, id: rec.ReplyID, dir: dir, inbox: wsinbox.Dir(dir),
		reqs: make(chan func()), inboxC: make(chan struct{}, 1), mailC: make(chan struct{}, 1),
		done: make(chan struct{}), settleC: make(chan struct{}),
		live: newLiveWriter(dir, rec.WSKey, rec.Backend, f.r.opts.Now, f.r.opts.Log),
	}
	if err := f.r.persistAgentRecord(dir, rec); err != nil {
		t.Fatal(err)
	}
	f.r.mu.Lock()
	f.r.convs[c.id] = c
	f.r.mu.Unlock()
	t.Cleanup(func() {
		f.r.mu.Lock()
		delete(f.r.convs, c.id)
		f.r.mu.Unlock()
	})
	if runLoop {
		drained := make(chan struct{})
		go func() {
			defer close(drained)
			for fn := range c.reqs {
				fn()
			}
		}()
		t.Cleanup(func() { close(c.reqs); <-drained })
	}
	return c
}

func (f *boardReplacementFixture) settleChild() {
	if !f.child.do(func() {}) {
		panic("predecessor loop ended")
	}
}

func (f *boardReplacementFixture) caller() AgentCaller {
	return AgentCaller{
		Parent:          ParentRef{Kind: ParentLead, ReplyID: wsmailbox.ReplyID(f.board)},
		PolicyKey:       f.board,
		VerifiedBackend: BackendClaude,
	}
}

func replacementTurn(request string, recoverKey func(Record) error) *OwnedTurn {
	turn := NewPersistentTurn(false, nil, nil)
	if recoverKey == nil {
		recoverKey = func(Record) error { return nil }
	}
	turn.ConfigureBoardSidecar(request, false,
		func() string { return "status: failed\nrequest_id: " + request },
		nil,
		func(fn func(string) (string, error)) error { _, err := fn("small"); return err },
		recoverKey,
		func(string) error { return nil })
	return turn
}

func (f *boardReplacementFixture) reserve(t *testing.T, request string, recoverKey func(Record) error) (func(), error) {
	t.Helper()
	return f.r.ReserveBoardSidecarReplacement(f.caller(), f.childKey, "dispatch "+request, replacementTurn(request, recoverKey))
}

func (f *boardReplacementFixture) binding(t *testing.T) (string, string) {
	t.Helper()
	rec := f.lead.record()
	return rec.BoardSidecarKey, rec.BoardSidecarPromptDigest
}

func TestBoardSidecarReplacementReserveReleaseAndReuse(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	release, err := f.reserve(t, "req-1", nil)
	if err != nil || release == nil {
		t.Fatalf("reserve idle predecessor: release=%v err=%v", release != nil, err)
	}
	var guarded bool
	f.child.do(func() { guarded = f.child.boardReplace.Load() != nil })
	if !guarded {
		t.Fatal("reserve did not publish the replacement guard")
	}
	if again, err := f.reserve(t, "req-2", nil); again != nil || err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("second reserve while guarded: release=%v err=%v", again != nil, err)
	}
	if err := f.r.ContinueBoardSidecar(f.caller(), f.childKey, "dispatch", replacementTurn("req-3", nil)); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("continuation while guarded: err=%v", err)
	}
	release()
	release() // idempotent: a second release must not panic or re-close done
	f.settleChild()
	f.child.do(func() { guarded = f.child.boardReplace.Load() != nil })
	if guarded {
		t.Fatal("release left the guard published")
	}
	// A failed admission (guard released with no bind) leaves the idle
	// predecessor immediately reusable for the next dispatch.
	release, err = f.reserve(t, "req-4", nil)
	if err != nil || release == nil {
		t.Fatalf("reserve after failed admission: err=%v", err)
	}
	release()
	f.settleChild()
}

// TestBoardSidecarReplacementImmediateSlotSwitchBusy proves an immediate
// (mode=now) account-slot switch refuses with the ordinary busy conflict
// while a replacement reservation guards the predecessor, mutating nothing
// and starting no work, then succeeds normally once the guard is released.
// The seeded predecessor has no session and no process, so the released
// switch takes the direct-bind path; slot-b admission uses a real registry
// entry with valid Claude credentials.
func TestBoardSidecarReplacementImmediateSlotSwitchBusy(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	slotBDir := t.TempDir()
	writeTestClaudeAuth(t, slotBDir, "tok-slot-b")
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(reg.Close)
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendClaude, Label: "Slot B", ConfigDir: slotBDir}); err != nil {
		t.Fatal(err)
	}
	f.r.opts.AccountSlots = reg
	f.settleChild()

	release, err := f.reserve(t, "req-slot-switch", nil)
	if err != nil || release == nil {
		t.Fatalf("reserve idle predecessor: release=%v err=%v", release != nil, err)
	}
	before := f.child.record()
	if before.SessionID != "" || before.AccountSlotID != "" {
		t.Fatalf("predecessor seed = session %q slot %q, want the direct-bind shape", before.SessionID, before.AccountSlotID)
	}
	guardState := func() (guarded, procNil bool) {
		f.child.do(func() { guarded, procNil = f.child.boardReplace.Load() != nil, f.child.proc == nil })
		return guarded, procNil
	}
	if guarded, procNil := guardState(); !guarded || !procNil {
		t.Fatalf("after reserve: guarded=%v procNil=%v, want guarded with no process", guarded, procNil)
	}

	res, err := f.r.SwitchConversationAccountSlotNow(before.ReplyID, "slot-b")
	if !isConflict(err) || !strings.Contains(err.Error(), "conversation_busy") {
		t.Fatalf("immediate switch during replacement reservation: res=%+v err=%v, want conversation_busy conflict", res, err)
	}
	if !reflect.DeepEqual(res, wsdashboard.AccountSlotSwitchResult{}) {
		t.Fatalf("immediate switch during replacement reservation returned %+v, want zero result", res)
	}
	f.settleChild()
	if after := f.child.record(); !reflect.DeepEqual(before, after) {
		t.Fatalf("guarded immediate switch mutated the predecessor record:\nbefore=%+v\nafter =%+v", before, after)
	}
	if guarded, procNil := guardState(); !guarded || !procNil {
		t.Fatalf("guarded immediate switch changed runtime state: guarded=%v procNil=%v", guarded, procNil)
	}

	release()
	f.settleChild()
	res, err = f.r.SwitchConversationAccountSlotNow(before.ReplyID, "slot-b")
	if err != nil {
		t.Fatalf("immediate switch after replacement release: %v", err)
	}
	if res.Mode != "immediate" || res.AccountSlotID != "slot-b" || res.ConversationID != before.ReplyID {
		t.Fatalf("immediate switch after release = %+v, want direct bind to slot-b", res)
	}
	f.settleChild()
	after := f.child.record()
	if after.AccountSlotID != "slot-b" || after.SessionID != "" || after.PendingAccountSlotID != "" {
		t.Fatalf("released switch record = slot %q session %q pending %q, want slot-b direct bind", after.AccountSlotID, after.SessionID, after.PendingAccountSlotID)
	}
	if guarded, procNil := guardState(); guarded || !procNil {
		t.Fatalf("after released switch: guarded=%v procNil=%v, want unguarded with no process started", guarded, procNil)
	}
}

func TestBoardSidecarReplacementBusyBeforeAndAfterCheck(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	setBusy := func(req string) {
		f.child.do(func() {
			_ = f.child.update(func(rec *Record) { rec.BoardSidecarRequest = req })
		})
	}
	setBusy("in-flight")
	if release, err := f.reserve(t, "req-1", nil); release != nil || err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("reserve against undispatched predecessor: release=%v err=%v", release != nil, err)
	}
	setBusy("")
	// The failed reserve took no guard, so the predecessor is reusable now.
	release, err := f.reserve(t, "req-2", nil)
	if err != nil || release == nil {
		t.Fatalf("reserve after busy cleared: err=%v", err)
	}
	release()
	f.settleChild()

	// A writer already holding wmu when the loop reaches publication is
	// admission work in flight: reservation refuses instead of blocking.
	f.child.wmu.Lock()
	release, err = f.reserve(t, "req-3", nil)
	f.child.wmu.Unlock()
	if release != nil || err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("reserve behind a wmu writer: release=%v err=%v", release != nil, err)
	}
	release, err = f.reserve(t, "req-4", nil)
	if err != nil || release == nil {
		t.Fatalf("reserve after writer released wmu: err=%v", err)
	}
	release()
	f.settleChild()
}

func TestBoardSidecarReplacementSimultaneousContenders(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	const contenders = 4
	start := make(chan struct{})
	results := make(chan error, contenders)
	releases := make(chan func(), contenders)
	var wg sync.WaitGroup
	for i := range contenders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			release, err := f.reserve(t, fmt.Sprintf("req-%d", i), nil)
			releases <- release
			results <- err
		}()
	}
	close(start)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "all reserve contenders finished", done)
	close(results)
	close(releases)
	wins := 0
	for err := range results {
		if err == nil {
			wins++
		} else if !strings.Contains(err.Error(), "busy") {
			t.Fatalf("losing contender error = %v, want busy", err)
		}
	}
	if wins != 1 {
		t.Fatalf("guard winners = %d, want exactly one", wins)
	}
	for release := range releases {
		if release != nil {
			release()
		}
	}
	f.settleChild()
	release, err := f.reserve(t, "after-race", nil)
	if err != nil || release == nil {
		t.Fatalf("reserve after race: err=%v", err)
	}
	release()
	f.settleChild()
}

func TestBoardSidecarReplacementWakeReplayAfterRelease(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	release, err := f.reserve(t, "req-1", nil)
	if err != nil || release == nil {
		t.Fatal(err)
	}
	// Real wakes arriving while guarded stay queued: the loop masks the
	// channels, and a serialized barrier proves the iteration ran without
	// consuming them.
	f.child.signalMail()
	f.child.signalInbox()
	f.settleChild()
	if len(f.child.mailC) != 1 || len(f.child.inboxC) != 1 {
		t.Fatalf("guarded wakes consumed early: mailC=%d inboxC=%d", len(f.child.mailC), len(f.child.inboxC))
	}
	release()
	wstestutil.Wait(t, "queued wakes replay after release", func() (bool, string) {
		return len(f.child.mailC) == 0 && len(f.child.inboxC) == 0,
			fmt.Sprintf("mailC=%d inboxC=%d", len(f.child.mailC), len(f.child.inboxC))
	})
}

// A no-work release queues nothing: with the loop held at a barrier,
// release returns with both channels untouched (and no mail debounce),
// so an immediate re-reservation is not spuriously busy. Real queued
// wakes are covered by TestBoardSidecarReplacementWakeReplayAfterRelease.
func TestBoardSidecarReplacementReleaseQueuesNoSyntheticWakes(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	release, err := f.reserve(t, "req-1", nil)
	if err != nil || release == nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	proceed := make(chan struct{})
	barrierDone := make(chan struct{})
	go func() {
		defer close(barrierDone)
		f.child.do(func() {
			close(entered)
			<-proceed
		})
	}()
	wstestutil.WaitSignal(t, "predecessor loop barrier entered", entered)
	release()
	mailLen, inboxLen, armed := len(f.child.mailC), len(f.child.inboxC), f.child.mailDebounce.armed.Load()
	close(proceed)
	wstestutil.WaitSignal(t, "predecessor loop barrier done", barrierDone)
	if mailLen != 0 || inboxLen != 0 || armed {
		t.Fatalf("release queued synthetic wakes: mailC=%d inboxC=%d mailDebounceArmed=%v", mailLen, inboxLen, armed)
	}
	f.settleChild()
	release, err = f.reserve(t, "req-2", nil)
	if err != nil || release == nil {
		t.Fatalf("immediate re-reservation after no-work release: release=%v err=%v", release != nil, err)
	}
	release()
	f.settleChild()
}

func TestBoardSidecarReplacementCASWinnerRetireProtection(t *testing.T) {
	const successor = "board-successor"
	f := newBoardReplacementFixture(t, nil)
	succConv := f.manualChild(t, successor, false)
	release, err := f.reserve(t, "req-1", nil)
	if err != nil || release == nil {
		t.Fatal(err)
	}
	// A competing dispatcher wins the binding CAS while the guard is held.
	succDigest := boardReplacementBase.BoundTo(successor)
	if err := f.r.BindBoardSidecarPrompt(f.board, f.childKey, successor, f.base); err != nil {
		t.Fatal(err)
	}
	if key, digest := f.binding(t); key != successor || digest != succDigest {
		t.Fatalf("competitor binding = (%q,%q)", key, digest)
	}
	// Neither the guard loser's bind nor a bind-back to the predecessor moves it.
	if err := f.r.BindBoardSidecarPrompt(f.board, f.childKey, "loser-child", f.base); err == nil {
		t.Fatal("guard loser bind-back succeeded")
	}
	if err := f.r.BindBoardSidecarPrompt(f.board, f.childKey, f.childKey, f.base); err == nil {
		t.Fatal("same-child bind-back restamped a transferred binding")
	}
	if key, digest := f.binding(t); key != successor || digest != succDigest {
		t.Fatalf("bind-back moved the winner: (%q,%q)", key, digest)
	}
	// Only the CAS winner's successor survives retirement: retiring the
	// superseded predecessor closes it, retiring the bound successor is a no-op.
	f.r.RetireBoardSidecar(f.board, f.childKey)
	if rec, ok := f.r.RecordByReplyID(f.child.rec.ReplyID); !ok || rec.ClosedAt == "" {
		t.Fatalf("superseded predecessor not retired: ok=%v closed=%q", ok, rec.ClosedAt)
	}
	f.r.RetireBoardSidecar(f.board, successor)
	if rec := succConv.record(); rec.ClosedAt != "" {
		t.Fatalf("bound successor was retired: closed=%q", rec.ClosedAt)
	}
	if key, _ := f.binding(t); key != successor {
		t.Fatalf("retirement moved the binding to %q", key)
	}
	release()
}

func TestBoardSidecarReplacementBindGuardedChildConflict(t *testing.T) {
	const other = "board-other"
	f := newBoardReplacementFixture(t, nil)
	otherConv := f.manualChild(t, other, true)
	// Its canKick must read true for Reserve to admit idleness; the manual
	// conv has no holder scan issue because scanDone already landed.
	// Guard the unbound predecessor while the lead still binds childKey.
	release, err := f.r.ReserveBoardSidecarReplacement(f.caller(), other, "dispatch", replacementTurn("req-other", nil))
	if err != nil || release == nil {
		t.Fatal(err)
	}
	if err := f.r.BindBoardSidecarPrompt(f.board, f.childKey, other, f.base); err == nil {
		t.Fatal("bind transferred the binding to a guarded child")
	}
	if key, digest := f.binding(t); key != f.childKey || digest != f.base.BoundTo(f.childKey) {
		t.Fatalf("guarded bind moved the binding: (%q,%q)", key, digest)
	}
	release()
	otherConv.do(func() {})
	if err := f.r.BindBoardSidecarPrompt(f.board, f.childKey, other, f.base); err != nil {
		t.Fatalf("bind after guard release: %v", err)
	}
	if key, digest := f.binding(t); key != other || digest != f.base.BoundTo(other) {
		t.Fatalf("post-release bind = (%q,%q)", key, digest)
	}
}

func TestBoardSidecarReplacementCancelAndRecoveryFailureReuse(t *testing.T) {
	t.Run("cancelled reservation", func(t *testing.T) {
		f := newBoardReplacementFixture(t, nil)
		turn := replacementTurn("req-cancel", nil)
		release, err := f.r.ReserveBoardSidecarReplacement(f.caller(), f.childKey, "dispatch", turn)
		if err != nil || release == nil {
			t.Fatal(err)
		}
		turn.Cancel()
		release()
		f.settleChild()
		release, err = f.reserve(t, "req-after-cancel", nil)
		if err != nil || release == nil {
			t.Fatalf("reserve after cancellation: err=%v", err)
		}
		release()
		f.settleChild()
	})
	t.Run("recovery unavailable holds then frees", func(t *testing.T) {
		f := newBoardReplacementFixture(t, nil)
		release, err := f.reserve(t, "req-rec", func(Record) error { return ErrBoardSidecarUnavailable })
		if release == nil || !errors.Is(err, ErrBoardSidecarUnavailable) {
			t.Fatalf("recovery-closed reserve: release=%v err=%v", release != nil, err)
		}
		if again, err := f.reserve(t, "req-rec-2", nil); again != nil || err == nil || !strings.Contains(err.Error(), "busy") {
			t.Fatalf("second reserve while recovery guard held: release=%v err=%v", again != nil, err)
		}
		release()
		f.settleChild()
		release, err = f.reserve(t, "req-rec-3", nil)
		if err != nil || release == nil {
			t.Fatalf("reserve after recovery guard released: err=%v", err)
		}
		release()
		f.settleChild()
	})
	t.Run("recovery error takes no guard", func(t *testing.T) {
		f := newBoardReplacementFixture(t, nil)
		boom := errors.New("credential recovery failed")
		release, err := f.reserve(t, "req-err", func(Record) error { return boom })
		if release != nil || !errors.Is(err, boom) {
			t.Fatalf("failed recovery reserve: release=%v err=%v", release != nil, err)
		}
		release, err = f.reserve(t, "req-err-2", nil)
		if err != nil || release == nil {
			t.Fatalf("reserve immediately after recovery failure: err=%v", err)
		}
		release()
		f.settleChild()
	})
	t.Run("exhausted predecessor rides the turn", func(t *testing.T) {
		f := newBoardReplacementFixture(t, func(rec *Record) {
			rec.BoardSidecarQuota = true
			rec.BoardSidecarResetAt = time.Now().Add(time.Hour).UnixMilli()
		})
		turn := replacementTurn("req-exhausted", nil)
		release, err := f.r.ReserveBoardSidecarReplacement(f.caller(), f.childKey, "dispatch", turn)
		if err != nil || release == nil {
			t.Fatal(err)
		}
		if turn.persistent.exhausted == nil || turn.persistent.exhausted.WSKey != f.childKey {
			t.Fatalf("exhausted predecessor not recorded on the turn: %+v", turn.persistent.exhausted)
		}
		release()
		f.settleChild()
	})
}

// probeSlotBackend counts slot auth preflights through the real Claude
// credential check so a reacquire can be proven probe-free.
type probeSlotBackend struct {
	ClaudeBackend
	checks atomic.Int32
}

func (b *probeSlotBackend) slotTargetAuthPreflight(rec Record, target, dir string) error {
	b.checks.Add(1)
	return b.ClaudeBackend.slotTargetAuthPreflight(rec, target, dir)
}

type createAdmissionFixture struct {
	r      *Runner
	probe  *probeSlotBackend
	reg    *wscred.AccountSlotRegistry
	dirs   map[string]string
	parent *ParentRef
	def    Profile
	spawn  *SpawnSpec
}

func newCreateAdmissionFixture(t *testing.T) *createAdmissionFixture {
	t.Helper()
	f := &createAdmissionFixture{dirs: map[string]string{}, def: Profile{Backend: BackendClaude}}
	f.reg = wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
	t.Cleanup(f.reg.Close)
	for _, id := range []string{"slot-a", "slot-b"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"tok-`+id+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := f.reg.AddSlot(wscred.AccountSlot{ID: id, Harness: BackendClaude, ConfigDir: dir}); err != nil {
			t.Fatal(err)
		}
		f.dirs[id] = dir
	}
	if err := f.reg.SetActive(BackendClaude, "slot-a"); err != nil {
		t.Fatal(err)
	}
	f.probe = &probeSlotBackend{}
	parentID := wsmailbox.ReplyID("creation-parent")
	rec := Record{WSKey: "creation-parent", ReplyID: parentID, Lead: true, Backend: BackendClaude,
		OpenGen: 7, PermissionMode: string(PermissionWorkdirWrite)}
	pc := &conv{r: nil, id: parentID, rec: rec}
	f.r = &Runner{
		convs: map[string]*conv{parentID: pc},
		opts: Options{
			Dir:                   t.TempDir(),
			AccountSlots:          f.reg,
			Backends:              map[string]BackendRegistration{BackendClaude: {Backend: f.probe}},
			QuotaAdmissionForSlot: func(_, _, _ string) wslive.QuotaAdmission { return wslive.QuotaAdmission{} },
		},
	}
	pc.r = f.r
	f.parent = &ParentRef{Kind: ParentLead, ReplyID: parentID}
	f.spawn = &SpawnSpec{Parent: f.parent, PermissionLevel: PermissionReadOnly, delegatedAuthority: true, owned: NewPersistentTurn(false, nil, nil)}
	return f
}

func (f *createAdmissionFixture) hold(t *testing.T, lead *LeadOptions) (createSlot, func(), createReacquire) {
	t.Helper()
	slot, release, reacquire, err := f.r.holdCreateAdmission(f.def, lead, f.spawn)
	if err != nil {
		t.Fatalf("holdCreateAdmission: %v", err)
	}
	return slot, release, reacquire
}

func (f *createAdmissionFixture) writerLockFree(t *testing.T) {
	t.Helper()
	slot := f.r.permissionSlot(f.parent.ReplyID, wsdashboard.SessionDir(f.r.opts.Dir, f.parent.ReplyID))
	acquired := make(chan struct{})
	go func() {
		slot.admission.Lock()
		close(acquired)
		slot.admission.Unlock()
	}()
	wstestutil.WaitSignal(t, "parent admission writer lock is free", acquired)
}

func TestBoardSidecarCreationRecheckRejectsStaleParentGeneration(t *testing.T) {
	f := newCreateAdmissionFixture(t)
	_, release, reacquire := f.hold(t, nil)
	release()
	pc := f.r.convs[f.parent.ReplyID]
	pc.mu.Lock()
	pc.rec.OpenGen = 8
	pc.mu.Unlock()
	slot, release, err := reacquire()
	if err == nil || slot.id != "" || release != nil {
		t.Fatalf("reacquire across parent generations: slot=%+v release=%v err=%v", slot, release != nil, err)
	}
	f.writerLockFree(t)
}

func TestBoardSidecarCreationRecheckRejectsPermissionChange(t *testing.T) {
	f := newCreateAdmissionFixture(t)
	_, release, reacquire := f.hold(t, nil)
	release()
	f.spawn.PermissionLevel = PermissionLevel("bogus-level")
	if slot, release, err := reacquire(); err == nil || slot.id != "" || release != nil {
		t.Fatalf("reacquire with a bogus permission level: slot=%+v release=%v err=%v", slot, release != nil, err)
	}
	f.writerLockFree(t)
}

func TestBoardSidecarCreationRecheckRejectsSlotChangeWithoutProbe(t *testing.T) {
	f := newCreateAdmissionFixture(t)
	slot, release, reacquire := f.hold(t, nil)
	if slot.id != "slot-a" {
		t.Fatalf("initial selection = %q, want slot-a", slot.id)
	}
	// slot-a is a named (non-default) selection, so the initial hold ran
	// exactly one auth preflight; the whole point of reacquire is that
	// the dropped window reruns none.
	if got := f.probe.checks.Load(); got != 1 {
		t.Fatalf("initial hold preflights = %d, want 1", got)
	}
	release()
	if err := f.reg.SetActive(BackendClaude, "slot-b"); err != nil {
		t.Fatal(err)
	}
	if slot, release, err := reacquire(); err == nil || slot.id != "" || release != nil {
		t.Fatalf("reacquire across a slot change: slot=%+v release=%v err=%v", slot, release != nil, err)
	}
	if got := f.probe.checks.Load(); got != 1 {
		t.Fatalf("reacquire ran %d extra preflights, want none", got-1)
	}
	f.writerLockFree(t)
}

// A registry write to the same active slot (no cursor move, so slot
// equality alone cannot see it) still bumps the full revision the
// reacquire pins, and must reject without a second auth probe.
func TestBoardSidecarCreationRecheckRejectsSameSlotRevisionChange(t *testing.T) {
	f := newCreateAdmissionFixture(t)
	slot, release, reacquire := f.hold(t, nil)
	if slot.id != "slot-a" {
		t.Fatalf("initial selection = %q, want slot-a", slot.id)
	}
	release()
	revBefore := f.reg.Revision()
	if err := f.reg.UpdateSlotLabel(BackendClaude, "slot-a", "renamed"); err != nil {
		t.Fatal(err)
	}
	if f.reg.Revision() <= revBefore {
		t.Fatalf("same-slot registry write kept revision %d", revBefore)
	}
	if id, _ := f.reg.ActiveSlotState(BackendClaude); id != "slot-a" {
		t.Fatalf("active slot after same-slot write = %q, want slot-a", id)
	}
	if slot, release, err := reacquire(); err == nil || slot.id != "" || release != nil {
		t.Fatalf("reacquire across a same-slot revision change: slot=%+v release=%v err=%v", slot, release != nil, err)
	}
	if got := f.probe.checks.Load(); got != 1 {
		t.Fatalf("reacquire ran a second preflight (total %d)", got)
	}
	f.writerLockFree(t)
}

// Only persistent spawns drop and reacquire around Admit; other spawns
// get no reacquire closure at all.
func TestBoardSidecarCreationNonPersistentGetsNoReacquire(t *testing.T) {
	f := newCreateAdmissionFixture(t)
	f.spawn.owned = nil
	slot, release, reacquire := f.hold(t, nil)
	if slot.id != "slot-a" {
		t.Fatalf("initial selection = %q, want slot-a", slot.id)
	}
	if reacquire != nil {
		t.Fatal("non-persistent spawn got a reacquire closure")
	}
	release()
	f.writerLockFree(t)
}

func TestBoardSidecarCreationRecheckSucceedsWithoutSecondPreflight(t *testing.T) {
	f := newCreateAdmissionFixture(t)
	lead := &LeadOptions{AccountSlotID: "slot-b"}
	slot, release, reacquire := f.hold(t, lead)
	if slot.id != "slot-b" || f.probe.checks.Load() != 1 {
		t.Fatalf("initial hold: slot=%q preflights=%d", slot.id, f.probe.checks.Load())
	}
	release()
	// Break the slot's credentials during the dropped window. A second
	// preflight would now fail; reacquire must be memory-only and pass
	// with the pinned slot while the explicit pin is unchanged.
	if err := os.WriteFile(filepath.Join(f.dirs["slot-b"], ".credentials.json"), []byte(`{bad`), 0o600); err != nil {
		t.Fatal(err)
	}
	f.writerLockFree(t)
	again, release, err := reacquire()
	if err != nil {
		t.Fatalf("reacquire after credential breakage: %v", err)
	}
	if again != slot {
		t.Fatalf("reacquire slot = %+v, want the pinned %+v", again, slot)
	}
	if got := f.probe.checks.Load(); got != 1 {
		t.Fatalf("reacquire ran a second preflight (total %d)", got)
	}
	release()
}

func TestBoardSidecarCreationRecheckQuotaGateAfterReacquire(t *testing.T) {
	f := newCreateAdmissionFixture(t)
	var exhausted atomic.Bool
	f.r.opts.QuotaAdmissionForSlot = func(_, _, _ string) wslive.QuotaAdmission {
		return wslive.QuotaAdmission{Exhausted: exhausted.Load()}
	}
	_, release, reacquire := f.hold(t, nil)
	release()
	// The quota gate that creation reruns under the reacquired holds is
	// re-evaluated against current evidence, not the pre-drop snapshot.
	again, release, err := reacquire()
	if err != nil {
		t.Fatal(err)
	}
	exhausted.Store(true)
	if err := f.r.checkBoardSidecarReplacement(nil, BackendClaude, "provider", "model", storedAccountSlotID(again.id)); err == nil {
		t.Fatal("quota gate passed an exhausted candidate after reacquire")
	}
	exhausted.Store(false)
	if err := f.r.checkBoardSidecarReplacement(nil, BackendClaude, "provider", "model", storedAccountSlotID(again.id)); err != nil {
		t.Fatalf("quota gate rejected a healthy candidate: %v", err)
	}
	release()
}
