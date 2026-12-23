package wsagent

import (
	"fmt"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// Idle-churn baseline for the 261223 daemon mailbox/spawn/index ticket:
// one parent with ~2k direct idle children, seeded repeatedly through the
// real eligible seedSpawnRows path. The parent/live-writer construction
// mirrors spawn_selection_test.go; the writer is warmed with one real
// seed pass before the timer starts so every measured pass re-projects
// rows a previous pass already left.
//
// Fixture shape: 2,000 direct open (never closed, so no closed-record
// hydration) idle children of "parent". Each carries a realistic record
// and resident payload: profile/backend/root/cwd/session, model/effort,
// one ext-chat access entry, two model observations plus the latest
// pointer, one batch view with two calls, and context-token/window
// state. Distinct CreatedAt stamps (1s apart) make the newest-first
// idle selection deterministic.

const idleChurnSpawnChildren = 2000

func newIdleChurnSpawnParent(tb testing.TB) *conv {
	tb.Helper()
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	r := NewRunner(Options{Now: func() time.Time { return now }})
	root := tb.TempDir()
	parent := &conv{
		r:    r,
		rec:  Record{ReplyID: "parent", WSKey: "parent-key", Backend: "pi", Root: root, Cwd: root},
		live: newLiveWriter(tb.TempDir(), "parent-key", "pi", r.opts.Now, io.Discard),
	}
	r.convs["parent"] = parent

	base := now.Add(-time.Hour)
	for i := range idleChurnSpawnChildren {
		id := fmt.Sprintf("idle%04d", i)
		created := base.Add(time.Duration(i) * time.Second)
		tokens := float64(12_000 + i)
		obs := []wslive.ModelObservation{
			{ID: fmt.Sprintf("%s-o0", id), Model: "gpt-5.3-codex", Source: "pi.assistant", At: created.UnixMilli(), Effort: "high"},
			{ID: fmt.Sprintf("%s-o1", id), Model: "gpt-5.3-codex", Source: "pi.assistant", At: created.UnixMilli() + 500, Effort: "high"},
		}
		latest := obs[1]
		started := created.UnixMilli()
		c := &conv{
			r: r,
			rec: Record{
				ReplyID:         id,
				WSKey:           id + "-key",
				Profile:         "worker",
				Backend:         "pi",
				Root:            root,
				Cwd:             filepath.Join(root, "agents-plugin-tool", "internal", "wsagent"),
				SessionID:       fmt.Sprintf("backend-session-%04d", i),
				Model:           "gpt-5.3-codex",
				Provider:        "openai-codex",
				Effort:          "high",
				CreatedAt:       created.Format(time.RFC3339),
				CreatedUnixNano: created.UnixNano(),
				ExtChatAccess:   []string{"idle-chat"},
				Parent:          &ParentRef{Kind: ParentConversation, ReplyID: "parent"},
			},
			observed:      &latest,
			observations:  obs,
			contextTokens: &tokens,
			contextWindow: 272_000,
			batches: []wslive.BatchView{{
				Epoch:     fmt.Sprintf("epoch-%d", i),
				Seq:       int64(i + 1),
				ToolNames: []string{"fs_read", "fs_grep"},
				CallCount: 2,
				StartedAt: started,
				EndedAt:   started + 900,
				Calls: []wslive.BatchCall{
					{Name: "fs_read", StartedAt: started, EndedAt: started + 300},
					{Name: "fs_grep", StartedAt: started + 400, EndedAt: started + 900},
				},
			}},
		}
		r.convs[id] = c
		r.indexChildLocked(c.rec)
	}
	return parent
}

// BenchmarkIdleSeedSpawnRows is one eligible seedSpawnRows pass per
// iteration: dirty is forced and spawnNext zeroed (zero throttle), so
// every pass walks the full direct-child tree and re-projects its kept
// rows through the warmed live writer.
func BenchmarkIdleSeedSpawnRows(b *testing.B) {
	parent := newIdleChurnSpawnParent(b)
	// Warm the live writer with a real pass, as a daemon that already
	// published these rows would hold them.
	parent.spawnDirty, parent.spawnNext = true, time.Time{}
	parent.seedSpawnRows()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		parent.spawnDirty, parent.spawnNext = true, time.Time{}
		parent.seedSpawnRows()
	}
	b.StopTimer()
	rows := parent.live.st.AgentRows()
	if len(rows) == 0 {
		b.Fatal("seedSpawnRows left no agent rows")
	}
	b.ReportMetric(float64(len(rows)), "idle-rows")
	b.ReportMetric(float64(idleChurnSpawnChildren), "idle-children")
}
