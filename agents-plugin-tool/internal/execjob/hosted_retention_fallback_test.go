package execjob

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestHostedRetentionActiveOwnerAtHistoryCap(t *testing.T) {
	for _, floor := range []int{10, 20} {
		t.Run(fmt.Sprintf("floor=%d", floor), func(t *testing.T) {
			fx := newHostedFixture(t, time.Second)
			h := fx.h
			defer h.Close()
			now := time.Unix(2000000, 0)
			h.opts.Now = func() time.Time { return now }
			if floor == 20 {
				h.opts.MinOwnerRetained = floor
			}
			if h.opts.MinOwnerRetained != floor || h.opts.MaxHistoryJobs != 10000 {
				t.Fatalf("unexpected floor/cap %d/%d", h.opts.MinOwnerRetained, h.opts.MaxHistoryJobs)
			}
			// 9,997 rows about two days old, two or three per inactive owner.
			base := now.Add(-48 * time.Hour).UnixMilli()
			h.mu.Lock()
			for i := 0; i < 9997; i++ {
				retentionBudgetJob(h, fmt.Sprintf("old-%d", i), fmt.Sprintf("owner-%d", i%3899), base+int64(i))
			}
			h.mu.Unlock()
			last := floor
			if floor == 10 {
				last++ // The eleventh completion reactivates protected eviction.
			}
			for n := 1; n <= last; n++ {
				end := now.Add(time.Duration(n-last) * time.Second)
				completeRetentionJob(t, h, fmt.Sprintf("active-%d", n), "active", end.UnixMilli()-1, end.Format(time.RFC3339Nano))
				if n <= 3 {
					continue
				}
				victim, owner := fmt.Sprintf("old-%d", n-4), fmt.Sprintf("owner-%d", n-4)
				if n > floor {
					victim, owner = "active-1", "active"
				}
				if len(fx.store.deleted) != n-3 || fx.store.deleted[n-4] != victim {
					t.Fatalf("completion %d: deletions %v, want next victim %s", n, fx.store.deleted, victim)
				}
				if _, err := h.Get(owner, victim); !errors.Is(err, ErrExecEvicted) {
					t.Fatalf("Get(%s, %s) = %v, want eviction", owner, victim, err)
				}
				if h.retention.finished != 10000 || h.retention.bytes >= h.opts.MaxResidentBytes {
					t.Fatalf("completion %d: count=%d bytes=%d", n, h.retention.finished, h.retention.bytes)
				}
				for i := max(1, n-floor+1); i <= n; i++ {
					id := fmt.Sprintf("active-%d", i)
					if v, err := h.Get("active", id); err != nil || string(v.Tails[StreamCombined]) != id {
						t.Fatalf("Get(%s) output=%q, err=%v", id, v.Tails[StreamCombined], err)
					}
					if _, tail, err := h.Tail("active", id, 0); err != nil || string(tail.Data) != id {
						t.Fatalf("Tail(%s) output=%q, err=%v", id, tail.Data, err)
					}
				}
			}
			assertRetentionIndex(t, h)
		})
	}
}

func TestHostedRetentionEndSeq(t *testing.T) {
	for _, tc := range []struct {
		name  string
		floor int
	}{{"protected", 1}, {"fallback", 10}} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newHostedFixture(t, time.Second)
			h := fx.h
			defer h.Close()
			h.opts.Now = func() time.Time { return time.UnixMilli(100) }
			h.opts.MinOwnerRetained = tc.floor
			// Sequence zero precedes live jobs, even with a later start.
			restored := retentionBudgetJob(h, "restored", "one", 100)
			restored.row.StartedAt = 99
			first := completeRetentionJob(t, h, "z", "one", 90, "")
			second := completeRetentionJob(t, h, "b", "one", 80, "")
			third := completeRetentionJob(t, h, "a", "one", 80, "")
			if first.endSeq == 0 || first.endSeq >= second.endSeq || second.endSeq >= third.endSeq ||
				compareRetentionAge(restored, first) >= 0 || compareRetentionAge(first, second) >= 0 || compareRetentionAge(second, third) >= 0 {
				t.Errorf("wrong same-millisecond order: restored, z(%d), b(%d), a(%d)", first.endSeq, second.endSeq, third.endSeq)
			}
			h.opts.MaxHistoryJobs = 1
			h.pruneBeforeAdmit()
			if !slices.Equal(fx.store.deleted, []string{"restored", "z", "b"}) {
				t.Fatalf("same-millisecond victims %v", fx.store.deleted)
			}
			assertRetentionIndex(t, h)
		})
	}
}

func TestHostedRetentionLateHolderExit(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	h := fx.h
	defer h.Close()
	now := time.Unix(2000000, 0)
	h.opts.Now = func() time.Time { return now }
	started := now.Add(-time.Minute).UnixMilli()
	newer := completeRetentionJob(t, h, "newer", "one", started, "")
	older := completeRetentionJob(t, h, "older", "one", started, now.Add(-time.Second).Format(time.RFC3339Nano))
	if older.endSeq <= newer.endSeq || compareRetentionAge(older, newer) >= 0 ||
		h.retention.jobs.head.job != older || h.retention.owners["one"].jobs.head.job != older {
		t.Errorf("late exit ordered incorrectly: global=%s owner=%s", h.retention.jobs.head.job.row.ID, h.retention.owners["one"].jobs.head.job.row.ID)
	}
	h.opts.MaxHistoryJobs = 1
	h.pruneBeforeAdmit()
	if !slices.Equal(fx.store.deleted, []string{"older"}) {
		t.Fatalf("late exit victims %v", fx.store.deleted)
	}
	assertRetentionIndex(t, h)
}

func TestHostedRetentionFallbackGuardedPrefix(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	h := fx.h
	defer h.Close()
	base := h.opts.Now().UnixMilli() - 100
	for i := 0; i < 8; i++ {
		j := retentionBudgetJob(h, fmt.Sprint(i), "one", base+int64(i))
		j.holderPinned = i < 3
	}
	before := h.retention.visits
	h.opts.MaxHistoryJobs = 5
	h.pruneBeforeAdmit()
	if !slices.Equal(fx.store.deleted, []string{"3", "4", "5"}) {
		t.Fatalf("guarded prefix victims %v", fx.store.deleted)
	}
	if got := h.retention.visits - before; got != 1+3+3 {
		t.Errorf("visited %d, want one heap top, three guards and three victims", got)
	}
	assertRetentionIndex(t, h)
	// A new prune must reconsider the previously guarded prefix.
	h.jobs["0"].holderPinned = false
	h.opts.MaxHistoryJobs--
	h.pruneBeforeAdmit()
	if !slices.Equal(fx.store.deleted, []string{"3", "4", "5", "0"}) {
		t.Fatalf("victims after guard release %v", fx.store.deleted)
	}
	assertRetentionIndex(t, h)
}
