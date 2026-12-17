package wsagent

import (
	"context"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wscred"
	"os"
	"strings"
)

func (p *EphemeralPool) startSlot(ctx context.Context, slot *ephemeralSlot, backend Backend) error {
	// Captured before Start binds anything: an InvalidateHarness that lands
	// while the process starts leaves it stale rather than silently current.
	epoch := p.currentEpoch(slot.key.harness)
	reg := builtinRegistration(slot.key.harness)
	lifecycle := reg.Lifecycle
	slot.lifecycle = lifecycle
	if pruner, ok := backend.(ephemeralStatePruner); ok {
		slot.statePruner = pruner
	} else if pruner, ok := reg.Backend.(ephemeralStatePruner); ok {
		slot.statePruner = pruner
	} else {
		slot.statePruner = nil
	}
	spec := StartSpec{
		Ephemeral:       true,
		Model:           slot.key.model,
		Effort:          slot.key.effort,
		Provider:        slot.key.provider,
		PermissionLevel: PermissionReadOnly,
		SystemPrompt:    slot.key.systemPrompt,
		Env:             environ(),
	}
	if lifecycle.EphemeralNoScratchCwd {
		// Keep in-process ephemeral slots completely off disk (no scratch mkdir).
		spec.Root = os.TempDir()
		spec.Cwd = spec.Root
	} else {
		cwd, err := p.ensureScratchCwd()
		if err != nil {
			return err
		}
		spec.Root = cwd
		spec.Cwd = cwd
	}
	if lifecycle.EphemeralIsolatedStateDir {
		ns, err := p.ensureScratchNamespace()
		if err != nil {
			return fmt.Errorf("ephemeral pool: create isolated state dir: %w", err)
		}
		stateDir, err := os.MkdirTemp(ns, "ws-ephemeral-state-*")
		if err != nil {
			return fmt.Errorf("ephemeral pool: create isolated state dir: %w", err)
		}
		slot.stateDir = stateDir
		spec.ephemeralStateDir = stateDir
	}
	// Start the long-lived process with the pool's lifetime context (p.ctx), not
	// the per-call ctx, because in-process backends bind their event loop
	// lifetime to the context passed to Start. Still honor call ctx
	// cancellation/timeout while Start is in progress.
	type startResult struct {
		proc Process
		err  error
	}
	started := make(chan startResult, 1)
	go func() {
		if slot.key.accountSlotID != "" {
			if !wscred.SupportedSlotHarness(slot.key.harness) {
				started <- startResult{err: errors.New("ephemeral pool: account_slot_unsupported")}
				return
			}
			if p.resolveAccountSlot == nil {
				started <- startResult{err: errors.New("ephemeral pool: account slot resolver is unavailable")}
				return
			}
			requested := slot.key.accountSlotID
			if slot.key.implicitDefault {
				requested = ""
			}
			configDir, err := p.resolveAccountSlot(slot.key.harness, requested)
			if err != nil {
				started <- startResult{err: err}
				return
			}
			if slot.key.accountSlotID != wscred.DefaultAccountSlotID && strings.TrimSpace(configDir) == "" {
				started <- startResult{err: errors.New("ephemeral pool: account slot config directory is empty")}
				return
			}
			spec.AccountSlotID = slot.key.accountSlotID
			spec.AccountConfigDir = configDir
		}
		if err := ctx.Err(); err != nil {
			started <- startResult{err: err}
			return
		}
		proc, err := backend.Start(p.ctx, spec)
		started <- startResult{proc: proc, err: err}
	}()
	select {
	case res := <-started:
		if res.err != nil {
			if slot.stateDir != "" {
				_ = os.RemoveAll(slot.stateDir)
				slot.stateDir = ""
			}
			return res.err
		}
		if ctx.Err() != nil {
			_ = res.proc.Close()
			if slot.stateDir != "" {
				_ = os.RemoveAll(slot.stateDir)
				slot.stateDir = ""
			}
			return ctx.Err()
		}
		slot.proc = res.proc
		slot.epoch = epoch
		slot.controls = controlsFor(res.proc)
		slot.turns = 0
		slot.tokens = 0
		slot.resets = 0
		return nil
	case <-ctx.Done():
		stateDir := slot.stateDir
		slot.stateDir = ""
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			res := <-started
			if res.proc != nil {
				_ = res.proc.Close()
			}
			if stateDir != "" {
				_ = os.RemoveAll(stateDir)
			}
		}()
		return ctx.Err()
	}
}
func (p *EphemeralPool) backendFor(harness string) (Backend, error) {
	if b, ok := p.backends[harness]; ok && b != nil {
		return b, nil
	}
	if reg := builtinRegistration(harness); reg.Backend != nil {
		return reg.Backend, nil
	}
	return nil, fmt.Errorf("ephemeral pool: unknown harness %q", harness)
}

// SupportsHarness reports from memory whether harness has a backend registered
// in this pool or the built-in registrations.
func (p *EphemeralPool) SupportsHarness(harness string) bool {
	if p == nil {
		return false
	}
	harness = strings.TrimSpace(harness)
	if harness == "" {
		return false
	}
	_, err := p.backendFor(harness)
	return err == nil
}

func (p *EphemeralPool) resolveSlotKey(spec AcquireSpec) ephemeralSlotKey {
	harness := strings.TrimSpace(spec.Harness)
	omitted := strings.TrimSpace(spec.AccountSlotID) == ""
	if !wscred.SupportedSlotHarness(harness) {
		return slotKeyFor(spec)
	}
	if omitted && p.activeAccountSlotID != nil {
		spec.AccountSlotID = p.activeAccountSlotID(harness)
	}
	// Only strict defaults need separate warm processes. Named slots always
	// require the same admission, regardless of how they were selected.
	if (omitted || spec.implicitDefault) && wscred.NormalizeAccountSlotID(spec.AccountSlotID) == wscred.DefaultAccountSlotID {
		backend, _ := p.backendFor(harness)
		a, ok := backend.(strictSlotAdmitter)
		spec.implicitDefault = ok && a.strictSlotAdmission()
		if spec.implicitDefault && p.resolveAccountSlot != nil {
			spec.AccountSlotID = wscred.DefaultAccountSlotID
		}
	}
	return slotKeyFor(spec)
}
