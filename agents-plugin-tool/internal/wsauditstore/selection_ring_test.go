package wsauditstore

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// selectionFIFO deliberately appends before evicting and never reuses slots.
// It models the selection contract without circular indexing or bare cursors.
type selectionFIFO struct {
	refs      []recordRef
	call      *recordRef
	limits    WindowReadLimits
	callID    string
	callBytes int64
	truncated bool
	cut       bool
}

func (f *selectionFIFO) bytes() int64 {
	var n int64
	for _, r := range f.list() {
		n += int64(r.entry.size)
	}
	return n
}

func (f *selectionFIFO) list() []recordRef {
	var out []recordRef
	if f.call != nil {
		out = append(out, *f.call)
	}
	return append(out, f.refs...)
}

func (f *selectionFIFO) pop() recordRef {
	r := f.refs[0]
	f.refs = append([]recordRef(nil), f.refs[1:]...)
	return r
}

func (f *selectionFIFO) add(r recordRef) {
	r.scan = nil
	f.refs = append(f.refs, r)
	for (f.limits.MaxRecords > 0 && len(f.refs) > f.limits.MaxRecords) ||
		(f.limits.MaxBytes > 0 && f.bytes() > f.limits.MaxBytes) {
		f.pop()
		f.truncated = true
	}
	for f.callBytes > 0 && f.bytes() > f.callBytes && len(f.refs) > 0 {
		r := f.pop()
		if f.call == nil && r.entry.CallID == f.callID && IsCallEvent(r.entry.CallID, r.entry.Kind, r.entry.Subkind) {
			f.call = &r
		} else {
			f.cut = true
		}
	}
}

func (f *selectionFIFO) keepLine(scan []byte, room int64) {
	if len(scan) == 0 || int64(len(scan)) > room || len(f.refs) == 0 {
		return
	}
	held := func() int64 {
		var n int64
		for _, r := range f.list() {
			n += int64(len(r.line))
		}
		return n
	}
	// A page drops ordinary oldest lines before the spared call's line.
	for i := 0; held()+int64(len(scan)) > room && i < len(f.refs)-1; i++ {
		f.refs[i].line = nil
	}
	if held()+int64(len(scan)) > room && f.call != nil {
		f.call.line = nil
	}
	f.refs[len(f.refs)-1].line = append([]byte(nil), scan...)
}

func checkSelectionFIFO(t *testing.T, q *recordSelection, f *selectionFIFO, rd *segmentReader) {
	t.Helper()
	want := f.list()
	got := q.list()
	if len(got) != len(want) {
		t.Fatalf("length=%d want %d", len(got), len(want))
	}
	var kept int64
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("ref %d=%+v want %+v", i, got[i], want[i])
		}
		kept += int64(len(want[i].line))
	}
	var each []recordRef
	q.each(func(r recordRef) { each = append(each, r) })
	if len(each) != len(want) {
		t.Fatalf("each length=%d want %d", len(each), len(want))
	}
	for i := range each {
		if !reflect.DeepEqual(each[i], want[i]) {
			t.Fatalf("each ref %d=%+v want %+v", i, each[i], want[i])
		}
	}
	offset := 0
	if q.call != nil {
		offset = 1
	}
	for i := 0; i < q.count; i++ {
		if !reflect.DeepEqual(*q.at(i), want[offset+i]) {
			t.Fatalf("at(%d) out of FIFO order", i)
		}
		if i < q.bare && q.at(i).line != nil {
			t.Fatalf("bare=%d skips captured line %d", q.bare, i)
		}
	}
	if q.bytes != f.bytes() || q.kept != kept || q.cut != f.cut || q.truncated != f.truncated {
		t.Fatalf("bytes=%d/%d kept=%d/%d cut=%t/%t truncated=%t/%t",
			q.bytes, f.bytes(), q.kept, kept, q.cut, f.cut, q.truncated, f.truncated)
	}
	if rd != nil && rd.refs != 1+len(want) {
		t.Fatalf("reader shares=%d want %d (logical views must borrow)", rd.refs, 1+len(want))
	}
	// Vacated physical slots must not retain reader or captured-line pointers.
	for i, r := range q.refs {
		live := false
		for j := 0; j < q.count; j++ {
			live = live || i == (q.head+j)%len(q.refs)
		}
		if !live && !reflect.DeepEqual(r, recordRef{}) {
			t.Fatalf("vacated slot %d=%+v", i, r)
		}
	}
}

func TestSelectionRingFIFO(t *testing.T) {
	for _, tc := range []struct {
		name   string
		limits WindowReadLimits
	}{
		{"exact count", WindowReadLimits{MaxRecords: 4}},
		{"one record", WindowReadLimits{MaxRecords: 1}},
		{"byte only", WindowReadLimits{MaxBytes: 13}},
		{"mixed", WindowReadLimits{MaxRecords: 4, MaxBytes: 13}},
		{"oversized", WindowReadLimits{MaxBytes: 1}},
		{"unlimited", WindowReadLimits{}},
		{"nonpositive", WindowReadLimits{MaxRecords: -1, MaxBytes: -1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rd := &segmentReader{refs: 1}
			q := recordSelection{limits: tc.limits}
			defer q.clear()
			f := selectionFIFO{limits: tc.limits}
			// Includes exact fits, repeated multi-eviction, oversize then retry,
			// and enough slides to traverse both physical spans repeatedly.
			for i := 0; i < 96; i++ {
				size := []int{4, 4, 5, 12, 2, 19, 1, 3}[i%8]
				r := recordRef{reader: rd, entry: eventIndex{ID: fmt.Sprint(i), size: size},
					origin: EventOrigin{Position: fmt.Sprintf("r:1:%d", i)}}
				q.add(r)
				f.add(r)
				checkSelectionFIFO(t, &q, &f, rd)
			}
			q.clear()
			if rd.refs != 1 || q.head != 0 || q.count != 0 || q.bytes != 0 || q.kept != 0 || q.bare != 0 || q.call != nil {
				t.Fatalf("clear: readers=%d q=%+v", rd.refs, q)
			}
			// Retry callers explicitly reset status after releasing all ownership.
			q.cut, q.truncated = false, false
			f = selectionFIFO{limits: tc.limits}
			r := recordRef{reader: rd, entry: eventIndex{ID: "retry", size: 1}}
			q.add(r)
			f.add(r)
			checkSelectionFIFO(t, &q, &f, rd)
		})
	}
}

func TestSelectionRingSteadyAllocations(t *testing.T) {
	for _, tc := range []struct {
		name   string
		limits WindowReadLimits
		park   bool
	}{
		{"exact count", WindowReadLimits{MaxRecords: 4}, false},
		{"byte only", WindowReadLimits{MaxBytes: 16}, false},
		{"parked call", WindowReadLimits{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rd := &segmentReader{refs: 1}
			q := recordSelection{limits: tc.limits}
			defer q.clear()
			r := recordRef{reader: rd, entry: eventIndex{size: 4}}
			if tc.park {
				q.callID, q.callBytes = "c", 20
				call := r
				call.entry.CallID, call.entry.Kind = "c", wsaudit.KindToolCall
				q.add(call)
			}
			for range 16 {
				q.add(r)
			}
			if q.count != 4 || (!tc.park && len(q.refs) != 4) || (q.call != nil) != tc.park {
				t.Fatalf("warm occupancy=%d slots=%d call=%v", q.count, len(q.refs), q.call)
			}
			base := &q.refs[0]
			slots := len(q.refs)
			allocs := testing.AllocsPerRun(1000, func() { q.add(r) })
			if allocs != 0 || base != &q.refs[0] || len(q.refs) != slots {
				t.Fatalf("steady allocs=%g backing changed=%t slots=%d", allocs, base != &q.refs[0], len(q.refs))
			}
			shares := 1 + q.count
			if tc.park {
				shares++
			}
			if rd.refs != shares {
				t.Fatalf("reader shares=%d", rd.refs)
			}
			t.Logf("steady allocations/add=%g; backing stable", allocs)
		})
	}
}

func TestSelectionRingGrowthAndViews(t *testing.T) {
	q := recordSelection{limits: WindowReadLimits{MaxRecords: 4}}
	defer q.clear()
	f := selectionFIFO{limits: q.limits}
	for i := 0; i < 6; i++ {
		r := recordRef{entry: eventIndex{ID: fmt.Sprint(i), size: 1}}
		q.add(r)
		f.add(r)
	}
	if q.head != 2 || q.count != 4 {
		t.Fatalf("fixture did not wrap: head=%d count=%d", q.head, q.count)
	}
	checkSelectionFIFO(t, &q, &f, nil)
	// Growing from a wrapped queue must copy both spans in logical order.
	q.limits, f.limits = WindowReadLimits{}, WindowReadLimits{}
	r := recordRef{entry: eventIndex{ID: "growth", size: 1}}
	q.add(r)
	f.add(r)
	if q.head != 0 || len(q.refs) <= 4 {
		t.Fatalf("wrapped growth: head=%d slots=%d", q.head, len(q.refs))
	}
	checkSelectionFIFO(t, &q, &f, nil)

	// Nonpositive and byte-only limits impose no implicit fixed record cap.
	for _, limits := range []WindowReadLimits{{MaxRecords: -1, MaxBytes: -1}, {MaxBytes: 10000}} {
		q.clear()
		q.limits = limits
		for i := 0; i < 5000; i++ {
			q.add(recordRef{entry: eventIndex{ID: fmt.Sprint(i), size: 1}})
		}
		if q.count != 5000 || q.bytes != 5000 || q.at(0).entry.ID != "0" || q.at(4999).entry.ID != "4999" {
			t.Fatalf("growth capped: count=%d bytes=%d", q.count, q.bytes)
		}
	}
}

func TestSelectionRingContiguousOffsetAndDirectFill(t *testing.T) {
	rd := &segmentReader{refs: 1}
	q := recordSelection{}
	defer q.clear()
	// Match window_read's direct fill: reader shares and byte accounting are
	// already owned by the caller, with spare capacity beyond the live suffix.
	refs := make([]recordRef, 4, 8)
	for i := range refs {
		refs[i] = recordRef{reader: rd, entry: eventIndex{ID: fmt.Sprint(i), size: 2}}
		refs[i].retain()
	}
	q.useList(refs)
	q.bytes = 8
	if q.count != 4 || len(q.refs) != 8 || rd.refs != 5 {
		t.Fatalf("direct fill: q=%+v readers=%d", q, rd.refs)
	}
	q.drop(q.shift())
	q.drop(q.shift())
	got := q.list()
	if q.head != 2 || len(got) != 2 || &got[0] != &q.refs[2] {
		t.Fatalf("head-offset list lost live span: head=%d list=%v", q.head, got)
	}
	base := &q.refs[0]
	q.useList(got)
	if q.head != 0 || q.count != 2 || q.bare != 0 || &q.refs[0] != &got[0] || rd.refs != 3 {
		t.Fatalf("offset transfer changed ownership: q=%+v readers=%d", q, rd.refs)
	}
	q.clear()
	if rd.refs != 1 {
		t.Fatalf("clear after offset transfer: readers=%d", rd.refs)
	}
	// The slots preceding the transferred suffix were already cleared.
	if !reflect.DeepEqual(*base, recordRef{}) {
		t.Fatalf("old prefix retained a ref: %+v", *base)
	}
	q.add(recordRef{reader: rd, entry: eventIndex{ID: "retry", size: 3}})
	if q.count != 1 || q.bytes != 3 || q.at(0).entry.ID != "retry" || rd.refs != 2 {
		t.Fatalf("retry after direct fill: q=%+v readers=%d", q, rd.refs)
	}
}

func TestSelectionRingCapturedLinesAndParkedCall(t *testing.T) {
	for _, callBudget := range []int64{0, 10, 1} {
		t.Run(fmt.Sprint(callBudget), func(t *testing.T) {
			rd := &segmentReader{refs: 1}
			q := recordSelection{callID: "c", callBytes: callBudget}
			defer q.clear()
			f := selectionFIFO{callID: "c", callBytes: callBudget}
			for i := 0; i < 40; i++ {
				scan := []byte(fmt.Sprintf("%04d", i))
				r := recordRef{reader: rd, scan: scan, entry: eventIndex{ID: fmt.Sprint(i), CallID: "c", Kind: wsaudit.KindToolResult, size: len(scan)}}
				if i == 0 {
					r.entry.Kind = wsaudit.KindToolCall
				}
				q.add(r)
				f.add(r)
				room := int64([]int{8, 7, 3, 12}[i%4])
				q.keepLine(scan, room)
				f.keepLine(scan, room)
				scan[0] = 'x'
				checkSelectionFIFO(t, &q, &f, rd)
			}
			if callBudget > 0 && (!q.cut || q.truncated || q.call == nil) {
				t.Fatalf("parked-call flags: cut=%t truncated=%t call=%v", q.cut, q.truncated, q.call)
			}
			// An independent merge retains shares before either source clears.
			merged := recordSelection{}
			defer merged.clear()
			q.each(merged.add)
			want := append([]recordRef(nil), q.list()...)
			q.clear()
			if !reflect.DeepEqual(merged.list(), want) || rd.refs != 1+len(want) {
				t.Fatalf("borrowed merge lost refs: readers=%d", rd.refs)
			}
			merged.clear()
			if rd.refs != 1 {
				t.Fatalf("merge clear leaked shares: %d", rd.refs)
			}
		})
	}
}

func TestSelectionRingReadPageOrder(t *testing.T) {
	// A single source with many more matches than the limit wraps its local
	// queue; multiple sources also exercise each during oldest-first merges.
	var extra []scanEvent
	for seg := 1; seg <= 4; seg++ {
		if seg == 1 {
			extra = append(extra, callEvent(seg, "call", "deep"))
		}
		for i := 0; i < 11; i++ {
			extra = append(extra, resultEvent(seg, fmt.Sprintf("r-%d-%02d", seg, i), "deep"))
		}
	}
	for name, mutate := range map[string]func(*Options){
		"captured":          nil,
		"reopened":          func(o *Options) { o.lineCaptureBytes = 1 },
		"uncached metadata": indexOnly,
	} {
		t.Run(name, func(t *testing.T) {
			s := scanStore(t, 3, mutate, extra...)
			sizes := recordSizes(t, s)
			full, _ := readCounted(t, s, callQuery("deep"))
			if len(full.Events) != len(extra) || len(full.Origins) != len(full.Events) {
				t.Fatalf("fixture events=%d origins=%d", len(full.Events), len(full.Origins))
			}
			for _, cold := range []bool{false, true} {
				if cold {
					windowUnload(t, s)
				}
				for _, before := range []string{"", "r-4-00"} {
					baseline := full
					if before != "" {
						// Exclude the RAW tail so bounded windows also wrap
						// captured archive lines and preserve archive positions.
						baseline.Events = full.Events[:len(full.Events)-11]
						baseline.Origins = full.Origins[:len(full.Origins)-11]
					}
					for _, limits := range []WindowReadLimits{
						{MaxRecords: 4},
						{MaxBytes: sizeOf(t, sizes, "r-4-07", "r-4-08", "r-4-09", "r-4-10")},
						{MaxRecords: 4, MaxBytes: sizeOf(t, sizes, "r-4-09", "r-4-10")},
						{},
					} {
						f := selectionFIFO{limits: limits}
						for i, e := range baseline.Events {
							f.add(recordRef{entry: eventIndex{ID: e.ID, size: int(sizes[e.ID])}, origin: baseline.Origins[i]})
						}
						query := callQuery("deep")
						query.Before = before
						query.MaxRecords, query.MaxBytes = limits.MaxRecords, limits.MaxBytes
						for _, reset := range []func(*Store){scanCold, dropPages} {
							reset(s)
							p, err := s.ReadPage(context.Background(), "sess", query)
							if err != nil || len(p.Events) != len(f.refs) || len(p.Origins) != len(p.Events) {
								t.Fatalf("limits=%+v cold=%t events=%d origins=%d err=%v", limits, cold, len(p.Events), len(p.Origins), err)
							}
							start := len(baseline.Events) - len(f.refs)
							for i, r := range f.refs {
								if !reflect.DeepEqual(p.Events[i], baseline.Events[start+i]) || p.Events[i].ID != r.entry.ID || p.Origins[i] != r.origin || p.Origins[i].Position == "" {
									t.Fatalf("limits=%+v index=%d event=%s origin=%+v want %s at %+v", limits, i, p.Events[i].ID, p.Origins[i], r.entry.ID, r.origin)
								}
							}
							if p.Truncated || p.Incomplete {
								t.Fatalf("ordinary window confused call-cut/scan flags: %+v", p)
							}
						}
					}
				}
			}
		})
	}
}
