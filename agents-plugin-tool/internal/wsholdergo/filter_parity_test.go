package wsholdergo

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

type scriptedPipe struct{ chunks [][]byte }

func (r *scriptedPipe) Read(data []byte) (int, error) {
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(data, r.chunks[0])
	r.chunks[0] = r.chunks[0][n:]
	if len(r.chunks[0]) == 0 {
		r.chunks = r.chunks[1:]
	}
	return n, nil
}
func (*scriptedPipe) Close() error { return nil }

type parityRecord struct {
	Seq              uint64
	Data             []byte
	Partial          bool
	Offset, Combined uint64
}
type parityAudit struct {
	Op                                                      string
	Anchor, Index, Next, Through, Sent, Dropped, LostBefore uint64
	Final                                                   bool
}
type filterSnapshot struct {
	Records []parityRecord
	Audit   []parityAudit
}

// Exercise the frozen Python algorithms with the identical read boundaries.
// Time is excluded; all sequence ranges, output bytes and audit counts match.
func TestParityLegacyReadBatches(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		python, err = exec.LookPath("python")
	}
	if err != nil {
		t.Skip("legacy Python fixture is unavailable")
	}
	chunks := [][]byte{
		[]byte("skip one\nkept one\nkept two\nskip two\n"),
		[]byte("skip thr"),
		[]byte("ee\n" + strings.Repeat("x", 20<<10)),
		[]byte(strings.Repeat("x", 20<<10) + "\nkept tail"),
	}
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	c := &child{id: "child", skip: regexp.MustCompile("skip"), pulse: "pulse", ring: outputRing{next: 1, limit: 32 << 20}}
	conn := newServerConn(s, nil)
	s.mu.Lock()
	s.attachLocked(conn, c, 1)
	s.mu.Unlock()
	s.readOutput(c, &scriptedPipe{chunks: append([][]byte(nil), chunks...)}, "stdout")
	var got filterSnapshot
	for _, record := range c.ring.records {
		ev := record.event
		got.Records = append(got.Records, parityRecord{ev.Seq, ev.Data, ev.Partial, ev.StreamOffset, ev.CombinedOffset})
	}
	for _, ev := range c.audit {
		got.Audit = append(got.Audit, parityAudit{ev.Op, ev.Anchor, ev.Index, ev.Next, ev.Through, ev.Sent, ev.Dropped, ev.LostBefore, ev.Final})
	}
	input, err := json.Marshal(chunks)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(testContext(t), python, "-c", legacyBatchFixture, filepath.Join("..", "wsholder", "holder.py"))
	cmd.Stdin = bytes.NewReader(input)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("legacy batch fixture: %v\n%s", err, output)
	}
	var want filterSnapshot
	if err := json.Unmarshal(output, &want); err != nil {
		t.Fatalf("legacy fixture JSON: %v: %s", err, output)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("batch parity: Core records=%d audit=%+v; legacy records=%d audit=%+v", len(got.Records), got.Audit, len(want.Records), want.Audit)
	}
	if len(got.Records) != 5 || len(got.Records[3].Data) != (40<<10)+1 || got.Records[4].Partial {
		t.Fatalf("long line/EOF boundary: records=%d final=%+v", len(got.Records), got.Records[len(got.Records)-1])
	}
}

const legacyBatchFixture = `
import base64, json, re, runpy, sys, threading, types
m = types.SimpleNamespace(**runpy.run_path(sys.argv[1], run_name="parity_fixture"))
h = object.__new__(m.Holder)
h.cond = threading.Condition()
h.ring = m.Ring(32 << 20)
messages = []
h.attachment = types.SimpleNamespace(audit=True, push_audit=lambda message, tee: messages.append(message) is None)
h.tee_anchor = h.tee_index = h.tee_sent = h.tee_dropped = h.tee_carry = h.tee_run_first = 0
h.ring_pulse, h.ring_pulse_at, h.ring_pulse_seconds = b"pulse\n", float("-inf"), 5
splitter, at_start = m.LineSplitter(1 << 20), True
for chunk in json.load(sys.stdin):
    marked, at_start = m.split_skipped(re.compile(b"skip"), list(splitter.feed(base64.b64decode(chunk))), at_start)
    h._append_marked("stdout", marked)
marked, at_start = m.split_skipped(re.compile(b"skip"), list(splitter.flush()), at_start)
h._append_marked("stdout", marked)
h._audit_fence(0, h.tee_anchor, final=True)
records = [dict(Seq=r.seq, Data=base64.b64encode(r.data).decode(), Partial=r.partial, Offset=r.offset, Combined=r.combined_offset) for r in h.ring.items]
audit = [dict(Op=e["event"], Anchor=e.get("anchor", 0), Index=e.get("index", 0), Next=e.get("next", 0), Through=e.get("through", 0), Sent=e.get("tee_count_sent", 0), Dropped=e.get("dropped_count", 0), LostBefore=e.get("lost_before", 0), Final=e.get("final", False)) for e in messages]
json.dump(dict(Records=records, Audit=audit), sys.stdout)
`

func TestParityAuditQueuePressure(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	c := &child{id: "child", ring: outputRing{next: 1, limit: 32 << 20}}
	conn := newServerConn(s, nil)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attachLocked(conn, c, 1)
	for i := 0; i < 3; i++ {
		if !s.queueAuditLocked(c, Event{Op: "audit", Data: make([]byte, 900<<10)}) {
			t.Fatalf("audit %d dropped before legacy byte cap", i)
		}
	}
	if s.queueAuditLocked(c, Event{Op: "audit", Data: make([]byte, 400<<10)}) {
		t.Fatal("audit passed legacy byte cap")
	}
	fill := ((4 << 20) - c.auditBytes - 96) / 4 * 3
	if !s.queueAuditLocked(c, Event{Op: "audit", Data: make([]byte, fill)}) {
		t.Fatal("cannot fill queue to byte cap")
	}
	beforeFence := c.auditBytes
	if !s.queueAuditLocked(c, Event{Op: "audit_fence"}) {
		t.Fatal("fence incorrectly obeyed tee byte cap")
	}
	// Encoded data, not raw data, determines the bounded queue charge.
	if beforeFence > 4<<20 || beforeFence+96 <= 4<<20 || c.auditBytes != beforeFence+96 {
		t.Fatalf("queue charge=%d", c.auditBytes)
	}
}

func TestParityCaptureNoteNormalizesAndTruncatesBytes(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint()})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.reserve()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "capture")
	capture := &frameCapture{config: HTTP2Capture{Path: path, MaxBytes: 4096}}
	defer capture.close()
	s.children[id].capture = capture
	text := strings.Repeat("x", 510) + "\n" + strings.Repeat("é", 20)
	captured, err := s.captureNote(id, text)
	if err != nil || !captured {
		t.Fatalf("oversized note: captured=%v err=%v", captured, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	normalized := []byte(strings.ReplaceAll(text, "\n", " "))[:512]
	if !bytes.HasSuffix(data, append(normalized, '\n')) {
		t.Fatal("note did not preserve legacy byte truncation")
	}
	if _, err := s.captureNote(id, ""); err == nil {
		t.Fatal("empty note accepted")
	}
}
