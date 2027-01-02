package wslive

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func makeAllocTestRecord(base time.Time, seq int, text string) RingRecord {
	at := base.Add(time.Duration(seq) * time.Millisecond).UTC()
	return RingRecord{
		RingEntry: RingEntry{
			Kind: RingUser,
			Text: text,
		},
		Name: fmt.Sprintf("%s-%08x.json", at.Format(ringStampLayout), seq),
		At:   at,
	}
}

func assertTailZeroed(t *testing.T, recs []RingRecord, label string) {
	t.Helper()
	full := recs[:cap(recs)]
	for i := len(recs); i < len(full); i++ {
		if !reflect.ValueOf(full[i]).IsZero() {
			t.Fatalf("%s: tail slot %d (len=%d cap=%d) not zeroed: %+v", label, i, len(recs), cap(recs), full[i])
		}
	}
}

func TestRingMemInsertFullCapShiftClearAndShrink(t *testing.T) {
	base := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	var rm ringMem

	// Seed exactly RingHistoryCap records with pointer-bearing entries so GC
	// clearing covers reference fields as well as strings.
	seed := make([]RingRecord, RingHistoryCap)
	for i := 0; i < RingHistoryCap; i++ {
		r := makeAllocTestRecord(base, i, fmt.Sprintf("msg-%d", i))
		r.Tools = &ToolSummary{Calls: 1, Tools: []ToolTally{{Name: "read", Calls: 1}}}
		seed[i] = r
	}
	if evicted := rm.insertRecordsLocked(seed); len(evicted) != 0 {
		t.Fatalf("seed evicted %d records, want 0", len(evicted))
	}
	if len(rm.records) != RingHistoryCap {
		t.Fatalf("len after seed = %d, want %d", len(rm.records), RingHistoryCap)
	}

	// Perform one insert to allow initial growth from RingHistoryCap to steady cap.
	seq := RingHistoryCap
	firstEvicted := rm.insertRecordsLocked([]RingRecord{makeAllocTestRecord(base, seq, "warm")})
	if len(firstEvicted) != 1 || firstEvicted[0] != seed[0].Name {
		t.Fatalf("first evicted = %v, want [%s]", firstEvicted, seed[0].Name)
	}
	seq++
	steadyCap := cap(rm.records)
	if steadyCap > 2*RingHistoryCap {
		t.Fatalf("steady cap = %d exceeds 2*RingHistoryCap (%d)", steadyCap, 2*RingHistoryCap)
	}
	steadyBacking := &rm.records[0]
	assertTailZeroed(t, rm.records, "after warmup eviction")

	// Steady 1-entry inserts must keep the same backing array, exact eviction
	// order, exact retained records, and zeroed vacated tail slots.
	const steadyInserts = 150
	for i := 0; i < steadyInserts; i++ {
		wantEvicted := seed[1+i].Name
		rec := makeAllocTestRecord(base, seq, fmt.Sprintf("steady-%d", i))
		ev := rm.insertRecordsLocked([]RingRecord{rec})
		if len(ev) != 1 || ev[0] != wantEvicted {
			t.Fatalf("insert %d evicted = %v, want [%s]", i, ev, wantEvicted)
		}
		if len(rm.records) != RingHistoryCap {
			t.Fatalf("insert %d len = %d, want %d", i, len(rm.records), RingHistoryCap)
		}
		if cap(rm.records) != steadyCap {
			t.Fatalf("insert %d cap changed: got %d, want %d", i, cap(rm.records), steadyCap)
		}
		if &rm.records[0] != steadyBacking {
			t.Fatalf("insert %d reallocated backing slice", i)
		}
		if rm.records[0].Name != seed[2+i].Name {
			t.Fatalf("insert %d oldest retained = %s, want %s", i, rm.records[0].Name, seed[2+i].Name)
		}
		if rm.records[len(rm.records)-1].Name != rec.Name {
			t.Fatalf("insert %d newest retained = %s, want %s", i, rm.records[len(rm.records)-1].Name, rec.Name)
		}
		assertTailZeroed(t, rm.records, fmt.Sprintf("steady-%d", i))
		seq++
	}

	// Out-of-order dedup must clear dropped tail slots.
	dupTarget := rm.records[RingHistoryCap-2]
	dupTarget.Tools = &ToolSummary{Calls: 9, Tools: []ToolTally{{Name: "dup", Calls: 9}}}
	dupBatch := []RingRecord{dupTarget, makeAllocTestRecord(base, seq, "after-dup")}
	seq++
	ev := rm.insertRecordsLocked(dupBatch)
	if len(ev) != 1 {
		t.Fatalf("dup batch evicted %d, want 1", len(ev))
	}
	assertTailZeroed(t, rm.records, "after dedup+eviction")

	// A burst exceeding 2*RingHistoryCap must shrink cap back to RingHistoryCap
	// while retaining only the newest RingHistoryCap entries in order.
	burstSize := 2*RingHistoryCap + 50
	burst := make([]RingRecord, burstSize)
	for i := 0; i < burstSize; i++ {
		burst[i] = makeAllocTestRecord(base, seq+i, fmt.Sprintf("burst-%d", i))
	}
	prevAll := append([]RingRecord(nil), rm.records...)
	prevAll = append(prevAll, burst...)
	ev = rm.insertRecordsLocked(burst)
	if len(ev) != burstSize {
		t.Fatalf("burst evicted %d, want %d", len(ev), burstSize)
	}
	for i := 0; i < len(ev); i++ {
		if ev[i] != prevAll[i].Name {
			t.Fatalf("burst evicted[%d] = %s, want %s", i, ev[i], prevAll[i].Name)
		}
	}
	if len(rm.records) != RingHistoryCap {
		t.Fatalf("after burst len = %d, want %d", len(rm.records), RingHistoryCap)
	}
	if cap(rm.records) != RingHistoryCap {
		t.Fatalf("after burst cap = %d, want shrunk %d", cap(rm.records), RingHistoryCap)
	}
	wantRetained := prevAll[len(prevAll)-RingHistoryCap:]
	for i := range wantRetained {
		if rm.records[i].Name != wantRetained[i].Name {
			t.Fatalf("retained[%d] = %s, want %s", i, rm.records[i].Name, wantRetained[i].Name)
		}
	}
}

func TestRingMemDedupTailClearedWithoutEviction(t *testing.T) {
	base := time.Date(2027, 1, 2, 11, 0, 0, 0, time.UTC)
	var rm ringMem

	r0 := makeAllocTestRecord(base, 0, "zero")
	r1 := makeAllocTestRecord(base, 1, "one")
	r1.Tools = &ToolSummary{Calls: 2}
	r2 := makeAllocTestRecord(base, 2, "two")
	rm.insertRecordsLocked([]RingRecord{r0, r1, r2})

	// Re-insert duplicates of r1 and r0 (triggers needSort and dedup without hitting RingHistoryCap).
	r1Dup := r1
	r1Dup.Text = "one-dup"
	r0Dup := r0
	r0Dup.Text = "zero-dup"
	if ev := rm.insertRecordsLocked([]RingRecord{r1Dup, r0Dup}); len(ev) != 0 {
		t.Fatalf("unexpected eviction: %v", ev)
	}
	if len(rm.records) != 3 {
		t.Fatalf("len after dedup = %d, want 3", len(rm.records))
	}
	assertTailZeroed(t, rm.records, "dedup without eviction")
}

func TestRingMemConcurrentInsertAndSliceRingPage(t *testing.T) {
	base := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	var rm ringMem
	seed := make([]RingRecord, RingHistoryCap)
	for i := 0; i < RingHistoryCap; i++ {
		seed[i] = makeAllocTestRecord(base, i, fmt.Sprintf("init-%d", i))
	}
	rm.insertRecordsLocked(seed)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)

	errCh := make(chan error, 2)
	go func() {
		defer wg.Done()
		seq := RingHistoryCap
		for i := 0; i < 600; i++ {
			rec := makeAllocTestRecord(base, seq, fmt.Sprintf("w-%d", seq))
			rm.mu.Lock()
			rm.insertRecordsLocked([]RingRecord{rec})
			if i%17 == 0 && len(rm.records) > 10 {
				// Also exercise out-of-order dedup branch under contention.
				dup := rm.records[len(rm.records)-5]
				rm.insertRecordsLocked([]RingRecord{dup})
			}
			rm.mu.Unlock()
			seq++
		}
		close(stop)
	}()

	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			rm.mu.Lock()
			page := sliceRingPage(rm.records, "", 50)
			rm.mu.Unlock()
			if len(page.Records) == 0 {
				continue
			}
			snapNames := make([]string, len(page.Records))
			for i, r := range page.Records {
				snapNames[i] = r.Name
				if i > 0 && r.Name <= page.Records[i-1].Name {
					errCh <- fmt.Errorf("page unsorted at %d: %s <= %s", i, r.Name, page.Records[i-1].Name)
					return
				}
			}
			// Re-verify snapshot after further writer mutations to prove isolation.
			for i, r := range page.Records {
				if r.Name != snapNames[i] {
					errCh <- fmt.Errorf("page mutated after unlock at %d: %s != %s", i, r.Name, snapNames[i])
					return
				}
			}
		}
	}()

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

func TestNotifyRingObserversExactCapAndIsolation(t *testing.T) {
	base := time.Date(2027, 1, 2, 13, 0, 0, 0, time.UTC)
	dir := filepath.Join(t.TempDir(), "ring")

	for _, n := range []int{3, 5, 7} {
		t.Run(fmt.Sprintf("len_%d", n), func(t *testing.T) {
			added := make([]RingRecord, n)
			evicted := make([]string, n)
			for i := 0; i < n; i++ {
				added[i] = makeAllocTestRecord(base, i, fmt.Sprintf("obs-%d", i))
				evicted[i] = fmt.Sprintf("ev-%d.json", i)
			}
			// Deliberately pass over-capacity source slices to verify clipping.
			addedOver := make([]RingRecord, n, n+11)
			copy(addedOver, added)
			evictedOver := make([]string, n, n+13)
			copy(evictedOver, evicted)

			var (
				mu        sync.Mutex
				calls     int
				obs2Add   []RingRecord
				obs2Ev    []string
				obs1CapOK bool
			)
			unsub1 := RegisterRingObserver(func(gotDir string, a []RingRecord, e []string) {
				if filepath.Clean(gotDir) != filepath.Clean(dir) {
					return
				}
				mu.Lock()
				obs1CapOK = cap(a) == len(a) && cap(e) == len(e)
				calls++
				mu.Unlock()
				// Appending must reallocate because cap == len.
				_ = append(a, makeAllocTestRecord(base, 999, "mutated"))
				_ = append(e, "mutated.json")
			})
			unsub2 := RegisterRingObserver(func(gotDir string, a []RingRecord, e []string) {
				if filepath.Clean(gotDir) != filepath.Clean(dir) {
					return
				}
				mu.Lock()
				obs2Add = a
				obs2Ev = e
				calls++
				mu.Unlock()
			})
			defer unsub1()
			defer unsub2()

			notifyRingObservers(dir, addedOver, evictedOver)

			mu.Lock()
			defer mu.Unlock()
			if calls != 2 {
				t.Fatalf("observer calls = %d, want 2", calls)
			}
			if !obs1CapOK {
				t.Fatalf("observer 1 did not receive exact-cap slices")
			}
			if len(obs2Add) != n || cap(obs2Add) != n {
				t.Fatalf("observer 2 added len/cap = %d/%d, want %d/%d", len(obs2Add), cap(obs2Add), n, n)
			}
			if len(obs2Ev) != n || cap(obs2Ev) != n {
				t.Fatalf("observer 2 evicted len/cap = %d/%d, want %d/%d", len(obs2Ev), cap(obs2Ev), n, n)
			}
			for i := 0; i < n; i++ {
				if obs2Add[i].Name != added[i].Name || obs2Add[i].Text != added[i].Text {
					t.Fatalf("observer 2 added[%d] corrupted: got %+v, want %+v", i, obs2Add[i], added[i])
				}
				if obs2Ev[i] != evicted[i] {
					t.Fatalf("observer 2 evicted[%d] corrupted: got %q, want %q", i, obs2Ev[i], evicted[i])
				}
			}
		})
	}
}

func refEncodeSegmentLines(t *testing.T, records []RingRecord, prevMax string) []byte {
	t.Helper()
	var buf bytes.Buffer
	for i, rec := range records {
		line := ringSegmentLine{Name: rec.Name, Entry: rec.RingEntry}
		if i == 0 && prevMax != "" {
			line.PrevMax = prevMax
		}
		raw, err := json.Marshal(line)
		if err != nil {
			t.Fatalf("reference json.Marshal: %v", err)
		}
		buf.Write(raw)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

func TestEncodeSegmentLinesParity(t *testing.T) {
	base := time.Date(2027, 1, 2, 14, 0, 0, 0, time.UTC)
	prevMax := makeAllocTestRecord(base, 0, "").Name

	rHTML := makeAllocTestRecord(base, 1, "check <a> & <b> \"quoted\"\nline2 日本語")
	rHTML.Origin = "terminal"
	rHTML.Title = "<script>alert(1)&x</script>"
	rHTML.PermissionDenial = &PermissionDenial{
		Tool: "exec", Command: "echo 1 & 2", Reason: "denied <policy>", Message: "blocked",
	}
	rTools := makeAllocTestRecord(base, 2, "")
	rTools.Kind = RingTools
	rTools.Tools = &ToolSummary{
		Calls: 3, Failed: 1, DurationMs: 420,
		Tools: []ToolTally{{Name: "read_file", Calls: 2}, {Name: "edit_file", Calls: 1}},
		Usage: &TokenUsage{Input: 100, Output: 50},
	}
	rCard := makeAllocTestRecord(base, 3, "")
	rCard.Kind = RingCard
	rCard.Card = &CardRef{Store: "work", Alias: "item-1", Title: "Title & <More>"}
	rUI := makeAllocTestRecord(base, 4, "")
	rUI.Kind = RingUI
	rUI.UI = &UICommand{Op: "focus", Arg: "tab-1", Comment: "<b>ok</b>"}
	rNotice := makeAllocTestRecord(base, 5, "")
	rNotice.Kind = "notice"
	rNotice.Notice = &Notice{Kind: "rate_limit", Text: "wait <1s>", ResetsAt: 12345}
	rSummary := makeAllocTestRecord(base, 6, "summary")
	rSummary.Kind = RingTurn
	rSummary.SummaryHistory = &SummaryHistory{V: 1, Commit: "abc123"}

	cases := []struct {
		name    string
		records []RingRecord
		prevMax string
	}{
		{"empty", nil, ""},
		{"empty_with_prevMax", nil, prevMax},
		{"single_html_no_prevMax", []RingRecord{rHTML}, ""},
		{"single_html_with_prevMax", []RingRecord{rHTML}, prevMax},
		{"multi_all_nested", []RingRecord{rHTML, rTools, rCard, rUI, rNotice, rSummary}, prevMax},
	}

	var reusable bytes.Buffer
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := refEncodeSegmentLines(t, tc.records, tc.prevMax)

			got, err := encodeSegmentLines(tc.records, tc.prevMax)
			if err != nil {
				t.Fatalf("encodeSegmentLines: %v", err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("encodeSegmentLines mismatch:\ngot:  %q\nwant: %q", got, want)
			}

			// Seed garbage in reusable buffer to prove encodeSegmentLinesInto resets it.
			reusable.WriteString("STALE_PREFIX_GARBAGE")
			if err := encodeSegmentLinesInto(&reusable, tc.records, tc.prevMax); err != nil {
				t.Fatalf("encodeSegmentLinesInto: %v", err)
			}
			if !bytes.Equal(reusable.Bytes(), want) {
				t.Fatalf("encodeSegmentLinesInto mismatch:\ngot:  %q\nwant: %q", reusable.Bytes(), want)
			}
		})
	}
}

func TestRingMemEncodeBufRetentionCeilingAndClose(t *testing.T) {
	base := time.Date(2027, 1, 2, 15, 0, 0, 0, time.UTC)
	dir := filepath.Join(t.TempDir(), "ring")
	rm := &ringMem{dir: dir, legacySet: map[string]struct{}{}}
	defer func() { _ = rm.close() }()

	// Small write retains reset buffer for reuse.
	rm.mu.Lock()
	_, _, err := rm.appendRecordsNLocked([]RingRecord{makeAllocTestRecord(base, 1, "small")})
	if err != nil {
		rm.mu.Unlock()
		t.Fatalf("small append: %v", err)
	}
	if rm.encodeBuf.Len() != 0 {
		rm.mu.Unlock()
		t.Fatalf("encodeBuf.Len() = %d, want 0", rm.encodeBuf.Len())
	}
	smallCap := rm.encodeBuf.Cap()
	if smallCap == 0 || smallCap > ringEncodeBufMaxCap {
		rm.mu.Unlock()
		t.Fatalf("small encodeBuf.Cap() = %d, want in (0, %d]", smallCap, ringEncodeBufMaxCap)
	}

	// Idle append close preserves encodeBuf (Prior Decision 270101).
	if err := rm.closeAppendLocked(); err != nil {
		rm.mu.Unlock()
		t.Fatalf("closeAppendLocked: %v", err)
	}
	if rm.encodeBuf.Cap() == 0 {
		rm.mu.Unlock()
		t.Fatalf("closeAppendLocked unexpectedly dropped encodeBuf")
	}

	// Oversized successful write drops encodeBuf past ringEncodeBufMaxCap.
	bigText := strings.Repeat("x", ringEncodeBufMaxCap+1024)
	_, _, err = rm.appendRecordsNLocked([]RingRecord{makeAllocTestRecord(base, 2, bigText)})
	if err != nil {
		rm.mu.Unlock()
		t.Fatalf("big append: %v", err)
	}
	if rm.encodeBuf.Cap() != 0 {
		rm.mu.Unlock()
		t.Fatalf("oversized write left encodeBuf.Cap() = %d, want 0", rm.encodeBuf.Cap())
	}

	// Oversized failed write also drops encodeBuf.
	if err := rm.file.Close(); err != nil {
		rm.mu.Unlock()
		t.Fatalf("force-close file: %v", err)
	}
	_, _, err = rm.appendRecordsNLocked([]RingRecord{makeAllocTestRecord(base, 3, bigText)})
	if err == nil {
		rm.mu.Unlock()
		t.Fatalf("expected write error on closed segment file")
	}
	if rm.encodeBuf.Cap() != 0 {
		rm.mu.Unlock()
		t.Fatalf("oversized failed write left encodeBuf.Cap() = %d, want 0", rm.encodeBuf.Cap())
	}

	// Full close drops even a small retained encodeBuf.
	_, _, err = rm.appendRecordsNLocked([]RingRecord{makeAllocTestRecord(base, 4, "small-again")})
	if err != nil {
		rm.mu.Unlock()
		t.Fatalf("small-again append: %v", err)
	}
	if rm.encodeBuf.Cap() == 0 {
		rm.mu.Unlock()
		t.Fatalf("small-again expected retained encodeBuf")
	}
	rm.mu.Unlock()

	if err := rm.close(); err != nil {
		t.Fatalf("rm.close: %v", err)
	}
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if rm.encodeBuf.Cap() != 0 {
		t.Fatalf("rm.close left encodeBuf.Cap() = %d, want 0", rm.encodeBuf.Cap())
	}
}
