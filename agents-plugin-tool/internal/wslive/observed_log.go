package wslive

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	ObservedLogName         = "model-evidence.jsonl"
	ObservedLogPreviousName = "model-evidence.previous.jsonl"
	observedLogPreviousName = ObservedLogPreviousName
	observedLogSegmentBytes = 64 * 1024
	observedLogStaleCheck   = 60 * time.Second
	observedLineCap         = 4096
)

const observedGenerationLimit = 4096

var observedWrites struct {
	sync.Mutex
	seq, floor uint64
	byDir      map[string]uint64
}

// ObservedGeneration returns an in-process change token for the session's
// evidence segments. Sample it before statting so a racing append expires
// the result. External writers still need a nudge or periodic revalidation.
func ObservedGeneration(dir string) uint64 {
	key := filepath.Clean(dir)
	observedWrites.Lock()
	defer observedWrites.Unlock()
	return max(observedWrites.floor, observedWrites.byDir[key])
}

func bumpObservedGeneration(dir string) {
	key := filepath.Clean(dir)
	observedWrites.Lock()
	defer observedWrites.Unlock()
	if len(observedWrites.byDir) >= observedGenerationLimit && observedWrites.byDir[key] == 0 {
		// Replacing a full table must also expire tokens for absent keys,
		// including sessions last observed before their first local write.
		observedWrites.seq++
		observedWrites.floor = observedWrites.seq
		observedWrites.byDir = nil
	}
	if observedWrites.byDir == nil {
		observedWrites.byDir = make(map[string]uint64)
	}
	observedWrites.seq++
	observedWrites.byDir[key] = observedWrites.seq
}

// ObservedLog holds one share-delete append handle. Rotation reads the shared
// fold, so evidence from other writers joins the opening compacted snapshot.
type ObservedLog struct {
	mu          sync.Mutex
	dir         string
	file        *os.File
	bytes       int64
	prepared    bool
	initialized bool
	checkedAt   time.Time
	staleDue    bool
	retryAt     int64
	idle        appendIdleHandle
	idleLog     appendIdleLog

	// Test seams; set before the first Append.
	maxBytes  int64
	now       func() time.Time
	readFile  func(string) ([]byte, error)
	statPath  func(string) (wsstate.FileStamp, error)
	writeFile func(*os.File, []byte) (int, error)
	replace   func(src, dst string) error
}

// NewObservedLog constructs a lazy log without file I/O.
func NewObservedLog(dir string) *ObservedLog {
	return &ObservedLog{dir: dir, idle: appendIdleHandle{queue: &liveAppendHandles}}
}

// ObservedLogPath names the active session evidence segment.
func ObservedLogPath(dir string) string { return filepath.Join(dir, ObservedLogName) }

func frameObserved(records []ObservedRecord) ([]byte, error) {
	var batch []byte
	for _, r := range records {
		raw, err := json.Marshal(r)
		if err != nil {
			return nil, err
		}
		if len(raw) > observedLineCap {
			continue
		}
		batch = append(batch, '\n')
		batch = append(batch, raw...)
		batch = append(batch, '\n')
	}
	return batch, nil
}

// Append writes one batch with a single write. Leading newlines isolate prior
// torn tails. Rotation failures defer compaction without retries or sleeps.
func (l *ObservedLog) Append(records []ObservedRecord) error {
	if l == nil || len(records) == 0 {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	batch, err := frameObserved(records)
	if err != nil || len(batch) == 0 {
		return err
	}
	now := time.Now()
	if l.now != nil {
		now = l.now()
	}
	// Opening can create a segment, and rotation or a short write can
	// change evidence even if Append ultimately reports an error.
	defer bumpObservedGeneration(l.dir)
	opened := l.file == nil
	if err := l.ensureOpen(now); err != nil {
		return err
	}
	elapsed := now.Sub(l.checkedAt)
	reopened := false
	if !opened && (l.staleDue || elapsed < 0 || elapsed >= observedLogStaleCheck) {
		same, err := wsstate.SameFileAsPath(l.file, ObservedLogPath(l.dir))
		l.checkedAt, l.staleDue = now, false
		if err == nil && !same {
			if err := l.closeHandle(); err != nil {
				return err
			}
			// A stale reopen starts this writer's counter at zero, even if another
			// writer already put a large compacted snapshot into the active segment.
			l.bytes, l.retryAt = 0, 0
			if err := l.ensureOpen(now); err != nil {
				return err
			}
			reopened = true
		}
	}
	limit := l.maxBytes
	if limit <= 0 {
		limit = observedLogSegmentBytes
	}
	if !reopened && l.bytes > 0 && l.bytes+int64(len(batch)) > limit && l.bytes >= l.retryAt {
		if err := l.rotate(now, limit); err != nil {
			return err
		}
	}
	n, err := l.write(batch)
	l.bytes += int64(n)
	return err
}

func (l *ObservedLog) ensureOpen(now time.Time) error {
	if l.file != nil {
		return nil
	}
	if !l.prepared {
		wsstate.CountFileIO("mkdir_all")
		if err := os.MkdirAll(l.dir, 0700); err != nil {
			return err
		}
		l.prepared = true
	}
	f, err := wsstate.OpenAppendShared(ObservedLogPath(l.dir), 0600)
	if err != nil {
		return err
	}
	l.file = f
	l.idle.opened(&l.mu, l.expireIdleLocked)
	if l.idleLog.stamp != nil {
		_, changed, err := l.idleLog.reopened(f)
		if err != nil {
			return errors.Join(err, l.closeHandle())
		}
		if changed {
			// Match stale-path reopen: recovery snapshots do not contribute
			// to this writer's trigger, and this append cannot rotate.
			l.bytes, l.retryAt = 0, 0
			l.staleDue = false
		}
	}
	if !l.initialized {
		info, err := wsstate.StatHandle(f)
		if err != nil {
			_ = l.closeHandle()
			return err
		}
		l.bytes = info.Size
		l.initialized = true
	}
	l.checkedAt = now
	return nil
}

func (l *ObservedLog) write(batch []byte) (int, error) {
	wsstate.CountFileIO("write")
	var (
		n   int
		err error
	)
	if l.writeFile != nil {
		n, err = l.writeFile(l.file, batch)
	} else {
		n, err = l.file.Write(batch)
	}
	l.idle.noteUse()
	if err == nil && n != len(batch) {
		err = io.ErrShortWrite
	}
	return n, err
}

func (l *ObservedLog) closeHandle() error {
	if l.file == nil {
		return nil
	}
	wsstate.CountFileIO("close")
	err := l.file.Close()
	l.file = nil
	l.idle.closed()
	return err
}

func (l *ObservedLog) expireIdleLocked() error {
	if l.file == nil {
		return nil
	}
	if err := l.idleLog.capture(l.file); err != nil {
		return fmt.Errorf("observed log: %w", err)
	}
	wsstate.CountFileIO("close")
	err := l.idleLog.close(l.file)
	l.file = nil
	l.idle.closed()
	if err != nil {
		return fmt.Errorf("close idle observed log: %w", err)
	}
	return nil
}

func (l *ObservedLog) rotationFailed(limit int64) {
	l.staleDue = true
	l.retryAt = l.bytes + limit
}

func observedRecordEqual(a, b ObservedRecord) bool {
	if a.AgentID != b.AgentID ||
		a.ID != b.ID ||
		a.Model != b.Model ||
		a.Source != b.Source ||
		a.At != b.At ||
		a.Effort != b.Effort ||
		a.EffortSource != b.EffortSource {
		return false
	}
	if (a.OutputTps == nil) != (b.OutputTps == nil) {
		return false
	}
	return a.OutputTps == nil || *a.OutputTps == *b.OutputTps
}

func activeCoversSnapshot(activeWinners map[string]ObservedRecord, snapshot []ObservedRecord) bool {
	for _, r := range snapshot {
		got, ok := activeWinners[observationKey(r)]
		if !ok || !observedRecordEqual(got, r) {
			return false
		}
	}
	return true
}

func (l *ObservedLog) rotate(now time.Time, limit int64) error {
	readFile := l.readFile
	if readFile == nil {
		readFile = wsstate.ReadFileShared
	}
	records, legacy, activeWinners, complete := readObservedSourcesWith(l.dir, readFile, l.statPath)
	if !complete {
		l.rotationFailed(limit)
		return nil
	}
	kept := observedKeep(records)
	snapshot := make([]ObservedRecord, 0, len(kept))
	for _, r := range kept {
		if !legacy[observationKey(r)] {
			snapshot = append(snapshot, r)
		}
	}
	batch, err := frameObserved(snapshot)
	if err != nil {
		l.rotationFailed(limit)
		return nil
	}
	if len(batch) != 0 && !activeCoversSnapshot(activeWinners, snapshot) {
		same, err := wsstate.SameFileAsPath(l.file, ObservedLogPath(l.dir))
		if err != nil {
			l.rotationFailed(limit)
			return nil
		}
		if !same {
			// Another writer already rotated or active disappeared; reopen the
			// active path rather than writing the snapshot into previous or
			// replacing previous with an incomplete active segment.
			if err := l.closeHandle(); err != nil {
				return err
			}
			l.bytes, l.retryAt = 0, 0
			l.staleDue = false
			return l.ensureOpen(now)
		}
		n, err := l.write(batch)
		l.bytes += int64(n)
		if err != nil {
			l.rotationFailed(limit)
			return err
		}
	}
	if err := l.closeHandle(); err != nil {
		l.rotationFailed(limit)
		return l.ensureOpen(now)
	}
	replace := l.replace
	if replace == nil {
		replace = wsstate.ReplaceFileOnce
	}
	if err := replace(ObservedLogPath(l.dir), filepath.Join(l.dir, observedLogPreviousName)); err != nil {
		l.rotationFailed(limit)
		return l.ensureOpen(now)
	}
	// The snapshot is recovery state, never bytes toward this writer's trigger.
	// A failed reopen leaves nil for the next Append to open lazily.
	l.bytes, l.retryAt = 0, 0
	l.staleDue = false
	if err := l.ensureOpen(now); err != nil {
		return err
	}
	if len(batch) != 0 {
		if n, err := l.write(batch); err != nil {
			l.bytes += int64(n)
			l.rotationFailed(limit)
			return err
		}
	}
	l.checkedAt = now
	return nil
}

// Close releases the held handle and is nil-safe and idempotent.
func (l *ObservedLog) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closeHandle()
}

// WriteObserved is the one-shot fixture/maintenance form of ObservedLog.
func WriteObserved(dir string, records []ObservedRecord) error {
	log := NewObservedLog(dir)
	if err := log.Append(records); err != nil {
		_ = log.Close()
		return err
	}
	return log.Close()
}
