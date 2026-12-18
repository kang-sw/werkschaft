package wsagent

import (
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The hook runs only after LaunchShard has returned a successful reservation.
// It precedes the fake host's Spawn, so rejection cannot have admitted a child.
type admissionShardHost struct {
	*strictCredGenShardHost
	onSpawn  func(string, int) error
	mu       sync.Mutex
	attempts int
}

func (s *admissionShardHost) Spawn(id string, spec wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	s.mu.Lock()
	s.attempts++
	n := s.attempts
	s.mu.Unlock()
	if err := s.onSpawn(id, n); err != nil {
		return wsholder.ChildStatus{}, err
	}
	return s.strictCredGenShardHost.Spawn(id, spec)
}

func TestAgyShardSignInAfterReservation(t *testing.T) {
	slot := "signin-after-reservation"
	reserved, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var host *admissionShardHost
	var rejected string
	h, base, strict := setupAgySlotHarness(t, slot, func(opts *Options) {
		host = &admissionShardHost{strictCredGenShardHost: opts.Holders.(*strictCredGenShardHost)}
		host.onSpawn = func(id string, n int) error {
			if n != 2 {
				return nil
			}
			rejected = id
			close(reserved)
			wstestutil.WaitSignal(t, "release reserved spawn", release)
			return &wsholdergo.Error{Code: "draining", PreAdmission: true}
		}
		opts.Holders = host
	})
	t.Cleanup(unblock)
	sibling := h.lead(BackendAgy, LeadOptions{AccountSlotID: slot})
	h.send(sibling.ID, "keep sibling live")
	siblingHolder := h.holder(sibling.ID)
	wstestutil.Wait(t, "sibling prompt", func() (bool, string) {
		n := len(agyPromptIDs(h, siblingHolder))
		return n == 1, fmt.Sprint(n)
	})
	siblingRec := h.record(sibling.ID)

	queued := h.lead(BackendAgy, LeadOptions{AccountSlotID: slot})
	if _, err := h.runner.Send(queued.ID, "start after reservation"); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "successful reservation before Spawn", reserved)
	launches := base.launches()
	if len(launches) != 2 || launches[0].key != launches[1].key {
		t.Fatalf("reserved keys must share sibling generation: %+v", launches)
	}
	h.runner.holders.mu.Lock()
	reservedBinding := h.runner.holders.procs[rejected]
	liveSiblingBinding := h.runner.holders.procs[siblingHolder]
	h.runner.holders.mu.Unlock()
	if reservedBinding == nil || liveSiblingBinding == nil || reservedBinding == liveSiblingBinding {
		t.Fatalf("reservation bindings: reserved=%p sibling=%p", reservedBinding, liveSiblingBinding)
	}
	h.runner.AccountSignedIn(BackendAgy, slot)
	if gen := h.runner.slotCredGen(BackendAgy, slot); gen != 1 {
		t.Fatalf("generation=%d", gen)
	}
	strict.mu.Lock()
	floor := strict.floorBySlot[[2]string{BackendAgy, slot}]
	strict.mu.Unlock()
	if floor != 1 {
		t.Fatalf("drained floor=%d", floor)
	}
	unblock()
	replacement := h.holder(queued.ID)
	wstestutil.Wait(t, "replacement prompt", func() (bool, string) {
		n := len(agyPromptIDs(h, replacement))
		return n == 1, fmt.Sprint(n)
	})
	keys := strict.launchedKeys()
	if len(keys) != 3 || keys[2].CredGen != 1 || keys[2].Slot != slot {
		t.Fatalf("replacement keys=%+v", keys)
	}
	if replacement == rejected || replacement == siblingHolder {
		t.Fatalf("replacement=%s rejected=%s sibling=%s", replacement, rejected, siblingHolder)
	}
	if rec := h.record(queued.ID); rec.HolderID != replacement || rec.HostPID == 0 || rec.HostPID == siblingRec.HostPID {
		t.Fatalf("replacement record=%+v", rec)
	}
	h.runner.holders.mu.Lock()
	oldBinding := h.runner.holders.procs[rejected]
	newBinding := h.runner.holders.procs[replacement]
	siblingBinding := h.runner.holders.procs[siblingHolder]
	h.runner.holders.mu.Unlock()
	if oldBinding != nil || newBinding == nil || siblingBinding == nil || newBinding == siblingBinding {
		t.Fatalf("bindings: rejected=%p replacement=%p sibling=%p", oldBinding, newBinding, siblingBinding)
	}
	if rec := h.record(sibling.ID); rec.HolderID != siblingHolder || rec.HostPID != siblingRec.HostPID {
		t.Fatalf("sibling changed: %+v", rec)
	}
	if n := base.opCount("stop " + siblingHolder); n != 0 {
		t.Fatalf("sibling stopped %d times", n)
	}
	settleAgyPrompt(t, h, base, sibling.ID, siblingHolder, 1)
	settleAgyPrompt(t, h, base, queued.ID, replacement, 1)
	h.send(sibling.ID, "sibling continues on old generation")
	settleAgyPrompt(t, h, base, sibling.ID, siblingHolder, 2)
}

func TestAgyShardAdmissionTerminalAndBounded(t *testing.T) {
	refusal := func() error { return &wsholdergo.Error{Code: "draining", PreAdmission: true} }
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"uncertain", &wsholdergo.Error{Code: "draining", PreAdmission: true, Uncertain: true}, 1},
		{"not_pre_admission", &wsholdergo.Error{Code: "draining"}, 1},
		{"other_code", &wsholdergo.Error{Code: "busy", PreAdmission: true}, 1},
		{"ordinary", errors.New("spawn failed"), 1},
		{"shutdown", errors.Join(refusal(), wsholder.ErrStopping), 1},
		{"bounded", refusal(), 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := newShardFakeHolders(t)
			host := &admissionShardHost{strictCredGenShardHost: newStrictCredGenShardHost(base)}
			host.onSpawn = func(string, int) error { return tc.err }
			table := &holderTable{}
			key := wsholder.ShardKey{Harness: BackendAgy, Slot: "terminal"}
			child := &holderChild{host: host, table: table, shardKey: &key}
			p := &streamProcess{}
			err := child.start(p, exec.Command("agy-test"))
			if !errors.Is(err, tc.err) {
				t.Fatalf("start=%v want %v", err, tc.err)
			}
			if host.attempts != tc.want || len(base.launches()) != tc.want {
				t.Fatalf("attempts=%d launches=%d want=%d", host.attempts, len(base.launches()), tc.want)
			}
			table.mu.Lock()
			bindings := len(table.procs)
			table.mu.Unlock()
			if bindings != 0 {
				t.Fatalf("rejected bindings=%d", bindings)
			}
		})
	}
}

// Shutdown can begin during the definite refusal; it must fence the next
// reservation even though the refusal itself would otherwise permit retry.
func TestAgyShardAdmissionShutdownBeforeRetry(t *testing.T) {
	base := newShardFakeHolders(t)
	host := &admissionShardHost{strictCredGenShardHost: newStrictCredGenShardHost(base)}
	stopping := false
	host.onSpawn = func(string, int) error {
		stopping = true
		return &wsholdergo.Error{Code: "draining", PreAdmission: true}
	}
	key := wsholder.ShardKey{Harness: BackendAgy, Slot: "shutdown-before-retry"}
	child := &holderChild{host: host, table: &holderTable{}, shardKey: &key,
		shardStartErr: func() error {
			if stopping {
				return errRunnerStopping
			}
			return nil
		},
	}
	p := &streamProcess{}
	err := child.start(p, exec.Command("agy-test"))
	if !errors.Is(err, errRunnerStopping) || host.attempts != 1 || len(base.launches()) != 1 {
		t.Fatalf("start=%v attempts=%d launches=%d", err, host.attempts, len(base.launches()))
	}
	if len(child.table.procs) != 0 {
		t.Fatal("shutdown retained rejected binding")
	}
}
