package wstrackerhost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wstracker"
)

type registrationGate struct {
	mu       sync.Mutex
	once     sync.Once
	entered  chan struct{}
	release  chan struct{}
	postPush bool
	pushed   bool
	fault    error
	used     bool
}

func (g *registrationGate) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	return g.RunGitInput(ctx, root, nil, args...)
}
func (g *registrationGate) RunGitInput(ctx context.Context, root string, input []byte, args ...string) ([]byte, error) {
	g.mu.Lock()
	gate := slices.Contains(args, "fetch") && !g.used && (!g.postPush || g.pushed)
	if gate {
		g.used = true
	}
	g.mu.Unlock()
	if gate {
		g.once.Do(func() { close(g.entered) })
		select {
		case <-g.release:
			if g.fault != nil {
				return nil, g.fault
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	out, err := (batchRunner{}).RunGitInput(ctx, root, input, args...)
	if err == nil && slices.Contains(args, "push") {
		g.mu.Lock()
		g.pushed = true
		g.mu.Unlock()
	}
	return out, err
}

func waitRegistration(t *testing.T, h *Host, id, state string) RegistrationJob {
	t.Helper()
	var out RegistrationJob
	wstestutil.WaitFor(t, 20*time.Second, "registration "+state, func() (bool, string) {
		job, err := h.registrationJob(id)
		if err != nil {
			return false, err.Error()
		}
		job.mu.Lock()
		out = job.copyLocked()
		job.mu.Unlock()
		return out.State == state, fmt.Sprintf("%+v", out)
	})
	return out
}

func jobRequest(remote string) RegisterRequest {
	return RegisterRequest{ID: "team", Label: "Team", Remote: remote, Member: "ada", Profile: &wstracker.Profile{Given: "Ada"}}
}

func TestRegistrationJobAcceptCancelRetryAndDuplicate(t *testing.T) {
	w := newWorld(t)
	h := w.machine("jobs")
	gate := &registrationGate{entered: make(chan struct{}), release: make(chan struct{})}
	h.runner = gate
	job, err := h.StartRegistration(jobRequest(w.remote))
	if err != nil || job.State != "running" || !job.Cancellable {
		t.Fatalf("accept = %+v %v", job, err)
	}
	wstestutil.WaitSignal(t, "registration entered fetch", gate.entered)
	if _, err := h.StartRegistration(jobRequest(w.remote)); !errors.Is(err, ErrRegistrationConflict) {
		t.Fatalf("duplicate: %v", err)
	}
	other := jobRequest(w.remote)
	other.ID = "other"
	if _, err := h.StartRegistration(other); !errors.Is(err, ErrRegistrationConflict) {
		t.Fatalf("same remote: %v", err)
	}
	if _, err := h.Register(context.Background(), jobRequest(w.remote)); !errors.Is(err, ErrRegistrationConflict) {
		t.Fatalf("synchronous claim race: %v", err)
	}
	if _, err := h.RegistrationAction(job.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	waitRegistration(t, h, job.ID, "cancelled")
	if _, err := os.Stat(filepath.Join(h.root, "team")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancel left partial store: %v", err)
	}
	again, err := h.RegistrationAction(job.ID, "retry")
	if err != nil {
		t.Fatal(err)
	}
	waitRegistration(t, h, again.ID, "succeeded")
	if _, err := h.Entry("team"); err != nil {
		t.Fatal(err)
	}
	if jobs := h.RegistrationJobs(); len(jobs) != 0 {
		t.Fatalf("ready store retained pending jobs: %+v", jobs)
	}
}

func TestRegistrationJobPublicationFailureKeepsSameKeyRetry(t *testing.T) {
	w := newWorld(t)
	h := w.machine("post")
	gate := &registrationGate{entered: make(chan struct{}), release: make(chan struct{}), postPush: true, fault: errors.New("transport dead peer")}
	h.runner = gate
	job, err := h.StartRegistration(jobRequest(w.remote))
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "post-publication fetch", gate.entered)
	snapshot := h.RegistrationJobs()
	if len(snapshot) != 1 || snapshot[0].Cancellable {
		t.Fatalf("publish snapshot %+v", snapshot)
	}
	if _, err := h.RegistrationAction(job.ID, "cancel"); !errors.Is(err, ErrRegistrationConflict) {
		t.Fatalf("late cancel: %v", err)
	}
	close(gate.release)
	failed := waitRegistration(t, h, job.ID, "failed")
	if failed.Error == "" || failed.Cancellable {
		t.Fatalf("failed snapshot %+v", failed)
	}
	again, err := h.RegistrationAction(job.ID, "retry")
	if err != nil {
		t.Fatal(err)
	}
	waitRegistration(t, h, again.ID, "succeeded")
	if got := view(t, h, "team").Members; len(got) != 1 || got["ada"].Profile.Given != "Ada" {
		t.Fatalf("same-key retry membership %+v", got)
	}
}

func TestRegistrationJobShutdownCleansBeforeReopen(t *testing.T) {
	w := newWorld(t)
	h := w.machine("shutdown")
	gate := &registrationGate{entered: make(chan struct{}), release: make(chan struct{})}
	h.runner = gate
	job, err := h.StartRegistration(jobRequest(w.remote))
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "shutdown while fetching", gate.entered)
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	waitRegistration(t, h, job.ID, "cancelled")
	again, err := New(Options{Root: h.root, Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	accepted, err := again.StartRegistration(jobRequest(w.remote))
	if err != nil {
		t.Fatal(err)
	}
	waitRegistration(t, again, accepted.ID, "succeeded")
}

// Pause the legacy protocol at its Mkdir boundary, before remote work and
// registry persistence. A second host must not modify anything in that claim.
func TestRegistrationClaimPreservesLegacyDirectory(t *testing.T) {
	w := newWorld(t)
	h := w.machine("legacy")
	if err := os.MkdirAll(h.root, 0o700); err != nil {
		t.Fatal(err)
	}
	req := jobRequest(w.remote)
	dir := filepath.Join(h.root, req.ID)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(dir, "legacy-work")
	if err := os.WriteFile(payload, []byte("in progress"), 0o600); err != nil {
		t.Fatal(err)
	}
	other, err := New(Options{Root: h.root, Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Register(context.Background(), req); err == nil {
		t.Fatal("accepted legacy directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "legacy-work" {
		t.Fatalf("legacy directory changed: %v, %v", entries, err)
	}
	if got, err := os.ReadFile(payload); err != nil || string(got) != "in progress" {
		t.Fatalf("legacy data changed: %q, %v", got, err)
	}
}

func TestRegistrationClaimReclaimsOnlyInterruptedDirectory(t *testing.T) {
	w := newWorld(t)
	h := w.machine("claim")
	req := jobRequest(w.remote)
	entry := StoreEntry{ID: req.ID, Dir: filepath.Join(h.root, req.ID)}
	claim, err := h.claimRegistration(context.Background(), entry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(entry.Dir, registrationClaimFile)); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(entry.Dir, "live")
	if err := os.WriteFile(marker, []byte("live"), 0o600); err != nil {
		t.Fatal(err)
	}
	other, err := New(Options{Root: h.root, Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Register(context.Background(), req); !errors.Is(err, ErrRegistrationConflict) {
		t.Fatalf("live claim: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("live registration removed: %v", err)
	}
	if err := claim.Unlock(); err != nil {
		t.Fatal(err)
	}
	// A crash leaves the protocol marker, no registry entry and a free lock.
	if _, err := other.Register(context.Background(), req); err != nil {
		t.Fatalf("restart reclaim: %v", err)
	}
	if _, err := os.Stat(filepath.Join(entry.Dir, registrationClaimFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("completed claim marker retained: %v", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("leftover marker was retained: %v", err)
	}
}

func TestRegistrationCancelPublicationAreExclusive(t *testing.T) {
	for i := 0; i < 32; i++ {
		h, err := New(Options{Root: t.TempDir(), Log: io.Discard})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(h.ctx)
		job := &registrationJob{snapshot: RegistrationJob{ID: "race", State: "running", Cancellable: true}, cancel: cancel, shutdown: h.ctx}
		h.jobs = map[string]*registrationJob{"race": job}
		start := make(chan struct{})
		published := make(chan error, 1)
		cancelled := make(chan error, 1)
		go func() { <-start; _, err := h.jobProgress(job, ctx, "publish"); published <- err }()
		go func() { <-start; _, err := h.RegistrationAction("race", "cancel"); cancelled <- err }()
		close(start)
		var pubErr, canErr error
		budget := time.NewTimer(wstestutil.Deadline(t, 5*time.Second).Sub(time.Now()))
		select {
		case pubErr = <-published:
		case <-budget.C:
			t.Fatal("publish deadlock")
		}
		select {
		case canErr = <-cancelled:
		case <-budget.C:
			t.Fatal("cancel deadlock")
		}
		budget.Stop()
		if canErr == nil && !errors.Is(pubErr, context.Canceled) {
			t.Fatalf("cancel won but publish = %v", pubErr)
		}
		if pubErr == nil && !errors.Is(canErr, ErrRegistrationConflict) {
			t.Fatalf("publish won but cancel = %v", canErr)
		}
		cancel()
		h.Close()
	}
}

func TestRegistrationJobSnapshotsAreOwnedAndIOFree(t *testing.T) {
	h, err := New(Options{Root: t.TempDir(), Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.jobs = map[string]*registrationJob{"job": {snapshot: RegistrationJob{ID: "job", State: "failed", Error: "diagnostic"}}}
	before := wsstate.FileIOCounters()["file_io_total"]
	for i := 0; i < 50; i++ {
		snapshots := h.RegistrationJobs()
		if len(snapshots) != 1 || snapshots[0].Error != "diagnostic" {
			t.Fatalf("snapshot %+v", snapshots)
		}
		snapshots[0].Error = "caller mutation"
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("50 job reads made %d file operations", delta)
	}
	if _, err := h.RegistrationAction("job", "dismiss"); err != nil {
		t.Fatal(err)
	}
	if len(h.RegistrationJobs()) != 0 {
		t.Fatal("dismiss retained job")
	}
}

func TestRegistrationJobInputValidationBeforeAcceptance(t *testing.T) {
	h, err := New(Options{Root: t.TempDir(), Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	valid := jobRequest("ssh://git@example.invalid/team")
	cases := []RegisterRequest{valid, valid, valid, valid, valid}
	cases[0].ID = "keys"
	cases[1].Member = "bad.member"
	cases[2].Label = "line\nbreak"
	cases[3].Remote = "-remote-option"
	cases[4].Profile = &wstracker.Profile{}
	for _, req := range cases {
		if _, err := h.StartRegistration(req); err == nil {
			t.Fatalf("accepted %+v", req)
		}
	}
	if len(h.RegistrationJobs()) != 0 {
		t.Fatal("validation left jobs")
	}
	if _, err := os.Stat(filepath.Join(h.root, "team")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("validation made store: %v", err)
	}
}
