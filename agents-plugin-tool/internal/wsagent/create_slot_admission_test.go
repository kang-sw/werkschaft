package wsagent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Pause the first real named-slot lookup before taking the fake store's mutex.
type createSlotKeychain struct {
	fakeAgentClaudeKeychain
	entered chan struct{}
	release chan struct{}
	reads   atomic.Int32
}

func (k *createSlotKeychain) Read(service string) ([]byte, error) {
	if k.reads.Add(1) == 1 {
		close(k.entered)
		<-k.release
	}
	return k.fakeAgentClaudeKeychain.Read(service)
}

func createSlotFixture(t *testing.T) (*leadHarness, *wscred.AccountSlotRegistry, *createSlotKeychain) {
	t.Helper()
	reg, dir := compactionSlotRegistry(t, BackendClaude)
	k := &createSlotKeychain{entered: make(chan struct{}), release: make(chan struct{})}
	path := filepath.Join(dir, ".credentials.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	k.items = map[string][]byte{wscred.ClaudeKeychainServiceName(dir): raw}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(wscred.SetClaudeKeychainForTest(k))
	h := permissionHarness(t)
	h.opts.AccountSlots, h.opts.ExplicitHome = reg, t.TempDir()
	h.start()
	return h, reg, k
}

// Join both calls on failure too. A regression that holds admission during
// Read must still release the probe before joining the blocked parent writer.
func (k *createSlotKeychain) duringCreate(t *testing.T, create func() (State, error), change func() error) (State, error) {
	t.Helper()
	release := sync.OnceFunc(func() { close(k.release) })
	created := make(chan struct{})
	var st State
	var err error
	go func() {
		defer close(created)
		st, err = create()
	}()
	defer func() {
		release()
		wstestutil.WaitSignal(t, "create joined", created)
	}()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case <-k.entered:
	case <-created:
		t.Fatalf("creation returned before the named-slot probe: %v", err)
	case <-ctx.Done():
		t.Fatal("named-slot probe did not start")
	}
	changed := make(chan struct{})
	var changeErr error
	go func() {
		defer close(changed)
		changeErr = change()
	}()
	defer func() {
		release()
		wstestutil.WaitSignal(t, "writer joined", changed)
	}()
	wstestutil.WaitSignal(t, "write completed while the credential probe was blocked", changed)
	if changeErr != nil {
		t.Fatal(changeErr)
	}
	release()
	wstestutil.WaitSignal(t, "creation after credential probe", created)
	return st, err
}

func TestCreateSlotAdmissionRechecksParent(t *testing.T) {
	for _, scenario := range []string{"lower-permission", "close"} {
		t.Run(scenario, func(t *testing.T) {
			h, reg, k := createSlotFixture(t)
			h.globalProfile("permission-worker", permissionWorkerProfile)
			parent := h.lead(BackendClaude, LeadOptions{PermissionLevel: PermissionWorkdirWrite})
			if err := reg.SetActive(BackendClaude, "slot-next"); err != nil {
				t.Fatal(err)
			}
			child, err := k.duringCreate(t, func() (State, error) {
				return h.runner.Spawn(SpawnSpec{
					Profile: "permission-worker", Root: h.root, Prompt: "work",
					Parent: &ParentRef{Kind: ParentLead, ReplyID: parent.ID},
				})
			}, func() error {
				if scenario == "close" {
					_, err := h.runner.CloseConversation(parent.ID)
					return err
				}
				_, err := h.runner.SetPermissionLevel(parent.ID, PermissionReadOnly)
				return err
			})
			if scenario == "close" {
				if !errors.Is(err, errClosed) {
					t.Errorf("spawn after closure = %v, want errClosed", err)
				}
			} else {
				var refusal *admissionRefusal
				if !errors.As(err, &refusal) || !strings.Contains(refusal.Error(), "authority workdir-write is above the parent's current level read-only") {
					t.Errorf("spawn after permission downgrade = %v, want read-only ceiling refusal", err)
				}
			}
			if states := h.runner.List(); child.ID != "" || len(states) != 1 || states[0].ID != parent.ID {
				t.Errorf("refused spawn returned %q and left %d conversations", child.ID, len(states))
			}
			if h.holders.opCount("spawn ") != 0 || h.holders.opCount("launch ") != 0 {
				t.Errorf("refused spawn reached a holder: %v", h.holders.opList())
			}
		})
	}
}

func TestCreateSlotAdmissionRechecksRegistry(t *testing.T) {
	for _, scenario := range []string{"active-changed", "active-unauthenticated", "unrelated-write"} {
		t.Run(scenario, func(t *testing.T) {
			h, reg, k := createSlotFixture(t)
			other := t.TempDir()
			if scenario != "active-unauthenticated" {
				writeTestClaudeAuth(t, other, "other")
			}
			if _, err := reg.AddSlot(wscred.AccountSlot{Harness: BackendClaude, ID: "other", ConfigDir: other}); err != nil {
				t.Fatal(err)
			}
			if err := reg.SetActive(BackendClaude, "slot-next"); err != nil {
				t.Fatal(err)
			}
			before := reg.Revision()
			_, oldActiveRev := reg.ActiveSlotState(BackendClaude)
			// CreateLead does not launch. A second lookup here can only come
			// from creation retrying, never from the process startup check.
			st, err := k.duringCreate(t, func() (State, error) {
				return h.runner.CreateLead(BackendClaude, h.root, LeadOptions{})
			}, func() error {
				if scenario == "unrelated-write" {
					return reg.UpdateSlotLabel(BackendClaude, "other", "unrelated")
				}
				return reg.SetActive(BackendClaude, "other")
			})
			if scenario == "active-unauthenticated" {
				if err == nil || err.Error() != claudeSlotUnauthenticated || st.ID != "" || len(h.runner.List()) != 0 {
					t.Fatalf("stale credentials admitted new selection: id=%q err=%v", st.ID, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			id, activeRev := reg.ActiveSlotState(BackendClaude)
			if reg.Revision() <= before || reg.Revision() == activeRev {
				t.Fatalf("expected a distinct registry write, revision %d -> %d, activeRev %d", before, reg.Revision(), activeRev)
			}
			if scenario == "unrelated-write" {
				if activeRev != oldActiveRev || id != "slot-next" || k.reads.Load() != 2 {
					t.Errorf("unrelated write: slot %q revision %d, reads %d, want slot-next at %d and two reads", id, activeRev, k.reads.Load(), oldActiveRev)
				}
			} else if id != "other" || activeRev <= oldActiveRev {
				t.Errorf("active selection did not change: %q at %d", id, activeRev)
			}
			assertRevisionFailoverSlot(t, h.runner.conv(st.ID), id, "", activeRev)
			if rec := h.record(st.ID); rec.AccountSlotID != id || rec.AccountSlotRev != activeRev {
				t.Fatalf("stored %q at %d, want %q at active revision %d", rec.AccountSlotID, rec.AccountSlotRev, id, activeRev)
			}
		})
	}
}
