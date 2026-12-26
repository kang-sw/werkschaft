package wsauditstore

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// BenchmarkArchiveReadPeakHeap reports the memory that concurrent cold reads
// add to an idle store. It only measures: no bound is asserted. Each iteration
// is one sample, so take several:
//
//	go test ./internal/wsauditstore -run '^$' -bench '^BenchmarkArchiveReadPeakHeap$' -benchtime 5x -timeout 60m
//
// The full data set writes several GiB below TMPDIR; -short shrinks it.
//
// heap is the memory in heap spans, uncollected garbage included, live what the
// last collection found reachable, and os what the runtime holds from the OS.
// Each is a peak above a baseline taken after a collection. resident is the live
// heap of that baseline: the collector's headroom, and so heap, grows with it.
func BenchmarkArchiveReadPeakHeap(b *testing.B) {
	// The daemon sets neither knob, so it runs with the runtime defaults.
	defer debug.SetGCPercent(debug.SetGCPercent(100))
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(math.MaxInt64))

	user := []wsaudit.Kind{wsaudit.KindUser}
	newest := EventReadQuery{IncludeArchived: true, WithContext: true, MaxRecords: 100}
	rare := newest
	rare.Kinds = user
	transcript := EventReadQuery{IncludeArchived: true, MaxRecords: 64, MaxBytes: 8 * mib, Kinds: user, Scan: ScanWholeHistory}
	call := func(id string) EventReadQuery {
		return EventReadQuery{IncludeArchived: true, WithContext: true, CallID: id}
	}
	page := func(q EventReadQuery) peakRead {
		return func(ctx context.Context, s *Store, session string) error {
			p, err := s.ReadPage(ctx, session, q)
			switch {
			case err != nil:
			case len(p.Events) == 0:
				err = fmt.Errorf("session %s: empty page", session)
			case q.CallID != "" && (p.Events[0].CallID != q.CallID || p.Events[0].Kind != wsaudit.KindToolCall):
				err = fmt.Errorf("session %s: page does not start at call %s", session, q.CallID)
			}
			runtime.KeepAlive(p)
			return err
		}
	}
	type peakCase struct {
		name    string
		readers int
		read    peakRead
	}
	for _, set := range []struct {
		shape peakShape
		cases []peakCase
	}{
		{peakMixed, []peakCase{
			{"events-newest", 4, page(newest)},
			{"events-rare-kind", 4, page(rare)},
			{"events-rare-kind", 8, page(rare)},
			{"call-few", 4, page(call(peakFewCall))},
			{"call-large", 4, page(call(peakLargeCall))},
			{"call-largest", 4, page(call(peakLargestCall))},
			{"search", 4, peakSearch},
			{"search", 8, peakSearch},
			{"transcript-rare-kind", 4, page(transcript)},
		}},
		{peakSmall, []peakCase{
			{"events-rare-kind", 4, page(rare)},
			{"transcript-rare-kind", 4, page(transcript)},
		}},
		{peakCapped, []peakCase{
			{"events-newest", 4, page(newest)},
			{"search", 4, peakSearch},
			{"search", 8, peakSearch},
		}},
		{peakWindow16, []peakCase{{"compaction-window", 4, peakWindow}}},
		{peakWindow80, []peakCase{{"compaction-window", 4, peakWindow}}},
	} {
		b.Run(set.shape.name, func(b *testing.B) {
			s := openPeakStore(b, set.shape, nil)
			for _, c := range set.cases {
				b.Run(fmt.Sprintf("%s/readers=%d", c.name, c.readers), func(b *testing.B) {
					measurePeak(b, s, c.readers, c.read)
				})
			}
		})
	}
}

type peakRead func(ctx context.Context, s *Store, session string) error

// peakSearch pages as the dashboard's archived search without a hit does:
// newest first, one page of events held at a time, until it scanned 64 MiB of
// bodies.
func peakSearch(ctx context.Context, s *Store, session string) error {
	const budget = 64 << 20
	q := EventReadQuery{IncludeArchived: true, MaxRecords: 64, MaxBytes: budget, Scan: ScanWholeHistory}
	for scanned := 0; scanned < budget; {
		p, err := s.ReadPage(ctx, session, q)
		if err != nil {
			return err
		}
		if !p.CursorFound || len(p.Events) == 0 {
			return fmt.Errorf("session %s: search page made no progress", session)
		}
		for _, ev := range p.Events {
			scanned += len(ev.In) + len(ev.Out)
		}
		if p.End {
			return nil
		}
		q.Before, q.CursorPosition = p.Events[0].ID, p.Origins[0].Position
	}
	return nil
}

// peakWindow reads the window as a compaction rotation does.
func peakWindow(ctx context.Context, s *Store, session string) error {
	w, err := s.CurrentWindow(ctx, session, WindowReadLimits{
		Kinds: []wsaudit.Kind{
			wsaudit.KindUser, wsaudit.KindAssistantText, wsaudit.KindSystemReminder,
			wsaudit.KindToolCall, wsaudit.KindToolResult, wsaudit.KindCompaction, wsaudit.KindSystem,
		},
		MaxBytes: 64 * mib,
	})
	if err == nil && len(w.Events) == 0 {
		err = fmt.Errorf("session %s: empty window", session)
	}
	runtime.KeepAlive(w)
	return err
}

// Memory measurement.

const (
	peakHeap = iota
	peakLive
	peakOS
	peakValues
)

// peakSampler reads all values from one metrics.Read, so they are consistent.
type peakSampler struct{ samples []metrics.Sample }

func newPeakSampler() *peakSampler {
	names := []string{
		"/memory/classes/heap/objects:bytes", "/memory/classes/heap/unused:bytes",
		"/gc/heap/live:bytes",
		"/memory/classes/total:bytes", "/memory/classes/heap/released:bytes",
	}
	p := &peakSampler{}
	for _, name := range names {
		p.samples = append(p.samples, metrics.Sample{Name: name})
	}
	return p
}

func (p *peakSampler) read() (v [peakValues]uint64) {
	metrics.Read(p.samples)
	at := func(i int) uint64 { return p.samples[i].Value.Uint64() }
	v[peakHeap], v[peakLive], v[peakOS] = at(0)+at(1), at(2), at(3)-at(4)
	return v
}

// measurePeak takes b.N samples of readers concurrent reads, one session each.
func measurePeak(b *testing.B, s *Store, readers int, read peakRead) {
	var growth [peakValues][]float64
	var opens int
	var resident uint64
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		s.clearPageReads(nil, true)
		gate := newPeakGate(b, min(readers, peakConcurrency(s)))
		debug.FreeOSMemory()
		runtime.GC()
		sampler := newPeakSampler()
		base := sampler.read()
		resident = max(resident, base[peakLive])
		peak := base
		var stop atomic.Bool
		sampled := make(chan struct{})
		b.StartTimer()
		go func() {
			defer close(sampled)
			for !stop.Load() {
				for i, v := range sampler.read() {
					peak[i] = max(peak[i], v)
				}
				runtime.Gosched()
			}
		}()
		errs := make([]error, readers)
		var wg sync.WaitGroup
		for i := range readers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = read(context.Background(), s, peakSession(i))
			}()
		}
		wg.Wait()
		b.StopTimer()
		stop.Store(true)
		<-sampled
		opens += gate.restore()
		for _, err := range errs {
			if err != nil {
				b.Fatal(err)
			}
		}
		for i := range growth {
			growth[i] = append(growth[i], float64(peak[i]-base[i])/float64(mib))
		}
		b.StartTimer()
	}
	b.StopTimer()
	for i, name := range [peakValues]string{"heap", "live", "os"} {
		slices.Sort(growth[i])
		b.ReportMetric(growth[i][len(growth[i])/2], name+"-med-MiB")
		b.ReportMetric(growth[i][len(growth[i])-1], name+"-max-MiB")
	}
	b.ReportMetric(float64(resident)/float64(mib), "resident-MiB")
	b.ReportMetric(float64(opens)/float64(b.N), "opens/op")
}

// peakConcurrency is how many page attempts can read archives at once.
func peakConcurrency(s *Store) int { return cap(s.archiveSlots) }

// peakGate proves that parties reads overlap: a read stops at its first archive
// open or record decode until that many reads have stopped there.
type peakGate struct {
	parties int32
	arrived atomic.Int32
	all     chan struct{}
	opens   atomic.Int32
	restore func() int
}

func newPeakGate(b *testing.B, parties int) *peakGate {
	g := &peakGate{parties: int32(parties), all: make(chan struct{})}
	open, decode := openGzip, decodeRecord
	openGzip = func(r io.Reader) (*gzip.Reader, error) {
		g.opens.Add(1)
		g.wait()
		return open(r)
	}
	decodeRecord = func(raw []byte) (wsaudit.Envelope, error) {
		g.wait()
		return decode(raw)
	}
	g.restore = func() int {
		openGzip, decodeRecord = open, decode
		if g.arrived.Load() < g.parties {
			b.Fatalf("only %d of %d reads overlapped", g.arrived.Load(), g.parties)
		}
		return int(g.opens.Load())
	}
	return g
}

func (g *peakGate) wait() {
	if g.arrived.Load() >= g.parties {
		<-g.all
		return
	}
	switch n := g.arrived.Add(1); {
	case n == g.parties:
		close(g.all)
	default:
		<-g.all
	}
}

// Synthetic data.

const (
	peakFewCall     = "toolu_few_matches"
	peakLargeCall   = "toolu_many_large_matches"
	peakLargestCall = "toolu_most_matches_in_budget"
	// Segments of the mixed shape, counted from the newest archive. The deepest
	// is the last one that the scan budget of a call lookup reaches.
	peakFewDepth     = 6
	peakLargeDepth   = 3
	peakLargestDepth = 8
)

// peakShape describes the sessions of one store. Every session has archives
// full segments, one compaction, then a window of RAW bytes. Segments rotate at
// the store's own 16 MiB.
type peakShape struct {
	name     string
	sessions int
	archives int
	window   int64
	calls    bool // plants the three calls
	result   func(*rand.Rand) int
	text     func(*rand.Rand) int
	input    func(*rand.Rand) int
}

var (
	// peakMixed is a coding session: mostly records of a few KiB, one tool result
	// in five of 16-100 KiB and one in thirty of 100-600 KiB.
	peakMixed = peakShape{name: "mixed", sessions: 8, archives: 12, window: 256 * kib, calls: true,
		result: func(r *rand.Rand) int {
			switch n := r.Intn(100); {
			case n < 3:
				return between(r, 100<<10, 600<<10)
			case n < 20:
				return between(r, 16<<10, 100<<10)
			}
			return between(r, 512, 8<<10)
		},
		text:  func(r *rand.Rand) int { return between(r, 200, 3<<10) },
		input: func(r *rand.Rand) int { return between(r, 100, 3<<10) },
	}
	// peakSmall has records of about 1 KiB, which makes the most segment metadata.
	peakSmall = peakShape{name: "small", sessions: 4, archives: 12, window: 64 * kib,
		result: func(r *rand.Rand) int { return between(r, 100, 1200) },
		text:   func(r *rand.Rand) int { return between(r, 50, 500) },
		input:  func(r *rand.Rand) int { return between(r, 50, 400) },
	}
	// peakCapped has every body at the 1 MiB body cap: the worst case.
	peakCapped = peakShape{name: "capped", sessions: 8, archives: 9, window: 4 * mib,
		result: func(*rand.Rand) int { return 1 << 20 },
		text:   func(*rand.Rand) int { return 1 << 20 },
		input:  func(*rand.Rand) int { return 1 << 20 },
	}
	// The window shapes have no archive to read: one RAW segment since the last
	// compaction, and more than the 64 MiB a rotation reads.
	peakWindow16 = peakShape{name: "window-16MiB", sessions: 4, window: 15 * mib,
		result: peakMixed.result, text: peakMixed.text, input: peakMixed.input}
	peakWindow80 = peakShape{name: "window-80MiB", sessions: 4, window: 80 * mib,
		result: peakMixed.result, text: peakMixed.text, input: peakMixed.input}
)

func between(r *rand.Rand, lo, hi int) int { return lo + r.Intn(hi-lo) }

func peakSession(i int) string { return fmt.Sprintf("peak-%d", i) }

// openPeakStore builds shape in a new store, rings loaded and metadata cold.
func openPeakStore(b *testing.B, shape peakShape, mutate func(*Options)) *Store {
	b.Helper()
	if testing.Short() {
		shape.archives = min(shape.archives, peakLargestDepth+1)
		shape.window = min(shape.window, 20*mib)
	}
	limits := DefaultLimits()
	limits.RawBytes = 0 // only this fixture freezes
	opts := Options{Root: filepath.Join(b.TempDir(), "audit"), Limits: limits, SweepInterval: -1, IdleCheckInterval: -1}
	if mutate != nil {
		mutate(&opts)
	}
	open := func() *Store {
		s, err := Open(opts)
		if err != nil {
			b.Fatal(err)
		}
		if err := s.WaitInventory(context.Background()); err != nil {
			b.Fatal(err)
		}
		return s
	}
	s := open()
	// Through the variable: a reopened store must not keep the first one alive.
	wstestutil.CloseBeforeTempDir(b, func() error { return s.Close() })
	pool := peakText()
	var writers []*peakWriter
	var archives, records int
	var inflated, stored int64
	for i := range shape.sessions {
		w := &peakWriter{b: b, s: s, session: peakSession(i), rng: rand.New(rand.NewSource(int64(i + 1))), pool: pool, shape: shape}
		writers = append(writers, w)
		w.fill()
		entries, _ := s.segments.snapshot(w.session)
		for _, seg := range rawSegments(entries) {
			if seg.id.seq > uint64(shape.archives) {
				continue
			}
			var frozen error
			if _, err := s.call(context.Background(), job{kind: jobBarrier, fn: func() { frozen = s.freezeSegment(seg.id) }}); err != nil || frozen != nil {
				b.Fatalf("freeze: call=%v result=%v", err, frozen)
			}
			archives++
			inflated += seg.rawSize
		}
		records += w.archived
		entries, _ = s.segments.snapshot(w.session)
		for _, seg := range entries {
			if seg.archiveName != "" {
				stored += seg.archiveSize
			}
		}
	}
	if n := s.Dropped(); n != 0 {
		b.Fatalf("dropped %d events", n)
	}
	if archives > 0 {
		b.Logf("%s: %d sessions, %d archives each, %.1f MiB inflated and %.1f MiB stored per archive, %d records per archive, %d B per record",
			shape.name, shape.sessions, archives/shape.sessions, float64(inflated)/float64(archives)/float64(mib), float64(stored)/float64(archives)/float64(mib),
			records/archives, inflated/int64(records))
		// The fixture held every archive in RAW at once. Reopen, so that ring
		// state sized for that does not count as resident, and load the rings.
		if err := s.Close(); err != nil {
			b.Fatal(err)
		}
		s = open()
		for _, w := range writers {
			w.s = s
			w.append(wsaudit.KindAssistantText, 0, 100, nil)
			w.flush()
		}
	}
	return s
}

// peakText is prose, paths and numbers that gzip reduces about threefold. Its
// repeats lie further apart than the deflate window.
func peakText() string {
	r := rand.New(rand.NewSource(1))
	words := make([]string, 4096)
	for i := range words {
		w := make([]byte, between(r, 2, 11))
		for j := range w {
			w[j] = "etaoinshrdlucmfwypvbgkqjxz"[min(r.Intn(26), r.Intn(26))]
		}
		words[i] = string(w)
	}
	var out strings.Builder
	for out.Len() < 8<<20 {
		switch n := r.Intn(40); {
		case n == 0:
			fmt.Fprintf(&out, "%d:", r.Intn(5000))
		case n == 1:
			fmt.Fprintf(&out, "internal/%s/%s.go ", words[r.Intn(len(words))], words[r.Intn(len(words))])
		case n == 2:
			out.WriteString("\"")
		case n < 6:
			out.WriteString("\n\t")
		default:
			// Squaring favours the front of the list, as word frequencies do.
			f := r.Float64()
			out.WriteString(words[int(f*f*float64(len(words)))])
			out.WriteByte(' ')
		}
	}
	return out.String()
}

type peakWriter struct {
	b       *testing.B
	s       *Store
	session string
	rng     *rand.Rand
	pool    string
	shape   peakShape

	seq      uint64
	request  string
	pending  int // bytes appended since the last flush
	records  int
	archived int
	bytes    int64 // of bodies
}

func (w *peakWriter) body(n int) string {
	from := w.rng.Intn(len(w.pool) - n)
	return w.pool[from : from+n]
}

func (w *peakWriter) append(kind wsaudit.Kind, in, out int, edit func(*wsaudit.Envelope)) {
	w.b.Helper()
	w.seq++
	ev, err := wsaudit.NewEnvelope(w.session, "claude", time.Unix(1_700_000_000+int64(w.seq), 0), kind)
	if err != nil {
		w.b.Fatal(err)
	}
	ev.ID = fmt.Sprintf("%08x-7d1c-4b52-9e0a-%012x", w.seq, w.rng.Int63n(1<<48))
	ev.Seq = w.seq
	if in > 0 {
		ev.In = w.body(in)
	}
	if out > 0 {
		ev.Out = w.body(out)
	}
	if edit != nil {
		edit(&ev)
	}
	id := wsaudit.SourceID{Source: "holder:1", Seq: w.seq}
	if err := w.s.AppendSourced(context.Background(), id, id, ev); err != nil {
		w.b.Fatal(err)
	}
	w.records++
	w.bytes += int64(in + out)
	if w.pending += in + out; w.pending > 256<<10 || w.records%256 == 0 {
		w.flush()
	}
}

func (w *peakWriter) flush() {
	w.pending = 0
	if err := w.s.Flush(context.Background()); err != nil {
		w.b.Fatal(err)
	}
}

// turn is one model request: text, a tool call and its result. One turn in 200
// starts with a user message, the rare kind of the filtered queries.
func (w *peakWriter) turn(parent string) {
	if w.rng.Intn(200) == 0 {
		w.append(wsaudit.KindUser, between(w.rng, 100, 2<<10), 0, nil)
	}
	prev := w.request
	w.request = fmt.Sprintf("req_%024x", w.rng.Int63())
	call := fmt.Sprintf("toolu_%024x", w.rng.Int63())
	meta := map[string]any{wsaudit.MetaRequest: map[string]any{"id": w.request, "prev_id": prev, "ctx": between(w.rng, 20_000, 180_000)}}
	w.append(wsaudit.KindAssistantText, 0, w.shape.text(w.rng), func(ev *wsaudit.Envelope) { ev.Meta, ev.ParentID = meta, parent })
	w.append(wsaudit.KindToolCall, w.shape.input(w.rng), 0, func(ev *wsaudit.Envelope) { ev.Meta, ev.CallID, ev.ParentID = meta, call, parent })
	w.append(wsaudit.KindToolResult, 0, w.shape.result(w.rng), func(ev *wsaudit.Envelope) { ev.CallID, ev.ParentID = call, parent })
}

func (w *peakWriter) call(id string) {
	w.append(wsaudit.KindToolCall, 1<<10, 0, func(ev *wsaudit.Envelope) { ev.CallID = id })
}

func (w *peakWriter) fill() {
	archives := uint64(w.shape.archives)
	limit := w.s.Limits().SegmentBytes()
	last := uint64(0)
	large, largest := "", ""
	for archives > 0 {
		seq, size := w.tail()
		if seq > archives || (seq == archives && size > limit*9/10) {
			break
		}
		if seq > last {
			last = seq
			if w.shape.calls && archives-seq == peakFewDepth-1 {
				w.call(peakFewCall)
				w.append(wsaudit.KindToolResult, 0, 2<<10, func(ev *wsaudit.Envelope) { ev.CallID = peakFewCall })
			}
			if w.shape.calls && archives-seq == peakLargeDepth-1 {
				w.call(peakLargeCall)
				large = peakLargeCall
			}
			if w.shape.calls && archives-seq == peakLargestDepth-1 {
				w.call(peakLargestCall)
				largest = peakLargestCall
			}
		}
		// Each call owns every other turn from its own segment on.
		w.turn(large)
		w.turn(largest)
	}
	w.flush()
	w.archived = w.records
	// The compaction rotates and moves the protected window past the archives.
	w.append(wsaudit.KindCompaction, 0, 4<<10, nil)
	for start := w.bytes; w.bytes-start < w.shape.window; {
		w.turn("")
	}
	w.flush()
}

// tail is the newest segment and its size as of the last flush.
func (w *peakWriter) tail() (seq uint64, size int64) {
	seq, ok := w.s.segments.maxRawSeq(sessionDirName(w.session))
	if !ok {
		return 0, 0
	}
	st, err := os.Stat(filepath.Join(w.s.opts.Root, sessionDirName(w.session), segmentName(seq)))
	if err != nil {
		w.b.Fatal(err)
	}
	return seq, st.Size()
}
