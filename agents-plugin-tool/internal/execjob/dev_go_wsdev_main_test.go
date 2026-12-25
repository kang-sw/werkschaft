//go:build wsdev

package execjob

import (
	"fmt"
	"os"
	"sync"
	"testing"
)

// TestMain confines every Hosted's ws-gotmp-<hash> root to one private
// directory removed at exit: each fixture's distinct ExitDir would otherwise
// leave its own root in the real OS temp directory. The directory is created
// on first use, so helper child processes of this binary that exit inside a
// test (bypassing the removal below) leave nothing behind.
func TestMain(m *testing.M) {
	var (
		once sync.Once
		dir  string
	)
	devTempDir = func() string {
		once.Do(func() {
			var err error
			if dir, err = os.MkdirTemp("", "execjob-wsdev-gotmp-"); err != nil {
				fmt.Fprintln(os.Stderr, "execjob wsdev TestMain:", err)
				os.Exit(1)
			}
		})
		return dir
	}
	code := m.Run()
	once.Do(func() {}) // orders the read below after any creation
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
	os.Exit(code)
}
