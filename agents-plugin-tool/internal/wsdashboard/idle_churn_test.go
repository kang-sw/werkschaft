package wsdashboard

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Idle-churn baselines for the 261223 daemon mailbox/spawn/index ticket:
// matched owned-live fixtures measuring the actual wsstate.FileIOCounters
// file operations behind RefreshKnown and a full readLane (RefreshSession).
//
// Fixture shape: 100 non-ended sessions, every one OwnedLive, with
// registration files and session directories aged 1h (past the 2s racy
// window, as a long-idle session). One benchmark iteration is 100
// sessions of work in both: one RefreshKnown call (every known row) vs
// one RefreshSession call per session (full readLane per row).

const idleChurnSessions = 100

type idleChurnIndexFixture struct {
	idx *Index
	ids []string
}

func newIdleChurnIndexFixture(tb testing.TB) *idleChurnIndexFixture {
	tb.Helper()
	dir, project := tb.TempDir(), tb.TempDir()
	ids := make([]string, 0, idleChurnSessions)
	aged := time.Now().Add(-time.Hour)
	for i := range idleChurnSessions {
		id := fmt.Sprintf("idle%03d", i)
		reg := Registration{
			ReplyID:      id,
			Project:      project,
			Harness:      "claude",
			RegisteredAt: stampFor(testNow),
			HeartbeatAt:  stampFor(testNow),
		}
		if err := WriteRegistration(dir, reg); err != nil {
			tb.Fatalf("WriteRegistration %s: %v", id, err)
		}
		// Age file and directory past the racy window so the warm
		// registration cache can serve by metadata, as on an idle daemon.
		for _, p := range []string{filepath.Join(SessionDir(dir, id), registrationFileName), SessionDir(dir, id)} {
			if err := os.Chtimes(p, aged, aged); err != nil {
				tb.Fatal(err)
			}
		}
		ids = append(ids, id)
	}

	idx := NewIndex(IndexOptions{
		Dir:         dir,
		Source:      newFakeSource(),
		Now:         func() time.Time { return testNow },
		LabelLookup: func(string) string { return "" },
		OwnedLive:   func(string) bool { return true },
	})
	tb.Cleanup(idx.Close)
	idx.Refresh()
	idx.Settle()
	// Warm every lane and the stable registration cache before timing.
	for _, id := range ids {
		idx.RefreshSession(id)
	}
	return &idleChurnIndexFixture{idx: idx, ids: ids}
}

// idleChurnReportIO reports the per-iteration counted file operations:
// session-directory stats (index_persistence.go readIndexStamp),
// registration stats and reads (registry.go readRegistration), and the
// process-wide counted total over the loop.
func idleChurnReportIO(b *testing.B, before, after map[string]int64, sessions int) {
	b.Helper()
	n := float64(b.N)
	b.ReportMetric(float64(ioDelta(before, after, "index_persistence.go", "stat"))/n, "dir-stat/op")
	b.ReportMetric(float64(ioDelta(before, after, "registry.go", "stat"))/n, "reg-stat/op")
	b.ReportMetric(float64(ioDelta(before, after, "registry.go", "read_file"))/n, "reg-read/op")
	b.ReportMetric(float64(after["file_io_total"]-before["file_io_total"])/n, "file-ops/op")
	b.ReportMetric(float64(sessions), "sessions")
}

// BenchmarkIdleRefreshKnownOwnedLive is the 5-minute backstop over 100
// owned-live known rows: pre-change one session-directory stat per row.
func BenchmarkIdleRefreshKnownOwnedLive(b *testing.B) {
	fx := newIdleChurnIndexFixture(b)
	before := wsstate.FileIOCounters()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		fx.idx.RefreshKnown()
	}
	b.StopTimer()
	after := wsstate.FileIOCounters()
	if len(fx.ids) != idleChurnSessions {
		b.Fatalf("fixture sessions = %d, want %d", len(fx.ids), idleChurnSessions)
	}
	idleChurnReportIO(b, before, after, len(fx.ids))
}

// BenchmarkIdleRefreshSessionFullOwnedLive is the matched full readLane:
// one RefreshSession (full=true) per fixture session per iteration, so
// pre-change owned-live rows still pay a directory stat and a
// lease=0 registration stat (metadata-cache read when stable).
func BenchmarkIdleRefreshSessionFullOwnedLive(b *testing.B) {
	fx := newIdleChurnIndexFixture(b)
	before := wsstate.FileIOCounters()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, id := range fx.ids {
			fx.idx.RefreshSession(id)
		}
	}
	b.StopTimer()
	after := wsstate.FileIOCounters()
	idleChurnReportIO(b, before, after, len(fx.ids))
}
