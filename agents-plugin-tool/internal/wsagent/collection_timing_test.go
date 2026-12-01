//go:build timing

package wsagent

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wswake"
)

func TestCollectionTimeoutUsesRealSealedWindow(t *testing.T) {
	r := NewRunner(Options{})
	t.Cleanup(r.Close)
	sub := wswake.Mailbox.Subscribe()
	t.Cleanup(sub.Close)
	g := r.newSpawnCollection(leadParent, CollectionTurnDone, 1)
	m := collectionKey(g, "first-key")
	hold := r.CollectionMail(m.key, leadParent.ReplyID)
	hold.Enqueued()
	time.Sleep(1100 * time.Millisecond)
	noCollectionWake(t, sub)
	if !hold.Held() || !g.deadline.IsZero() {
		t.Fatal("collection expired during enrollment")
	}
	sealed := time.Now()
	g.seal()
	select {
	case <-sub.Hard():
		if time.Since(sealed) < time.Second || hold.Held() {
			t.Fatal("early expiry or mail still held")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("sealed timeout did not wake parent")
	}
}
