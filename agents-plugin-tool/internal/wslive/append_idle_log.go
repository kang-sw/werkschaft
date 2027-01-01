package wslive

import (
	"fmt"
	"os"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// appendIdleLog retains physical evidence only across a handle-only idle close.
// Its owner holds the writer mutex. The optional seams are immutable after use.
type appendIdleLog struct {
	stamp      *wsstate.FileStamp
	statHandle func(*os.File) (wsstate.FileStamp, error)
	idleClose  func(*os.File) error
}

func (l *appendIdleLog) stat(f *os.File) (wsstate.FileStamp, error) {
	if l.statHandle != nil {
		return l.statHandle(f)
	}
	return wsstate.StatHandle(f)
}

func (l *appendIdleLog) capture(f *os.File) error {
	stamp, err := l.stat(f)
	if err != nil {
		return fmt.Errorf("stat idle append handle: %w", err)
	}
	l.stamp = &stamp
	return nil
}

func (l *appendIdleLog) reopened(f *os.File) (wsstate.FileStamp, bool, error) {
	stamp, err := l.stat(f)
	if err != nil {
		return wsstate.FileStamp{}, false, fmt.Errorf("stat reopened append handle: %w", err)
	}
	// A reused identity with a smaller file is replacement too. Growth may be
	// another writer's append and must not replace this writer's own accounting.
	changed := stamp.ID == (wsstate.FileID{}) || stamp.ID != l.stamp.ID || stamp.Size < l.stamp.Size
	l.stamp = nil
	return stamp, changed, nil
}

func (l *appendIdleLog) close(f *os.File) error {
	if l.idleClose != nil {
		return l.idleClose(f)
	}
	return f.Close()
}
