package holderhub

import (
	"context"
	"errors"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func requireUnknownStop(t *testing.T, err error, incomplete bool) {
	t.Helper()
	if !errors.Is(err, wsholder.ErrUnknownHolder) || errors.Is(err, wsholder.ErrUnknownHolderIncomplete) != incomplete || errors.Is(err, wsholder.ErrDetached) {
		t.Fatalf("Stop unknown (incomplete=%v): %v", incomplete, err)
	}
}

func TestPTYStopAbsentAndRepeated(t *testing.T) {
	h, _, processes, _, exits := ptyHub(t)
	requireUnknownStop(t, h.Stop("gp-absent"), false)
	h.mu.Lock()
	h.incomplete = true
	h.mu.Unlock()
	requireUnknownStop(t, h.Stop("gp-absent"), true)
	h.mu.Lock()
	h.incomplete = false
	h.mu.Unlock()
	id := launchPTY(t, h, "terminal")
	spawnPTY(t, h, id)
	<-processes
	if err := h.Stop(id); err != nil {
		t.Fatal(err)
	}
	requireUnknownStop(t, h.Stop(id), false)
	if exits.Load() != 0 {
		t.Fatal("PTY Stop called Core OnExit")
	}
	// Consumer operations retain their independent loss contract.
	for _, op := range []func() error{
		func() error { return h.Input(id, nil, false) },
		func() error { return h.Resize(id, 24, 80) },
		func() error { return h.ReplayFrom(id, 0) },
		func() error { _, err := h.Spawn(id, wsholder.SpawnSpec{}); return err },
	} {
		if err := op(); !errors.Is(err, wsholder.ErrDetached) {
			t.Fatalf("retired consumer: %v", err)
		}
	}
}

func TestPTYStopMissingServiceResult(t *testing.T) {
	for _, code := range []string{"not_found", "result_expired"} {
		t.Run(code, func(t *testing.T) {
			// Reuse the authenticated service fixture with a one-result PTY
			// retention bound. No runtime internals or wall-clock expiry.
			h, _, c, g, processes, _ := fixture(t, nil, func(o *core.Options) {
				o.Endpoint.Kind = "pty"
				o.Limits.TerminalEntries = 1
			})
			h.mu.Lock()
			g.record.Kind = "pty"
			h.mu.Unlock()
			ctx := context.Background()
			raw := c.Endpoint().ID + ":999999"
			st := core.Status{ChildID: raw, State: "running", AttachmentEpoch: 1}
			if code == "result_expired" {
				var err error
				raw, err = c.Reserve(ctx)
				if err != nil {
					t.Fatal(err)
				}
				st, err = c.Spawn(ctx, core.SpawnSpec{ChildID: raw, Kind: "terminal", Argv: []string{"fixture"}, Env: []string{}, Cwd: t.TempDir(), Mode: "pty", Rows: 24, Cols: 80})
				if err != nil {
					t.Fatal(err)
				}
				p := <-processes
				p.finish()
				wstestutil.Wait(t, "first service exit", func() (bool, string) {
					v, err := c.Status(ctx, raw)
					return err == nil && v.State == "exited", v.State
				})
				if err := c.Ack(ctx, raw); err != nil {
					t.Fatal(err)
				}
				next, err := c.Reserve(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := c.Spawn(ctx, core.SpawnSpec{ChildID: next, Kind: "terminal", Argv: []string{"fixture"}, Env: []string{}, Cwd: t.TempDir(), Mode: "pty", Rows: 24, Cols: 80}); err != nil {
					t.Fatal(err)
				}
				(<-processes).finish()
				wstestutil.Wait(t, "acked result evicted", func() (bool, string) {
					_, err := c.Status(ctx, raw)
					var protocol *core.Error
					return errors.As(err, &protocol) && protocol.Code == code, ""
				})
			}
			_, err := c.Status(ctx, raw)
			var protocol *core.Error
			if !errors.As(err, &protocol) || protocol.Code != code {
				t.Fatalf("fixture missing result: %v", err)
			}
			h.mu.Lock()
			e := h.newEntryLocked(g, st)
			h.incomplete = true
			h.mu.Unlock()
			requireUnknownStop(t, h.Stop(e.id), true)
			if entryOf(h, e.id) != e {
				t.Fatal("incomplete inventory retired stale entry")
			}
			h.mu.Lock()
			h.incomplete = false
			h.mu.Unlock()
			// A refusal from an older connection cannot retire current ownership.
			requireUnknownStop(t, h.stopError(e.id, e, &core.Client{}, err), true)
			if entryOf(h, e.id) != e {
				t.Fatal("old connection retired entry")
			}
			requireUnknownStop(t, h.Stop(e.id), false)
			wstestutil.WaitSignal(t, "missing result worker retired", e.workerDone)
			if entryOf(h, e.id) != nil {
				t.Fatal("complete inventory retained missing result")
			}
			requireUnknownStop(t, h.Stop(e.id), false)
		})
	}
}
