package wsauditstore

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

func dormantSealedFixture(t *testing.T) (*Store, *fakeClock, retainedSegment) {
	t.Helper()
	clock := &fakeClock{now: time.Now().Add(time.Hour)}
	s, _ := openTest(t, tempRoot(t), dormantOptions(clock))
	dormantPressure(t, s)
	retentionPayload(t, s, "sess", 1, false)
	dormantFinalize(t, s, "sess", 1)
	clock.Advance(dormancyGrace)
	var data retainedSegment
	windowWriter(t, s, func() error {
		s.runnersKnown, s.retentionStarted = true, true
		if _, err := s.retentionState(s.sessions["sess"]); err != nil {
			return err
		}
		entries, _ := s.segments.snapshot("sess")
		for _, seg := range entries {
			if seg.id.seq == 1 {
				data = seg
			}
		}
		s.retentionPending = false
		return nil
	})
	if !data.sealed {
		t.Fatal("fixture did not seal")
	}
	return s, clock, data
}

func dormantFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDormantStubReopenDoesNotRefreshActivity(t *testing.T) {
	s, clock, _ := dormantSealedFixture(t)
	root := s.opts.Root
	before := clock.Now()
	st, err := os.Stat(filepath.Join(root, "sess", segmentName(2)))
	if err != nil || st.ModTime().After(before.Add(-dormancyGrace)) {
		t.Fatalf("stub refreshed activity: %v %v", st, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, _ = openTest(t, root, dormantOptions(clock))
	dormantPressure(t, s)
	// The sealed data was intentionally left in RAW, as after an interrupted
	// freeze. Reopen must not grant it another 24 hours because of its stub.
	s.MarkRunnersKnown()
	retentionRun(t, s)
	if !clock.Now().Equal(before) {
		t.Fatal("clock advanced")
	}
	if raw, zip := retentionHasSeq(s, "sess", 1); raw || !zip {
		t.Fatalf("stub delayed leftover RAW freeze %v/%v", raw, zip)
	}
}

func TestDormantFreezeVerifyFailureKeepsDataAndSnapshot(t *testing.T) {
	s, _, data := dormantSealedFixture(t)
	rawPath := filepath.Join(s.opts.Root, "sess", segmentName(1))
	stubPath := filepath.Join(s.opts.Root, "sess", segmentName(2))
	raw, stub := dormantFile(t, rawPath), dormantFile(t, stubPath)
	windowWriter(t, s, func() error {
		name, size, err := s.writeArchive(data, rawPath)
		if err != nil {
			return err
		}
		data.archiveName, data.archiveSize = name, size
		s.segments.addArchive(data) // model a committed freeze whose unlink was interrupted
		archivePath := filepath.Join(s.opts.ArchiveRoot, "sess", name)
		f, err := os.OpenFile(archivePath, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		_, err = f.WriteAt([]byte("bad"), 0)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		s.retentionPass()
		if !s.sessions["sess"].evictFailed {
			return fmt.Errorf("invalid archive was accepted")
		}
		return nil
	})
	if !bytes.Equal(raw, dormantFile(t, rawPath)) || !bytes.Equal(stub, dormantFile(t, stubPath)) {
		t.Fatal("failed verification changed RAW recovery evidence")
	}
	loaded(t, s, "sess")
	if rec := s.Recover("sess", "holder:1"); rec.MaxSeq != 1 || rec.Boundary != 1 {
		t.Fatalf("failed verify lost recovery %+v", rec)
	}
}

func TestDormantUnreadableHeaderKeepsRecoveryEvidence(t *testing.T) {
	clock := &fakeClock{now: time.Now().Add(time.Hour)}
	s, _ := openTest(t, tempRoot(t), dormantOptions(clock))
	dormantPressure(t, s)
	retentionPayload(t, s, "sess", 1, false)
	dormantFinalize(t, s, "sess", 1)
	rawPath := filepath.Join(s.opts.Root, "sess", segmentName(1))
	raw := dormantFile(t, rawPath)
	clock.Advance(dormancyGrace)
	windowWriter(t, s, func() error {
		old := readHead
		readHead = func(path string, n int) ([]byte, error) {
			if path == rawPath {
				return nil, fs.ErrPermission
			}
			return old(path, n)
		}
		defer func() { readHead = old }()
		s.runnersKnown, s.retentionStarted = true, true
		s.retentionPass()
		if !s.sessions["sess"].evictFailed {
			return fmt.Errorf("unreadable header not refused")
		}
		return nil
	})
	if !bytes.Equal(raw, dormantFile(t, rawPath)) {
		t.Fatal("unreadable header changed RAW")
	}
	if len(segSeqs(t, filepath.Join(s.opts.Root, "sess"))) != 1 {
		t.Fatal("unreadable recovery wrote a stub")
	}
	loaded(t, s, "sess")
	if rec := s.Recover("sess", "holder:1"); rec.MaxSeq != 1 || rec.Boundary != 1 {
		t.Fatalf("unreadable header lost state %+v", rec)
	}
}

func TestDormantAppendAfterInventoryDefersFreeze(t *testing.T) {
	s, _, data := dormantSealedFixture(t)
	rawPath := filepath.Join(s.opts.Root, "sess", segmentName(1))
	raw := dormantFile(t, rawPath)
	windowWriter(t, s, func() error {
		// A queued append can run after a previous pass selected its candidate,
		// before a subsequent freeze attempt. Drive that exact writer order.
		it := sourced("sess", 2, wsaudit.KindToolResult)
		if err := s.appendEvent(it.Envelope, &it.id, it.rec(), false); err != nil {
			return err
		}
		if err := s.freezeSegment(data.id); err == nil {
			return fmt.Errorf("stale dormant candidate froze after revival")
		}
		s.retentionPending = false
		return nil
	})
	if !bytes.Equal(raw, dormantFile(t, rawPath)) {
		t.Fatal("revival lost old RAW")
	}
	stub := dormantFile(t, filepath.Join(s.opts.Root, "sess", segmentName(2)))
	if !completeHeader(stub) || !bytes.Contains(stub, []byte("ev-2")) {
		t.Fatal("append or end-state header missing from revived stub")
	}
	if rec := s.Recover("sess", "holder:1"); rec.MaxSeq != 2 || rec.Boundary != 1 {
		t.Fatalf("revival lost sequence or boundary %+v", rec)
	}
}
