package wsagent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestRetiredPiStartupPublicationClosesUnclosedRecords(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, _ := openCutoverTestMeta(t, dir)
	holders := newFakeHolders(t)
	var records []Record
	for _, id := range []string{"openretired", "closedretired", "handedretired"} {
		rec := Record{ReplyID: id, Backend: BackendPi, Lead: true, Root: dir, WSKey: "fixture"}
		rec.HolderID = holders.add(holderSession{Kind: holderKindPiWorker, ReplyID: id})
		switch id {
		case "closedretired":
			rec.ClosedAt = "2026-01-01T00:00:00Z"
		case "handedretired":
			rec.HandedOffAt = "2026-01-01T00:00:00Z"
		}
		session := wsdashboard.SessionDir(dir, id)
		if err := writeRecord(session, rec); err != nil {
			t.Fatal(err)
		}
		createRetiredPiArchives(t, session, filepath.Join(dir, retiredPiHistoryDir, id))
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutRecord(context.Background(), id, "", raw); err != nil {
			t.Fatal(err)
		}
		records = append(records, rec)
	}
	before := retiredPiTree(t, filepath.Join(dir, retiredPiHistoryDir))
	snap, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Dir: dir, Holders: holders})
	t.Cleanup(r.Close)
	r.SetMeta(store, snap)
	phase := wsstate.BeginStartupPhase()
	r.StartForPublication(nil, make(chan struct{}))
	phase = phase.Finish()
	t.Logf("unclosed retired startup sites=%v", phase.SiteDeltas())
	for site := range phase.SiteDeltas() {
		if strings.Contains(site, "pi_history") || strings.Contains(site, "wslive/") {
			t.Errorf("startup touched retired history: %s", site)
		}
	}
	after := retiredPiTree(t, filepath.Join(dir, retiredPiHistoryDir))
	if len(before) != len(after) {
		t.Fatal("startup changed archive entries")
	}
	for path, raw := range before {
		if got, ok := after[path]; !ok || got != raw {
			t.Fatalf("startup changed archive entry %s", path)
		}
	}
	wait(t, "retired holder scan", r.rejoined)
	if len(r.convs) != 0 {
		t.Fatal("retired record became resident")
	}
	for _, rec := range records {
		if binding, ok := r.retiredPiBindings[rec.HolderID]; !ok || binding.child.Address != AgentAddress(rec.ReplyID) {
			t.Fatalf("lost holder binding for %s", rec.ReplyID)
		}
		state, err := r.Get(rec.ReplyID)
		if err != nil || state.Status != StatusClosed {
			t.Fatalf("state %s = %+v, %v", rec.ReplyID, state, err)
		}
		ar, ok, err := store.Record(context.Background(), rec.ReplyID)
		if err != nil || !ok {
			t.Fatalf("stored %s = %v, %v", rec.ReplyID, ok, err)
		}
		closed, err := decodeRecord("sqlite", rec.ReplyID, ar.JSON)
		if err != nil || (rec.HandedOffAt == "" && closed.ClosedAt == "") {
			t.Fatalf("retirement was not persisted: %+v, %v", closed, err)
		}
		if closed.HolderID != rec.HolderID {
			t.Fatal("retirement discarded holder identity")
		}
	}
}

func TestRetiredPiTranscriptReadsGenericRingLazilyAfterRestart(t *testing.T) {
	dir := t.TempDir()
	const id = "lazyretired"
	session := wsdashboard.SessionDir(dir, id)
	rec := Record{ReplyID: id, Backend: BackendPi, Lead: true, Root: dir, WSKey: "fixture", ClosedAt: "2026-01-01T00:00:00Z"}
	if err := writeRecord(session, rec); err != nil {
		t.Fatal(err)
	}
	ring := wslive.RingDir(session)
	if err := wslive.AppendRing(ring, []wslive.RingEntry{{Kind: "reply", Text: "generic retained output"}}); err != nil {
		t.Fatal(err)
	}
	start := func() *Runner {
		r := NewRunner(Options{Dir: dir})
		t.Cleanup(r.Close)
		r.Start(nil)
		return r
	}
	first := start()
	first.Close()
	wslive.DropRing(ring)
	second := start()
	if len(second.convs) != 0 {
		t.Fatal("retired session became resident")
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	history, err := second.Transcript(id)
	if err != nil || len(history) != 1 || history[0].Text != "generic retained output" {
		t.Fatalf("lazy transcript=%+v, %v", history, err)
	}
	if wsstate.FileIOCounters()["file_io_total"] == before {
		t.Fatal("transcript did not read the cold generic ring")
	}
	assertNotExist(t, filepath.Join(dir, retiredPiHistoryDir))
}

func TestRetiredPiStartupIgnoresGarbageArchiveRoot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root := filepath.Join(dir, retiredPiHistoryDir)
	const raw = "inert archive root"
	if err := os.WriteFile(root, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Dir: dir})
	t.Cleanup(r.Close)
	phase := wsstate.BeginStartupPhase()
	r.Start(nil)
	phase = phase.Finish()
	for site := range phase.SiteDeltas() {
		if strings.Contains(site, "pi_history") {
			t.Errorf("startup inspected archive root: %s", site)
		}
	}
	if got, err := os.ReadFile(root); err != nil || string(got) != raw {
		t.Fatalf("garbage root=%q, %v", got, err)
	}
}

func TestRetiredPiStartupLeavesArchiveOnlyHistoryInert(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const id = "archiveonly"
	previous := filepath.Join(dir, retiredPiHistoryDir, id+previousPiHistorySuffix)
	if err := writeRecord(previous, Record{ReplyID: id, Backend: BackendPi, Lead: true}); err != nil {
		t.Fatal(err)
	}
	before := retiredPiTree(t, filepath.Dir(previous))
	r := NewRunner(Options{Dir: dir})
	t.Cleanup(r.Close)
	r.Start(nil)
	if _, err := r.Get(id); err != errUnknown {
		t.Fatalf("archive-only record restored: %v", err)
	}
	after := retiredPiTree(t, filepath.Dir(previous))
	for path, raw := range before {
		if got, ok := after[path]; !ok || got != raw {
			t.Fatalf("startup changed archive-only entry %s", path)
		}
	}
	if len(before) != len(after) {
		t.Fatal("startup changed archive-only entries")
	}
	assertNotExist(t, wsdashboard.SessionDir(dir, id))
}
