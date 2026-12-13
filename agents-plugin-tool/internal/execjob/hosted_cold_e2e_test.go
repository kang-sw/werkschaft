package execjob

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

// Real databases and the existing fake holder sink exercise production ingest,
// durable exit, close and restore. Flush/exit provide synchronization barriers.
func coldE2EOpen(t *testing.T, dir string, now func() time.Time, ring RingOptions) (*Hosted, *SQLiteColdOutputStore) {
	t.Helper()
	s := hostedStoreTestOpen(t, filepath.Join(dir, "exec-jobs.db"))
	cold, err := OpenColdOutputStore(filepath.Join(dir, hostedExecOutputName), ColdStoreOptions{Now: now})
	var output ColdOutputStore
	if err == nil {
		output = cold
	}
	h, err := NewHosted(HostedOptions{Store: s, ColdStore: output, Holders: newFakeExecHolders(), Sessions: newFakeExecSessions(), Now: now, Ring: ring})
	coldCheck(t, err)
	t.Cleanup(func() { coldCheck(t, h.Close()) })
	return h, cold
}

func coldE2ESeed(t *testing.T, dir string, rows ...HostedJobRow) {
	t.Helper()
	s := hostedStoreTestOpen(t, filepath.Join(dir, "exec-jobs.db"))
	for _, row := range rows {
		coldCheck(t, s.Put(row))
	}
	coldCheck(t, s.Close())
}

func coldE2EExit(t *testing.T, h *Hosted, row HostedJobRow) {
	t.Helper()
	code := 0
	coldCheck(t, h.HolderGoneDurable(wsholder.Descriptor{ID: row.HolderID, Session: []byte(fmt.Sprintf(`{"kind":"exec","exec_id":%q}`, row.ID))}, wsholder.Exit{ExitCode: &code}))
}

// coldE2EReadAll pages forward Reads (each capped at textreader.MaxReadLimit)
// until n bytes are joined or a page is not contiguous with the cursor.
func coldE2EReadAll(out *JobOutput, s Stream, start, n int64) Slice {
	got := Slice{Stream: s, Start: start, End: start}
	for got.End < start+n {
		page := out.Read(s, got.End, start+n-got.End)
		if page.Start != got.End || page.End <= page.Start {
			break
		}
		got.Data = append(got.Data, page.Data...)
		got.End, got.Written = page.End, page.Written
	}
	return got
}

func coldE2EPattern(slot int) []byte {
	line := bytes.Repeat([]byte{'x'}, 1024)
	line[1023] = '\n'
	data := bytes.Repeat(line, coldChunkBytes/1024)
	copy(data, fmt.Sprintf("chunk-%03d ", slot))
	return data
}

func TestHostedCold48MiBRestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	clock := func() time.Time { return now }
	row := hostedStoreRunningRow("large-build", now.UnixMilli())
	coldE2ESeed(t, dir, row)
	h, cold := coldE2EOpen(t, dir, clock, RingOptions{RAMBytes: 2 << 20, IdleTTL: -1})
	const slots = 384
	for i := 0; i < slots; i++ {
		stream := "stdout"
		if i%2 != 0 {
			stream = "stderr"
		}
		c, s := int64(i*coldChunkBytes), int64(i/2*coldChunkBytes)
		h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Seq: uint64(i + 1), Stream: stream, Data: coldE2EPattern(i), Offset: &s, CombinedOffset: &c})
	}
	coldE2EExit(t, h, row)
	check := func(h *Hosted, cold *SQLiteColdOutputStore) {
		t.Helper()
		metas, err := cold.ChunkMetas(row.ID)
		coldCheck(t, err)
		if len(metas) != 256 {
			t.Fatalf("retained chunks=%d, want 256", len(metas))
		}
		out := h.jobs[row.ID].out
		// Compare every retained byte in both timelines without materializing
		// the full log. The small RAM cap forces cold loads even before restart.
		for _, m := range metas {
			slot := int(m.Start / coldChunkBytes)
			if slot >= 64 && slot < 192 {
				t.Fatalf("middle chunk survived: %d", slot)
			}
			want := coldE2EPattern(slot)
			for _, s := range []Stream{StreamCombined, StreamStdout, StreamStderr} {
				if s != StreamCombined && (s == StreamStdout) != (slot%2 == 0) {
					continue
				}
				start, written := m.Start, int64(slots*coldChunkBytes)
				if s != StreamCombined {
					start, written = int64(slot/2*coldChunkBytes), written/2
				}
				got := coldE2EReadAll(out, s, start, coldChunkBytes)
				if got.Start != start || got.End != start+coldChunkBytes || got.Written != written || !bytes.Equal(got.Data, want) {
					t.Fatalf("slot=%d stream=%d range=%d..%d written=%d len=%d", slot, s, got.Start, got.End, got.Written, len(got.Data))
				}
			}
		}
		for _, s := range []Stream{StreamCombined, StreamStdout, StreamStderr} {
			headEnd, tailStart, written := int64(8<<20), int64(24<<20), int64(48<<20)
			if s != StreamCombined {
				headEnd, tailStart, written = headEnd/2, tailStart/2, written/2
			}
			got := out.Read(s, headEnd, 1024)
			if got.Start != tailStart || got.Evicted != tailStart || !got.Below || got.Written != written {
				t.Fatalf("stream=%d gap=%+v", s, got)
			}
			head := out.Search(s, regexp.MustCompile("^chunk-"), headEnd-1024, 0, 4096)
			if head.End != headEnd || head.NextFromByte != headEnd {
				t.Fatalf("head continuation: %+v", head)
			}
			slot := 383
			if s == StreamStdout {
				slot = 382
			}
			tail := out.Search(s, regexp.MustCompile(fmt.Sprintf("^chunk-%03d ", slot)), head.NextFromByte, 0, 4096)
			index := slot
			if s != StreamCombined {
				index = slot / 2
			}
			if len(tail.Lines) != 1 || tail.Lines[0].Line != index*128+1 || tail.Lines[0].Start != int64(index*coldChunkBytes) {
				t.Fatalf("absolute search stream=%d: %+v", s, tail)
			}
			grep, err := out.Grep(s, "^chunk-", 0, 0, 1000, true)
			coldCheck(t, err)
			count, tailIndex, firstTail := 256, 64, 192
			if s != StreamCombined {
				count, tailIndex, firstTail = count/2, tailIndex/2, firstTail/2
			}
			if len(grep.Matches) != count || grep.Matches[tailIndex].Line != firstTail*128+1 {
				t.Fatalf("absolute grep stream=%d count=%d", s, len(grep.Matches))
			}
		}
		hud, err := h.ReadOutput(row.Owner, row.ID, 8<<20, 1024)
		coldCheck(t, err)
		if !hud.Gap || hud.From != 24<<20 || hud.Next != (24<<20)+1024 || hud.Written != 48<<20 {
			t.Fatalf("HUD gap=%+v", hud)
		}
	}
	check(h, cold)
	coldCheck(t, h.Close())
	h, cold = coldE2EOpen(t, dir, clock, RingOptions{RAMBytes: 2 << 20, IdleTTL: -1})
	if h.rings.Used() != 0 || h.jobs[row.ID].out.hydrated {
		t.Fatal("restart eagerly loaded output")
	}
	check(h, cold)
}

func TestHostedColdRAMRetentionDecoupled(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	clock := func() time.Time { return now }
	a, b := hostedStoreRunningRow("a", now.UnixMilli()), hostedStoreRunningRow("b", now.UnixMilli())
	coldE2ESeed(t, dir, a, b)
	h, cold := coldE2EOpen(t, dir, clock, RingOptions{RAMBytes: coldChunkBytes, IdleTTL: time.Hour})
	for _, row := range []HostedJobRow{a, b} {
		h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Data: coldE2EPattern(0)})
		coldE2EExit(t, h, row)
	}
	if h.rings.Used() > coldChunkBytes {
		t.Fatal("RAM capacity exceeded")
	}
	if got := h.jobs[a.ID].out.TailResident(StreamCombined, 1024); len(got.Data) != 0 {
		t.Fatal("capacity did not evict oldest job")
	}
	check := func() {
		t.Helper()
		rows, err := h.opts.Store.Load()
		coldCheck(t, err)
		if len(rows) != 2 {
			t.Fatal("RAM eviction deleted metadata")
		}
		for _, row := range []HostedJobRow{a, b} {
			metas, err := cold.ChunkMetas(row.ID)
			coldCheck(t, err)
			if len(metas) != 1 {
				t.Fatal("RAM eviction deleted cold output")
			}
			got := coldE2EReadAll(h.jobs[row.ID].out, StreamCombined, 0, coldChunkBytes)
			if !bytes.Equal(got.Data, coldE2EPattern(0)) || got.Start != 0 || got.End != coldChunkBytes {
				t.Fatal("rehydration differs")
			}
		}
	}
	check()
	now = now.Add(time.Hour + time.Millisecond)
	h.rings.Sweep()
	if h.rings.Used() != 0 {
		t.Fatal("idle TTL retained RAM")
	}
	check()
}

func TestHostedColdT0OldReaderRoundTrip(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	clock := func() time.Time { return now }
	a, b := hostedStoreRunningRow("old-deletes", now.UnixMilli()), hostedStoreRunningRow("old-keeps", now.UnixMilli())
	coldE2ESeed(t, dir, a, b)
	h, _ := coldE2EOpen(t, dir, clock, RingOptions{IdleTTL: -1})
	for _, row := range []HostedJobRow{a, b} {
		h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Data: []byte("stdout preview\n")})
		h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Stream: "stderr", Data: []byte("stderr preview\n")})
		coldE2EExit(t, h, row)
	}
	coldCheck(t, h.Close())
	// Independent v1 SQL deliberately uses only pre-existing columns.
	db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(dir, "exec-jobs.db")))
	coldCheck(t, err)
	defer db.Close()
	var version int
	coldCheck(t, db.QueryRow("PRAGMA user_version").Scan(&version))
	if version != 1 {
		t.Fatalf("v1 metadata schema changed: %d", version)
	}
	for _, row := range []HostedJobRow{a, b} {
		var combined, stdout, stderr []byte
		coldCheck(t, db.QueryRow("SELECT tail_combined, tail_stdout, tail_stderr FROM exec_jobs WHERE id=?", row.ID).Scan(&combined, &stdout, &stderr))
		if string(combined) != "stdout preview\nstderr preview\n" || string(stdout) != "stdout preview\n" || string(stderr) != "stderr preview\n" {
			t.Fatalf("v1 previews: %q %q %q", combined, stdout, stderr)
		}
	}
	_, err = db.Exec("DELETE FROM exec_jobs WHERE id=?", a.ID)
	coldCheck(t, err)
	coldCheck(t, db.Close())
	h, cold := coldE2EOpen(t, dir, clock, RingOptions{IdleTTL: -1})
	if h.jobs[a.ID] != nil || h.jobs[b.ID] == nil {
		t.Fatal("old deletion was resurrected")
	}
	metas, err := cold.ChunkMetas(a.ID)
	coldCheck(t, err)
	if len(metas) != 0 {
		t.Fatal("orphan chunks survived restart")
	}
	if got := h.jobs[b.ID].out.Tail(StreamCombined, 100); string(got.Data) != "stdout preview\nstderr preview\n" {
		t.Fatal("survivor output changed")
	}
}

func TestHostedColdUnavailablePreviewFallback(t *testing.T) {
	for _, state := range []string{"missing", "corrupt", "newer"} {
		t.Run(state, func(t *testing.T) {
			dir := t.TempDir()
			now := time.Now()
			clock := func() time.Time { return now }
			row := hostedStoreRunningRow("preview", now.UnixMilli())
			coldE2ESeed(t, dir, row)
			h, _ := coldE2EOpen(t, dir, clock, RingOptions{IdleTTL: -1})
			h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Data: []byte("durable preview\n")})
			coldE2EExit(t, h, row)
			coldCheck(t, h.Close())
			path := filepath.Join(dir, hostedExecOutputName)
			coldCheck(t, os.Remove(path))
			switch state {
			case "corrupt":
				coldCheck(t, os.WriteFile(path, []byte("not SQLite"), 0600))
			case "newer":
				db, err := sql.Open("sqlite", wssqlite.FileURI(path))
				coldCheck(t, err)
				_, err = db.Exec("PRAGMA user_version=2")
				coldCheck(t, err)
				coldCheck(t, db.Close())
			}
			before, _ := os.ReadFile(path)
			h, cold := coldE2EOpen(t, dir, clock, RingOptions{IdleTTL: -1})
			if state == "newer" && cold != nil {
				t.Fatal("newer schema accepted")
			}
			if got := h.jobs[row.ID].out.Tail(StreamCombined, 100); string(got.Data) != "durable preview\n" || got.End != 16 {
				t.Fatalf("fallback=%+v", got)
			}
			coldCheck(t, h.Close())
			if state == "newer" {
				after, err := os.ReadFile(path)
				coldCheck(t, err)
				if !bytes.Equal(before, after) {
					t.Fatal("newer DB modified")
				}
			}
		})
	}
}
