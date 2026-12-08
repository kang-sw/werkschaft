package wsauditstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

func TestCompactionWriteFailuresKeepCheckpointRetryOrdering(t *testing.T) {
	for _, fault := range []string{"drain", "drain-torn", "header", "header-torn", "cut", "cut-torn", "create"} {
		t.Run(fault, func(t *testing.T) {
			s := windowStore(t)
			mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
			flush(t, s)
			cut := sourced("sess", 3, wsaudit.KindCompaction)
			windowWriter(t, s, func() error {
				info := s.sessions["sess"]
				r := info.ring
				s.recordLoss("sess", wsaudit.SourceID{Source: "holder:1", Seq: 2}, "dropped")
				s.finalize("sess", "holder:1", 2)
				originalWrite, originalCreate := writeFile, createSegment
				defer func() { writeFile, createSegment = originalWrite, originalCreate }()
				injected := false
				writeFile = func(f *os.File, p []byte) (int, error) {
					stage := ""
					switch {
					case bytes.HasPrefix(p, []byte(`{"t":"h"`)):
						stage = "header"
					case bytes.Contains(p, []byte(`"id":"ev-3"`)):
						stage = "cut"
					case bytes.HasPrefix(p, []byte(`{"t":"loss"`)):
						stage = "drain"
					}
					if !injected && (fault == stage || fault == stage+"-torn") {
						injected = true
						n := 0
						if strings.HasSuffix(fault, "-torn") {
							n = len(p) / 2
							if stage == "drain" {
								// One whole loss line and a torn finalization line.
								n = bytes.IndexByte(p, '\n') + 4
							}
							written, err := originalWrite(f, p[:n])
							if err != nil {
								return written, err
							}
						}
						return n, errors.New("injected " + fault)
					}
					return originalWrite(f, p)
				}
				createSegment = func(path string) (*os.File, error) {
					if fault == "create" && !injected {
						injected = true
						return nil, errors.New("injected create")
					}
					return originalCreate(path)
				}
				err := s.appendEvent(cut.Envelope, &cut.id, cut.rec(), true)
				if err == nil || !injected {
					return fmt.Errorf("fault %s not reached: %v", fault, err)
				}
				if seq, known := info.window(); r.windowSeq != 0 || seq != 0 || !known || !r.forceRotate || len(r.events) != 1 {
					return fmt.Errorf("failed checkpoint mutated window/events: ring=%d mirror=(%d,%v) rotate=%v events=%d", r.windowSeq, seq, known, r.forceRotate, len(r.events))
				}
				wantPending := strings.HasPrefix(fault, "drain")
				if got := len(r.pendingLoss) > 0 && r.pendingFin["holder:1"] == 2; got != wantPending {
					return fmt.Errorf("pending after %s: loss=%d fin=%v", fault, len(r.pendingLoss), r.pendingFin)
				}
				writeFile, createSegment = originalWrite, originalCreate
				if err := s.appendEvent(cut.Envelope, &cut.id, cut.rec(), true); err != nil {
					return err
				}
				if len(r.pendingLoss) != 0 || len(r.pendingFin) != 0 || len(r.events) != 2 {
					return fmt.Errorf("retry: loss=%d fin=%v events=%d", len(r.pendingLoss), r.pendingFin, len(r.events))
				}
				return nil
			})
			var seq uint64
			windowWriter(t, s, func() error { seq = s.sessions["sess"].ring.windowSeq; return nil })
			dir := filepath.Join(s.opts.Root, "sess")
			lines := windowCutFirst(t, dir, seq, cut.ID)
			if len(lines) != 2 || lines[0].State.Boundaries["holder:1"] != 2 || lines[0].State.Loss != 1 {
				t.Fatalf("retry did not seed drained state: %+v", lines)
			}
			root := s.opts.Root
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, _ := openTest(t, root, nil)
			if got := sourceSeqs(t, reopened, "sess"); fmt.Sprint(got) != "[1 3]" || lossCount(t, reopened, "sess") != 1 {
				t.Fatalf("recovery duplicated/lost a record: %v", got)
			}
		})
	}
}

func TestCompactionFailedOrdinaryCutStaysLost(t *testing.T) {
	s := windowStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	flush(t, s)
	cut := sourced("sess", 2, wsaudit.KindCompaction)
	windowWriter(t, s, func() error {
		original := writeFile
		defer func() { writeFile = original }()
		writeFile = func(f *os.File, p []byte) (int, error) {
			if bytes.Contains(p, []byte(`"id":"ev-2"`)) {
				return 0, errors.New("ordinary cut failure")
			}
			return original(f, p)
		}
		if err := s.appendEvent(cut.Envelope, &cut.id, cut.rec(), false); err == nil {
			return errors.New("write error was hidden")
		}
		info := s.sessions["sess"]
		before := len(info.ring.segs)
		writeFile = original
		if err := s.appendEvent(cut.Envelope, &cut.id, cut.rec(), false); err != nil {
			return err
		}
		if len(info.ring.segs) != before || info.ring.windowSeq != 0 || len(info.ring.pendingLoss) != 1 {
			return errors.New("lost ordinary cut was retried or created a window")
		}
		return nil
	})
	flush(t, s)
	if len(events(t, s, "sess")) != 1 || lossCount(t, s, "sess") != 1 || s.Dropped() != 1 {
		t.Fatal("ordinary failure changed existing drop/loss semantics")
	}
	// Public checkpoint retries use the same path, but are not marked lost.
	next := sourced("sess", 3, wsaudit.KindCompaction)
	if err := s.AppendCheckpoint(context.Background(), next.id, next.Envelope); err != nil {
		t.Fatal(err)
	}
}
