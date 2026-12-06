package wsmailbox

import (
	"fmt"
	"testing"
	"time"
)

func TestPostSystemOnceSurvivesClaimAndRestart(t *testing.T) {
	f := newMemFixture(t)
	p := f.open()
	store := f.paths.Store()
	at := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	post := func() {
		t.Helper()
		if err := store.PostSystemOnce("mesh-notice-key", "local", "remote-mesh", "discarded", at); err != nil {
			t.Fatal(err)
		}
	}
	post()
	post()
	queue, err := store.ReplyQueue("local")
	if err != nil || len(queue) != 1 || queue[0] != (Envelope{Label: "remote-mesh", Content: "discarded", SentAt: at.Format(time.RFC3339)}) {
		t.Fatalf("system queue=%+v err=%v", queue, err)
	}
	if err := store.Update("claim", func(tx *Tx) error {
		claimed, err := tx.ClaimQueue("", "local", false)
		if err == nil && len(claimed) != 1 {
			return fmt.Errorf("claim count=%d", len(claimed))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.kill(p)
	f.open()
	post()
	if queue, err := store.ReplyQueue("local"); err != nil || len(queue) != 0 {
		t.Fatalf("duplicate after restart=%+v err=%v", queue, err)
	}
	if err := store.FinalizeRemote("mesh-notice-key"); err != nil {
		t.Fatal(err)
	}
}
