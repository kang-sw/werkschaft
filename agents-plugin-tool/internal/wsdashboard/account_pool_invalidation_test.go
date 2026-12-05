package wsdashboard_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Exercise StartDaemon's production callback wiring with a real pool. Explicit
// default-slot requests keep the key unchanged across the switch, so a changed
// active-slot key cannot conceal a missing invalidation callback.
func TestAccountPoolUsageProbeKeepsWarmWorkers(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a disk-backed daemon and a usage probe subprocess")
	}
	t.Setenv("WS_TEST_AGY_POOL_PROBE", "1")
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprintf("missing_executable=%t", missing), func(t *testing.T) {
			slots := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), wscred.AccountSlotsFileName))
			t.Cleanup(slots.Close)
			if _, err := slots.AddSlot(wscred.AccountSlot{ID: "work", Harness: "codex", ConfigDir: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			backend := &accountPoolBackend{}
			pool := wsagent.NewEphemeralPool(wsagent.EphemeralPoolOptions{
				Backends:    map[string]wsagent.Backend{"claude": backend, "codex": backend, "agy": backend},
				ScratchRoot: t.TempDir(), SweepInterval: -1,
				ResolveAccountSlot: func(_, _ string) (string, error) { return "", nil },
			})
			t.Cleanup(func() { _ = pool.Close() })
			var invalidations, resolves atomic.Int32
			d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
				Dir: t.TempDir(), Home: t.TempDir(), AccountSlots: slots,
				AccountChanged: func() { invalidations.Add(1); pool.InvalidateHarness("") },
				AgyCommand: func() (string, []string, error) {
					resolves.Add(1)
					if missing {
						return "", nil, os.ErrNotExist
					}
					prog, err := os.Executable()
					return prog, []string{"-test.run=^TestPlanUsageAgyPoolProbeHelper$", "--"}, err
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			executeAll := func() {
				t.Helper()
				for _, harness := range []string{"claude", "codex", "agy"} {
					_, err := pool.Execute(context.Background(), wsagent.EphemeralRequest{
						Acquire: wsagent.AcquireSpec{Harness: harness, AccountSlotID: wscred.DefaultAccountSlotID, Mode: wsagent.BoundedRotation},
						Prompt:  "warm turn",
					})
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			executeAll()
			probes := 1
			if missing {
				probes = 2 // No executable means no debounce; every popover open probes.
			}
			for i := 0; i < probes; i++ {
				revision, status, groups := wsdashboard.CompleteAccountUsageProbeForTest(t, d)
				if resolves.Load() != int32(i+1) || revision != 1 {
					t.Fatalf("probe completion: resolves=%d revision delta=%d", resolves.Load(), revision)
				}
				if !missing && (status != "" || groups != 2) {
					t.Fatalf("AGY probe status = %q, groups = %d", status, groups)
				}
				executeAll()
				if backend.starts.Load() != 3 || backend.closes.Load() != 0 || invalidations.Load() != 0 {
					t.Fatalf("probe retired warm workers: starts=%d closes=%d invalidations=%d", backend.starts.Load(), backend.closes.Load(), invalidations.Load())
				}
			}
			if err := slots.SetActive("codex", "work"); err != nil {
				t.Fatal(err)
			}
			if invalidations.Load() != 1 || backend.closes.Load() != 3 {
				t.Fatal("real slot switch did not invalidate all warm harnesses")
			}
			executeAll()
			if backend.starts.Load() != 6 {
				t.Fatal("slot switch reused stale workers")
			}
		})
	}
}

func TestPlanUsageAgyPoolProbeHelper(t *testing.T) {
	if os.Getenv("WS_TEST_AGY_POOL_PROBE") != "1" {
		return
	}
	fmt.Fprint(os.Stdout, `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Claude and GPT models","buckets":[{"name":"weekly","window":"weekly","remaining_fraction":0.65,"reset_time":"2099-01-07T00:00:00Z"}]},{"name":"Gemini Models","buckets":[{"name":"5h","window":"5h","remaining_fraction":0.80,"reset_time":"2099-01-01T00:00:00Z"}]}]}}}`)
	os.Exit(0)
}

type accountPoolBackend struct{ starts, closes atomic.Int32 }

func (b *accountPoolBackend) Start(context.Context, wsagent.StartSpec) (wsagent.Process, error) {
	b.starts.Add(1)
	return &accountPoolProcess{backend: b, events: make(chan wsagent.Event, 1)}, nil
}

type accountPoolProcess struct {
	backend *accountPoolBackend
	events  chan wsagent.Event
	once    sync.Once
}

func (p *accountPoolProcess) Events() <-chan wsagent.Event { return p.events }
func (p *accountPoolProcess) Send(string) error {
	p.events <- wsagent.Event{TurnEnd: true}
	return nil
}
func (p *accountPoolProcess) Interrupt() error       { return nil }
func (p *accountPoolProcess) SetModel(string) error  { return nil }
func (p *accountPoolProcess) SetEffort(string) error { return nil }
func (p *accountPoolProcess) Close() error {
	p.once.Do(func() { close(p.events); p.backend.closes.Add(1) })
	return nil
}
