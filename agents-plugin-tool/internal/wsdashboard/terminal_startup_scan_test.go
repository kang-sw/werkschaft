package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wsholder"
	"io"
	"testing"
)

type terminalStartupHost struct {
	TerminalHost
	scans, startups, lists int
	complete               bool
}

func (h *terminalStartupHost) Scan() { h.scans++; h.complete = true }
func (h *terminalStartupHost) ScanForStartup() {
	h.startups++
	if !h.complete {
		h.Scan()
	}
}
func (h *terminalStartupHost) List() wsholder.Listing {
	h.lists++
	return wsholder.Listing{Holders: []wsholder.Info{{ID: "discovered", Attached: true, Session: []byte(`{"kind":"terminal","reply_id":"session"}`)}}}
}
func TestTerminalStartupAlwaysSyncsAndClosesScanned(t *testing.T) {
	for _, complete := range []bool{false, true} {
		h := &terminalStartupHost{complete: complete}
		ts := newTerminals(h, io.Discard)
		ts.firstScan()
		select {
		case <-ts.scanned:
		default:
			t.Fatal("scanned not closed")
		}
		if h.startups != 1 || h.lists != 1 || ts.byID["discovered"] == nil {
			t.Fatalf("startup=%d lists=%d terminals=%v", h.startups, h.lists, ts.byID)
		}
		want := 1
		if complete {
			want = 0
		}
		if h.scans != want {
			t.Fatalf("scans=%d want=%d", h.scans, want)
		}
	}
}
