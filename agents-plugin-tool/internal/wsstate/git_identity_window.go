package wsstate

import (
	"sync/atomic"
	"time"
)

type gitIdentityWindowConfig struct {
	now      Clock
	duration time.Duration
}

var gitIdentityWindow atomic.Pointer[gitIdentityWindowConfig]

// EnableGitIdentityWindow opts the daemon process into bounded, stat-free
// top-level Git identity reads. Standalone processes retain stat-per-call reads.
func EnableGitIdentityWindow() {
	gitIdentityWindow.Store(newGitIdentityWindow(time.Now, 3*time.Second))
}

func newGitIdentityWindow(now Clock, duration time.Duration) *gitIdentityWindowConfig {
	if duration < 2*time.Second {
		duration = 2 * time.Second
	}
	if duration > 5*time.Second {
		duration = 5 * time.Second
	}
	return &gitIdentityWindowConfig{now: now, duration: duration}
}
