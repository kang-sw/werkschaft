package wsauditstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Run fixture mutations on the real writer, joining before inspecting them.
// Do not fail a test from the writer goroutine: return its error instead.
func windowWriter(t *testing.T, s *Store, fn func() error) {
	t.Helper()
	var result error
	_, err := s.call(context.Background(), job{kind: jobBarrier, fn: func() { result = fn() }})
	if err != nil || result != nil {
		t.Fatalf("writer fixture: call=%v result=%v", err, result)
	}
}

func windowStore(t *testing.T) *Store {
	t.Helper()
	s, _ := openTest(t, tempRoot(t), func(o *Options) { o.IdleCheckInterval = -1 })
	return s
}

func windowLines(t *testing.T, dir string, seq uint64) []line {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, segmentName(seq)))
	if err != nil {
		t.Fatal(err)
	}
	var out []line
	for _, text := range bytes.Split(bytes.TrimSuffix(raw, []byte{'\n'}), []byte{'\n'}) {
		var ln line
		if err := json.Unmarshal(text, &ln); err != nil {
			t.Fatalf("segment %d invalid line %q: %v", seq, text, err)
		}
		out = append(out, ln)
	}
	return out
}

func windowCutFirst(t *testing.T, dir string, seq uint64, id string) []line {
	t.Helper()
	lines := windowLines(t, dir, seq)
	if len(lines) < 2 || lines[0].T != lineHeader || lines[0].V != 1 || lines[0].State == nil ||
		lines[1].T != lineEvent || lines[1].Event == nil || lines[1].Event.ID != id || lines[1].Event.Kind != wsaudit.KindCompaction {
		t.Fatalf("segment %d does not start header + cut %s: %+v", seq, id, lines)
	}
	return lines
}

func TestCompactionRoutesRotateBeforeCut(t *testing.T) {
	for _, route := range []string{"plain", "sourced", "inferred", "checkpoint"} {
		t.Run(route, func(t *testing.T) {
			s := windowStore(t)
			mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
			flush(t, s)
			cut := sourced("sess", 2, wsaudit.KindCompaction)
			ctx := context.Background()
			switch route {
			case "plain":
				if err := s.Append(ctx, cut.Envelope); err != nil {
					t.Fatal(err)
				}
			case "sourced":
				mustAppend(t, s, cut)
			case "inferred":
				cut.id = wsaudit.SourceID{Source: "holder:1", Key: "inferred.compaction.1.1"}
				cut.from = wsaudit.SourceID{Source: "holder:1", Seq: 2}
				cut.Meta = map[string]any{"inferred_by": "command_end"}
				mustAppend(t, s, cut)
			case "checkpoint":
				if err := s.AppendCheckpoint(ctx, cut.id, cut.Envelope); err != nil {
					t.Fatal(err)
				}
			}
			flush(t, s)
			dir := filepath.Join(s.opts.Root, "sess")
			windowCutFirst(t, dir, 2, cut.ID)
			old := windowLines(t, dir, 1)
			if len(old) != 2 || old[1].Event.ID != "ev-1" {
				t.Fatalf("pre-cut segment: %+v", old)
			}
			windowWriter(t, s, func() error {
				info := s.sessions["sess"]
				seq, known := info.window()
				if info.ring.windowSeq != 2 || seq != 2 || !known || len(info.ring.segs) != 2 {
					return fmt.Errorf("ring=%d mirror=(%d,%v) segments=%d", info.ring.windowSeq, seq, known, len(info.ring.segs))
				}
				return nil
			})
		})
	}
}

func TestCompactionDrainsPendingControlsBeforeFreshHeader(t *testing.T) {
	s := windowStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	flush(t, s)
	free := holdAuditWriter(t, s)
	lost := wsaudit.SourceID{Source: "holder:1", Seq: 2}
	if err := s.RecordLoss(context.Background(), "sess", lost, wsaudit.LossDropped); err != nil {
		t.Fatal(err)
	}
	if err := s.Finalize(context.Background(), "sess", "holder:1", 2); err != nil {
		t.Fatal(err)
	}
	cut := sourced("sess", 3, wsaudit.KindCompaction)
	mustAppend(t, s, cut)
	free()
	flush(t, s)
	dir := filepath.Join(s.opts.Root, "sess")
	old := windowLines(t, dir, 1)
	if len(old) != 4 || old[1].Event.ID != "ev-1" || old[2].T != lineLoss || *old[2].ID != lost || old[3].T != lineFin || old[3].Seq != 2 {
		t.Fatalf("pre-cut ordering: %+v", old)
	}
	newest := windowCutFirst(t, dir, 2, cut.ID)
	st := newest[0].State
	if len(newest) != 2 || st.Loss != 1 || st.Boundaries["holder:1"] != 2 || len(st.Lost) != 1 || st.Lost[0] != lost || st.MaxSeq != 1 {
		t.Fatalf("post-drain header state: %+v; lines=%d", st, len(newest))
	}
}

func TestCompactionStartsOnNewAndHeaderOnlySegments(t *testing.T) {
	for _, initial := range []string{"new", "header-only", "recovered-header-only", "control-only"} {
		t.Run(initial, func(t *testing.T) {
			s := windowStore(t)
			windowWriter(t, s, func() error {
				info, err := s.info("sess", true)
				if err != nil {
					return err
				}
				r := info.ring
				if initial != "new" {
					if _, err := r.write(nil, s.limits.SegmentBytes(), s.limits.SessionBytes, nil); err != nil {
						return err
					}
				}
				if initial == "recovered-header-only" {
					r.retire()
					r = newRing("sess", r.dir)
					if err := r.recover(); err != nil {
						return err
					}
					info.ring = r
					info.view.Store(r)
					info.led.Store(r.led)
				}
				if initial == "control-only" {
					s.recordLoss("sess", wsaudit.SourceID{Source: "other", Seq: 1}, "dropped")
				}
				return s.appendEvent(sourced("sess", 1, wsaudit.KindCompaction).Envelope, nil, wsaudit.SourceID{}, false)
			})
			seq := uint64(1)
			if initial == "control-only" {
				seq = 2
			}
			windowCutFirst(t, filepath.Join(s.opts.Root, "sess"), seq, "ev-1")
		})
	}
}

func TestCompactionRejectionDoesNotRotateOrAdvanceWindow(t *testing.T) {
	s := windowStore(t)
	cut := sourced("sess", 1, wsaudit.KindCompaction)
	if err := s.AppendCheckpoint(context.Background(), cut.id, cut.Envelope); err != nil {
		t.Fatal(err)
	}
	windowWriter(t, s, func() error {
		info := s.sessions["sess"]
		r := info.ring
		check := func() error {
			if seq, known := info.window(); len(r.segs) != 1 || r.windowSeq != 1 || seq != 1 || !known {
				return fmt.Errorf("rejected cut changed window: segments=%d ring=%d mirror=(%d,%v)", len(r.segs), r.windowSeq, seq, known)
			}
			return nil
		}
		if err := s.appendEvent(cut.Envelope, &cut.id, cut.rec(), true); err != nil {
			return err
		}
		if err := check(); err != nil {
			return err
		}
		s.finalize("sess", "holder:1", 3)
		covered := sourced("sess", 2, wsaudit.KindCompaction)
		if err := s.appendEvent(covered.Envelope, &covered.id, covered.rec(), false); err != nil {
			return err
		}
		if err := check(); err != nil {
			return err
		}
		bad := sourced("sess", 4, wsaudit.KindCompaction)
		bad.V = wsaudit.SchemaVersion + 1
		if err := s.appendEvent(bad.Envelope, &bad.id, bad.rec(), true); err == nil {
			return errors.New("prepare accepted an invalid schema")
		}
		if err := check(); err != nil {
			return err
		}
		// Encoding/bound admission must also precede drain and rotation.
		bad = sourced("sess", 5, wsaudit.KindCompaction)
		bad.Meta = map[string]any{"bad": make(chan int)}
		if err := s.appendEvent(bad.Envelope, &bad.id, bad.rec(), true); err == nil {
			return errors.New("prepare/encoding accepted invalid metadata")
		}
		return check()
	})
}

func TestCompactionIsAHardBatchBoundary(t *testing.T) {
	s := windowStore(t)
	free := holdAuditWriter(t, s)
	for i := uint64(1); i <= 7; i++ {
		kind := wsaudit.KindToolCall
		if i == 4 {
			kind = wsaudit.KindCompaction
		}
		mustAppend(t, s, sourced("sess", i, kind))
	}
	free()
	flush(t, s)
	if got := sourceSeqs(t, s, "sess"); fmt.Sprint(got) != "[1 2 3 4 5 6 7]" {
		t.Fatalf("batch order: %v", got)
	}
	dir := filepath.Join(s.opts.Root, "sess")
	old, tail := windowLines(t, dir, 1), windowCutFirst(t, dir, 2, "ev-4")
	if len(old) != 4 || len(tail) != 5 || old[3].Event.ID != "ev-3" || tail[4].Event.ID != "ev-7" || len(segSeqs(t, dir)) != 2 {
		t.Fatalf("batch cut: old=%+v tail=%+v", old, tail)
	}
}

func TestCompactionSteadyAppendFileOperationsUnchanged(t *testing.T) {
	s := windowStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	flush(t, s)
	before := wsstate.FileIOCounters()
	for i := uint64(2); i <= 12; i++ {
		mustAppend(t, s, sourced("sess", i, wsaudit.KindToolCall))
		flush(t, s) // separate writer batches, exactly one write per append
	}
	after := wsstate.FileIOCounters()
	if writes, total := after["file_io_write"]-before["file_io_write"], after["file_io_total"]-before["file_io_total"]; writes != 11 || total != 11 {
		t.Fatalf("ordinary appends: writes=%d total=%d, want 11 writes only", writes, total)
	}
	// Compare index bytes too: no lifecycle/index append per ordinary event.
	if names := segSeqs(t, s.opts.Root); !reflect.DeepEqual(names, []string{"sess"}) {
		t.Fatalf("non-compaction created an index: %v", names)
	}
}

func TestCompactionSizeRotationKeepsWindowUntilNextCutSmall(t *testing.T) {
	testCompactionSizeRotationKeepsWindowUntilNextCut(t, fastStress)
}

func testCompactionSizeRotationKeepsWindowUntilNextCut(t *testing.T, sc stressScale) {
	s, _ := sc.open(t, tempRoot(t), func(o *Options) {
		o.Limits = sc.lim(smallLimits(64 * mib))
		o.IdleCheckInterval = -1
	})
	fillSized(t, s, "sess", 1, 40, sc.n(60*1024))
	windowWriter(t, s, func() error {
		r := s.sessions["sess"].ring
		if len(r.segs) < 2 || r.windowSeq != 0 {
			return fmt.Errorf("pre-cut size rotations: segments=%d window=%d", len(r.segs), r.windowSeq)
		}
		return nil
	})
	cut := sourced("sess", 41, wsaudit.KindCompaction)
	mustAppend(t, s, cut)
	flush(t, s)
	var cutSeq uint64
	windowWriter(t, s, func() error { cutSeq = s.sessions["sess"].ring.windowSeq; return nil })
	fillSized(t, s, "sess", 42, 90, sc.n(60*1024)) // trims the cut segment itself under SessionBytes
	windowWriter(t, s, func() error {
		info := s.sessions["sess"]
		r := info.ring
		if r.windowSeq != cutSeq || r.segs[0].seq <= cutSeq || len(r.segs) < 2 {
			return fmt.Errorf("size trim changed window: cut=%d now=%d segs=%+v", cutSeq, r.windowSeq, r.segs)
		}
		if seq, known := info.window(); seq != cutSeq || !known {
			return fmt.Errorf("unloaded mirror changed: (%d,%v)", seq, known)
		}
		return nil
	})
}
