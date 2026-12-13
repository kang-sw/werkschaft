package wsholdergo

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestCoalesceUndeliveredRecords(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	c := &child{id: "child", coalesce: true, ring: outputRing{next: 1, limit: 2 << 20}}
	s.mu.Lock()
	s.appendOutputLocked(c, "stdout", []byte("a\n"), false)
	s.appendOutputLocked(c, "stdout", []byte("b"), true)
	if len(c.ring.records) != 1 || string(c.ring.records[0].event.Data) != "a\nb" || !c.ring.records[0].event.Partial {
		t.Fatal("same-stream undelivered records did not merge")
	}
	conn := newServerConn(s, nil)
	sub := s.attachLocked(conn, c, 1)
	sub.ready = true
	frame, ok := conn.nextLocked()
	if !ok {
		t.Fatal("no output")
	}
	// Cursor crossed the encoded record. Appending cannot mutate that frame.
	s.appendOutputLocked(c, "stdout", []byte("c\n"), false)
	s.appendOutputLocked(c, "stderr", []byte("e\n"), false)
	s.appendOutputLocked(c, "stdout", []byte("d\n"), false)
	s.mu.Unlock()
	frame.data, err = frame.encode()
	if err != nil {
		t.Fatal(err)
	}
	var ev Event
	if json.Unmarshal(frame.data, &ev) != nil || string(ev.Data) != "a\nb" || ev.Seq != 1 {
		t.Fatalf("buffered record changed: %s", frame.data)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(c.ring.records) != 4 {
		t.Fatalf("record count %d", len(c.ring.records))
	}
	if c.ring.records[1].event.StreamOffset != 3 || c.ring.records[1].event.CombinedOffset != 3 {
		t.Fatal("offset discontinuity")
	}
}
func TestCoalesceReplayTailAndAlternationBound(t *testing.T) {
	for _, run := range []int{2 << 20, 1024, 2} {
		t.Run(string(rune('A'+run%26)), func(t *testing.T) {
			s, err := NewService(Options{Endpoint: endpoint()})
			if err != nil {
				t.Fatal(err)
			}
			c := &child{id: "child", coalesce: true, ring: outputRing{next: 1, limit: 2 << 20}}
			s.mu.Lock()
			for i := 0; i < 2<<20; i += 2 {
				stream := "stdout"
				if (i/run)%2 != 0 {
					stream = "stderr"
				}
				s.appendOutputLocked(c, stream, []byte("x\n"), false)
			}
			raw := 0
			for _, r := range c.ring.records {
				raw += len(r.event.Data)
				if len(r.event.Data) > 64<<10 {
					t.Fatal("coalesce cap exceeded")
				}
			}
			if run >= 1024 && raw < 1<<20 {
				t.Fatalf("last MiB lost: %d raw", raw)
			}
			if run == 2 && raw >= 1<<20 {
				t.Fatal("strict alternation fixture did not expose the disclosed residual")
			}
			for i := 1; i < len(c.ring.records); i++ {
				prev, next := c.ring.records[i-1].event, c.ring.records[i].event
				if next.Seq != prev.Seq+1 || next.CombinedOffset != prev.CombinedOffset+uint64(len(prev.Data)) {
					t.Fatal("replay gap inside retained window")
				}
			}
			s.mu.Unlock()
			t.Logf("same-stream run=%d raw bytes: retained=%d, charged=%d", run, raw, c.ring.bytes)
		})
	}
}
func TestCoalesceBufferedDeliveryRace(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	c := &child{id: "child", coalesce: true, ring: outputRing{next: 1, limit: 2 << 20}}
	conn := newServerConn(s, nil)
	s.mu.Lock()
	sub := s.attachLocked(conn, c, 1)
	sub.ready = true
	s.mu.Unlock()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 5000; i++ {
			s.mu.Lock()
			s.appendOutputLocked(c, "stdout", []byte("x\n"), false)
			s.mu.Unlock()
		}
	}()
	var received []byte
	check := func(frame outbound) {
		var err error
		frame.data, err = frame.encode()
		if err != nil {
			t.Fatal(err)
		}
		var e Event
		if err := json.Unmarshal(frame.data, &e); err != nil {
			t.Fatal(err)
		}
		if e.Op == "output" {
			if e.StreamOffset != uint64(len(received)) || e.CombinedOffset != uint64(len(received)) {
				t.Fatal("non-contiguous delivery")
			}
			received = append(received, e.Data...)
		}
	}
	for i := 0; i < 5000; i++ {
		s.mu.Lock()
		frame, ok := conn.nextLocked()
		s.mu.Unlock()
		if ok {
			check(frame)
		}
	}
	wg.Wait()
	for {
		s.mu.Lock()
		frame, ok := conn.nextLocked()
		s.mu.Unlock()
		if !ok {
			break
		}
		check(frame)
	}
	if !bytes.Equal(received, bytes.Repeat([]byte{120, 10}, 5000)) {
		t.Fatalf("lost/duplicated bytes: %d", len(received))
	}
}
func TestParityFilteringCaptureAuditAndTimes(t *testing.T) {
	p := newProcess()
	s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	c := testClient(t, s)
	ctx := testContext(t)
	id, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spec := fakeSpec(t, id)
	spec.Kind = "lead"
	spec.RingSkip = "skip"
	spec.RingPulse = "pulse"
	path := filepath.Join(t.TempDir(), "frames")
	spec.HTTP2Capture = &HTTP2Capture{Path: path, MaxBytes: 1024}
	st, err := c.Spawn(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	if st.StartedAt == "" || st.Audit != 1 {
		t.Fatalf("missing parity status: %+v", st)
	}
	if _, err = p.outWriter.Write([]byte("skip secret\nkept\n")); err != nil {
		t.Fatal(err)
	}
	if _, err = p.errWriter.Write([]byte("http2: Framer 0xabc: wrote DATA stream=1 len=3 data=\"secret\"\nhttp2: decoded hpack secret\nordinary\n")); err != nil {
		t.Fatal(err)
	}
	captured, err := c.CaptureNote(ctx, id, "ws cutoff\nmarker")
	if err != nil || !captured {
		t.Fatalf("note %v %v", captured, err)
	}
	p.finish()
	var output []byte
	var audit, final bool
	for {
		var ev Event
		select {
		case ev = <-c.Events():
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		output = append(output, ev.Data...)
		if ev.Op == "audit" {
			audit = string(ev.Data) == "skip secret\n" && ev.At != 0 && ev.Index == 1
		}
		if ev.Op == "audit_fence" && ev.Final {
			final = true
		}
		if ev.Op == "exit" {
			if ev.Exit.StoppedAt == "" {
				t.Fatal("missing exit time")
			}
			break
		}
	}
	if !audit || !final || !bytes.Contains(output, []byte("pulse\n")) || !bytes.Contains(output, []byte("kept\n")) || !bytes.Contains(output, []byte("ordinary\n")) {
		t.Fatalf("parity audit=%v final=%v output=%q", audit, final, output)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("secret")) || !bytes.Contains(data, []byte("wrote DATA stream=1 len=3")) || !bytes.Contains(data, []byte("ws cutoff marker")) {
		t.Fatalf("unsafe capture %q", data)
	}
}
func TestFeatureRefusalAndDigest(t *testing.T) {
	s := testService(t, Options{})
	c := testClient(t, s)
	c.features = nil
	spec := fakeSpec(t, "unused")
	spec.Coalesce = true
	_, err := c.Spawn(testContext(t), spec)
	code(t, err, "unsupported_feature")
	s.mu.Lock()
	allocations := s.allocation
	s.mu.Unlock()
	if allocations != 0 {
		t.Fatal("feature refusal admitted a child")
	}
	spec.Kind = "lead"
	if _, _, _, err = normalizeSpec(spec); err == nil {
		t.Fatal("lead coalescing admitted")
	}
	spec.Kind = "exec"
	spec.Coalesce = false
	_, before, _, err := normalizeSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	spec.RingSkip = "skip"
	_, after, _, err := normalizeSpec(spec)
	if err != nil || before == after {
		t.Fatal("parity fields missing from digest")
	}
}
func TestCaptureByteCapAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture")
	c := &frameCapture{config: HTTP2Capture{Path: path, MaxBytes: 160}}
	for i := 0; i < 20; i++ {
		c.write(strings.Repeat("x", 20))
	}
	c.close()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > 160 || bytes.Count(data, []byte(captureStop)) != 1 {
		t.Fatalf("cap: %q", data)
	}
	reopened := &frameCapture{config: c.config}
	if reopened.write("again") {
		t.Fatal("reopened stopped capture")
	}
	reopened.close()
	after, _ := os.ReadFile(path)
	if !bytes.Equal(data, after) {
		t.Fatal("reopen changed stopped capture")
	}
}
func TestParityGoldenFrames(t *testing.T) {
	lines, err := os.ReadFile("testdata/v1-parity-frames.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range bytes.Split(bytes.TrimSpace(lines), []byte("\n")) {
		var value map[string]any
		if err = json.Unmarshal(line, &value); err != nil {
			t.Fatal(err)
		}
		if op, _ := value["op"].(string); op == "spawn" {
			var req request
			if err = json.Unmarshal(line, &req); err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			var round map[string]any
			_ = json.Unmarshal(encoded, &round)
			if round["coalesce"] != true || round["ring_skip"] != "skip" {
				t.Fatal("spawn fields lost")
			}
		}
	}
}

func TestLargeLogicalLineFitsClientFrames(t *testing.T) {
	p := newProcess()
	s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	c := testClient(t, s)
	ctx := testContext(t)
	id, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	spec := fakeSpec(t, id)
	spec.Kind = "lead"
	if _, err = c.Spawn(ctx, spec); err != nil {
		t.Fatal(err)
	}
	data := append(bytes.Repeat([]byte("x"), 900<<10), byte(10))
	written := make(chan error, 1)
	go func() { _, err := p.outWriter.Write(data); p.finish(); written <- err }()
	var got []byte
	for {
		select {
		case ev := <-c.Events():
			if ev.Op == "gap" {
				t.Fatal("large line caused a gap")
			}
			if ev.Op == "output" {
				if ev.StreamOffset != uint64(len(got)) || ev.CombinedOffset != uint64(len(got)) {
					t.Fatal("output offset hole")
				}
				got = append(got, ev.Data...)
			}
			if ev.Op == "exit" {
				if err := <-written; err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, data) {
					t.Fatalf("long line got %d want %d", len(got), len(data))
				}
				return
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
func TestCoalesceCannotMutatePreviouslySentSequenceOnReattach(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	c := &child{id: "child", coalesce: true, ring: outputRing{next: 1, limit: 2 << 20}}
	conn := newServerConn(s, nil)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appendOutputLocked(c, "stdout", []byte("first"), true)
	sub := s.attachLocked(conn, c, 1)
	sub.ready = true
	if _, ok := conn.nextLocked(); !ok {
		t.Fatal("initial delivery missing")
	}
	// A reconnect sampled from before the first sink finished sequence 1.
	sub = s.attachLocked(conn, c, 1)
	sub.ready = true
	s.appendOutputLocked(c, "stdout", []byte("second"), false)
	if len(c.ring.records) != 2 || string(c.ring.records[0].event.Data) != "first" || c.ring.records[1].event.Seq != 2 {
		t.Fatal("stale cursor mutated sent bytes")
	}
}
