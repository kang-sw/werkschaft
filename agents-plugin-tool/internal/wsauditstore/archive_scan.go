package wsauditstore

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"regexp"
)

var archiveTempPattern = regexp.MustCompile(`^\.freeze-[0-9a-f]{32}\.tmp$`)

// scanArchives joins the existing bounded background inventory. It reads names
// and directory-entry metadata only: even a corrupt gzip costs no body read.
func (s *Store) scanArchives(ctx context.Context, recorded map[string]indexEntry, count int) error {
	dirs, err := readDir(s.opts.ArchiveRoot)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		s.scanErrors.Add(1)
		s.logf("archive inventory: %v", err)
		return nil
	}
	for _, dir := range dirs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !dir.IsDir() {
			continue
		}
		if count > 0 && count%auditScanBatchDirs == 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-s.opts.ScanPace(auditScanPaceInterval):
			}
		}
		count++
		entries, err := readDir(filepath.Join(s.opts.ArchiveRoot, dir.Name()))
		if err != nil {
			s.scanErrors.Add(1)
			s.logf("archive inventory session %s: %v", dir.Name(), err)
			continue
		}
		result := scanResult{scanTarget: scanTarget{dir: dir.Name()}, archiveScan: true, temps: map[string]int64{}}
		result.archiveSession = recorded[dir.Name()].Session
		if result.archiveSession == "" && literalDirPattern.MatchString(dir.Name()) {
			result.archiveSession = dir.Name()
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			if archiveTempPattern.MatchString(entry.Name()) {
				if info, err := entry.Info(); err == nil {
					result.temps[entry.Name()] = info.Size()
				}
				continue
			}
			if !archivePattern.MatchString(entry.Name()) {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			if seg, ok := parseArchive(dir.Name(), entry.Name(), info.Size()); ok {
				seg.session = result.archiveSession
				result.archives = append(result.archives, seg)
			}
		}
		if _, err := s.call(ctx, job{kind: jobApplyScanResult, scan: result}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) applyArchiveScanResult(result scanResult) {
	if s.archiveDeleted[result.dir] {
		return
	}
	for name, size := range result.temps {
		path := filepath.Join(s.opts.ArchiveRoot, result.dir, name)
		if err := removeFile(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			s.archiveTemps[path] = size
			s.mu.Lock()
			s.total += size
			s.mu.Unlock()
			s.logf("archive temporary cleanup: %v", err)
		}
	}
	if len(result.archives) == 0 {
		return
	}
	var added int64
	for _, seg := range result.archives {
		if s.segments.addArchive(seg) {
			added += seg.archiveSize
		}
	}
	s.mu.Lock()
	s.total += added
	if s.sessions[result.dir] == nil {
		info := &sessionInfo{dir: result.dir, session: result.archiveSession}
		info.markScanned()
		s.sessions[result.dir] = info
	}
	s.mu.Unlock()
}

// reconcileArchives completes only a proven interrupted unlink. Naming alone
// is insufficient: a corrupt gzip beside good RAW must never lose the RAW.
// Validation streams both copies in fixed scratch space and never merges old
// archive ledgers into a recreated RAW generation.
func (s *Store) reconcileArchives() {
	if !s.inventoryReady || !s.retentionStarted {
		return
	}
	for path, size := range s.archiveTemps {
		if err := removeFile(path); err == nil || errors.Is(err, fs.ErrNotExist) {
			delete(s.archiveTemps, path)
			s.mu.Lock()
			s.total -= size
			s.mu.Unlock()
		}
	}
	passes := make(map[*sessionInfo]func())
	defer func() {
		for _, end := range passes {
			end()
		}
	}()
	entries, _ := s.segments.snapshot("")
	for _, seg := range entries {
		if !seg.raw || seg.archiveName == "" || !seg.sealed {
			continue
		}
		s.mu.Lock()
		info := s.sessions[seg.id.dir]
		s.mu.Unlock()
		if info == nil || info.evictFailed {
			continue
		}
		if _, ok := passes[info]; !ok {
			passes[info] = info.beginValidationPass()
		}
		raw := filepath.Join(s.opts.Root, seg.id.dir, segmentName(seg.id.seq))
		if err := s.freezeRingReadable(info); err != nil {
			info.evictFailed = true
			continue
		}
		if err := s.verifyArchiveCached(info, seg, raw); err != nil {
			info.evictFailed = true
			s.logf("archive reconciliation session %s: %v; RAW kept", seg.id.dir, err)
			continue
		}
		if err := s.finishFreeze(info, seg); err != nil {
			info.evictFailed = true
			s.logf("archive reconciliation session %s: %v", seg.id.dir, err)
		}
	}
}

const archiveVerifyBufferBytes = 64 << 10

func (s *Store) verifyArchive(seg retainedSegment, raw string) (err error) {
	a, err := openSegmentReader(filepath.Join(s.opts.ArchiveRoot, seg.id.dir, seg.archiveName))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeFile(a)) }()
	gz, err := openGzip(bufio.NewReaderSize(retentionReader{a}, archiveVerifyBufferBytes))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, gz.Close()) }()
	f, err := openSegmentReader(raw)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeFile(f)) }()
	rawReader := bufio.NewReaderSize(retentionReader{f}, archiveVerifyBufferBytes)
	left, right := make([]byte, 32<<10), make([]byte, 32<<10)
	for {
		// Read directly so a short final chunk cannot hide a truncated trailer
		// behind io.ReadFull's synthesized ErrUnexpectedEOF.
		m, zipErr := gz.Read(right)
		n, rawErr := io.ReadFull(rawReader, left[:m])
		if n != m || !bytes.Equal(left[:n], right[:m]) {
			return errors.New("archive does not match RAW")
		}
		if rawErr != nil {
			return fmt.Errorf("archive validation: RAW %w", rawErr)
		}
		if zipErr == io.EOF {
			// gzip EOF proves CRC32 and ISIZE were verified. RAW must also end.
			_, rawErr = io.ReadFull(rawReader, left[:1])
			if rawErr != io.EOF {
				return fmt.Errorf("archive validation: RAW has trailing data or error: %v", rawErr)
			}
			return nil
		}
		if zipErr != nil {
			return fmt.Errorf("archive validation: gzip %w", zipErr)
		}
	}
}
