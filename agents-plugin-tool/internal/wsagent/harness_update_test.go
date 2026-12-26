package wsagent

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// harnessUpdateHost mirrors the wsdashboard spine's unexported interface
// so the runner's conformance is checked at compile time.
var _ interface {
	HarnessUpdateDir() string
	HarnessUpdateSessions(name string) []wsdashboard.HarnessUpdateSession
	PauseHarnessSession(name, id string) error
} = (*Runner)(nil)

// harnessUpdateFixture is a runner with two registered fakes: the suite
// backend (h.backend) and otherBackend() (other).
func harnessUpdateFixture(t *testing.T) (*harness, *fakeBackend) {
	t.Helper()
	h := newHarness(t, map[string]string{"chat": chatProfile, "other": `{"backend":"@other"}`})
	other := &fakeBackend{exe: "fake-other"}
	h.config.Backends[otherBackend()] = BackendRegistration{Backend: other, Permission: builtinPermission(otherBackend()), Lifecycle: builtinLifecycle(otherBackend())}
	h.runner.Close()
	h.start()
	return h, other
}

// runningOn creates a profile conversation, sends it a message and waits
// for its process on b to start.
func (h *harness) runningOn(b *fakeBackend, profile string) (State, *fakeProc) {
	h.t.Helper()
	n := b.startCount()
	st := h.create(profile)
	if _, err := h.runner.Send(st.ID, "hi"); err != nil {
		h.t.Fatal(err)
	}
	return st, b.waitProc(h.t, n)
}

func harnessUpdateIDs(list []wsdashboard.HarnessUpdateSession) []string {
	ids := make([]string, 0, len(list))
	for _, s := range list {
		ids = append(ids, s.ID)
	}
	return ids
}

// sameMembers compares IDs independent of order: creation-time ties make the
// listing order between two sessions unspecified.
func sameMembers(got, want []string) bool {
	g, w := slices.Clone(got), slices.Clone(want)
	slices.Sort(g)
	slices.Sort(w)
	return slices.Equal(g, w)
}

func TestHarnessUpdateRunnerListsLiveSessionsByBackend(t *testing.T) {
	t.Parallel()
	h, other := harnessUpdateFixture(t)
	if got := h.runner.HarnessUpdateDir(); got != h.dir {
		t.Fatalf("HarnessUpdateDir = %q, want %q", got, h.dir)
	}
	a, ap := h.runningOn(h.backend, "chat")
	b, bp := h.runningOn(other, "other")
	idle := h.create("chat")
	n := h.backend.startCount()
	w, err := h.runner.Spawn(SpawnSpec{Profile: "chat", Root: h.root, Prompt: "work", Label: "worker one", Parent: &leadParent})
	if err != nil {
		t.Fatal(err)
	}
	wp := h.backend.waitProc(t, n)

	starts, otherStarts := h.backend.startCount(), other.startCount()
	got := h.runner.HarnessUpdateSessions(suiteBackend)
	want := []wsdashboard.HarnessUpdateSession{
		{ID: a.ID, Title: a.ID, Kind: HarnessUpdateKindSession},
		{ID: w.ID, Title: "worker one", Kind: HarnessUpdateKindWorker},
	}
	sortSessions := func(s []wsdashboard.HarnessUpdateSession) {
		slices.SortFunc(s, func(x, y wsdashboard.HarnessUpdateSession) int { return strings.Compare(x.ID, y.ID) })
	}
	sortSessions(got)
	sortSessions(want)
	if !slices.Equal(got, want) {
		t.Fatalf("suite sessions = %+v, want %+v", got, want)
	}
	if slices.Contains(harnessUpdateIDs(got), idle.ID) {
		t.Fatalf("a conversation without a process is not affected: %+v", got)
	}
	if got := h.runner.HarnessUpdateSessions(otherBackend()); !slices.Equal(harnessUpdateIDs(got), []string{b.ID}) {
		t.Fatalf("other sessions = %+v, want only %s", got, b.ID)
	}
	if got := h.runner.HarnessUpdateSessions("not-registered"); got == nil || len(got) != 0 {
		t.Fatalf("an unknown harness lists an empty, non-nil set: %#v", got)
	}
	if got := h.runner.HarnessUpdateSessions(""); got == nil || len(got) != 0 {
		t.Fatalf("an empty harness name lists an empty, non-nil set: %#v", got)
	}
	// The listing is a dry run: nothing started or stopped.
	if h.backend.startCount() != starts || other.startCount() != otherStarts {
		t.Fatalf("listing started a process: %d->%d, %d->%d", starts, h.backend.startCount(), otherStarts, other.startCount())
	}
	for i, p := range []*fakeProc{ap, bp, wp} {
		if p.isClosed() {
			t.Fatalf("listing stopped process %d", i)
		}
	}
	if st := h.state(idle.ID); st.Process {
		t.Fatalf("listing launched the idle conversation: %+v", st)
	}
}

func TestHarnessUpdateRunnerPauseIsResumableAndIsolated(t *testing.T) {
	t.Parallel()
	h, other := harnessUpdateFixture(t)
	a, ap := h.runningOn(h.backend, "chat")
	b, bp := h.runningOn(other, "other")
	// a's child on the other harness must not be stopped through a.
	n := other.startCount()
	child, err := h.runner.Spawn(SpawnSpec{Profile: "other", Root: h.root, Prompt: "work", Label: "child", Parent: &ParentRef{Kind: ParentConversation, ReplyID: a.ID}})
	if err != nil {
		t.Fatal(err)
	}
	cp := other.waitProc(t, n)
	// A message sent during a's turn stays held across the pause.
	if _, err := h.runner.Send(a.ID, "follow-up"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "a holds the follow-up", func() bool { return h.state(a.ID).Held == 1 })

	if err := h.runner.PauseHarnessSession(suiteBackend, a.ID); err != nil {
		t.Fatalf("PauseHarnessSession: %v", err)
	}
	if !ap.isClosed() {
		t.Fatal("a's process is still running after the pause")
	}
	if bp.isClosed() || cp.isClosed() {
		t.Fatalf("the pause reached another harness: b closed=%v, child closed=%v", bp.isClosed(), cp.isClosed())
	}
	st := h.state(a.ID)
	if st.Status == StatusClosed || st.ClosedAt != "" || st.Process || st.Held != 1 {
		t.Fatalf("a after the pause = status %q closed_at %q process %v held %d, want an open, process-less conversation still holding 1", st.Status, st.ClosedAt, st.Process, st.Held)
	}
	if cs := h.state(child.ID); cs.Status == StatusClosed || !cs.Process {
		t.Fatalf("a's child after the pause = status %q process %v", cs.Status, cs.Process)
	}
	if got := h.runner.HarnessUpdateSessions(suiteBackend); len(got) != 0 {
		t.Fatalf("a paused session is no longer affected: %+v", got)
	}
	if got := harnessUpdateIDs(h.runner.HarnessUpdateSessions(otherBackend())); !sameMembers(got, []string{b.ID, child.ID}) {
		t.Fatalf("other sessions after the pause = %v, want %v", got, []string{b.ID, child.ID})
	}
	// Pausing again is a no-op.
	starts := h.backend.startCount()
	if err := h.runner.PauseHarnessSession(suiteBackend, a.ID); err != nil {
		t.Fatalf("second pause: %v", err)
	}
	if h.backend.startCount() != starts {
		t.Fatal("a repeated pause started a process")
	}

	// The next message resumes the same conversation on a fresh process.
	if _, err := h.runner.Send(a.ID, "again"); err != nil {
		t.Fatalf("resume send: %v", err)
	}
	h.backend.waitProc(t, starts)
	if st := h.state(a.ID); st.Status == StatusClosed || st.ClosedAt != "" {
		t.Fatalf("a after resume = %+v", st)
	}
}

func TestHarnessUpdateRunnerPauseRechecksBackend(t *testing.T) {
	t.Parallel()
	h, other := harnessUpdateFixture(t)
	a, ap := h.runningOn(h.backend, "chat")
	b, bp := h.runningOn(other, "other")

	for _, tc := range []struct{ name, id string }{{otherBackend(), a.ID}, {suiteBackend, b.ID}} {
		err := h.runner.PauseHarnessSession(tc.name, tc.id)
		if !errors.Is(err, ErrHarnessSessionMismatch) {
			t.Fatalf("PauseHarnessSession(%s, %s) = %v, want ErrHarnessSessionMismatch", tc.name, tc.id, err)
		}
		if requestStatus(err) != 409 {
			t.Fatalf("a mismatch answers 409, got %d", requestStatus(err))
		}
	}
	if ap.isClosed() || bp.isClosed() {
		t.Fatalf("a refused pause stopped a process: a=%v b=%v", ap.isClosed(), bp.isClosed())
	}

	// No resident conversation or no process: nothing to pause, nothing opened.
	idle := h.create("chat")
	starts := h.backend.startCount()
	for _, id := range []string{idle.ID, "no-such-session"} {
		if err := h.runner.PauseHarnessSession(suiteBackend, id); err != nil {
			t.Fatalf("PauseHarnessSession(%s) = %v, want nil", id, err)
		}
	}
	if h.backend.startCount() != starts {
		t.Fatal("pausing a process-less conversation started one")
	}
	if st := h.state(idle.ID); st.Process || st.Status == StatusClosed {
		t.Fatalf("idle after pause = status %q process %v", st.Status, st.Process)
	}
}
