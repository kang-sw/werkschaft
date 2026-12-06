package main

import (
	"io"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswake"
)

func TestRemoteMeshNoticePostsToSessionThenWakes(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsmailbox.EnablePersistent()
	t.Cleanup(func() { _ = wsmailbox.ClosePersistent() })
	if _, err := wsmailbox.OpenPersistent(wsmailbox.Paths{}); err != nil {
		t.Fatal(err)
	}
	wake := wswake.Mailbox.Subscribe()
	defer wake.Close()
	if err := newRemoteMailbox(io.Discard).PostMeshNotice("mesh-session", "mesh notice"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake.Hard():
	default:
		t.Fatal("notice did not wake mailbox waits")
	}
	queue, err := (wsmailbox.Paths{}).Store().ReplyQueue("mesh-session")
	if err != nil || len(queue) != 1 {
		t.Fatalf("queue=%+v %v", queue, err)
	}
	if queue[0].Label != "remote-mesh" || queue[0].Content != "mesh notice" || queue[0].From != "" || queue[0].ReplyTo != "" {
		t.Fatalf("notice envelope=%+v", queue[0])
	}
}
