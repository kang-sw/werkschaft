package wsdashboard

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

// largeBenchSnapshot is beatSnapshot grown to about 60 agents and a long
// streamed reply.
func largeBenchSnapshot(tb testing.TB) wslive.Snapshot {
	tb.Helper()
	snap := beatSnapshot(tb, 1)
	seed := snap.Agents
	for i := len(snap.Agents); i < 60; i++ {
		a := seed[i%len(seed)]
		a.ID = fmt.Sprintf("pi:c%d", i)
		a.Label = fmt.Sprintf("child %d", i)
		snap.Agents = append(snap.Agents, a)
	}
	reply := *snap.Lead.Reply
	reply.Text = strings.Repeat("a streamed line of the lead's reply text\n", 600)
	snap.Lead.Reply = &reply
	return snap
}

// BenchmarkPublishTwoCaches is one hosted publish into the daemon's cache and
// the session source's: a content change, or a heartbeat (only updatedAt
// moves).
func BenchmarkPublishTwoCaches(b *testing.B) {
	for _, kind := range []string{"content", "heartbeat"} {
		for _, size := range []string{"small", "large"} {
			b.Run(kind+"/"+size, func(b *testing.B) {
				snap := beatSnapshot(b, 1)
				if size == "large" {
					snap = largeBenchSnapshot(b)
				}
				dir, reply := b.TempDir(), "benchshare"
				holder := &shareBenchHolder{}
				stats := &streamStats{}
				d := &Daemon{dir: dir, snapshots: &SnapshotCache{}, source: agentSessions{inner: holder}, stats: stats, broker: newBroker(stats)}
				slot, ok := d.OpenHostedSlot(SessionDir(dir, reply))
				if !ok {
					b.Fatal("OpenHostedSlot failed")
				}
				b.Cleanup(slot.Close)
				slot.Publish(snap)
				if !holder.cache.hasLive(dir, reply) {
					b.Fatal("the source cache got no copy")
				}
				b.ReportAllocs()
				b.ResetTimer()
				for i := range b.N {
					snap.UpdatedAt = int64(i + 2)
					if kind == "content" {
						// One integer moves the document without
						// allocating outside Publish.
						snap.Lead.TurnAddedTokens = int64(i + 1)
					}
					slot.Publish(snap)
				}
			})
		}
	}
}
