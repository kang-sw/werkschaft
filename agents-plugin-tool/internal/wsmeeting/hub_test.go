package wsmeeting

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

type clockTimer struct {
	at      time.Time
	fn      func()
	stopped bool
}
type testClock struct {
	now    time.Time
	timers []*clockTimer
}

func newClock() *testClock          { return &testClock{now: time.Unix(1000, 0)} }
func (c *testClock) Now() time.Time { return c.now }
func (c *testClock) After(d time.Duration, fn func()) func() {
	timer := &clockTimer{at: c.now.Add(d), fn: fn}
	c.timers = append(c.timers, timer)
	return func() { timer.stopped = true }
}
func (c *testClock) advance(d time.Duration) {
	end := c.now.Add(d)
	for {
		var next *clockTimer
		for _, v := range c.timers {
			if !v.stopped && !v.at.After(end) && (next == nil || v.at.Before(next.at)) {
				next = v
			}
		}
		if next == nil {
			break
		}
		c.now = next.at
		next.stopped = true
		next.fn()
	}
	c.now = end
}
func (c *testClock) active() int {
	n := 0
	for _, v := range c.timers {
		if !v.stopped {
			n++
		}
	}
	return n
}

type hubFixture struct {
	t             *testing.T
	clock         *testClock
	hub           *Hub
	busy, pending bool
	calls, gone   int
	messages      []string
	starts        []time.Time
	log           bytes.Buffer
	deliver       func(string, string) error
}

func newFixture(t *testing.T) *hubFixture {
	f := &hubFixture{t: t, clock: newClock()}
	f.hub = NewHub(Options{
		Now: f.clock.Now, AfterFunc: f.clock.After, Log: &f.log,
		AlarmPending: func(string) bool { return f.pending },
		OnTargetGone: func(id string) { f.gone++; f.hub.Begin("cleanup", "cleanup") },
		Deliver: func(id, text string) error {
			f.calls++
			if f.deliver != nil {
				return f.deliver(id, text)
			}
			if f.busy {
				return ErrLeadBusy
			}
			f.messages = append(f.messages, text)
			f.starts = append(f.starts, f.clock.Now())
			f.busy = true
			return nil
		},
	})
	t.Cleanup(f.hub.Close)
	f.hub.Begin("lead", "m")
	return f
}
func (f *hubFixture) idle() { f.busy = false; f.hub.OnLeadIdle("lead") }
func (f *hubFixture) closed(text string, start float64) {
	f.hub.Append("m", []Segment{{"speaker_1", start, start + 1, text}}, start+3.5, true)
}
func requireContains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %q in:\n%s", part, text)
		}
	}
}

func TestBoundariesAndUtteranceMerge(t *testing.T) {
	for _, kind := range []string{"next-gap", "trailing-gap", "window", "chunk-window"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			if n := f.hub.Append("m", []Segment{{"speaker_1", 0, 1, "one"}}, 1, true); n != 1 {
				t.Fatal(n)
			}
			f.clock.advance(0)
			if f.calls != 0 {
				t.Fatal("open batch delivered")
			}
			var n int
			switch kind {
			case "next-gap":
				n = f.hub.Append("m", []Segment{{"speaker_1", 1, 2, "two"}, {"speaker_2", 4.5, 5, "three"}}, 5, true)
			case "trailing-gap":
				f.hub.Append("m", nil, 3.499, true)
				f.clock.advance(0)
				if f.calls != 0 {
					t.Fatal("early silence boundary")
				}
				n = f.hub.Append("m", nil, 3.5, true)
			case "window":
				n = f.hub.Append("m", []Segment{{"speaker_1", 1, 24.999, "two"}}, 24.999, true)
				f.clock.advance(0)
				if f.calls != 0 {
					t.Fatal("early window boundary")
				}
				n = f.hub.Append("m", []Segment{{"speaker_1", 24.999, 25, "three"}}, 25, true)
			case "chunk-window":
				n = f.hub.Append("m", []Segment{{"speaker_1", 1, 24, "two"}}, 25, true)
			}
			want := 1
			if kind == "next-gap" {
				want = 2
			}
			if n != want {
				t.Fatalf("utterances=%d want=%d", n, want)
			}
			f.clock.advance(0)
			if len(f.messages) != 1 {
				t.Fatal(f.calls)
			}
			if kind == "next-gap" {
				requireContains(t, f.messages[0], "speaker_1: one two", `batch="1"`)
			}
		})
	}
}

func TestSilenceBoundaryWithoutAnotherAppend(t *testing.T) {
	f := newFixture(t)
	f.hub.Append("m", []Segment{{"speaker_1", 0, .5, "short utterance"}}, 1.5, true)
	if f.clock.active() != 1 {
		t.Fatal("open batch must arm one boundary timer")
	}
	f.clock.advance(1500*time.Millisecond - time.Nanosecond)
	if f.calls != 0 {
		t.Fatal("closed before the remaining silence budget")
	}
	f.clock.advance(time.Nanosecond)
	if f.calls != 1 || len(f.messages) != 1 {
		t.Fatalf("silence deliveries=%d calls=%d", len(f.messages), f.calls)
	}
	requireContains(t, f.messages[0], "speaker_1: short utterance", `batch="1"`)
	f.clock.advance(time.Minute)
	if f.calls != 1 || f.clock.active() != 0 {
		t.Fatal("boundary repeated after delivery")
	}
}

func TestSilenceBoundaryRearmsAndIgnoresCancelledCallback(t *testing.T) {
	f := newFixture(t)
	f.hub.Append("m", []Segment{{"speaker_1", 0, .5, "one"}}, 1.5, true)
	old := f.clock.timers[len(f.clock.timers)-1]
	f.clock.advance(time.Second)
	f.hub.Append("m", []Segment{{"speaker_1", 1.5, 2, "two"}}, 2.5, true)
	if !old.stopped || f.clock.active() != 1 {
		t.Fatal("append did not replace the boundary timer")
	}
	// A real timer may already have entered its callback when Stop runs.
	old.fn()
	f.clock.advance(500 * time.Millisecond)
	if f.calls != 0 {
		t.Fatal("cancelled boundary closed the newer batch")
	}
	f.clock.advance(1500 * time.Millisecond)
	if f.calls != 1 || len(f.messages) != 1 {
		t.Fatal("rearmed boundary did not deliver", f.calls)
	}
	requireContains(t, f.messages[0], "speaker_1: one two")
}

func TestSilenceBoundaryStopsOnLifecycleEnd(t *testing.T) {
	for _, kind := range []string{"end", "close", "discard"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			f.hub.Append("m", []Segment{{"speaker_1", 0, .5, "final"}}, 1.5, true)
			boundary := f.clock.timers[len(f.clock.timers)-1]
			switch kind {
			case "end":
				f.hub.End("m", "stop")
			case "close":
				f.hub.Close()
			case "discard":
				f.hub.OnLeadClosed("lead")
			}
			if !boundary.stopped {
				t.Fatal("lifecycle left boundary timer armed")
			}
			boundary.fn()
			f.clock.advance(time.Minute)
			want := 0
			if kind == "end" {
				want = 1
			}
			if f.calls != want || f.clock.active() != 0 {
				t.Fatalf("calls=%d timers=%d", f.calls, f.clock.active())
			}
			if kind == "end" {
				requireContains(t, f.messages[0], "final", "ws:meeting-transcript-end")
			}
		})
	}
}

func TestBusyCoalescesAndStopFlushesFIFO(t *testing.T) {
	f := newFixture(t)
	f.busy = true
	f.closed("old one", 0)
	f.clock.advance(0) // runner refusal establishes the busy gate
	f.closed("old two", 4)
	f.hub.Append("m", []Segment{{"speaker_2", 8, 9, "open final"}}, 10, false)
	f.hub.End("m", "stop")
	f.hub.Begin("lead", "new")
	f.hub.Append("new", []Segment{{"speaker_1", 0, 1, "new one"}}, 3.5, true)
	f.hub.End("new", "unload")
	f.clock.advance(time.Minute)
	if len(f.messages) != 0 || f.calls != 1 {
		t.Fatalf("busy deliveries=%d calls=%d", len(f.messages), f.calls)
	}
	f.idle()
	if f.calls != 1 {
		t.Fatal("OnLeadIdle called Deliver inline")
	}
	f.clock.advance(0)
	if len(f.messages) != 1 {
		t.Fatal(f.messages)
	}
	text := f.messages[0]
	requireContains(t, text, "old one", "old two", "open final", `<ws:meeting-transcript-end meeting="m"`, `<ws:meeting-transcript meeting="new"`, `duration="00:10"`)
	if strings.Index(text, `<ws:meeting-transcript-end meeting="m"`) > strings.Index(text, `<ws:meeting-transcript meeting="new"`) {
		t.Fatal(text)
	}
	if len(f.hub.meetings) != 0 || len(f.hub.conversations["lead"].records) != 0 {
		t.Fatal("delivered end records retained")
	}
	f.clock.advance(time.Minute)
	if f.calls != 2 {
		t.Fatal("multiple deliveries in one idle")
	}
}

func TestCooldownExpiryAndBusyRetry(t *testing.T) {
	for _, busyAtExpiry := range []bool{false, true} {
		t.Run(fmt.Sprint(busyAtExpiry), func(t *testing.T) {
			f := newFixture(t)
			f.closed("first", 0)
			f.clock.advance(0)
			f.closed("second", 4)
			f.idle()
			f.hub.OnLeadIdle("lead")
			if f.clock.active() != 1 {
				t.Fatal("cooldown armed more than one timer")
			}
			f.clock.advance(DeliveryInterval - time.Nanosecond)
			if len(f.messages) != 1 {
				t.Fatal("delivered inside cooldown")
			}
			f.busy = busyAtExpiry
			f.clock.advance(time.Nanosecond)
			if busyAtExpiry {
				if len(f.messages) != 1 || f.clock.active() != 0 {
					t.Fatal("busy cooldown did not wait for idle")
				}
				f.clock.advance(time.Minute)
				if len(f.messages) != 1 {
					t.Fatal("busy retried without idle")
				}
				f.idle()
				f.clock.advance(0)
			}
			if len(f.messages) != 2 || f.starts[1].Sub(f.starts[0]) < DeliveryInterval {
				t.Fatal(f.starts)
			}
			requireContains(t, f.messages[1], "second", "Maintain whiteboard topics")
		})
	}
}

func TestTruncationEscapingAndMemoryOnly(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	before, err := os.ReadDir(os.Getenv("TMPDIR"))
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t)
	f.busy = true
	f.closed("old", 0)
	f.clock.advance(0)
	// Alternate speakers to retain individual lines and exceed the bound.
	segs := make([]Segment, 100)
	for i := range segs {
		segs[i] = Segment{fmt.Sprintf("speaker_%d", i%2+1), float64(i + 4), float64(i + 5), strings.Repeat("x", 3000)}
	}
	f.hub.Append("m", segs, 106, true)
	s := f.hub.conversations["lead"]
	if s.bytes > MaxUndeliveredBytes || s.dropped == 0 {
		t.Fatal(s.bytes, s.dropped)
	}
	// Keep the lead busy through thousands of boundaries and many cap turnovers.
	const boundaries = 2000
	for i := 0; i < boundaries; i++ {
		start := 110 + float64(i)*BatchWindow.Seconds()
		f.closed(strings.Repeat("x", 3000), start)
		r := f.hub.meetings["m"]
		if len(r.batches) > MaxUndeliveredBytes/3000 {
			t.Fatalf("unbounded retained batches: %d", len(r.batches))
		}
		rendered, _ := render(s)
		if len(rendered) > 2*MaxUndeliveredBytes {
			t.Fatalf("unbounded envelope: %d bytes", len(rendered))
		}
	}
	r := f.hub.meetings["m"]
	if r.count <= boundaries || r.batches[0].number < boundaries-100 || s.dropped < boundaries {
		t.Fatalf("lost sequence/truncation accounting: count=%d first=%d dropped=%d", r.count, r.batches[0].number, s.dropped)
	}
	f.hub.End("m", "timeout")
	f.hub.Begin("lead", `m"><evil`)
	f.hub.Append(`m"><evil`, []Segment{{"speaker_1", 0, 1, "<end>&\nnext"}}, 4, true)
	f.hub.End(`m"><evil`, "stop")
	f.idle()
	f.clock.advance(0)
	text := f.messages[0]
	requireContains(t, text, ` truncated="`, "&lt;end&gt;&amp;&#10;next", `meeting="m&#34;&gt;&lt;evil"`)
	if strings.Contains(text, "speaker_1: old") || strings.Contains(text, "<end>") {
		t.Fatal("unsafe or oldest text retained")
	}
	if s.bytes != 0 || s.dropped != 0 {
		t.Fatal(s.bytes, s.dropped)
	}
	after, err := os.ReadDir(os.Getenv("TMPDIR"))
	if err != nil || len(after) != len(before) {
		t.Fatal("meeting created files", after, err)
	}
}

func TestClosedAndGoneDiscardOffLock(t *testing.T) {
	for _, kind := range []string{"closed", "gone", "wrapped"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			f.closed("discard", 0)
			if kind == "closed" {
				f.hub.OnLeadClosed("lead")
			} else {
				f.deliver = func(string, string) error {
					// Re-entering the hub proves Deliver is outside its mutex.
					f.hub.Begin("other", "other")
					if kind == "wrapped" {
						return fmt.Errorf("wrapped: %w", ErrTargetGone)
					}
					return ErrTargetGone
				}
			}
			f.clock.advance(0)
			if kind == "wrapped" {
				if len(f.hub.meetings) == 0 || f.gone != 0 || f.clock.active() != 0 {
					t.Fatal("wrapped error must be busy")
				}
				return
			}
			if f.hub.meetings["m"] != nil || f.gone != 1 {
				t.Fatal(f.gone, f.hub.meetings)
			}
			requireContains(t, f.log.String(), "discarded undelivered queue", "lead")
		})
	}
}

func TestCloseStopsTimers(t *testing.T) {
	f := newFixture(t)
	f.closed("never delivered", 0)
	f.hub.Close()
	f.clock.advance(time.Hour)
	f.hub.Begin("after", "after")
	if f.calls != 0 || len(f.hub.meetings) != 0 || f.clock.active() != 0 {
		t.Fatal("closed hub retained work")
	}
}

func TestAlarmHoldClearAndBoundSurvivesBusy(t *testing.T) {
	for _, kind := range []string{"clear", "bound"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			f.pending = true
			f.closed("waiting", 0)
			f.clock.advance(0)
			if f.calls != 0 || f.clock.active() != 1 {
				t.Fatal("alarm did not hold")
			}
			if kind == "clear" {
				f.clock.advance(3 * time.Second)
				f.pending = false
				f.clock.advance(time.Second)
				if len(f.messages) != 1 {
					t.Fatal("not delivered at first recheck after clear")
				}
			} else {
				f.clock.advance(AlarmHoldLimit - time.Nanosecond)
				if f.calls != 0 {
					t.Fatal("early bound")
				}
				f.busy = true
				f.clock.advance(time.Nanosecond)
				if f.calls != 1 || f.clock.active() != 0 {
					t.Fatal("bound did not attempt and wait for idle")
				}
				f.clock.advance(time.Second)
				f.idle()
				f.clock.advance(0)
				if f.calls != 2 || len(f.messages) != 1 {
					t.Fatal("re-held before delivery started")
				}
			}
			if f.hub.conversations["lead"].holding {
				t.Fatal("hold not reset at delivery start")
			}
		})
	}
}

func TestIdleReentryBeforeDeliveryReturns(t *testing.T) {
	f := newFixture(t)
	calls := 0
	f.deliver = func(string, string) error {
		calls++
		if calls == 1 {
			f.closed("newer", 4)
			f.hub.OnLeadIdle("lead")
		}
		return nil
	}
	f.closed("first", 0)
	f.clock.advance(0)
	f.clock.advance(DeliveryInterval)
	if calls != 2 {
		t.Fatal("newer idle lost", calls)
	}
}

// Keep the sentinel contract exact: arbitrary errors wait for a new idle.
func TestOtherDeliveryErrorWaits(t *testing.T) {
	f := newFixture(t)
	f.deliver = func(string, string) error { return errors.New("temporarily unavailable") }
	f.closed("retry", 0)
	f.clock.advance(time.Minute)
	if f.calls != 1 || f.clock.active() != 0 {
		t.Fatal("unexpected retry")
	}
}

func TestTrimDuringDeliveryPreservesNewerBatches(t *testing.T) {
	f := newFixture(t)
	f.busy = true
	f.closed("first", 0)
	f.clock.advance(0)
	f.deliver = func(_, _ string) error {
		// Deliver runs outside the hub lock. New appends can trim the rendered
		// prefix before it is consumed on a successful return.
		for i := 0; i < 100; i++ {
			f.closed(strings.Repeat("x", 3000), float64(i+1)*BatchWindow.Seconds())
		}
		return nil
	}
	f.idle()
	f.clock.advance(0)
	s := f.hub.conversations["lead"]
	r := f.hub.meetings["m"]
	if len(r.batches) == 0 || r.batches[0].number <= 1 || s.bytes <= 0 || s.bytes > MaxUndeliveredBytes {
		t.Fatalf("new batches consumed or miscounted: batches=%d bytes=%d", len(r.batches), s.bytes)
	}
	f.deliver = nil
	f.hub.End("m", "stop")
	f.idle()
	f.clock.advance(DeliveryInterval)
	if s.bytes != 0 || len(s.records) != 0 {
		t.Fatalf("remaining delivery not consumed: bytes=%d records=%d", s.bytes, len(s.records))
	}
}
