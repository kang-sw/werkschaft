package wsauditstore

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestRetentionMetadataClosedColdCacheAndInvalidation(t *testing.T) {
	s, _ := openTest(t, tempRoot(t), func(o *Options) {
		o.DeferFirstSweep = true
		o.IsAlive = closedSession
		o.IdleCheckInterval = -1
	})
	mustAppend(t, s, sourced("closed", 1, wsaudit.KindToolResult))
	flush(t, s)
	windowWriter(t, s, func() error {
		info := s.sessions["closed"]
		s.unloadRing(info, false, s.opts.Now(), nil)
		s.retentionStarted = true
		// Candidate-only passes need not validate fresh small tails. Exercise
		// the metadata cache directly, including appends that are not candidates.
		original := readHead
		defer func() { readHead = original }()
		probes := 0
		readHead = func(path string, n int) ([]byte, error) {
			if strings.HasPrefix(path, filepath.Join(s.opts.Root, "closed")+string(filepath.Separator)) {
				probes++
			}
			return original(path, n)
		}
		if _, err := s.retentionState(info); err != nil {
			return err
		}
		if probes == 0 || info.retentionMetadata == nil || info.ring != nil {
			return fmt.Errorf("cold validation: probes=%d cached=%v loaded=%v", probes, info.retentionMetadata != nil, info.ring != nil)
		}
		probes = 0
		before := wsstate.FileIOCounters()["file_io_total"]
		for n := 0; n < 5; n++ {
			if _, err := s.retentionState(info); err != nil {
				return err
			}
		}
		if ops := wsstate.FileIOCounters()["file_io_total"] - before; probes != 0 || ops != 0 {
			return fmt.Errorf("unchanged closed session: probes=%d file_ops=%d", probes, ops)
		}
		// An unrelated session's inventory/window must not invalidate closed.
		if err := s.appendEvent(sourced("other", 1, wsaudit.KindCompaction).Envelope, nil, wsaudit.SourceID{}, false); err != nil {
			return err
		}
		if _, err := s.retentionState(info); err != nil {
			return err
		}
		if probes != 0 {
			return fmt.Errorf("other session invalidated cache: probes=%d", probes)
		}
		// New bytes in the same tail invalidate even without a rotation.
		for seq := uint64(2); seq <= 3; seq++ {
			kind := wsaudit.KindToolResult
			if seq == 3 {
				kind = wsaudit.KindCompaction
			}
			if err := s.appendEvent(sourced("closed", seq, kind).Envelope, nil, wsaudit.SourceID{}, false); err != nil {
				return err
			}
			probes = 0
			if _, err := s.retentionState(info); err != nil {
				return err
			}
			if probes == 0 {
				return fmt.Errorf("new bytes/window did not invalidate cached validation at %d", seq)
			}
		}
		// Loaded validation also survives an unchanged idle unload.
		s.unloadRing(info, false, s.opts.Now(), nil)
		probes = 0
		if _, err := s.retentionState(info); err != nil {
			return err
		}
		if probes != 0 {
			return fmt.Errorf("unchanged unload invalidated closed validation: %d", probes)
		}
		return nil
	})
	retentionAccounting(t, s)
}

func TestRetentionMetadataFailureRetriesOnlyOnSweep(t *testing.T) {
	s, _ := openTest(t, tempRoot(t), func(o *Options) {
		o.DeferFirstSweep = true
		o.IsAlive = closedSession
		o.IdleCheckInterval = -1
	})
	mustAppend(t, s, sourced("closed", 1, wsaudit.KindToolResult))
	flush(t, s)
	windowWriter(t, s, func() error {
		info := s.sessions["closed"]
		s.retentionStarted = true
		s.retentionPass()
		if err := s.appendEvent(sourced("closed", 2, wsaudit.KindToolResult).Envelope, nil, wsaudit.SourceID{}, false); err != nil {
			return err
		}
		original := readHead
		defer func() { readHead = original }()
		probes := 0
		fail := true
		readHead = func(path string, n int) ([]byte, error) {
			if strings.HasPrefix(path, filepath.Join(s.opts.Root, "closed")+string(filepath.Separator)) {
				probes++
				if fail {
					return nil, fs.ErrPermission
				}
			}
			return original(path, n)
		}
		s.retentionPass()
		if probes == 0 || !info.evictFailed || info.retentionMetadata != nil {
			return fmt.Errorf("failed validation was cached or hidden")
		}
		probes = 0
		fail = false
		s.retentionPass()
		if probes != 0 || !info.evictFailed {
			return fmt.Errorf("pressure pass retried failed validation")
		}
		s.sweep()
		if probes == 0 || info.evictFailed || info.retentionMetadata == nil {
			return fmt.Errorf("sweep did not rebuild failed validation")
		}
		return nil
	})
}

func TestRetentionMetadataRestartRevalidatesRecovery(t *testing.T) {
	root := tempRoot(t)
	opts := func(o *Options) {
		o.DeferFirstSweep = true
		o.IsAlive = closedSession
		o.IdleCheckInterval = -1
	}
	s, _ := openTest(t, root, opts)
	mustAppend(t, s, sourced("closed", 1, wsaudit.KindToolResult))
	if err := s.Finalize(context.Background(), "closed", "holder:1", 1); err != nil {
		t.Fatal(err)
	}
	flush(t, s)
	retentionRun(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, root, opts)
	windowWriter(t, reopened, func() error {
		info := reopened.sessions["closed"]
		if info.retentionMetadata != nil {
			return fmt.Errorf("RAM validation cache survived restart")
		}
		before := wsstate.FileIOCounters()["file_io_total"]
		reopened.sweep()
		// An unexpired recovery stub is not a retention candidate. Request
		// validation explicitly to test the RAM cache's restart boundary.
		if _, err := reopened.retentionState(info); err != nil {
			return err
		}
		if info.retentionMetadata == nil || wsstate.FileIOCounters()["file_io_total"] == before {
			return fmt.Errorf("restart did not revalidate recovery files")
		}
		before = wsstate.FileIOCounters()["file_io_total"]
		reopened.sweep()
		if _, err := reopened.retentionState(info); err != nil {
			return err
		}
		if n := wsstate.FileIOCounters()["file_io_total"] - before; n != 0 {
			return fmt.Errorf("validated restarted session reprobed: %d operations", n)
		}
		return nil
	})
	loaded(t, reopened, "closed")
	if rec := reopened.Recover("closed", "holder:1"); rec.Boundary != 1 || rec.MaxSeq != 1 {
		t.Fatalf("restart lost recovery point: %+v", rec)
	}
	retentionAccounting(t, reopened)
}

func TestRetentionMetadataRepresentationInvalidates(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	windowWriter(t, s, func() error {
		s.opts.IsAlive = closedSession
		s.retentionPass()
		info := s.sessions["sess"]
		if info.retentionMetadata == nil {
			return fmt.Errorf("closed metadata was not validated")
		}
		beforeKey := info.retentionMetadata.key
		if err := s.freezeSegment(first.id); err != nil {
			return err
		}
		original := readHead
		defer func() { readHead = original }()
		probes := 0
		readHead = func(path string, n int) ([]byte, error) {
			probes++
			return original(path, n)
		}
		s.retentionPass()
		if info.retentionMetadata == nil {
			return fmt.Errorf("closed metadata was not rebuilt after freeze")
		}
		if info.retentionMetadata.key.revision == beforeKey.revision || info.retentionMetadata.key.bytes >= beforeKey.bytes {
			return fmt.Errorf("freeze did not invalidate metadata key: before=%+v after=%+v", beforeKey, info.retentionMetadata.key)
		}
		if probes == 0 {
			return fmt.Errorf("fresh pass after freeze did not revalidate remaining RAW headers")
		}
		probes = 0
		s.retentionPass()
		if probes != 0 {
			return fmt.Errorf("validated frozen inventory reprobed: %d", probes)
		}
		return nil
	})
	retentionAccounting(t, s)
}
