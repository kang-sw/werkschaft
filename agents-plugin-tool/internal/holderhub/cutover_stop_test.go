package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// writeCutoverStopDeadRecord publishes a validated record for a holder
// process that cannot exist (PID 2147483647, closed port 1), so discovery
// proves death from OS identity instead of probing a plausible live PID.
func writeCutoverStopDeadRecord(t *testing.T, root, idDigit, hashDigit string) string {
	t.Helper()
	restartSafe := false
	record := core.Record{
		Schema: 1, ID: strings.Repeat(idDigit, 32), PID: 2147483647, Port: 1,
		Token: strings.Repeat("a", 64), Kind: "core", ProtocolVersion: core.ProtocolVersion,
		BinaryHash: strings.Repeat(hashDigit, 64),
		StartedAt:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano),
		StartTicks: 1, RestartSafe: &restartSafe,
	}
	if err := record.Validate(record.Generation() + ".json"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "holders-go")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, record.Generation()+".json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStopPriorMinorHoldersArgumentsAndCanceledContext(t *testing.T) {
	if err := StopPriorMinorHolders(context.Background(), ""); err == nil {
		t.Fatal("empty dashboard directory accepted")
	}

	state := t.TempDir()
	if err := StopPriorMinorHolders(nil, state); err != nil {
		t.Fatalf("nil context over empty namespaces: %v", err)
	}

	deadPath := writeCutoverStopDeadRecord(t, state, "e", "9")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := StopPriorMinorHolders(ctx, state)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stop = %v, want context canceled", err)
	}
	if _, statErr := os.Stat(deadPath); statErr != nil {
		t.Fatalf("canceled stop touched holder record: %v", statErr)
	}
}

func TestStopPriorMinorHoldersDeadOnlyReclamation(t *testing.T) {
	t.Run("dead record is reclaimed", func(t *testing.T) {
		state := t.TempDir()
		deadPath := writeCutoverStopDeadRecord(t, state, "e", "9")
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if err := StopPriorMinorHolders(ctx, state); err != nil {
			t.Fatalf("dead-only stop: %v", err)
		}
		if _, err := os.Stat(deadPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("dead record remains after stop: %v", err)
		}
	})

	t.Run("dead sibling reclaimed while idle live holder retires", func(t *testing.T) {
		state := t.TempDir()
		deadPath := writeCutoverStopDeadRecord(t, state, "e", "9")
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if err := StopPriorMinorHolders(ctx, state); err != nil {
			t.Fatalf("mixed dead and idle stop: %v", err)
		}
		if _, err := os.Stat(deadPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("dead record remains after mixed stop: %v", err)
		}
		if _, err := os.Stat(holder.recordPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("idle holder record remains after stop: %v", err)
		}
	})

	t.Run("unsupported record is preserved", func(t *testing.T) {
		state := t.TempDir()
		path := writeCutoverStopDeadRecord(t, state, "e", "9")
		broken := []byte("{broken\n")
		if err := os.WriteFile(path, broken, 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		err := StopPriorMinorHolders(ctx, state)
		holderPreflightRequireError(t, err, "unsupported or unreadable")
		if errors.Is(err, ErrCutoverHoldersActive) {
			t.Fatalf("unsupported record classified as active holders: %v", err)
		}
		got, readErr := os.ReadFile(path)
		if readErr != nil || string(got) != string(broken) {
			t.Fatalf("unsupported record changed: %q (%v)", got, readErr)
		}
	})
}

func TestValidateHolderClientLifecycleClassification(t *testing.T) {
	state := t.TempDir()
	holder := startHolderPreflightService(t, state, "c", "d", "core")
	client := holderPreflightDial(t, holder.svc)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	if err := ValidateHolderClient(ctx, nil); err == nil || !strings.Contains(err.Error(), "nil") {
		t.Fatalf("nil client validation = %v, want nil-client error", err)
	}
	canceled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if err := ValidateHolderClient(canceled, client); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled validation = %v, want context canceled", err)
	}
	if err := ValidateHolderClient(ctx, client); err != nil {
		t.Fatalf("empty holder validation: %v", err)
	}

	raw := holderPreflightSpawn(t, client, "core")
	holderPreflightWaitStatus(t, client, raw, "running", false)
	before := holderPreflightTree(t, state)
	if err := ValidateHolderClient(ctx, client); !errors.Is(err, ErrCutoverHoldersActive) {
		t.Fatalf("running validation = %v, want holders-active", err)
	}
	if after := holderPreflightTree(t, state); len(before) != len(after) {
		t.Fatalf("validation changed the holder namespace tree")
	}

	holder.finishAll()
	holderPreflightWaitStatus(t, client, raw, "exited", false)
	if err := ValidateHolderClient(ctx, client); !errors.Is(err, ErrCutoverHoldersActive) {
		t.Fatalf("unacked validation = %v, want holders-active", err)
	}

	if err := client.Ack(ctx, raw); err != nil {
		t.Fatal(err)
	}
	holderPreflightWaitStatus(t, client, raw, "exited", true)
	if err := ValidateHolderClient(ctx, client); err != nil {
		t.Fatalf("acked validation: %v", err)
	}
}

func TestStopPriorMinorHoldersRunningOrphanRefusalIsRecoverable(t *testing.T) {
	state := t.TempDir()
	holder := startHolderPreflightService(t, state, "c", "d", "core")

	spawner := holderPreflightDial(t, holder.svc)
	raw := holderPreflightSpawn(t, spawner, "core")
	holderPreflightWaitStatus(t, spawner, raw, "running", false)
	// Closing the spawner connection orphans the child: it stays running
	// with no consuming connection, so the stop routine may orphan-stop it.
	if err := spawner.Close(); err != nil {
		t.Fatal(err)
	}
	observer := holderPreflightDial(t, holder.svc)

	runCtx, runCancel := wstestutil.WaitContext(t)
	defer runCancel()
	ctx, cancel := context.WithCancel(runCtx)
	defer cancel()
	done := make(chan struct{})
	var stopErr error
	go func() {
		defer close(done)
		stopErr = StopPriorMinorHolders(ctx, state)
	}()

	// The exit observed here was produced by the stop routine itself.
	holderPreflightWaitStatus(t, observer, raw, "exited", false)
	if _, err := os.Stat(holder.recordPath); err != nil {
		t.Fatalf("holder retired before any original-consumer Ack: %v", err)
	}

	cancel()
	wstestutil.WaitSignal(t, "cutover stop returned after cancellation", done)
	if !errors.Is(stopErr, context.Canceled) {
		t.Fatalf("canceled stop = %v, want context canceled", stopErr)
	}
	if _, err := os.Stat(holder.recordPath); err != nil {
		t.Fatalf("canceled stop retired the holder: %v", err)
	}
	holderPreflightWaitStatus(t, observer, raw, "exited", false)

	// The preserved exit remains settleable: once the observing owner
	// Acks it, a fresh stop attempt may retire the now-idle holder.
	ackCtx, ackCancel := wstestutil.WaitContext(t)
	defer ackCancel()
	if err := observer.Ack(ackCtx, raw); err != nil {
		t.Fatal(err)
	}
	holderPreflightWaitStatus(t, observer, raw, "exited", true)
	if err := StopPriorMinorHolders(ackCtx, state); err != nil {
		t.Fatalf("retry stop after Ack: %v", err)
	}
	if _, err := os.Stat(holder.recordPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("holder record remains after retry stop: %v", err)
	}
}

func TestStopPriorMinorChildAckedClassification(t *testing.T) {
	for _, tc := range []struct {
		state string
		acked bool
		want  bool
		known bool
	}{
		{"exited", true, true, true},
		{"exited", false, false, true},
		{"pending", false, false, true},
		{"pending", true, false, true},
		{"running", false, false, true},
		{"cleanup_pending", false, false, true},
		{"reserved", false, false, true},
		{"", false, false, false},
		{"gone", true, false, false},
	} {
		acked, known := cutoverChildAcked(core.Status{State: tc.state, Acked: tc.acked})
		if acked != tc.want || known != tc.known {
			t.Errorf("cutoverChildAcked(%q, %v) = (%v, %v), want (%v, %v)",
				tc.state, tc.acked, acked, known, tc.want, tc.known)
		}
	}

	if got := nextCutoverStopPollInterval(100 * time.Millisecond); got != 200*time.Millisecond {
		t.Fatalf("poll backoff = %v, want 200ms", got)
	}
	if got := nextCutoverStopPollInterval(600 * time.Millisecond); got != time.Second {
		t.Fatalf("poll backoff cap = %v, want 1s", got)
	}
	if got := nextCutoverStopPollInterval(2 * time.Second); got != time.Second {
		t.Fatalf("poll backoff clamp = %v, want 1s", got)
	}
}

// stubCutoverProcessExited swaps the OS death seam for one test.
func stubCutoverProcessExited(t *testing.T, fn func(int) (bool, error)) {
	t.Helper()
	prev := cutoverProcessExited
	cutoverProcessExited = fn
	t.Cleanup(func() { cutoverProcessExited = prev })
}

// stubCutoverTerminate swaps the verified-termination seam for one test
// and returns a call counter reader.
func stubCutoverTerminate(t *testing.T, fn func(core.DiscoveryOptions, core.Record) error) func() int {
	t.Helper()
	prev := cutoverTerminateVerifiedHolder
	var calls atomic.Int32
	cutoverTerminateVerifiedHolder = func(ctx context.Context, o core.DiscoveryOptions, record core.Record) error {
		calls.Add(1)
		return fn(o, record)
	}
	t.Cleanup(func() { cutoverTerminateVerifiedHolder = prev })
	return func() int { return int(calls.Load()) }
}

// stubCutoverAckWait shrinks the production Ack-wait bound for stall tests.
func stubCutoverAckWait(t *testing.T, d time.Duration) {
	t.Helper()
	prev := cutoverStopAckWait
	cutoverStopAckWait = d
	t.Cleanup(func() { cutoverStopAckWait = prev })
}

func finishHolderPreflightProc(t *testing.T, h *holderPreflightService, index int) {
	t.Helper()
	h.mu.Lock()
	if index >= len(h.procs) {
		h.mu.Unlock()
		t.Fatalf("holder proc %d missing (have %d)", index, len(h.procs))
	}
	p := h.procs[index]
	h.mu.Unlock()
	p.finish()
}

// spawnCutoverOrphanExited spawns a child on a short-lived connection,
// closes that connection so no consumer holds it, finishes the process,
// and returns its ID once it is exited-unacked.
func spawnCutoverOrphanExited(t *testing.T, holder *holderPreflightService, observer *core.Client) string {
	t.Helper()
	spawner := holderPreflightDial(t, holder.svc)
	raw := holderPreflightSpawn(t, spawner, "core")
	holderPreflightWaitStatus(t, spawner, raw, "running", false)
	if err := spawner.Close(); err != nil {
		t.Fatal(err)
	}
	holder.mu.Lock()
	index := len(holder.procs) - 1
	holder.mu.Unlock()
	finishHolderPreflightProc(t, holder, index)
	holderPreflightWaitStatus(t, observer, raw, "exited", false)
	return raw
}

func TestCutoverOwnerProofValidation(t *testing.T) {
	hash := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name  string
		proof DeadOwnerProof
		want  bool
	}{
		{"valid 0.55.12", DeadOwnerProof{PID: 123, Version: "0.55.12", ContentHash: hash}, true},
		{"valid patch zero", DeadOwnerProof{PID: 1, Version: "0.55.0", ContentHash: hash}, true},
		{"valid max pid", DeadOwnerProof{PID: 4294967295, Version: "0.55.9", ContentHash: hash}, true},
		{"pid zero", DeadOwnerProof{PID: 0, Version: "0.55.12", ContentHash: hash}, false},
		{"pid negative", DeadOwnerProof{PID: -1, Version: "0.55.12", ContentHash: hash}, false},
		{"pid beyond uint32", DeadOwnerProof{PID: 4294967296, Version: "0.55.12", ContentHash: hash}, false},
		{"version 0.56", DeadOwnerProof{PID: 123, Version: "0.56.0", ContentHash: hash}, false},
		{"version 0.54", DeadOwnerProof{PID: 123, Version: "0.54.9", ContentHash: hash}, false},
		{"version missing patch", DeadOwnerProof{PID: 123, Version: "0.55", ContentHash: hash}, false},
		{"version prerelease", DeadOwnerProof{PID: 123, Version: "0.55.12-dev", ContentHash: hash}, false},
		{"version v prefix", DeadOwnerProof{PID: 123, Version: "v0.55.12", ContentHash: hash}, false},
		{"version leading zero patch", DeadOwnerProof{PID: 123, Version: "0.55.09", ContentHash: hash}, false},
		{"version empty", DeadOwnerProof{PID: 123, Version: "", ContentHash: hash}, false},
		{"hash uppercase", DeadOwnerProof{PID: 123, Version: "0.55.12", ContentHash: strings.Repeat("A", 64)}, false},
		{"hash short", DeadOwnerProof{PID: 123, Version: "0.55.12", ContentHash: strings.Repeat("a", 63)}, false},
		{"hash nonhex", DeadOwnerProof{PID: 123, Version: "0.55.12", ContentHash: strings.Repeat("g", 64)}, false},
		{"hash mixed digits", DeadOwnerProof{PID: 123, Version: "0.55.12", ContentHash: strings.Repeat("0123456789abcdef", 4)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateDeadOwnerProof(tc.proof)
			if tc.want && err != nil {
				t.Fatalf("ValidateDeadOwnerProof(%+v) = %v, want nil", tc.proof, err)
			}
			if !tc.want && err == nil {
				t.Fatalf("ValidateDeadOwnerProof(%+v) = nil, want error", tc.proof)
			}
		})
	}
}

// TestValidateDeadOwnerProofForCandidateSuffixes pins the candidate-side
// suffix contract: a valid prerelease and/or build suffix on the
// candidate (validated like wsdashboard's parseVersion) resolves to the
// same prior minor as the bare release, while the dead-owner proof
// itself stays strict and bare. Pure format checks only — no process
// probing, signalling, or waiting.
func TestValidateDeadOwnerProofForCandidateSuffixes(t *testing.T) {
	hash := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name      string
		proof     string // dead-owner proof version; must stay bare canonical
		candidate string
		want      bool
	}{
		// Bare candidates keep their prior behaviour.
		{"bare candidate", "0.55.12", "0.56.0", true},
		{"bare next minor candidate", "0.56.3", "0.57.0", true},
		// Valid candidate suffixes resolve to the same prior minor.
		{"candidate prerelease dev", "0.55.12", "0.56.0-dev", true},
		{"candidate prerelease dotted", "0.55.0", "0.56.1-canary.1", true},
		{"candidate build metadata", "0.55.9", "0.56.0+build.42", true},
		{"candidate combined prerelease and build", "0.55.2", "0.56.2-rc.1+build.42", true},
		{"candidate prerelease hyphen identifier", "0.55.1", "0.56.0-dev-1", true},
		{"next minor prerelease candidate", "0.56.3", "0.57.0-dev", true},
		{"next minor combined candidate", "0.56.0", "0.57.1-canary.1+build.7", true},
		{"other major prerelease candidate", "1.55.0", "1.56.0-dev", true},
		// Malformed candidate suffixes fail closed.
		{"candidate empty prerelease", "0.55.12", "0.56.0-", false},
		{"candidate empty build", "0.55.12", "0.56.0+", false},
		{"candidate empty build after prerelease", "0.55.12", "0.56.0-dev+", false},
		{"candidate empty prerelease before build", "0.55.12", "0.56.0-+build.1", false},
		{"candidate prerelease empty identifier", "0.55.12", "0.56.0-dev..1", false},
		{"candidate build empty identifier", "0.55.12", "0.56.0+build..1", false},
		{"candidate prerelease illegal underscore", "0.55.12", "0.56.0-dev_1", false},
		{"candidate prerelease illegal space", "0.55.12", "0.56.0-dev 1", false},
		{"candidate second plus in build", "0.55.12", "0.56.0+build+more", false},
		// The numeric candidate core stays canonical behind a suffix.
		{"candidate leading zero minor with suffix", "0.55.12", "0.056.0-dev", false},
		{"candidate leading zero patch with suffix", "0.55.12", "0.56.00-dev", false},
		{"candidate v prefix with suffix", "0.55.12", "v0.56.0-dev", false},
		{"candidate missing patch with suffix", "0.55.12", "0.56-dev", false},
		{"candidate zero minor with prerelease", "0.55.12", "0.0.1-dev", false},
		{"candidate zero minor with build", "0.55.12", "1.0.0+build.1", false},
		// The proof must remain the minor immediately below the candidate.
		{"proof is candidate minor itself", "0.56.0", "0.56.0-dev", false},
		{"proof two minors below", "0.54.9", "0.56.1-canary.1", false},
		{"proof below next minor candidate", "0.55.9", "0.57.0-dev", false},
		{"proof wrong major", "1.55.0", "0.56.0+build.42", false},
		{"proof leading zero patch", "0.55.09", "0.56.0-dev", false},
		// A suffixed proof is never accepted, however valid the candidate.
		{"proof prerelease suffix", "0.55.12-dev", "0.56.0-dev", false},
		{"proof build suffix", "0.55.12+build.42", "0.56.0+build.42", false},
		{"proof prerelease matching candidate", "0.55.0-canary.1", "0.56.1-canary.1", false},
		{"proof combined suffix", "0.55.0-rc.1+build.42", "0.56.2-rc.1+build.42", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proof := DeadOwnerProof{PID: 123, Version: tc.proof, ContentHash: hash}
			err := ValidateDeadOwnerProofForCandidate(proof, tc.candidate)
			if tc.want && err != nil {
				t.Fatalf("ValidateDeadOwnerProofForCandidate(proof version %q, candidate %q) = %v, want nil", tc.proof, tc.candidate, err)
			}
			if !tc.want && err == nil {
				t.Fatalf("ValidateDeadOwnerProofForCandidate(proof version %q, candidate %q) = nil, want error", tc.proof, tc.candidate)
			}
		})
	}
}

func TestCutoverOwnerProcessExitedRealOS(t *testing.T) {
	if exited, err := core.ProcessExited(os.Getpid()); exited || err != nil {
		t.Fatalf("ProcessExited(self) = (%v, %v), want (false, nil)", exited, err)
	}
	if _, err := core.ProcessExited(0); err == nil {
		t.Fatal("ProcessExited(0) accepted, want range error")
	}
	// 2147483647 cannot name a live process on supported OSes; the dead
	// holder-record helper above relies on the same fact.
	if exited, err := core.ProcessExited(2147483647); !exited || err != nil {
		t.Fatalf("ProcessExited(impossible pid) = (%v, %v), want (true, nil)", exited, err)
	}
}

func TestStopPriorMinorHoldersForDeadOwnerRetiresExitedUnacked(t *testing.T) {
	state := t.TempDir()
	holder := startHolderPreflightService(t, state, "c", "d", "core")
	observer := holderPreflightDial(t, holder.svc)
	raw := spawnCutoverOrphanExited(t, holder, observer)
	if st := holderPreflightWaitStatus(t, observer, raw, "exited", false); st.Acked {
		t.Fatalf("child acked before stop: %+v", st)
	}
	stubCutoverProcessExited(t, func(int) (bool, error) { return true, nil })
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	// The default API is unchanged by the exception's existence.
	err := StopPriorMinorHolders(ctx, state)
	holderPreflightRequireError(t, err, "pre-existing unacked exit")
	if _, err := os.Stat(holder.recordPath); err != nil {
		t.Fatalf("default stop retired the holder: %v", err)
	}

	proof := DeadOwnerProof{PID: 424242, Version: "0.55.12", ContentHash: strings.Repeat("d", 64)}
	if err := StopPriorMinorHoldersForDeadOwner(ctx, state, proof); err != nil {
		t.Fatalf("dead-owner stop: %v", err)
	}
	if _, err := os.Stat(holder.recordPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("holder record remains after dead-owner stop: %v", err)
	}
}

func TestStopPriorMinorHoldersForDeadOwnerRefusals(t *testing.T) {
	proofFor := func(hashDigit string) DeadOwnerProof {
		return DeadOwnerProof{PID: 424242, Version: "0.55.12", ContentHash: strings.Repeat(hashDigit, 64)}
	}

	t.Run("hash mismatch preserves ordinary refusal", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		observer := holderPreflightDial(t, holder.svc)
		spawnCutoverOrphanExited(t, holder, observer)
		stubCutoverProcessExited(t, func(int) (bool, error) { return true, nil })
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		err := StopPriorMinorHoldersForDeadOwner(ctx, state, proofFor("e"))
		holderPreflightRequireError(t, err, "pre-existing unacked exit")
		if _, err := os.Stat(holder.recordPath); err != nil {
			t.Fatalf("hash-mismatch stop retired the holder: %v", err)
		}
	})

	t.Run("running orphan sibling is orphan-stopped and retired under dead owner", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		observer := holderPreflightDial(t, holder.svc)
		spawnCutoverOrphanExited(t, holder, observer)
		runningSpawner := holderPreflightDial(t, holder.svc)
		runningRaw := holderPreflightSpawn(t, runningSpawner, "core")
		holderPreflightWaitStatus(t, observer, runningRaw, "running", false)
		if err := runningSpawner.Close(); err != nil {
			t.Fatal(err)
		}
		stubCutoverProcessExited(t, func(int) (bool, error) { return true, nil })
		terminated := stubCutoverTerminate(t, func(core.DiscoveryOptions, core.Record) error {
			t.Error("verified termination fired for a gracefully orphan-stopped sibling")
			return nil
		})
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if err := StopPriorMinorHoldersForDeadOwner(ctx, state, proofFor("d")); err != nil {
			t.Fatalf("mixed dead-owner stop: %v", err)
		}
		if got := terminated(); got != 0 {
			t.Fatalf("verified termination calls = %d, want 0", got)
		}
		if _, err := os.Stat(holder.recordPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("mixed dead-owner stop left the holder record: %v", err)
		}
	})

	t.Run("foreign attachment is not provably detached", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		observer := holderPreflightDial(t, holder.svc)
		// The spawner stays open, so its connection still holds the child
		// after the child exits: AttachOrphan must refuse pre-admission.
		foreign := holderPreflightDial(t, holder.svc)
		raw := holderPreflightSpawn(t, foreign, "core")
		holderPreflightWaitStatus(t, foreign, raw, "running", false)
		finishHolderPreflightProc(t, holder, 0)
		holderPreflightWaitStatus(t, observer, raw, "exited", false)
		stubCutoverProcessExited(t, func(int) (bool, error) { return true, nil })
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		err := StopPriorMinorHoldersForDeadOwner(ctx, state, proofFor("d"))
		holderPreflightRequireError(t, err, "not provably detached")
		if _, err := os.Stat(holder.recordPath); err != nil {
			t.Fatalf("foreign-attached stop retired the holder: %v", err)
		}
		if st := holderPreflightWaitStatus(t, observer, raw, "exited", false); st.Acked {
			t.Fatalf("refused stop acked the child: %+v", st)
		}
	})

	t.Run("indeterminate owner identity refuses", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		observer := holderPreflightDial(t, holder.svc)
		spawnCutoverOrphanExited(t, holder, observer)
		stubCutoverProcessExited(t, func(int) (bool, error) { return false, errors.New("identity query unavailable") })
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		err := StopPriorMinorHoldersForDeadOwner(ctx, state, proofFor("d"))
		holderPreflightRequireError(t, err, "indeterminate")
		if _, err := os.Stat(holder.recordPath); err != nil {
			t.Fatalf("indeterminate-owner stop retired the holder: %v", err)
		}
	})

	t.Run("live owner waits boundedly and refuses on cancel", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		observer := holderPreflightDial(t, holder.svc)
		spawnCutoverOrphanExited(t, holder, observer)
		entered := make(chan struct{})
		var once sync.Once
		stubCutoverProcessExited(t, func(int) (bool, error) {
			once.Do(func() { close(entered) })
			return false, nil
		})
		runCtx, runCancel := wstestutil.WaitContext(t)
		defer runCancel()
		ctx, cancel := context.WithCancel(runCtx)
		defer cancel()
		done := make(chan struct{})
		var stopErr error
		go func() {
			defer close(done)
			stopErr = StopPriorMinorHoldersForDeadOwner(ctx, state, proofFor("d"))
		}()
		wstestutil.WaitSignal(t, "dead-owner wait entered", entered)
		cancel()
		wstestutil.WaitSignal(t, "dead-owner stop returned after cancellation", done)
		if !errors.Is(stopErr, context.Canceled) {
			t.Fatalf("canceled dead-owner stop = %v, want context canceled", stopErr)
		}
		if _, err := os.Stat(holder.recordPath); err != nil {
			t.Fatalf("live-owner stop retired the holder: %v", err)
		}
	})
}

func cutoverForceProof(hashDigit string) DeadOwnerProof {
	return DeadOwnerProof{PID: 424242, Version: "0.55.12", ContentHash: strings.Repeat(hashDigit, 64)}
}

// spawnCutoverRunningOrphan spawns a running child on a short-lived
// connection and closes it, leaving a running orphan with no consumer.
func spawnCutoverRunningOrphan(t *testing.T, holder *holderPreflightService, observer *core.Client) string {
	t.Helper()
	spawner := holderPreflightDial(t, holder.svc)
	raw := holderPreflightSpawn(t, spawner, "core")
	holderPreflightWaitStatus(t, spawner, raw, "running", false)
	if err := spawner.Close(); err != nil {
		t.Fatal(err)
	}
	holderPreflightWaitStatus(t, observer, raw, "running", false)
	return raw
}

func TestStopPriorMinorForDeadOwnerForceOnAckStall(t *testing.T) {
	state := t.TempDir()
	holder := startHolderPreflightService(t, state, "c", "d", "core")
	observer := holderPreflightDial(t, holder.svc)
	raw := spawnCutoverRunningOrphan(t, holder, observer)

	stubCutoverProcessExited(t, func(int) (bool, error) { return true, nil })
	stubCutoverAckWait(t, 250*time.Millisecond)
	terminated := stubCutoverTerminate(t, func(o core.DiscoveryOptions, record core.Record) error {
		if o.Kind != "core" {
			t.Errorf("termination kind = %q, want core", o.Kind)
		}
		if record.PID != holder.record.PID || record.BinaryHash != holder.record.BinaryHash || record.ID != holder.record.ID {
			t.Errorf("termination record = %+v, want the authenticated holder record", record)
		}
		// Simulate the production seam's verified exit plus guarded
		// record reclaim: the dead holder can no longer unlink itself.
		return os.Remove(holder.recordPath)
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := StopPriorMinorHoldersForDeadOwner(ctx, state, cutoverForceProof("d")); err != nil {
		t.Fatalf("force fallback stop: %v", err)
	}
	if got := terminated(); got != 1 {
		t.Fatalf("verified termination calls = %d, want 1", got)
	}
	if _, err := os.Stat(holder.recordPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("holder record remains after force fallback: %v", err)
	}
	// No exit was fabricated or Acked by the fallback: the child stays
	// exited-unacked exactly as the orphan stop left it.
	if st := holderPreflightWaitStatus(t, observer, raw, "exited", false); st.Acked {
		t.Fatalf("force fallback acked the child: %+v", st)
	}
}

func TestStopPriorMinorForDeadOwnerForceRefusals(t *testing.T) {
	t.Run("wrong proof hash never terminates", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		observer := holderPreflightDial(t, holder.svc)
		spawnCutoverRunningOrphan(t, holder, observer)
		stubCutoverProcessExited(t, func(int) (bool, error) { return true, nil })
		stubCutoverAckWait(t, 250*time.Millisecond)
		terminated := stubCutoverTerminate(t, func(core.DiscoveryOptions, core.Record) error { return nil })
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		err := StopPriorMinorHoldersForDeadOwner(ctx, state, cutoverForceProof("e"))
		holderPreflightRequireError(t, err, "without original-consumer Ack")
		if got := terminated(); got != 0 {
			t.Fatalf("wrong-hash verified termination calls = %d, want 0", got)
		}
		if _, err := os.Stat(holder.recordPath); err != nil {
			t.Fatalf("wrong-hash stop retired the holder: %v", err)
		}
	})

	t.Run("owner pid reused at force time refuses", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		observer := holderPreflightDial(t, holder.svc)
		spawnCutoverRunningOrphan(t, holder, observer)
		var queries atomic.Int32
		stubCutoverProcessExited(t, func(int) (bool, error) {
			// The initial bounded drain wait proves death; every later
			// recheck sees the PID named by a live (reused) process.
			return queries.Add(1) == 1, nil
		})
		stubCutoverAckWait(t, 250*time.Millisecond)
		terminated := stubCutoverTerminate(t, func(core.DiscoveryOptions, core.Record) error { return nil })
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		err := StopPriorMinorHoldersForDeadOwner(ctx, state, cutoverForceProof("d"))
		holderPreflightRequireError(t, err, "not proven dead")
		if got := terminated(); got != 0 {
			t.Fatalf("reused-owner verified termination calls = %d, want 0", got)
		}
		if _, err := os.Stat(holder.recordPath); err != nil {
			t.Fatalf("reused-owner stop retired the holder: %v", err)
		}
	})

	t.Run("foreign-attached running child is never terminated", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		observer := holderPreflightDial(t, holder.svc)
		// The spawner stays open and holds the running child, so no
		// AttachOrphan claim can prove detachment.
		foreign := holderPreflightDial(t, holder.svc)
		raw := holderPreflightSpawn(t, foreign, "core")
		holderPreflightWaitStatus(t, observer, raw, "running", false)
		stubCutoverProcessExited(t, func(int) (bool, error) { return true, nil })
		stubCutoverAckWait(t, 250*time.Millisecond)
		terminated := stubCutoverTerminate(t, func(core.DiscoveryOptions, core.Record) error { return nil })
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		err := StopPriorMinorHoldersForDeadOwner(ctx, state, cutoverForceProof("d"))
		holderPreflightRequireError(t, err, "not provably detached")
		if got := terminated(); got != 0 {
			t.Fatalf("foreign-attached verified termination calls = %d, want 0", got)
		}
		if _, err := os.Stat(holder.recordPath); err != nil {
			t.Fatalf("foreign-attached stop retired the holder: %v", err)
		}
		holderPreflightWaitStatus(t, observer, raw, "running", false)
	})

	t.Run("cancellation during the ack stall never terminates", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		observer := holderPreflightDial(t, holder.svc)
		raw := spawnCutoverRunningOrphan(t, holder, observer)
		stubCutoverProcessExited(t, func(int) (bool, error) { return true, nil })
		terminated := stubCutoverTerminate(t, func(core.DiscoveryOptions, core.Record) error { return nil })
		runCtx, runCancel := wstestutil.WaitContext(t)
		defer runCancel()
		ctx, cancel := context.WithCancel(runCtx)
		defer cancel()
		done := make(chan struct{})
		var stopErr error
		go func() {
			defer close(done)
			stopErr = StopPriorMinorHoldersForDeadOwner(ctx, state, cutoverForceProof("d"))
		}()
		// The exit observed here was produced by the graceful orphan
		// stop inside the stop routine; cancel while its Ack wait runs.
		holderPreflightWaitStatus(t, observer, raw, "exited", false)
		cancel()
		wstestutil.WaitSignal(t, "canceled force stop returned", done)
		if !errors.Is(stopErr, context.Canceled) {
			t.Fatalf("canceled force stop = %v, want context canceled", stopErr)
		}
		if got := terminated(); got != 0 {
			t.Fatalf("canceled verified termination calls = %d, want 0", got)
		}
		if _, err := os.Stat(holder.recordPath); err != nil {
			t.Fatalf("canceled stop retired the holder: %v", err)
		}
	})
}
