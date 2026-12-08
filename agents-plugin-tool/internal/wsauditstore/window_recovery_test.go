package wsauditstore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

func TestCompactionWindowRecoveryAndUnload(t *testing.T) {
	s := windowStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	mustAppend(t, s, sourced("sess", 2, wsaudit.KindCompaction))
	flush(t, s)
	windowWriter(t, s, func() error {
		info := s.sessions["sess"]
		if !s.unloadRing(info, false, s.opts.Now(), nil) {
			return fmt.Errorf("ring did not unload")
		}
		seq, known := info.window()
		if info.ring != nil || !known || seq != 2 {
			return fmt.Errorf("unloaded mirror=(%d,%v) ring=%p", seq, known, info.ring)
		}
		return nil
	})
	// This goes through replayCold, whose transient index sees the same cut.
	v, err := s.View(context.Background(), "sess")
	if err != nil || len(v.Events) != 2 || v.Events[1].Kind != wsaudit.KindCompaction {
		t.Fatalf("cold replay: %+v %v", v, err)
	}
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, root, nil)
	windowWriter(t, reopened, func() error {
		info := reopened.sessions["sess"]
		if seq, known := info.window(); seq != 2 || !known || info.ring != nil {
			return fmt.Errorf("Open mirror=(%d,%v), unexpectedly loaded=%v", seq, known, info.ring != nil)
		}
		info, err := reopened.info("sess", false)
		if err != nil {
			return err
		}
		if info.ring.windowSeq != 2 || !info.ring.segs[1].content {
			return fmt.Errorf("recover window=%d content=%v", info.ring.windowSeq, info.ring.segs[1].content)
		}
		return nil
	})
}

func TestCompactionOldStyleMidSegmentRecovery(t *testing.T) {
	for _, cutInTail := range []bool{false, true} {
		t.Run(fmt.Sprint(cutInTail), func(t *testing.T) {
			root := tempRoot(t)
			dir := filepath.Join(root, "sess")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			cutSegment := uint64(1)
			if cutInTail {
				cutSegment = 2
			}
			for seq := uint64(1); seq <= 2; seq++ {
				raw, err := newRing("sess", dir).headerLine()
				if err != nil {
					t.Fatal(err)
				}
				for n := uint64(1); n <= 3; n++ {
					kind := wsaudit.KindToolCall
					if seq == cutSegment && n == 2 {
						kind = wsaudit.KindCompaction
					}
					ev := sourced("sess", (seq-1)*3+n, kind)
					ln, err := encodeLine(line{T: lineEvent, Event: &ev.Envelope, ID: &ev.id})
					if err != nil {
						t.Fatal(err)
					}
					raw = append(raw, ln...)
				}
				if err := os.WriteFile(filepath.Join(dir, segmentName(seq)), raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			r := newRing("sess", dir)
			if err := r.recover(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(r.retire)
			if r.windowSeq != cutSegment || len(r.events) != 6 {
				t.Fatalf("legacy recover: window=%d events=%d", r.windowSeq, len(r.events))
			}
			tail := recoverTail("sess", dir)
			if tail == nil {
				t.Fatal("tail recovery failed")
			}
			t.Cleanup(tail.retire)
			wantTail := uint64(0) // partial tail does not scan older segments for a cut
			if cutInTail {
				wantTail = 2
			}
			if tail.windowSeq != wantTail || len(tail.events) != 3 {
				t.Fatalf("tail window=%d events=%d, want %d/3", tail.windowSeq, len(tail.events), wantTail)
			}
			// Full recovery publishes the old mid-segment cut in the mirror too.
			r.retire()
			s, _ := openTest(t, root, nil)
			windowWriter(t, s, func() error {
				info, err := s.info("sess", false)
				if err != nil {
					return err
				}
				if seq, known := info.window(); seq != cutSegment || !known {
					return fmt.Errorf("legacy mirror=(%d,%v), want %d", seq, known, cutSegment)
				}
				return nil
			})
		})
	}
}

func TestCompactionIndexPersistsOncePerCutAndPreservesWindow(t *testing.T) {
	s := windowStore(t)
	windowWriter(t, s, func() error {
		original := writeFile
		defer func() { writeFile = original }()
		indexWrites := 0
		writeFile = func(f *os.File, p []byte) (int, error) {
			if indexPattern.MatchString(filepath.Base(f.Name())) {
				indexWrites++
			}
			return original(f, p)
		}
		for n := uint64(1); n <= 5; n++ {
			kind := wsaudit.KindToolCall
			if n == 2 || n == 4 {
				kind = wsaudit.KindCompaction
			}
			ev := sourced("sess", n, kind)
			if err := s.appendEvent(ev.Envelope, &ev.id, ev.rec(), false); err != nil {
				return err
			}
		}
		if indexWrites != 2 {
			return fmt.Errorf("index writes=%d, want one per cut", indexWrites)
		}
		info := s.sessions["sess"]
		// A lifecycle touch must not erase the compaction metadata.
		s.touchNormalized("sess", info.recorded.Add(time.Hour))
		// Nor may a full-snapshot rotation erase it.
		return s.idx.rotate(s.snapshot())
	})
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	idx, entries, err := openIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	idx.close()
	entry := entries["sess"]
	if entry.Window == nil || *entry.Window != 3 {
		t.Fatalf("index window after touch/snapshot: %+v", entry)
	}
	// Exercise the unchanged baseline decoder shape, including snapshots.
	type oldEntry struct {
		Dir     string `json:"dir"`
		Session string `json:"session,omitempty"`
		Seen    string `json:"seen"`
	}
	type oldLine struct {
		oldEntry
		Snap []oldEntry `json:"snap,omitempty"`
	}
	files, err := filepath.Glob(filepath.Join(root, "index-*.jsonl"))
	if err != nil || len(files) != 1 {
		t.Fatalf("index files=%v err=%v", files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var old oldLine
	if err := json.Unmarshal(bytes.TrimSpace(raw), &old); err != nil || len(old.Snap) != 1 || old.Snap[0].Dir != "sess" || old.Snap[0].Seen != entry.Seen {
		t.Fatalf("old reader rejected new snapshot: %+v %v", old, err)
	}
	// Simulate old writer's snapshot rotation: it drops the unknown member.
	oldBytes, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files[0], append(oldBytes, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, root, nil)
	windowWriter(t, reopened, func() error {
		info := reopened.sessions["sess"]
		if seq, known := info.window(); seq != 0 || known {
			return fmt.Errorf("old-writer window was guessed: (%d,%v)", seq, known)
		}
		info, err := reopened.info("sess", false)
		if err != nil {
			return err
		}
		if seq, known := info.window(); seq != 3 || !known {
			return fmt.Errorf("new reopen did not recover retained RAW cut: (%d,%v)", seq, known)
		}
		return nil
	})
}

func TestCompactionIndexDistinguishesMissingAndKnownZero(t *testing.T) {
	for _, member := range []string{"", `,"window":0`, `,"window":17`} {
		t.Run(member, func(t *testing.T) {
			root := tempRoot(t)
			if err := os.Mkdir(filepath.Join(root, "sess"), 0o700); err != nil {
				t.Fatal(err)
			}
			raw := fmt.Sprintf("{\"dir\":\"sess\",\"session\":\"sess\",\"seen\":%q%s}\n", formatTime(time.Now()), member)
			if err := os.WriteFile(filepath.Join(root, indexName(1)), []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			s, _ := openTest(t, root, nil)
			windowWriter(t, s, func() error {
				seq, known := s.sessions["sess"].window()
				want := uint64(0)
				if member == `,"window":17` {
					want = 17
				}
				if known != (member != "") || seq != want {
					return fmt.Errorf("window (%d,%v), want (%d,%v)", seq, known, want, member != "")
				}
				return nil
			})
		})
	}
}
