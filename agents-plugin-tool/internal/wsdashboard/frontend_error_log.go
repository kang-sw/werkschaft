package wsdashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	frontendErrorBurst  = 30
	frontendErrorWindow = time.Minute
	frontendErrorLogCap = 8 << 20
)

// Type 1 diagnostic log. The daemon owns both generations under dashboard.lock.
// Admission never waits for a client upload or a file operation.
type frontendErrorLog struct {
	rateMu sync.Mutex
	now    func() time.Time
	start  time.Time
	count  int

	mu     sync.Mutex
	file   *os.File
	size   int64
	closed bool
}

func (l *frontendErrorLog) admit() (time.Time, bool) {
	l.rateMu.Lock()
	defer l.rateMu.Unlock()
	clock := l.now
	if clock == nil {
		clock = time.Now
	}
	now := clock()
	if l.count == 0 || now.Sub(l.start) >= frontendErrorWindow {
		l.start, l.count = now, 0
	}
	if l.count >= frontendErrorBurst {
		return now, false
	}
	l.count++
	return now, true
}

func (l *frontendErrorLog) append(dir string, at time.Time, report frontendErrorRecord) error {
	line, err := json.Marshal(struct {
		Timestamp int64 `json:"timestamp"`
		frontendErrorRecord
	}{at.UnixMilli(), report})
	if err != nil {
		return err
	}
	line = append(line, '\n')

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return os.ErrClosed
	}
	if dir == "" {
		return os.ErrInvalid
	}
	if l.file == nil {
		if err := l.open(filepath.Join(dir, "frontend-errors.log")); err != nil {
			return err
		}
	}
	// Keep each line intact. Drop the Windows handle before replacing .1.
	if l.size > frontendErrorLogCap-int64(len(line)) {
		path := l.file.Name()
		if err := l.release(); err != nil {
			return err
		}
		if err := wsstate.AtomicReplaceFile(path, path+".1"); err != nil {
			return err
		}
		if err := l.open(path); err != nil {
			return err
		}
	}
	wsstate.CountFileIO("write")
	n, err := l.file.Write(line)
	l.size += int64(n)
	if err != nil {
		_ = l.release()
	}
	return err
}

func (l *frontendErrorLog) open(path string) error {
	f, err := wsstate.OpenAppendShared(path, 0o600)
	if err != nil {
		return err
	}
	info, err := wsstate.StatHandle(f)
	if err != nil {
		_ = f.Close()
		return err
	}
	l.file, l.size = f, info.Size
	return nil
}

func (l *frontendErrorLog) release() error {
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}

func (l *frontendErrorLog) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	// A request may still be reading its body when HTTP shutdown times out.
	l.closed = true
	_ = l.release()
}
