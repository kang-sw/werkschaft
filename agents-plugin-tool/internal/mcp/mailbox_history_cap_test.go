package mcp

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestMailboxHistoryMemoInvalidatesAfterByteEviction(t *testing.T) {
	setupMailboxTestEnv(t)
	wsmailbox.ResetActiveSessions()
	t.Cleanup(wsmailbox.ResetActiveSessions)
	p, err := wsmailbox.OpenPersistent(wsmailbox.Paths{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	store := (wsmailbox.Paths{}).Store()
	key := "byte-cap-memo"
	if err := store.Update("memo", func(tx *wsmailbox.Tx) error {
		_, err := tx.AppendHistory(key, time.Now().Add(-time.Hour), wsmailbox.HistoryEntry{Direction: wsmailbox.HistoryRecv, Body: strings.Repeat("x", 8<<20)})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	cache := os.Getenv("WS_CACHE_HOME")
	first, rev, _, err := readMailboxHistoryWithRev(cache, key)
	if err != nil || len(first) != 1 {
		t.Fatal("cold memo", len(first), err)
	}
	_, _, warm, err := readMailboxHistoryWithRev(cache, key)
	if err != nil || !warm {
		t.Fatal("warm memo", warm, err)
	}
	wsmailbox.UpdateActiveSessions(nil)
	wsmailbox.TriggerStartupRelief()
	entries, next, warm, err := readMailboxHistoryWithRev(cache, key)
	if err != nil || len(entries) != 0 || next == rev || warm {
		t.Fatalf("stale eviction memo len=%d warm=%v err=%v", len(entries), warm, err)
	}
}
