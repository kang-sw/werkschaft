package wsagent

import (
	"context"
	"testing"
	"time"
)

// startRedirectCacheRunner starts a wsmeta-backed runner whose redirect cache
// holds at most cacheCap entries (0 keeps the default).
func startRedirectCacheRunner(t *testing.T, cacheCap int) *leadHarness {
	t.Helper()
	h := newLeadHarness(t)
	store, snap := openCutoverTestMeta(t, h.dir)
	r := NewRunner(h.opts)
	r.sessionRedirectCache.cap = cacheCap
	r.SetMeta(store, snap)
	r.Start(nil)
	t.Cleanup(r.Close)
	h.runner = r
	return h
}

func assertRedirect(t *testing.T, r *Runner, id, want string) {
	t.Helper()
	target, ok := r.MailRedirect(id)
	if want == "" {
		if ok || target != "" {
			t.Fatalf("MailRedirect(%s) = (%q, %v), want no redirect", id, target, ok)
		}
		return
	}
	if !ok || target != want {
		t.Fatalf("MailRedirect(%s) = (%q, %v), want (%q, true)", id, target, ok, want)
	}
}

func TestSessionRedirectCacheEvictsAndColdLookupFindsEvicted(t *testing.T) {
	t.Parallel()
	h := startRedirectCacheRunner(t, 2)
	r := h.runner
	for _, p := range [][2]string{{"evicta1", "evictd1"}, {"evicta2", "evictd2"}, {"evicta3", "evictd3"}} {
		if err := r.recordSessionRedirect(p[0], p[1], time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if n := r.sessionRedirectCache.len(); n != 2 {
		t.Fatalf("cache entries = %d, want the cap 2", n)
	}

	// The newest tombstone is answered from the cache.
	assertRedirect(t, r, "evicta3", "evictd3")
	if n := r.sessionRedirectColdReads.Load(); n != 0 {
		t.Fatalf("cold reads after a cached hit = %d, want 0", n)
	}

	// The evicted one costs one primary-key lookup, then is cached again.
	assertRedirect(t, r, "evicta1", "evictd1")
	if n := r.sessionRedirectColdReads.Load(); n != 1 {
		t.Fatalf("cold reads after an evicted lookup = %d, want 1", n)
	}
	assertRedirect(t, r, "evicta1", "evictd1")
	if n := r.sessionRedirectColdReads.Load(); n != 1 {
		t.Fatalf("cold reads after a repeated lookup = %d, want 1", n)
	}
	if n := r.sessionRedirectCache.len(); n != 2 {
		t.Fatalf("cache entries after refill = %d, want 2", n)
	}

	// Revival guards stay correct for a tombstone outside the cache.
	if !r.RetiredByMove("evicta2") {
		t.Fatal("RetiredByMove(evicted tombstone) = false, want true")
	}
	if n := r.sessionRedirectColdReads.Load(); n != 2 {
		t.Fatalf("cold reads after RetiredByMove of an evicted id = %d, want 2", n)
	}
}

func TestSessionRedirectNegativeCacheInvalidatedByRecord(t *testing.T) {
	t.Parallel()
	h := startRedirectCacheRunner(t, 0)
	r := h.runner

	assertRedirect(t, r, "negsrc1", "")
	assertRedirect(t, r, "negsrc1", "")
	if r.RetiredByMove("negsrc1") {
		t.Fatal("RetiredByMove(unknown) = true")
	}
	if n := r.sessionRedirectColdReads.Load(); n != 1 {
		t.Fatalf("cold reads for repeated negative lookups = %d, want 1 (cached)", n)
	}

	if err := r.recordSessionRedirect("negsrc1", "negdst1", time.Now()); err != nil {
		t.Fatal(err)
	}
	assertRedirect(t, r, "negsrc1", "negdst1")
	if !r.RetiredByMove("negsrc1") {
		t.Fatal("RetiredByMove after record = false, want true")
	}
	if n := r.sessionRedirectColdReads.Load(); n != 1 {
		t.Fatalf("cold reads after record = %d, want 1 (the record replaced the negative entry)", n)
	}

	if err := r.forgetSessionRedirect("negsrc1"); err != nil {
		t.Fatal(err)
	}
	assertRedirect(t, r, "negsrc1", "")
	if r.RetiredByMove("negsrc1") {
		t.Fatal("RetiredByMove after forget = true, want false")
	}
	if _, found, err := r.meta.SessionRedirect(context.Background(), "negsrc1"); err != nil || found {
		t.Fatalf("meta.SessionRedirect after forget = found=%v err=%v, want gone", found, err)
	}
}

func TestSessionRedirectOpenSessionLookupsSkipMeta(t *testing.T) {
	t.Parallel()
	h := startRedirectCacheRunner(t, 0)
	r := h.runner
	open := h.lead(BackendClaude, LeadOptions{Label: "Open Lookup"})
	closing := h.lead(BackendClaude, LeadOptions{Label: "Closed Lookup"})
	if _, err := r.CloseConversation(closing.ID); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 3; i++ {
		for _, id := range []string{open.ID, closing.ID} {
			assertRedirect(t, r, id, "")
			if r.RetiredByMove(id) {
				t.Fatalf("RetiredByMove(%s) = true", id)
			}
		}
	}
	if n := r.sessionRedirectColdReads.Load(); n != 0 {
		t.Fatalf("cold reads for resident sessions = %d, want 0", n)
	}
}
