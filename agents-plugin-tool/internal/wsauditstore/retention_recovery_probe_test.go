package wsauditstore

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestRecoveryProbeNewestFirst(t *testing.T) {
	for _, tc := range []struct {
		name            string
		incomplete      bool
		unreadableOlder bool
	}{
		{name: "healthy"},
		{name: "incomplete_newest", incomplete: true},
		{name: "unreadable_older", unreadableOlder: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := seedMultiSegmentSession(t, 10, nil)
			windowWriter(t, s, func() error {
				info := s.sessions["sess"]
				s.retentionStarted = true
				s.unloadRing(info, false, s.opts.Now(), nil)
				newest := filepath.Join(s.opts.Root, info.dir, segmentName(10))
				older := filepath.Join(s.opts.Root, info.dir, segmentName(1))
				origHead, origFile, origDir, origTail := readHead, readFile, readDir, openTailReader
				defer func() {
					readHead, readFile, readDir, openTailReader = origHead, origFile, origDir, origTail
				}()
				var probes []string
				var files, dirs, formatProbes, tailOpens int
				readHead = func(path string, n int) ([]byte, error) {
					// The unchanged foreign-format guard probes HeaderBound bytes.
					// Selection and per-victim validation use HeaderBound+1.
					if n == int(HeaderBound) {
						formatProbes++
						return origHead(path, n)
					}
					probes = append(probes, path)
					if tc.unreadableOlder && path == older {
						return nil, fs.ErrPermission
					}
					if tc.incomplete && path == newest {
						return []byte("{"), nil
					}
					return origHead(path, n)
				}
				readFile = func(path string) ([]byte, error) {
					files++
					return origFile(path)
				}
				openTailReader = func(path string) (*os.File, error) {
					tailOpens++
					if path != newest {
						return nil, fmt.Errorf("unexpected tail open %s", path)
					}
					return origTail(path)
				}
				readDir = func(path string) ([]fs.DirEntry, error) {
					dirs++
					return origDir(path)
				}
				before := wsstate.FileIOCounters()
				state, err := s.retentionRecoveryPoint(info, true)
				delta := diffIOCounters(before, wsstate.FileIOCounters())
				t.Logf("recovery I/O: heads=%v tail opens=%d full reads=%d directory reads=%d counters=%v", probes, tailOpens, files, dirs, delta)
				if err != nil {
					return err
				}
				wantSeq, wantProbes := uint64(10), 1
				if tc.incomplete {
					wantSeq, wantProbes = 9, 2
				}
				if state.keepRAW != wantSeq || len(probes) != wantProbes || probes[0] != newest {
					return fmt.Errorf("keepRAW=%d probes=%v, want seq=%d probes=%d newest first", state.keepRAW, probes, wantSeq, wantProbes)
				}
				if tc.incomplete && probes[1] != filepath.Join(s.opts.Root, info.dir, segmentName(9)) {
					return fmt.Errorf("fallback did not probe second-newest: %v", probes)
				}
				// The unchanged foreign-format guard lists once and probes all 10
				// headers. recoverHistoryTailMetadata uses cached inventory (0
				// extra readDir) and streams the newest tail via openTailReader
				// (0 full readFile).
				if tailOpens != 1 || files != 0 || dirs != 1 || formatProbes != 10 {
					return fmt.Errorf("tail I/O changed: openTailReader=%d readFile=%d readDir=%d formatProbes=%d, want 1/0/1/10", tailOpens, files, dirs, formatProbes)
				}
				if tc.unreadableOlder {
					// Freeze must reject the skipped older victim before writing/removing it.
					s.opts.IsAlive = closedSession
					entries, _ := s.segments.snapshot(info.dir)
					var victim segmentIdentity
					for _, seg := range entries {
						if seg.id.seq == 1 {
							victim = seg.id
						}
					}
					if err := s.freezeSegment(victim); err == nil || !info.evictFailed {
						return fmt.Errorf("unreadable victim did not fail closed: err=%v evictFailed=%v", err, info.evictFailed)
					}
					if _, err := os.Stat(older); err != nil {
						return fmt.Errorf("unreadable RAW victim lost: %w", err)
					}
				}
				return nil
			})
			retentionAccounting(t, s)
		})
	}
}
