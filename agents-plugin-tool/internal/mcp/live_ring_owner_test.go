package mcp

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type ringOwnerHost struct{ slot wsdashboard.HostedSlot }

func (h ringOwnerHost) OpenHostedSlot(string) (wsdashboard.HostedSlot, bool) { return h.slot, true }

type ringOwnerCheckpoint struct {
	entered, proceed chan struct{}
	once             sync.Once
}

func (p *ringOwnerCheckpoint) release() { p.once.Do(func() { close(p.proceed) }) }

// The registration flock is real (lockSummaryOwner), and this slot holds a
// real generation lease. A checkpoint pauses only after both are acquired.
type ringOwnerSlot struct {
	*summaryIntakeSlot
	next chan *ringOwnerCheckpoint
}

func (s *ringOwnerSlot) LockOwner() (func(), bool) {
	release, owned := s.summaryIntakeSlot.LockOwner()
	if !owned {
		return nil, false
	}
	select {
	case p := <-s.next:
		close(p.entered)
		<-p.proceed
	default:
	}
	return release, true
}

func (s *ringOwnerSlot) checkpoint() *ringOwnerCheckpoint {
	p := &ringOwnerCheckpoint{entered: make(chan struct{}), proceed: make(chan struct{})}
	s.next <- p
	return p
}

func ownedRingBarrierFixture(t *testing.T) (liveFixture, *liveSession, *ringOwnerSlot) {
	t.Helper()
	var slot *ringOwnerSlot
	f, _ := newSummaryIntakeFixtureWithHost(t, func(base *summaryIntakeSlot) wsdashboard.LiveHost {
		slot = &ringOwnerSlot{summaryIntakeSlot: base, next: make(chan *ringOwnerCheckpoint, 1)}
		return ringOwnerHost{slot}
	})
	fastLive(t, time.Hour)
	f.server.setIntakeOrder(&intakeOrder{ordered: true})
	r := f.server.handleDashboardIntake(json.RawMessage("1"), map[string]any{
		"session_key": f.keyA, "adapter": f.server.currentHarness(), "events": []any{},
	})
	if responseIsError(r) {
		t.Fatal(doResponseText(r))
	}
	ls := f.server.live.existing(f.keyA)
	if !f.server.summaryCapable(ls) || !f.server.intakeOrder().enabled() {
		t.Fatal("fixture must exercise the ordered, summary-capable ownership path")
	}
	return f, ls, slot
}

func ownedRingIntake(f liveFixture) response {
	return f.server.handleDashboardIntake(json.RawMessage("2"), map[string]any{
		"session_key": f.keyA, "adapter": f.server.currentHarness(),
		"events": []any{map[string]any{"kind": "agent", "batches": []any{ringBarrierBatch(1, "intake")}}},
	})
}

// callToolWithKey/mustSend run a complete ServeStdio connection, whose teardown
// ends the registration. Use the handler so this owned connection stays live.
func queueOwnedRingMail(t *testing.T, f liveFixture) {
	t.Helper()
	r := f.server.handleMailboxSend(json.RawMessage("20"), map[string]any{
		"session_key": f.keyB, "to": wsmailbox.ReplyIDPrefix + f.replyA, "content": "barrier",
	})
	if responseIsError(r) || !strings.HasPrefix(doResponseText(r), "sent to ") {
		t.Fatalf("queue barrier mail: %s", doResponseText(r))
	}
}

func ownedRingBarrier(t *testing.T, f liveFixture, path string) {
	t.Helper()
	switch path {
	case "do":
		if result := ringBarrierInvoke(f.server, f.keyA, 1); result.Err != nil {
			t.Errorf("do child: %v", result.Err)
		}
	case "mail":
		f.server.recordLiveMail(f.keyA, []mailboxHistoryEntry{{Body: "barrier", Direction: wslive.MailRecv}}, nil)
	case "lead-mail":
		m := &LeadMailbox{server: f.server, dir: f.stateDir}
		if got, err := m.Drain(f.root, f.keyA, nil); err != nil || len(got) != 1 {
			t.Errorf("Drain = %+v, %v", got, err)
		}
	case "whiteboard":
		ringBarrierEffect(f.server, f.keyA)
	}
}

func ownedRingBarrierLabel(path string) string {
	switch path {
	case "do":
		return "do-77-1"
	case "whiteboard":
		return string(wslive.RingWhiteboardEffects)
	default:
		return "mail:barrier"
	}
}

// Holding mu models the old cycle's child reducer boundary. The barrier must
// acquire ownership even while mu is unavailable, then serialize an ordered
// intake behind that fence. Old mu -> ringMu -> ownership code times out at
// the first checkpoint; cleanup releases mu so that failure remains bounded.
func TestLiveRingOwnedBarrierBeforeOrderedIntake(t *testing.T) {
	for _, path := range []string{"do", "mail", "lead-mail", "whiteboard"} {
		t.Run(path, func(t *testing.T) {
			f, ls, slot := ownedRingBarrierFixture(t)
			if path == "lead-mail" {
				queueOwnedRingMail(t, f)
			}
			ls.mu.Lock()
			var unlockOnce sync.Once
			unlock := func() { unlockOnce.Do(ls.mu.Unlock) }
			p := slot.checkpoint()
			barrierDone := make(chan struct{})
			intakeDone := make(chan struct{})
			intakeStarted := false
			t.Cleanup(func() {
				unlock()
				p.release()
				wstestutil.WaitSignal(t, "barrier joined before fixture cleanup", barrierDone)
				if intakeStarted {
					wstestutil.WaitSignal(t, "intake joined before fixture cleanup", intakeDone)
				}
			})
			go func() { defer close(barrierDone); ownedRingBarrier(t, f, path) }()
			wstestutil.WaitSignal(t, "barrier acquires ownership before waiting for mu", p.entered)
			if !ls.ringMu.TryLock() {
				t.Fatal("barrier acquired ringMu before ownership")
			}
			ls.ringMu.Unlock()
			intakeStarted = true
			go func() {
				defer close(intakeDone)
				if r := ownedRingIntake(f); responseIsError(r) {
					t.Errorf("ordered intake: %s", doResponseText(r))
				}
			}()
			unlock()
			p.release()
			wstestutil.WaitSignal(t, "barrier finishes with competing ordered intake", barrierDone)
			wstestutil.WaitSignal(t, "ordered intake finishes behind barrier", intakeDone)
			ringBarrierWant(t, ls.dir, ownedRingBarrierLabel(path), "intake")
		})
	}
}

// Exercise the other half of the deadlock schedule: intake owns the flock and
// generation lease while mu is held. A competing barrier must wait outside mu
// and ringMu, allowing intake to drain and append before the barrier.
func TestLiveRingOwnedIntakeBeforeBarrier(t *testing.T) {
	for _, path := range []string{"do", "mail", "lead-mail", "whiteboard"} {
		t.Run(path, func(t *testing.T) {
			f, ls, slot := ownedRingBarrierFixture(t)
			if path == "lead-mail" {
				queueOwnedRingMail(t, f)
			}
			var unlockOnce sync.Once
			unlock := func() { unlockOnce.Do(ls.mu.Unlock) }
			p := slot.checkpoint()
			intakeDone, barrierDone := make(chan struct{}), make(chan struct{})
			barrierStarted := false
			muLocked := false
			t.Cleanup(func() {
				if muLocked {
					unlock()
				}
				p.release()
				wstestutil.WaitSignal(t, "intake joined before fixture cleanup", intakeDone)
				if barrierStarted {
					wstestutil.WaitSignal(t, "barrier joined before fixture cleanup", barrierDone)
				}
			})
			go func() {
				defer close(intakeDone)
				if r := ownedRingIntake(f); responseIsError(r) {
					t.Errorf("ordered intake: %s", doResponseText(r))
				}
			}()
			wstestutil.WaitSignal(t, "ordered intake holds ownership ahead of mu", p.entered)
			ls.mu.Lock()
			muLocked = true
			barrierStarted = true
			go func() { defer close(barrierDone); ownedRingBarrier(t, f, path) }()
			p.release()
			unlock()
			wstestutil.WaitSignal(t, "intake finishes while barrier contends for ownership", intakeDone)
			wstestutil.WaitSignal(t, "barrier finishes after intake", barrierDone)
			ringBarrierWant(t, ls.dir, "intake", ownedRingBarrierLabel(path))
		})
	}
}

func TestLiveRingOwnershipUnavailableRetainsTools(t *testing.T) {
	for _, path := range []string{"do", "mail", "lead-mail", "whiteboard", "legacy-intake"} {
		t.Run(path, func(t *testing.T) {
			f, ls, slot := ownedRingBarrierFixture(t)
			if path == "lead-mail" {
				queueOwnedRingMail(t, f)
			}
			ls.mu.Lock()
			ls.state.RecordDoSubCall("pending", "", "doc", "", 100, 200, false)
			ls.mu.Unlock()
			slot.lease.Lock()
			slot.owned = false
			slot.lease.Unlock()
			want := []string{"pending"}
			if path == "legacy-intake" {
				f.server.setIntakeOrder(&intakeOrder{})
				if r := ownedRingIntake(f); responseIsError(r) {
					t.Fatal(doResponseText(r))
				}
				want = append(want, "intake")
			} else {
				ownedRingBarrier(t, f, path)
				if path == "do" {
					want = append(want, "do-77-1")
				}
			}
			ls.ringMu.Lock()
			retained := len(ls.unwritten)
			ls.ringMu.Unlock()
			if retained != len(want) {
				t.Fatalf("unavailable fence retained %d tools, want %d", retained, len(want))
			}
			if records := readLiveRing(t, ls.dir); len(records) != 0 {
				t.Fatalf("unowned writer appended: %+v", records)
			}
			slot.lease.Lock()
			slot.owned = true
			slot.lease.Unlock()
			ringBarrierEffect(f.server, f.keyA)
			want = append(want, string(wslive.RingWhiteboardEffects))
			ringBarrierWant(t, ls.dir, want...)
			ringBarrierEffect(f.server, f.keyA)
			ringBarrierWant(t, ls.dir, append(want, string(wslive.RingWhiteboardEffects))...)
			ls.ringMu.Lock()
			retained = len(ls.unwritten)
			ls.ringMu.Unlock()
			if retained != 0 {
				t.Fatalf("committed tools retained for duplicate retry: %d", retained)
			}
		})
	}
}
