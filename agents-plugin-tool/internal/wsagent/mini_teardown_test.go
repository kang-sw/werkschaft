package wsagent

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestMiniOwnerCloseCascadesBeforeRecordPrune(t *testing.T) {
	t.Parallel()
	f := newMiniFixture(t)
	f.r.SetMiniManager(f.manager)
	a, b := f.lead(t, BackendClaude), f.lead(t, BackendCodex)
	one, two := f.ensure(t, a), f.ensure(t, b)
	if _, err := f.r.CloseConversation(a); err != nil {
		t.Fatal(err)
	}
	if miniRecord(t, f.r, one.MiniReplyID).ClosedAt == "" {
		t.Fatal("owner closed before its mini")
	}
	if miniRecord(t, f.r, two.MiniReplyID).ClosedAt != "" {
		t.Fatal("closed another lead's mini")
	}
	snap, err := f.store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.MiniAssistants[a]; ok {
		t.Fatal("owner close retained mini mapping")
	}
	if !f.r.ForgetClosed(a) {
		t.Fatal("closed owner could not be pruned")
	}
	if !f.manager.IsMiniSession(one.MiniReplyID) {
		t.Fatal("closed mini lost privacy marker")
	}
	if err := f.manager.VerifyMiniOwnership(b, one.MiniReplyID); err == nil {
		t.Fatal("closed mini crossed owners")
	}
}

func TestMiniOwnerCloseRefusesForeignMappingAndCanRetry(t *testing.T) {
	t.Parallel()
	f := newMiniFixture(t)
	f.r.SetMiniManager(f.manager)
	a, b := f.lead(t, BackendClaude), f.lead(t, BackendCodex)
	one, two := f.ensure(t, a), f.ensure(t, b)
	entry := f.manager.entry(a)
	entry.mu.Lock()
	entry.rec.MiniReplyID = two.MiniReplyID
	entry.mu.Unlock()
	if _, err := f.r.CloseConversation(a); err == nil {
		t.Fatal("closed owner with a foreign mini mapping")
	}
	if miniRecord(t, f.r, a).ClosedAt != "" || miniRecord(t, f.r, two.MiniReplyID).ClosedAt != "" {
		t.Fatal("failed close changed owner or foreign mini")
	}
	entry.mu.Lock()
	entry.rec.MiniReplyID = one.MiniReplyID
	entry.mu.Unlock()
	if _, err := f.r.CloseConversation(a); err != nil {
		t.Fatal(err)
	}
	if miniRecord(t, f.r, one.MiniReplyID).ClosedAt == "" {
		t.Fatal("retry did not close owned mini")
	}
}

func TestMiniOwnerCloseFencesRecreationWhileCloseInFlight(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newMiniFixture(t)
	f.r.SetMiniManager(f.manager)
	a := f.lead(t, BackendClaude)
	first := f.ensure(t, a)

	entered := make(chan struct{})
	release := make(chan struct{})
	closeDone := make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	f.r.opts.beforeOwnerCloseCascade = func(id string) {
		if id == a {
			enterOnce.Do(func() { close(entered) })
			<-release
		}
	}

	var closeErr error
	go func() {
		defer close(closeDone)
		_, closeErr = f.r.CloseConversation(a)
	}()
	defer func() {
		releaseFn()
		wstestutil.WaitSignal(t, "owner close complete", closeDone)
	}()

	wstestutil.WaitSignal(t, "owner close paused after mini teardown", entered)

	if _, err := f.manager.Ensure(ctx, a); !errors.Is(err, errClosed) {
		t.Fatalf("Ensure during owner close = %v, want errClosed", err)
	}
	if _, err := f.manager.Send(ctx, a, "should be refused"); !errors.Is(err, errClosed) {
		t.Fatalf("Send during owner close = %v, want errClosed", err)
	}
	if _, err := f.manager.SetHarness(ctx, a, BackendCodex, "", "", ""); !errors.Is(err, errClosed) {
		t.Fatalf("SetHarness during owner close = %v, want errClosed", err)
	}
	if got := f.r.CompanionSessions(CompanionRoleMiniAssistant); len(got) != 0 {
		t.Fatalf("unexpected open mini sessions during owner close: %+v", got)
	}
	if miniRecord(t, f.r, first.MiniReplyID).ClosedAt == "" {
		t.Fatal("original mini remained open during owner close")
	}

	releaseFn()
	wstestutil.WaitSignal(t, "owner close complete", closeDone)
	if closeErr != nil {
		t.Fatalf("CloseConversation: %v", closeErr)
	}
	if miniRecord(t, f.r, a).ClosedAt == "" {
		t.Fatal("owner remained open")
	}
	snap, err := f.store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.MiniAssistants[a]; ok {
		t.Fatal("owner close retained mini mapping")
	}
}

func TestMiniOwnerCloseWaitsForInFlightEnsureAndClosesNewMini(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newMiniFixture(t)
	f.r.SetMiniManager(f.manager)
	a := f.lead(t, BackendClaude)

	entered := make(chan struct{})
	release := make(chan struct{})
	ensureDone := make(chan struct{})
	closeDone := make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(release) }) }
	f.manager.resolve = func(ctx context.Context, explicit, lead, key string) (MiniResolvedTier, error) {
		if key == miniRecord(t, f.r, a).WSKey {
			enterOnce.Do(func() { close(entered) })
			<-release
		}
		return miniResolver(ctx, explicit, lead, key)
	}

	var ensured MiniState
	var ensureErr error
	go func() {
		defer close(ensureDone)
		ensured, ensureErr = f.manager.Ensure(ctx, a)
	}()
	defer func() {
		releaseFn()
		wstestutil.WaitSignal(t, "ensure complete", ensureDone)
		wstestutil.WaitSignal(t, "owner close complete", closeDone)
	}()

	wstestutil.WaitSignal(t, "ensure entered resolver", entered)

	var closeErr error
	go func() {
		defer close(closeDone)
		_, closeErr = f.r.CloseConversation(a)
	}()

	releaseFn()
	wstestutil.WaitSignal(t, "ensure complete", ensureDone)
	wstestutil.WaitSignal(t, "owner close complete", closeDone)
	if ensureErr != nil || ensured.MiniReplyID == "" {
		t.Fatalf("in-flight ensure = %+v, %v", ensured, ensureErr)
	}
	if closeErr != nil {
		t.Fatalf("CloseConversation: %v", closeErr)
	}
	if miniRecord(t, f.r, a).ClosedAt == "" {
		t.Fatal("owner remained open")
	}
	if miniRecord(t, f.r, ensured.MiniReplyID).ClosedAt == "" {
		t.Fatal("in-flight mini remained open after owner close")
	}
	snap, err := f.store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.MiniAssistants[a]; ok {
		t.Fatal("owner close retained mini mapping")
	}
	if _, err := f.manager.Ensure(ctx, a); !errors.Is(err, errClosed) {
		t.Fatalf("Ensure after owner close = %v, want errClosed", err)
	}
}

func TestMiniOwnerCloseFailureLiftsAdmissionFence(t *testing.T) {
	t.Parallel()
	f := newMiniFixture(t)
	f.r.SetMiniManager(f.manager)
	a := f.lead(t, BackendClaude)
	first := f.ensure(t, a)

	c := f.r.conv(a)
	c.do(func() {
		c.workerRetiring = true
		c.lastErr = "holder busy"
	})

	if _, err := f.r.CloseConversation(a); !errors.Is(err, errHolderNotEnded) {
		t.Fatalf("CloseConversation = %v, want errHolderNotEnded", err)
	}
	if miniRecord(t, f.r, a).ClosedAt != "" {
		t.Fatal("failed CloseConversation closed owner")
	}
	if miniRecord(t, f.r, first.MiniReplyID).ClosedAt == "" {
		t.Fatal("owned mini was not closed before owner close failure")
	}

	recreated := f.ensure(t, a)
	if recreated.MiniReplyID == "" || recreated.MiniReplyID == first.MiniReplyID {
		t.Fatalf("expected new mini after failed owner close, got %+v (first=%s)", recreated, first.MiniReplyID)
	}
}
