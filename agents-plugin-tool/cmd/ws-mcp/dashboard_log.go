package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const dashboardLogCap = 8 << 20

// dashboardLog owns a bounded append log only while the daemon holds its
// singleton lock. The mutex serializes writes with opening, rotation and close.
type dashboardLog struct {
	mu          sync.Mutex
	path        string
	file        *os.File
	size        int64
	fallback    io.Writer
	atLineStart bool
	now         func() time.Time
}

func openDashboardLog(dir string) *dashboardLog {
	return &dashboardLog{path: filepath.Join(dir, "dashboard.log"), fallback: os.Stderr, now: time.Now, atLineStart: true}
}

func (l *dashboardLog) begin() func() {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		var info os.FileInfo
		info, err = f.Stat()
		if err == nil {
			l.size = info.Size()
			l.file = f
			l.atLineStart = true
		} else {
			_ = f.Close()
		}
	}
	if err != nil {
		fmt.Fprintf(l.fallback, "dashboard: open log: %v\n", err)
	}
	return l.end
}

func (l *dashboardLog) end() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.atLineStart = true
	if l.file != nil {
		if err := l.file.Close(); err != nil {
			fmt.Fprintf(l.fallback, "dashboard: close log: %v\n", err)
		}
		l.file = nil
	}
}

// rotate closes the Windows handle before replacing the retained generation.
func (l *dashboardLog) rotate() error {
	err := l.file.Close()
	l.file = nil
	if err != nil {
		return err
	}
	if err := wsstate.AtomicReplaceFile(l.path, l.path+".1"); err != nil {
		return err
	}
	l.file, err = os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	l.size = 0
	return err
}

func (l *dashboardLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	total := 0
	for len(p) > 0 {
		if l.file == nil {
			n, err := l.fallback.Write(p)
			return total + n, err
		}
		if l.size >= dashboardLogCap {
			if err := l.rotate(); err != nil {
				fmt.Fprintf(l.fallback, "dashboard: rotate log: %v\n", err)
				return total, err
			}
		}
		if l.atLineStart {
			now := l.now
			if now == nil {
				now = time.Now
			}
			prefix := []byte(now().UTC().Format("2006-01-02T15:04:05.000Z "))
			if dashboardLogCap-l.size < int64(len(prefix)+1) {
				if err := l.rotate(); err != nil {
					return total, err
				}
			}
			n, err := l.file.Write(prefix)
			l.size += int64(n)
			if err != nil {
				return total, err
			}
			if n != len(prefix) {
				return total, io.ErrShortWrite
			}
			l.atLineStart = false
		}
		count := len(p)
		if newline := bytes.IndexByte(p, '\n'); newline >= 0 {
			count = newline + 1
		}
		count = min(count, dashboardLogCap-int(l.size))
		n, err := l.file.Write(p[:count])
		l.size += int64(n)
		total += n
		if n > 0 {
			l.atLineStart = p[n-1] == '\n'
		}
		p = p[n:]
		if err != nil {
			return total, err
		}
		if n != count {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}
