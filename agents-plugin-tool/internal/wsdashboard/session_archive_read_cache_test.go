package wsdashboard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestColdReadCacheBoundsAndIdle(t *testing.T) {
	var c coldReadCache
	now := time.Unix(1, 0)
	load := func() (any, error) { return strings.Repeat("x", 1<<20), nil }
	for i := 0; i < 20; i++ {
		var out string
		if err := c.read(coldReadKey{id: fmt.Sprint(i)}, now.Add(time.Duration(i)*time.Second), &out, load); err != nil {
			t.Fatal(err)
		}
	}
	if c.bytes > coldReadBytes || len(c.values) >= 20 {
		t.Fatal(c.bytes, len(c.values))
	}
	c.prune(now.Add(coldReadIdle + time.Minute))
	if c.bytes != 0 || len(c.values) != 0 {
		t.Fatal("idle bodies retained")
	}
	for i := 0; i < 70; i++ {
		var out string
		_ = c.read(coldReadKey{id: fmt.Sprint(i)}, now, &out, func() (any, error) { return "small", nil })
	}
	if len(c.values) != coldReadEntries {
		t.Fatal(len(c.values))
	}
}

func TestArchivedReadCacheReuseAndPromotion(t *testing.T) {
	a, _ := coldReadFixture(t)
	dir := ArchivedSessionDir(a.dir, "20261211", "a")
	shadowOK(t, os.WriteFile(filepath.Join(dir, "snapshot.json"), []byte(`{}`), 0600))
	r := pageReader{dir: a.dir, index: a.idx, archive: a, source: a.idx.opts.Source}.coldReader("a")
	// Exercise the snapshot through the same reader used by page/fragment GETs.
	first := r.coldSnapshot("a")
	if first == nil {
		t.Fatal("missing fixture snapshot")
	}
	first.Adapter = "mutated caller copy"
	before := a.coldReads.loads
	if second := r.coldSnapshot("a"); second == nil || second.Adapter != "" {
		t.Fatal("cache mutation leaked")
	}
	if a.coldReads.loads != before {
		t.Fatal("second snapshot read hit disk")
	}
	_, _, _, ok, err := r.readSessionWith("a", nil, true, true)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	before = a.coldReads.loads
	// A new request resolves through the archive-location LRU again.
	r = pageReader{dir: a.dir, index: a.idx, archive: a, source: a.idx.opts.Source}.coldReader("a")
	_, _, _, ok, err = r.readSessionWith("a", nil, true, true)
	if err != nil || !ok || a.coldReads.loads != before {
		t.Fatal("repeated page reread bodies", ok, err, before, a.coldReads.loads)
	}
	_, err = a.Promote(context.Background(), "a")
	shadowOK(t, err)
	for k := range a.coldReads.values {
		if k.id == "a" {
			t.Fatal("promotion retained cold body")
		}
	}
}
