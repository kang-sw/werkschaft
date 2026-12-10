package wsagent

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/kang-sw/devenv/internal/wslive"
	"strings"
	"sync"
	"testing"
	"time"
)

type foldFakeTimer struct {
	mu       sync.Mutex
	duration time.Duration
	stopped  bool
	fn       func()
}

func (t *foldFakeTimer) Stop() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	was := !t.stopped
	t.stopped = true
	return was
}

type foldFakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*foldFakeTimer
}

func (c *foldFakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *foldFakeClock) AfterFunc(d time.Duration, fn func()) EscalationTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &foldFakeTimer{fn: fn, duration: d}
	c.timers = append(c.timers, t)
	return t
}
func (c *foldFakeClock) advance(d time.Duration, fire bool) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	timers := append([]*foldFakeTimer(nil), c.timers...)
	c.mu.Unlock()
	if fire {
		for _, timer := range timers {
			timer.mu.Lock()
			fn := timer.fn
			run := !timer.stopped
			timer.stopped = true
			timer.mu.Unlock()
			if run {
				fn()
			}
		}
	}
}
func foldSubmission(id string, settle func(bool, string, EscalationTerminalReason)) EscalationSubmission {
	return EscalationSubmission{Kind: EscalationPendingOperation, Request: ApprovalRequest{ID: id, Input: []byte(`{"x":1}`)}, ChildConvID: "child", RootConvID: "root", Generation: 1, Settle: settle}
}
func TestRootEscalationBrokerAnswerAndCopies(t *testing.T) {
	t.Parallel()
	clock := &foldFakeClock{now: time.Unix(100, 0)}
	calls := 0
	changes := 0
	var b *RootEscalationBroker
	b = NewRootEscalationBroker(clock, 0, func(root string) { changes++; b.PendingForRoot(root) }, nil)
	sub := foldSubmission("a", func(allow bool, message string, reason EscalationTerminalReason) {
		calls++
		if !allow || message != "yes" || reason != EscalationAnswered {
			t.Errorf("answer %v %q %s", allow, message, reason)
		}
		b.Has("a")
	})
	if err := b.Submit(sub); err != nil {
		t.Fatal(err)
	}
	sub.Request.Input[0] = 'x'
	req := b.PendingForRoot("root")[0]
	if req.DeadlineAt != clock.Now().Add(90*time.Second).UnixMilli() || len(req.Nonce) != 32 || req.SourceConvID != "child" || req.EscalationKind != EscalationPendingOperation {
		t.Fatalf("request %+v", req)
	}
	if _, err := hex.DecodeString(req.Nonce); err != nil || req.Nonce != strings.ToLower(req.Nonce) {
		t.Fatal("invalid nonce", req.Nonce)
	}
	if cDuration := clock.timers[0].duration; cDuration != DefaultRootEscalationTimeout {
		t.Fatal(cDuration)
	}
	for _, answer := range []struct{ root, nonce string }{{"child", req.Nonce}, {"root", ""}} {
		if _, err := b.Resolve(answer.root, "a", answer.nonce, true, ""); !errors.Is(err, ErrEscalationUnauthorized) {
			t.Fatal(err)
		}
	}
	req.Input[0] = 'z'
	if b.PendingForRoot("root")[0].Input[0] != '{' {
		t.Fatal("aliased input")
	}
	for _, root := range []string{"child", "root"} {
		if _, err := b.Resolve(root, "a", "wrong", true, ""); !errors.Is(err, ErrEscalationUnauthorized) {
			t.Fatal(err)
		}
	}
	if !b.Has("a") || b.PendingForChild("child") != 1 {
		t.Fatal("unauthorized consumed entry")
	}
	if _, err := b.Resolve("root", "a", req.Nonce, true, "yes"); err != nil {
		t.Fatal(err)
	}
	clock.advance(90*time.Second, true)
	if calls != 1 || changes != 2 {
		t.Fatalf("calls=%d changes=%d", calls, changes)
	}
	if _, err := b.Resolve("root", "a", req.Nonce, true, ""); !errors.Is(err, ErrEscalationNotFound) {
		t.Fatal(err)
	}
}
func TestRootEscalationBrokerLifecycle(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		reason EscalationTerminalReason
		act    func(*RootEscalationBroker, *foldFakeClock)
	}{
		{"timeout", EscalationTimeout, func(b *RootEscalationBroker, c *foldFakeClock) { c.advance(90*time.Second, true) }},
		{"child", EscalationChildExit, func(b *RootEscalationBroker, c *foldFakeClock) { b.OnChildExit("child") }},
		{"root", EscalationRootExit, func(b *RootEscalationBroker, c *foldFakeClock) { b.OnRootExit("root") }},
		{"cancel", EscalationCanceled, func(b *RootEscalationBroker, c *foldFakeClock) { b.Cancel("child", "a") }},
		{"cancel-child", EscalationCanceled, func(b *RootEscalationBroker, c *foldFakeClock) { b.CancelChild("child") }},
		{"generation", EscalationStaleGeneration, func(b *RootEscalationBroker, c *foldFakeClock) { b.SetChildGeneration("child", 2) }},
		{"close", EscalationDaemonLoss, func(b *RootEscalationBroker, c *foldFakeClock) { b.Close() }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &foldFakeClock{}
			b := NewRootEscalationBroker(c, 0, nil, nil)
			calls := 0
			sub := foldSubmission("a", func(allow bool, _ string, reason EscalationTerminalReason) {
				calls++
				if allow || reason != tc.reason {
					t.Errorf("%v %s", allow, reason)
				}
				b.PendingForChild("child")
			})
			if err := b.Submit(sub); err != nil {
				t.Fatal(err)
			}
			tc.act(b, c)
			tc.act(b, c)
			c.advance(90*time.Second, true)
			if calls != 1 || b.Has("a") {
				t.Fatalf("calls=%d", calls)
			}
		})
	}
}
func TestRootEscalationBrokerExpiryBeforeTimer(t *testing.T) {
	t.Parallel()
	c := &foldFakeClock{}
	b := NewRootEscalationBroker(c, 0, nil, nil)
	calls := 0
	if err := b.Submit(foldSubmission("a", func(allow bool, _ string, r EscalationTerminalReason) {
		calls++
		if allow || r != EscalationTimeout {
			t.Errorf("%v %s", allow, r)
		}
	})); err != nil {
		t.Fatal(err)
	}
	req := b.PendingForRoot("root")[0]
	c.advance(90*time.Second, false)
	out, err := b.Resolve("root", "a", req.Nonce, true, "")
	if !errors.Is(err, ErrEscalationExpired) || out.Allow || out.Reason != EscalationTimeout {
		t.Fatalf("%+v %v", out, err)
	}
	c.advance(time.Second, true)
	if calls != 1 {
		t.Fatal(calls)
	}
}

type foldRetryer struct {
	retry func(ApprovalRequest, string) error
}

func (r foldRetryer) Retry(req ApprovalRequest, message string) error { return r.retry(req, message) }
func TestRootEscalationBrokerDeniedAndNotice(t *testing.T) {
	t.Parallel()
	c := &foldFakeClock{}
	notices := 0
	var b *RootEscalationBroker
	b = NewRootEscalationBroker(c, 0, nil, func(root string, n *wslive.PermissionDenial) { notices++; b.Has("none"); n.Reason = "changed" })
	notice := &wslive.PermissionDenial{Reason: "original"}
	if err := b.Submit(EscalationSubmission{Kind: EscalationNoticeOnly, RootConvID: "root", Notice: notice}); err != nil {
		t.Fatal(err)
	}
	if notices != 1 || notice.Reason != "original" || len(c.timers) != 0 || len(b.PendingForRoot("root")) != 0 {
		t.Fatal("notice became pending or aliased")
	}
	sub := foldSubmission("a", func(bool, string, EscalationTerminalReason) { t.Error("retry synthesized pending settlement") })
	sub.Kind = EscalationDeniedOperation
	if err := b.Submit(sub); !errors.Is(err, ErrEscalationInvalid) {
		t.Fatal(err)
	}
	retries := 0
	retryErr := errors.New("retry failed")
	sub.Retryer = foldRetryer{func(req ApprovalRequest, message string) error {
		retries++
		b.Has("a")
		if req.ID != "a" || message != "retry" {
			t.Error("wrong retry")
		}
		return retryErr
	}}
	if err := b.Submit(sub); err != nil {
		t.Fatal(err)
	}
	req := b.PendingForRoot("root")[0]
	if _, err := b.Resolve("root", "a", req.Nonce, true, "retry"); !errors.Is(err, retryErr) {
		t.Fatal(err)
	}
	if retries != 1 || b.Has("a") {
		t.Fatal("retry not one shot")
	}
	sub.Request.ID = "b"
	settled := 0
	sub.Settle = func(allow bool, _ string, _ EscalationTerminalReason) {
		settled++
		if allow {
			t.Error("allowed denial")
		}
	}
	if err := b.Submit(sub); err != nil {
		t.Fatal(err)
	}
	req = b.PendingForRoot("root")[0]
	b.Resolve("root", "b", req.Nonce, false, "")
	if settled != 1 || retries != 1 {
		t.Fatal("denial retried")
	}
	b.Close()
	if err := b.Submit(EscalationSubmission{Kind: EscalationNoticeOnly, Notice: notice}); !errors.Is(err, ErrEscalationClosed) {
		t.Fatal(err)
	}
}
func TestRootEscalationBrokerValidationGenerationAndOrdering(t *testing.T) {
	t.Parallel()
	b := NewRootEscalationBroker(&foldFakeClock{}, 0, nil, nil)
	base := foldSubmission("a", func(bool, string, EscalationTerminalReason) {})
	mutations := []func(*EscalationSubmission){
		func(s *EscalationSubmission) { s.Kind = "bad" }, func(s *EscalationSubmission) { s.Request.ID = "" },
		func(s *EscalationSubmission) { s.ChildConvID = "" }, func(s *EscalationSubmission) { s.RootConvID = "" },
		func(s *EscalationSubmission) { s.ChildConvID = s.RootConvID }, func(s *EscalationSubmission) { s.Generation = 0 },
		func(s *EscalationSubmission) { s.Settle = nil },
	}
	for i, mutate := range mutations {
		s := base
		mutate(&s)
		if err := b.Submit(s); !errors.Is(err, ErrEscalationInvalid) {
			t.Fatalf("case %d: %v", i, err)
		}
	}
	stale := 0
	base.Settle = func(_ bool, _ string, r EscalationTerminalReason) {
		if r == EscalationStaleGeneration {
			stale++
		}
	}
	if err := b.Submit(base); err != nil {
		t.Fatal(err)
	}
	if err := b.Submit(base); !errors.Is(err, ErrEscalationDuplicate) {
		t.Fatal(err)
	}
	b.SetChildGeneration("child", 2)
	if stale != 1 {
		t.Fatal(stale)
	}
	if err := b.Submit(base); !errors.Is(err, ErrEscalationStaleGeneration) {
		t.Fatal(err)
	}
	b.SetChildGeneration("child", 1)
	if err := b.Submit(base); !errors.Is(err, ErrEscalationStaleGeneration) {
		t.Fatal("generation rolled back", err)
	}
	for i, id := range []string{"z", "a", "b"} {
		s := base
		s.Generation = 2
		s.Request.ID = id
		s.Request.StartedAt = 10
		if i == 2 {
			s.Request.StartedAt = 5
		}
		if err := b.Submit(s); err != nil {
			t.Fatal(err)
		}
	}
	reqs := b.PendingForRoot("root")
	if len(reqs) != 3 || reqs[0].ID != "b" || reqs[1].ID != "z" || reqs[2].ID != "a" {
		t.Fatal(reqs)
	}
	b.Cancel("unrelated", "a")
	b.OnRootExit("unrelated")
	b.OnChildExit("unrelated")
	if b.PendingForChild("child") != 3 {
		t.Fatal("unrelated lifecycle removed entries")
	}
	b.Close()
	if err := b.Submit(base); !errors.Is(err, ErrEscalationClosed) {
		t.Fatal(err)
	}
	fresh := NewRootEscalationBroker(&foldFakeClock{}, 0, nil, nil)
	if fresh.Has("a") || fresh.PendingForChild("child") != 0 {
		t.Fatal("restart retained state")
	}
}
func TestRootEscalationBrokerConcurrentResolve(t *testing.T) {
	t.Parallel()
	b := NewRootEscalationBroker(&foldFakeClock{}, 0, nil, nil)
	calls := 0
	var mu sync.Mutex
	if err := b.Submit(foldSubmission("a", func(bool, string, EscalationTerminalReason) { mu.Lock(); calls++; mu.Unlock() })); err != nil {
		t.Fatal(err)
	}
	req := b.PendingForRoot("root")[0]
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := b.Resolve("root", "a", req.Nonce, true, "")
			if err != nil && !errors.Is(err, ErrEscalationNotFound) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if calls != 1 {
		t.Fatal(calls)
	}
}
func TestEscalationAdapterRegistry(t *testing.T) {
	t.Parallel()
	r := DefaultEscalationAdapterRegistry()
	raw, _ := json.Marshal(r.Descriptors())
	for _, bad := range []string{"261118-", "agents-plugin-tool/", "ai-docs/"} {
		if strings.Contains(string(raw), bad) {
			t.Fatalf("shipped descriptor leaked %s", bad)
		}
	}
	descs := r.Descriptors()
	if len(descs) != 6 {
		t.Fatal(descs)
	}
	descs[0].Kinds[0] = EscalationDeniedOperation
	d, ok := r.Lookup("claude_child")
	if !ok || !d.Wired || d.SupportsRetry || d.Kinds[0] != EscalationPendingOperation {
		t.Fatal(d)
	}
	b := NewRootEscalationBroker(&foldFakeClock{}, 0, nil, nil)
	a, err := r.Adapter("claude_child", b)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Submit(EscalationSubmission{Kind: EscalationDeniedOperation}); err == nil {
		t.Fatal("Claude accepted retry")
	}
	if err := a.Submit(foldSubmission("a", func(bool, string, EscalationTerminalReason) {})); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"codex", "acp", "werk", "hosted_exec", "sidecar_auto", "unknown"} {
		if _, err := r.Adapter(name, b); err == nil {
			t.Fatalf("wired %s", name)
		}
	}
	b.Close()
}

type foldReentrantClock struct {
	foldFakeClock
	arm func(func())
}

func (c *foldReentrantClock) AfterFunc(d time.Duration, fn func()) EscalationTimer {
	c.arm(fn)
	return c.foldFakeClock.AfterFunc(d, fn)
}
func TestRootEscalationBrokerReentrantTimerArming(t *testing.T) {
	t.Parallel()
	for _, timeout := range []bool{false, true} {
		t.Run(map[bool]string{false: "cancel", true: "immediate-timeout"}[timeout], func(t *testing.T) {
			c := &foldReentrantClock{}
			b := NewRootEscalationBroker(c, time.Second, nil, nil)
			calls := 0
			c.arm = func(fn func()) {
				if timeout {
					fn()
				} else {
					b.CancelChild("child")
				}
			}
			sub := foldSubmission("a", func(allow bool, _ string, r EscalationTerminalReason) {
				calls++
				if allow {
					t.Error("allowed")
				}
				want := EscalationCanceled
				if timeout {
					want = EscalationTimeout
				}
				if r != want {
					t.Error(r)
				}
				b.Has("a")
			})
			if err := b.Submit(sub); err != nil {
				t.Fatal(err)
			}
			if calls != 1 || b.Has("a") {
				t.Fatal("arm race left pending", calls)
			}
			if len(c.timers) != 1 {
				t.Fatal("missing timer")
			}
			c.timers[0].mu.Lock()
			stopped := c.timers[0].stopped
			c.timers[0].mu.Unlock()
			if !stopped {
				t.Fatal("timer leaked after settlement during arm")
			}
		})
	}
}

func TestRootEscalationBrokerDeniedSuccessAndTimeout(t *testing.T) {
	t.Parallel()
	for _, allow := range []bool{true, false} {
		t.Run(map[bool]string{true: "allow", false: "timeout"}[allow], func(t *testing.T) {
			c := &foldFakeClock{}
			b := NewRootEscalationBroker(c, 0, nil, nil)
			retries, settled := 0, 0
			sub := foldSubmission("a", func(a bool, _ string, r EscalationTerminalReason) {
				settled++
				if a || r != EscalationTimeout {
					t.Errorf("%v %s", a, r)
				}
			})
			sub.Kind = EscalationDeniedOperation
			sub.Retryer = foldRetryer{func(ApprovalRequest, string) error { retries++; return nil }}
			if err := b.Submit(sub); err != nil {
				t.Fatal(err)
			}
			req := b.PendingForRoot("root")[0]
			if allow {
				if _, err := b.Resolve("root", "a", req.Nonce, true, ""); err != nil {
					t.Fatal(err)
				}
			}
			c.advance(DefaultRootEscalationTimeout, true)
			if allow {
				if retries != 1 || settled != 0 {
					t.Fatal(retries, settled)
				}
			} else if retries != 0 || settled != 1 {
				t.Fatal(retries, settled)
			}
		})
	}
}
