package wsagent

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsredact"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Every token here is synthetic or drawn for the test, and no failure message
// prints one.

func syntheticBearer(n int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("synthetic bearer %d", n)))
	return hex.EncodeToString(sum[:])
}

// newLiveTokenRunner is a runner with an endpoint and nothing started.
func newLiveTokenRunner() (*Runner, *testClock) {
	clock := &testClock{now: time.Unix(1_000_000, 0)}
	return &Runner{endpoint: "http://127.0.0.1:1", rejoined: make(chan struct{}), opts: Options{Now: clock.Now}}, clock
}

// masksToken reports whether a surface wired to lookup hides token.
func masksToken(lookup wsredact.LiveLookup, token string) bool {
	return token != "" && lookup.Mask("x "+token+" y") == "x *** y"
}

func assertMasked(t *testing.T, r *Runner, when string, tokens map[string]string) {
	t.Helper()
	for name, token := range tokens {
		if !masksToken(r.LiveTokens, token) {
			t.Errorf("%s: the %s token is not masked", when, name)
		}
	}
}

func assertReadable(t *testing.T, r *Runner, when string, tokens map[string]string) {
	t.Helper()
	for name, token := range tokens {
		if token == "" || masksToken(r.LiveTokens, token) {
			t.Errorf("%s: the %s token is empty or still masked", when, name)
		}
	}
}

// assertRetired checks that tokens are masked only for the retention time.
// It moves the clock to its end.
func assertRetired(t *testing.T, r *Runner, clock *testClock, tokens map[string]string) {
	t.Helper()
	clock.advance(liveTokenRetention - time.Nanosecond)
	assertMasked(t, r, "just before the retention ends", tokens)
	clock.advance(time.Nanosecond)
	assertReadable(t, r, "after the retention", tokens)
}

func TestLiveTokenCapabilityIssueAndRevoke(t *testing.T) {
	var none *Runner
	r, clock := newLiveTokenRunner()
	if none.LiveTokens() != nil || r.LiveTokens() != nil {
		t.Fatal("a snapshot exists before the first token")
	}
	first, _, association := r.issueStartToken("w1", "")
	other, _ := r.issueToken("w2", "")
	assertMasked(t, r, "after the issue", map[string]string{"first": first, "other": other})
	assertReadable(t, r, "after the issue", map[string]string{"association (not a credential)": association})

	second, _ := r.issueToken("w1", "")
	assertMasked(t, r, "after a new issue", map[string]string{"voided": first, "second": second, "other": other})
	assertRetired(t, r, clock, map[string]string{"voided": first})

	beforeRevoke := r.LiveTokens()
	r.revokeToken("w1")
	assertMasked(t, r, "after the revocation", map[string]string{"revoked": second, "other": other})
	assertRetired(t, r, clock, map[string]string{"revoked": second})
	assertMasked(t, r, "long after", map[string]string{"other": other})
	// A snapshot a reader already holds never changes.
	if !masksToken(func() *wsredact.LiveTokens { return beforeRevoke }, second) {
		t.Error("the revocation changed a snapshot that was already published")
	}

	r.revokeCapabilityToken("w2")
	assertMasked(t, r, "after the capability revocation", map[string]string{"other": other})
	assertRetired(t, r, clock, map[string]string{"other": other})
}

func TestLiveTokenSessionAttachAndVoid(t *testing.T) {
	r, clock := newLiveTokenRunner()
	first := r.attachMCP("c1", "", nil, "/w", 0, BackendCodex)
	if first == nil {
		t.Fatal("attachMCP returned no session")
	}
	firstToken := first.Token
	assertMasked(t, r, "after the attach", map[string]string{"first": firstToken})
	second := r.attachMCP("c1", "", nil, "/w", 0, BackendCodex)
	assertMasked(t, r, "after a new attach", map[string]string{"voided": firstToken, "second": second.Token})
	assertRetired(t, r, clock, map[string]string{"voided": firstToken})
	assertMasked(t, r, "after the retention", map[string]string{"second": second.Token})
	r.revokeToken("c1") // The process ended.
	assertRetired(t, r, clock, map[string]string{"second": second.Token})
}

func TestLiveTokenStartupBatch(t *testing.T) {
	r, clock := newLiveTokenRunner()
	shared, replaced, latest, attached, single := syntheticBearer(0), syntheticBearer(1), syntheticBearer(2), syntheticBearer(3), syntheticBearer(4)
	r.attachMCP("c4", attached, nil, "/w", 1, BackendCodex)
	batch := []pendingMCPToken{
		newPendingMCPToken("c1", shared),
		newPendingMCPToken("c2", replaced),
		newPendingMCPToken("c3", shared), // The same value again: the later owner wins.
		newPendingMCPToken("c2", latest), // The same conversation again: the later value wins.
		newPendingMCPToken("c5", single),
		newPendingMCPToken("c4", attached), // Already restored.
		newPendingMCPToken("", syntheticBearer(5)),
		newPendingMCPToken("c6", ""),
	}
	r.registerPendingMCPRecoveries(nil)
	r.registerPendingMCPRecoveries(batch)

	r.mu.Lock()
	owners := map[string]string{}
	for id, token := range r.mcpPendingByID {
		if p := r.mcpPending[token]; p == nil || p.replyID != id {
			t.Errorf("the pending entry of %s belongs to another conversation", id)
		}
		owners[id] = token
	}
	pending := len(r.mcpPending)
	r.mu.Unlock()
	if pending != 3 || len(owners) != 3 || owners["c3"] != shared || owners["c2"] != latest || owners["c5"] != single {
		t.Fatalf("%d pending tokens for %d conversations, want the last registration of c2, c3 and c5", pending, len(owners))
	}
	for i, wantReleased := range []bool{true, true, false, false, false} {
		if recycleClosed(batch[i].recovery.done) != wantReleased {
			t.Errorf("batch entry %d: waiters released = %v, want %v", i, !wantReleased, wantReleased)
		}
	}
	live := map[string]string{"shared": shared, "latest": latest, "single": single, "attached": attached}
	assertMasked(t, r, "during startup", live)

	// Restoring a pending token changes nothing a reader can see.
	published := r.LiveTokens()
	r.attachMCP("c3", shared, nil, "/w", 2, BackendCodex)
	if !recycleClosed(batch[2].recovery.done) || recycleClosed(batch[3].recovery.done) {
		t.Error("the restore did not release exactly its own waiters")
	}
	r.attachMCP("c3", shared, nil, "/w", 2, BackendCodex) // A second rejoin of the same process.
	if r.LiveTokens() != published {
		t.Error("restoring a pending token published a new snapshot")
	}
	clock.advance(2 * liveTokenRetention)
	assertMasked(t, r, "long after startup", live)

	r.finishMCPRejoinWithActive(map[string]bool{"c2": true}) // c5 is given up.
	if !recycleClosed(batch[4].recovery.done) || recycleClosed(batch[3].recovery.done) {
		t.Error("the end of the rejoin did not release exactly the waiters it gave up")
	}
	assertMasked(t, r, "after the rejoin", live)
	assertRetired(t, r, clock, map[string]string{"given up": single})

	r.clearPendingMCPRecovery("c2")
	// A recovery that was given up can still restore its token.
	r.attachMCP("c2", latest, nil, "/w", 3, BackendCodex)
	clock.advance(2 * liveTokenRetention)
	assertMasked(t, r, "after a late restore", map[string]string{"latest": latest, "shared": shared, "attached": attached})

	r.registerPendingMCPRecovery("c7", replaced)
	r.mu.Lock()
	r.clearAllPendingMCPRecoveryLocked()
	r.mu.Unlock()
	assertRetired(t, r, clock, map[string]string{"cleared": replaced})
}

func TestLiveTokenNoOpKeepsSnapshot(t *testing.T) {
	r, _ := newLiveTokenRunner()
	r.issueToken("w1", "")
	session := r.attachMCP("w1", "", nil, "/w", 0, BackendCodex)
	r.registerPendingMCPRecovery("w2", syntheticBearer(0))
	published := r.LiveTokens()
	for _, step := range []struct {
		name string
		run  func()
	}{
		{"revoking an unknown conversation", func() { r.revokeToken("unknown") }},
		{"revoking an unknown capability", func() { r.revokeCapabilityToken("unknown") }},
		{"clearing an unknown recovery", func() { r.clearPendingMCPRecovery("unknown") }},
		{"an empty batch", func() { r.registerPendingMCPRecoveries(nil) }},
		{"registering a pending token again", func() { r.registerPendingMCPRecovery("w2", syntheticBearer(0)) }},
		{"moving a pending token", func() { r.registerPendingMCPRecovery("w3", syntheticBearer(0)) }},
		{"registering an attached token", func() { r.registerPendingMCPRecovery("w1", session.Token) }},
		{"voiding an unknown conversation", func() { r.mu.Lock(); r.voidMCPLocked("unknown"); r.mu.Unlock() }},
	} {
		step.run()
		if r.LiveTokens() != published {
			t.Fatalf("%s published a new snapshot", step.name)
		}
	}
}

func TestLiveTokenRetiredCap(t *testing.T) {
	r, clock := newLiveTokenRunner()
	const extra = 6
	token := syntheticBearer
	id := func(n int) string { return fmt.Sprintf("c%d", n) }
	var batch []pendingMCPToken
	for n := range maxRetiredLiveTokens + extra {
		batch = append(batch, newPendingMCPToken(id(n), token(n)))
	}
	r.registerPendingMCPRecoveries(batch)
	// assertRange checks that exactly the tokens [from, to) of total are masked.
	assertRange := func(when string, from, to, total int) {
		t.Helper()
		for n := range total {
			if want := from <= n && n < to; masksToken(r.LiveTokens, token(n)) != want {
				t.Fatalf("%s: token %d masked = %v, want %v", when, n, !want, want)
			}
		}
	}
	assertRange("while all are pending", 0, len(batch), len(batch))

	// One publication revokes more than the cap, in this order.
	r.mu.Lock()
	for n := range batch {
		r.clearPendingMCPRecoveryByIDLocked(id(n))
	}
	r.publishLiveTokensLocked()
	r.mu.Unlock()
	assertRange("after the batch", extra, len(batch), len(batch))

	// At the cap, a token that only changes maps takes no retired slot.
	clock.advance(time.Minute)
	next := len(batch)
	r.registerPendingMCPRecovery("late", token(next))
	r.attachMCP("late", token(next), nil, "/w", 1, BackendCodex)
	assertRange("after a restore at the cap", extra, next+1, next+1)
	// A revoked one drops the oldest.
	r.revokeToken("late")
	assertRange("after one more revocation", extra+1, next+1, next+1)

	clock.advance(liveTokenRetention - time.Minute)
	assertRange("once the batch expired", next, next+1, next+1)
	// The next publication also frees what expired.
	r.issueToken("w1", "")
	r.mu.Lock()
	kept := len(r.liveTokens.retired)
	r.mu.Unlock()
	if kept != 1 {
		t.Errorf("%d revoked tokens kept after the batch expired, want 1", kept)
	}
	clock.advance(time.Minute)
	assertRange("once all expired", 0, 0, next+1)
}

func TestLiveTokenRecycleRetiresTheLoser(t *testing.T) {
	for _, c := range []struct {
		name  string
		pid   int
		match bool
	}{{"match", 5001, true}, {"mismatch", 9999, false}} {
		t.Run(c.name, func(t *testing.T) {
			r, _, dir := newRecycleUnitRunner(t)
			clock := newTestClock()
			r.opts.Now = clock.Now
			conv := recycleUnitConv(r, "w1", BackendAgy, dir, false, false)
			cand := recycleMakeCandidate(t, r, conv, true, true)
			recyclePark(t, r, cand)
			parked := cand.session.Token
			assertRetired(t, r, clock, map[string]string{"parked capability": cand.capTok})
			assertMasked(t, r, "while parked", map[string]string{"parked": parked})

			session, entry, capability := recycleStageNext(t, r, conv, true, true)
			staged := entry.token
			assertMasked(t, r, "while staged", map[string]string{"parked": parked, "staged": staged, "capability": capability})

			if session.finalizeRecycle("gs-gen1-1", c.pid, recycleHarnessEnv) != c.match {
				t.Fatalf("finalizeRecycle = %v, want %v", !c.match, c.match)
			}
			winner, loser := parked, staged
			if !c.match {
				winner, loser = staged, parked
			}
			if session.Token != winner {
				t.Fatal("the session does not hold the winner's token")
			}
			assertRetired(t, r, clock, map[string]string{"loser's": loser})
			assertMasked(t, r, "after the retention", map[string]string{"winner's": winner, "capability": capability})
		})
	}
}

func TestLiveTokenDropParked(t *testing.T) {
	r, _, dir := newRecycleUnitRunner(t)
	clock := newTestClock()
	r.opts.Now = clock.Now
	conv := recycleUnitConv(r, "w1", BackendAgy, dir, false, false)
	cand := recycleMakeCandidate(t, r, conv, false, true)
	drop := func() {
		r.mu.Lock()
		r.dropParkedLocked("w1")
		r.mu.Unlock()
	}
	published := r.LiveTokens()
	drop() // A live conversation keeps its entry.
	if r.LiveTokens() != published {
		t.Fatal("dropping a conversation that is not parked published a new snapshot")
	}
	recyclePark(t, r, cand)
	_, entry, _ := recycleStageNext(t, r, conv, false, true)
	r.mu.Lock()
	if r.parked == nil {
		r.parked = map[string]bool{}
	}
	r.parked["w1"] = true
	r.mu.Unlock()
	drop()
	if recycleEntryOf(r, cand.session.Token) != nil || recycleEntryOf(r, entry.token) != nil {
		t.Fatal("dropping the parked conversation kept an entry")
	}
	assertRetired(t, r, clock, map[string]string{"parked": cand.session.Token, "staged": entry.token})
}

// Readers never wait for r.mu, and a token handed out is already masked.
func TestLiveTokenConcurrentReaders(t *testing.T) {
	r, _ := newLiveTokenRunner()
	stable, _ := r.issueToken("stable", "")
	r.mu.Lock()
	masked := masksToken(r.LiveTokens, stable)
	r.mu.Unlock()
	if !masked {
		t.Fatal("the stable token is not masked")
	}

	const readers, rounds = 4, 100
	var handedOut atomic.Value
	handedOut.Store(stable)
	stop, started := make(chan struct{}), make(chan struct{}, readers)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer close(stop)
	for range readers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for first := true; ; first = false {
				latest := handedOut.Load().(string)
				if !masksToken(r.LiveTokens, latest) || !masksToken(r.LiveTokens, stable) {
					t.Error("a reader saw a snapshot without a token already handed out")
					if first {
						started <- struct{}{}
					}
					return
				}
				if first {
					started <- struct{}{}
				}
				select {
				case <-stop:
					return
				default:
				}
			}
		}()
	}
	for range readers {
		wstestutil.WaitSignal(t, "a reader's first read", started)
	}
	for n := range rounds {
		capability, _ := r.issueToken("w1", "")
		handedOut.Store(capability)
		session := r.attachMCP("w1", "", nil, "/w", 0, BackendCodex)
		handedOut.Store(session.Token)
		pending := syntheticBearer(n)
		r.registerPendingMCPRecovery("w2", pending)
		handedOut.Store(pending)
		r.revokeToken("w1")
		r.clearPendingMCPRecovery("w2")
	}
}
