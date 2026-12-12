package wsauditstore

import (
	"context"
	"github.com/kang-sw/devenv/internal/wsstate"
	"strings"
	"testing"
)

func TestCountedReadPurposes(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	sites := func(before, after map[string]int64) map[string]bool {
		out := map[string]bool{}
		var reads int64
		for key, n := range after {
			if strings.Contains(key, "file_io_site:wsauditstore/counted_readers.go:") && strings.HasSuffix(key, ":read") && n > before[key] {
				out[key] = true
				reads += n - before[key]
			}
		}
		if len(out) == 0 || after["file_io_read"]-before["file_io_read"] < reads || after["file_io_total"]-before["file_io_total"] < reads {
			t.Fatalf("missing read accounting: %v", out)
		}
		return out
	}
	before := wsstate.FileIOCounters()
	archiveFreeze(t, s, first.id)
	retention := sites(before, wsstate.FileIOCounters())
	before = wsstate.FileIOCounters()
	page, err := s.ReadPage(context.Background(), "sess", EventReadQuery{IncludeArchived: true, MaxRecords: 100})
	if err != nil || len(page.Events) != 2 || !page.Origins[0].Archived {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	for key := range sites(before, wsstate.FileIOCounters()) {
		if retention[key] {
			t.Fatalf("shared retention/page site: %s", key)
		}
	}
}
