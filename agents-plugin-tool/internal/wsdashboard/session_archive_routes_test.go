package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestArchivedSessionPagesAndFragments(t *testing.T) {
	rt := &archiveRuntimeFake{}
	f := startPageFixture(t, func(o *DaemonOptions) { o.ArchiveRuntime = rt })
	if f.d.archive == nil {
		t.Fatal("metadata archive disabled")
	}
	id := "coldhistory"
	f.src.setPage(id, PageContent{})
	cold := ArchivedSessionDir(f.dir, "20261211", id)
	shadowOK(t, os.MkdirAll(cold, 0700))
	s := Session{Registration: Registration{ReplyID: id, Project: f.project, Hosted: true, EndedAt: time.Now().Add(-time.Hour).Format(time.RFC3339Nano)}, Hidden: true, Lifecycle: SessionArchived}
	raw, _ := json.Marshal(s)
	shadowOK(t, f.d.meta.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{{ReplyID: id, Location: wsmeta.ArchiveArchived, BucketDate: "20261211", RowJSON: raw}}, nil))
	shadowOK(t, wslive.AppendRing(wslive.RingDir(cold), []wslive.RingEntry{{Kind: wslive.RingReply, Text: "archive only transcript"}}))
	for _, suffix := range []string{"", "?frame=1", "/fragment", "/history"} {
		code, _, body := fetchFragment(t, http.MethodGet, f.base+"/s/"+id+suffix)
		if code != 200 {
			t.Fatalf("%s: %d %s", suffix, code, body)
		}
		if suffix != "" && !strings.Contains(body, "archive only transcript") {
			t.Fatalf("%s missing archived transcript", suffix)
		}
	}
	f.d.entries.mu.Lock()
	_, cached := f.d.entries.sessions[id]
	f.d.entries.mu.Unlock()
	if cached {
		t.Fatal("cold page populated rendered-entry cache")
	}
	if archiveExists(SessionDir(f.dir, id)) || !archiveExists(cold) || wslive.RingPinned(wslive.RingDir(cold)) {
		t.Fatal("read changed archive location/lease")
	}
	rt.mu.Lock()
	adopted := len(rt.adopted)
	rt.mu.Unlock()
	if adopted != 0 {
		t.Fatal("read woke runner")
	}
	// A mixed-version hot writer creates a readable conflict; selector retains cold.
	register(t, f.dir, id, f.project, time.Now())
	shadowOK(t, wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, id)), []wslive.RingEntry{{Kind: wslive.RingReply, Text: "hot only transcript"}}))
	f.d.index.reread(id)
	for _, suffix := range []string{"?frame=1&copy=archive", "/fragment?copy=archive", "/history?copy=archive"} {
		code, _, body := fetchFragment(t, http.MethodGet, f.base+"/s/"+id+suffix)
		if code != 200 || !strings.Contains(body, "archive only transcript") || strings.Contains(body, "hot only transcript") {
			t.Fatalf("%s: %d wrong copy", suffix, code)
		}
	}
	if _, err := os.Stat(filepath.Join(cold, registrationFileName)); !os.IsNotExist(err) {
		t.Fatal("read wrote archive registration", err)
	}
}
