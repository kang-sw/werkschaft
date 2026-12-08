package wsdashboard

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func nextDevEvent(t *testing.T, events <-chan sseEvent, name string) sseEvent {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 10*time.Second)))
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatalf("stream closed waiting for %s", name)
			}
			if ev.name == name {
				return ev
			}
		case <-timer.C:
			t.Fatalf("stream never sent %s", name)
		}
	}
}

func nextDevAssetID(t *testing.T, events <-chan sseEvent) string {
	t.Helper()
	ev := nextDevEvent(t, events, "assets")
	var got assetsEvent
	if err := json.Unmarshal([]byte(ev.data), &got); err != nil {
		t.Fatal(err)
	}
	return got.ID
}

func TestDevGenerationStreamWake(t *testing.T) {
	dash, _ := devSource(t)
	root := wsdevassets.Current().Root
	wsdevassets.Revert()
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.refreshInterval = time.Hour
		o.keepAlive = time.Hour
	})
	const streamCount = 3
	streams := make([]<-chan sseEvent, streamCount)
	embeddedID := ""
	for i := range streams {
		streams[i] = openSSE(t, f.base+"/events")
		id := nextDevAssetID(t, streams[i])
		if embeddedID == "" {
			embeddedID = id
		}
		if id != embeddedID {
			t.Fatal("embedded connect ids disagree")
		}
		// The first region proves the initial render finished its asset reads.
		nextDevEvent(t, streams[i], "region")
	}
	editFile(t, dash("dashboard.css"), "{", "{/*generation-swap*/")
	var reads atomic.Int32
	restore := wsdevassets.ObserveReads(func(rel string) {
		if rel == devAssetDir+"/dashboard.tmpl" {
			reads.Add(1)
		}
	})
	t.Cleanup(restore)
	snap := wsdevassets.Swap(root)
	newID := ""
	for _, events := range streams {
		id := nextDevAssetID(t, events)
		if newID == "" {
			newID = id
		}
		if id != newID || id == embeddedID || strings.HasPrefix(id, "dev-error-") {
			t.Fatalf("swap assets id = %q, first = %q", id, newID)
		}
	}
	if got := reads.Load(); got != 1 {
		t.Fatalf("one swap read dashboard.tmpl %d times for %d streams", got, streamCount)
	}
	restore()
	// In-place edits publish a new revision, wake streams and share the build
	// with new connections and pages.
	editFile(t, dash("dashboard.css"), "generation-swap", "in-place-edit")
	if wsdevassets.Current() == snap {
		t.Fatal("file edit did not publish a generation")
	}
	code, body := get(t, f.base+"/?frame=1")
	if code != 200 {
		t.Fatalf("fresh page = %d %s", code, body)
	}
	fresh := firstAssets(t, f.base+"/events")
	if fresh == newID || fresh != dataAssets(t, body) {
		t.Fatalf("fresh stream id %q; page %q; cached %q", fresh, dataAssets(t, body), newID)
	}
	for _, events := range streams {
		if got := nextDevAssetID(t, events); got != fresh {
			t.Fatalf("edit wake id = %q, want %q", got, fresh)
		}
	}
	if err := writeLiveAsset(t, dash("dashboard.tmpl"), []byte("{{if}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	broken := wsdevassets.Current()
	for _, events := range streams {
		if got := nextDevAssetID(t, events); got != fresh {
			t.Fatalf("broken generation assets = %q", got)
		}
	}
	if err := lastLiveBuildError(); err == nil || err.Generation != broken.Gen {
		t.Fatalf("last error = %#v", err)
	}
	wsdevassets.Revert()
	for _, events := range streams {
		if got := nextDevAssetID(t, events); got != embeddedID {
			t.Fatalf("revert assets = %q, want %q", got, embeddedID)
		}
	}
	// Identity plus the still-open wake channel proves inactive revert cannot
	// wake any select subscriber, without a timed negative assertion.
	inactive := wsdevassets.Current()
	if wsdevassets.Revert() != inactive {
		t.Fatal("inactive revert changed snapshot")
	}
	select {
	case <-inactive.Changed():
		t.Fatal("inactive revert closed the wake channel")
	default:
	}
}
