package wsagent

import (
	"encoding/json"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswake"
)

func cleanupMailbox(t *testing.T) (wsmailbox.Store, func()) {
	t.Helper()
	paths := wsmailbox.Paths{
		Config: wsconfig.Options{ConfigHome: t.TempDir()},
		State:  wsstate.Options{CacheHome: t.TempDir()},
	}
	open := func() *wsmailbox.Persistent {
		t.Helper()
		p, err := wsmailbox.OpenPersistent(paths)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := p.Close(); err != nil {
				t.Error(err)
			}
		})
		return p
	}
	p := open()
	return paths.Store(), func() {
		t.Helper()
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		p = open()
	}
}

func requireChildMailRetry(t *testing.T, r *Runner, want ...string) {
	t.Helper()
	q := &r.childMailRetry
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) != len(want) {
		t.Fatalf("pending cleanup = %v, want %v", q.pending, want)
	}
	for _, key := range want {
		if _, ok := q.pending[key]; !ok {
			t.Fatalf("cleanup lost %s: %v", key, q.pending)
		}
	}
}

func TestChildMailCleanupAfterCheckpoint(t *testing.T) {
	for _, recovery := range []string{"interrupted", "failed-restart", "failed-retry"} {
		t.Run(recovery, func(t *testing.T) {
			store, reopen := cleanupMailbox(t)
			blocked := admissionStore(t)
			blockAdmission(t, blocked)
			var refuse atomic.Bool
			h, fallback := agentHarness(t, func(o *Options) {
				o.heartbeat = time.Hour // Drive the park sweep explicitly.
				o.ChildMailStore = func() wsmailbox.Store {
					if refuse.Load() {
						return blocked
					}
					return store
				}
			})
			id, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
			c := h.settledLoop(id)
			rec := c.record()
			key := h.runner.childTurnKey(rec)
			sub := wswake.Mailbox.Subscribe()
			defer sub.Close()
			var err error
			var woke bool
			c.do(func() {
				c.setStatus(func() { c.turn = false })
				c.wmu.Lock()
				c.onPersistRecord = func(next Record) error {
					if next.LastTurn != nil {
						// Admission has returned. Consume its wake before a
						// spurious cleanup wake could coalesce with it.
						select {
						case <-sub.Hard():
							woke = true
						default:
						}
						refuse.Store(recovery != "interrupted")
					}
					return nil
				}
				c.wmu.Unlock()
				defer func() {
					c.wmu.Lock()
					c.onPersistRecord = nil
					c.wmu.Unlock()
				}()
				if recovery == "interrupted" {
					// Stop at the durable boundary, before any cleanup owner exists.
					err = h.runner.admitChildMail(rec, leadParent, "answer", key)
					if err == nil {
						err = c.commitTurn(TurnResult{ID: id, Status: TurnDone, Message: "answer", mark: rec.TurnMark}, nil)
					}
					return
				}
				c.reply = "answer"
				err = c.completeTurn(TurnDone, "", rec.TurnMark)
			})
			if err != nil {
				t.Fatal(err)
			}
			requireChildStamp(t, h.record(id), rec.TurnMark, TurnDone)
			if !woke {
				t.Fatal("child was checkpointed before the admission wake")
			}
			claimChildAdmission(t, store, id, "answer")
			requireAdmission(t, store, key, true)

			if recovery == "interrupted" {
				requireChildMailRetry(t, h.runner)
			} else {
				requireChildMailRetry(t, h.runner, key)
			}
			if recovery == "failed-retry" {
				h.runner.flushChildMailCleanup() // Still refused. The detached batch must return.
				requireAdmission(t, store, key, true)
				requireChildMailRetry(t, h.runner, key)
				refuse.Store(false)
				h.runner.flushChildMailCleanup()
				requireChildMailRetry(t, h.runner)
				requireAdmission(t, store, key, false)
			}
			h.runner.Close()
			reopen()
			requireAdmission(t, store, key, recovery != "failed-retry")
			refuse.Store(false)
			h.start()
			h.runner.Close()
			reopen()
			requireChildStamp(t, h.record(id), rec.TurnMark, TurnDone)
			requireAdmission(t, store, key, false)
			claimChildAdmission(t, store, id)
			if len(sub.Hard()) != 0 || len(fallback.list()) != 0 {
				t.Fatalf("cleanup repeated delivery: wakes=%d callback=%+v", len(sub.Hard()), fallback.list())
			}
		})
	}
}

func TestChildMailCleanupRetainedLegacySuffix(t *testing.T) {
	store, reopen := cleanupMailbox(t)
	blocked := admissionStore(t)
	blockAdmission(t, blocked)
	dir := t.TempDir()
	const id = "suffixchild"
	raw := legacyRecordJSON(t, baseLegacyRecord(id, dir, map[string]any{
		"pending_reports": []legacyPendingReport{
			{ID: "prefix", Result: TurnResult{Status: TurnDone, Message: "prefix"}},
			{ID: "shared", Result: TurnResult{Status: TurnDone, Message: "original"}},
			{Result: TurnResult{Status: TurnDone, Message: "suffix"}},
			{ID: "shared", Result: TurnResult{Status: TurnDone, Message: "duplicate"}},
		},
		"held_turn": TurnResult{Status: TurnDone, Message: "held"},
	}))
	rec, err := decodeRecord("fixture", id, raw)
	if err != nil {
		t.Fatal(err)
	}
	// Lose the ring after two admissions. The suffix checkpoint succeeds
	// but the attempt to finalize the prefix fails as well.
	calls := 0
	first := NewRunner(Options{Dir: dir, ChildMailStore: func() wsmailbox.Store {
		calls++
		if calls > 2 {
			return blocked
		}
		return store
	}})
	t.Cleanup(first.Close)
	records := []Record{rec, {ReplyID: leadParent.ReplyID}}
	first.drainLegacyChildMail(records, slices.Clone(records), nil)
	requireChildMailRetry(t, first, first.childAdmissionKey(rec, "legacy", "id:prefix"))
	first.Close()
	claimChildAdmission(t, store, id, "prefix", "original")
	saved, err := readRecord(wsdashboard.SessionDir(dir, id))
	if err != nil {
		t.Fatal(err)
	}
	var suffix []legacyPendingReport
	if err := json.Unmarshal(saved.unknown[legacyKeyPendingReports], &suffix); err != nil || len(suffix) != 2 || suffix[0].ID != "" || suffix[1].ID != "shared" {
		t.Fatalf("persisted suffix = %+v, %v", suffix, err)
	}

	opts := Options{Dir: dir, ChildMailStore: func() wsmailbox.Store { return store }}
	r := NewRunner(opts)
	t.Cleanup(r.Close)
	prefix := r.childAdmissionKey(saved, "legacy", "id:prefix")
	shared := r.childAdmissionKey(saved, "legacy", "id:shared")
	ordinal := r.childAdmissionKey(saved, "legacy", "pending:2")
	held := r.childAdmissionKey(saved, "legacy", "held")
	requireAdmission(t, store, prefix, true)
	requireAdmission(t, store, shared, true)

	// A later replay admitted the remaining items before losing its
	// checkpoint. Other owners share this ring, including the same turn
	// identity under a different runner directory.
	live := Record{ReplyID: "live", Parent: &leadParent, TurnOpen: true, TurnStartSeq: 8}
	durable := Record{ReplyID: "durable", Parent: &leadParent, DurableTurn: &durableTurnInput{ID: "active"}}
	other := NewRunner(Options{Dir: t.TempDir()})
	t.Cleanup(other.Close)
	protected := []string{
		r.childTurnKey(live), r.childTurnKey(durable),
		other.childAdmissionKey(saved, "legacy", "id:prefix"), "remote-key",
	}
	for _, key := range protected {
		if fresh, err := store.AdmitOnce(key, "anotherparent", wsmailbox.Envelope{Content: key}, nil); err != nil || !fresh {
			t.Fatalf("seed %s: fresh=%v err=%v", key, fresh, err)
		}
	}
	sub := wswake.Mailbox.Subscribe()
	defer sub.Close()
	for _, item := range []struct{ key, body string }{{ordinal, "suffix"}, {held, "held"}} {
		if err := r.admitChildMail(saved, leadParent, item.body, item.key); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "admission of "+item.body, sub.Hard())
	}
	claimChildAdmission(t, store, id, "suffix", "held")
	reopen()
	all := []Record{saved, live, durable, {ReplyID: leadParent.ReplyID}}
	r.reconcileChildAdmissions(all, true)
	requireAdmission(t, store, prefix, false)
	for _, key := range []string{shared, ordinal, held} {
		requireAdmission(t, store, key, true)
	}
	r.drainLegacyChildMail(all, slices.Clone(all), nil)
	reopen()
	saved, err = readRecord(wsdashboard.SessionDir(dir, id))
	if err != nil || hasLegacyChildMailKeys(saved.unknown) {
		t.Fatalf("legacy payload still pending: %v, %v", saved.unknown, err)
	}
	for _, key := range []string{prefix, shared, ordinal, held} {
		requireAdmission(t, store, key, false)
	}
	for _, key := range protected {
		requireAdmission(t, store, key, true)
	}
	claimChildAdmission(t, store, id)
	if len(sub.Hard()) != 0 {
		t.Fatal("cleanup or replay issued a second hard wake")
	}
}
