package wsauditstore

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"time"
)

const (
	auditScanBatchDirs    = 64
	auditScanPaceInterval = 5 * time.Millisecond
)

// Targets are captured before either goroutine starts. The scanner only reads
// their immutable identity and atomics; all accounting belongs to the writer.
type scanTarget struct {
	dir  string
	info *sessionInfo
	gen  uint64
}
type scanResult struct {
	scanTarget
	bytes          int64
	newest         time.Time
	segments       []segment
	archiveScan    bool
	archiveSession string
	archives       []retainedSegment
	temps          map[string]int64
}

func (info *sessionInfo) markScanned() {
	info.scanned = true
	info.scannedAtomic.Store(true)
}

func (s *Store) scanInventory(ctx context.Context, targets []scanTarget, recorded map[string]indexEntry) {
	defer s.scanWG.Done()
	defer close(s.scanDone)
	for i, target := range targets {
		if ctx.Err() != nil {
			return
		}
		if i > 0 && i%auditScanBatchDirs == 0 {
			select {
			case <-ctx.Done():
				return
			case <-s.opts.ScanPace(auditScanPaceInterval):
			}
		}
		if target.info.view.Load() != nil || target.info.scannedAtomic.Load() {
			continue
		}
		var err error
		if s.opts.scanBefore != nil {
			err = s.opts.scanBefore(ctx, target.dir)
		}
		if ctx.Err() != nil {
			return
		}
		result := scanResult{scanTarget: target}
		if err == nil {
			var segs []segment
			segs, result.newest, err = listSegments(filepath.Join(s.opts.Root, target.dir))
			result.segments = segs
			for _, seg := range segs {
				result.bytes += seg.size
			}
		}
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				s.scanErrors.Add(1)
				s.logf("inventory session %s: %v; left unscanned", target.dir, err)
			}
			continue
		}
		if _, err := s.call(ctx, job{kind: jobApplyScanResult, scan: result}); err != nil {
			return
		}
	}
	if ctx.Err() != nil {
		return
	}
	if err := s.scanArchives(ctx, recorded, len(targets)); err != nil {
		return
	}
	// The acknowledgement includes cap enforcement and every deferred sweep.
	// scanDone cannot close before those writer operations have completed.
	_, _ = s.call(ctx, job{kind: jobScanComplete})
}

func (s *Store) applyScanResult(result scanResult) {
	if result.archiveScan {
		s.applyArchiveScanResult(result)
		return
	}
	info := result.info
	s.mu.Lock()
	defer s.mu.Unlock()
	// A failed recovery advances gen but leaves the files untouched: recover
	// can only truncate the newest segment, after its last fallible read.
	// Every completed writer mutation instead marks scanned (or removes the
	// entry). Accept this size result after failed recovery without retrying
	// persistent read errors or doing directory I/O on the writer.
	if s.sessions[result.dir] != info || info.scanned || info.ring != nil ||
		info.busy.Load() != 0 {
		return
	}
	s.segments.syncRaw(info.dir, info.session, result.segments)
	info.bytes = result.bytes
	info.lastSeen = maxTime(info.lastSeen, result.newest)
	info.markScanned()
	s.total += result.bytes
}

// ScanErrors counts inventory failures other than a disappearing directory.
func (s *Store) ScanErrors() uint64 { return s.scanErrors.Load() }

// WaitInventory waits for inventory, cap enforcement, and deferred retention.
// Cancellation or Close never turns an incomplete inventory into success.
func (s *Store) WaitInventory(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		return ErrClosed
	case <-s.scanDone:
		s.qmu.Lock()
		closed := s.closed
		s.qmu.Unlock()
		if closed {
			return ErrClosed
		}
		select {
		case <-s.done:
			return ErrClosed
		default:
		}
		// Cancellation closes scanDone too; scanCancel's context is checked by
		// the scanner, and Close is the only caller that cancels it.
		return nil
	}
}
