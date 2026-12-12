package wsholdergo

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// NativeStarter returns the default OS process backend.
func NativeStarter() Starter { return nativeStarter{} }

type nativeStarter struct{}

// Resolve using the child's explicit environment, never the holder's PATH.
// Executable/image/cwd OS I/O is launch overhead, not holder-state file I/O.
func executableFor(spec SpawnSpec) (string, error) {
	name := spec.Argv[0]
	if filepath.IsAbs(name) {
		return name, nil
	}
	if strings.ContainsAny(name, "/\\") {
		return filepath.Join(spec.Cwd, name), nil
	}
	path := ""
	for _, e := range spec.Env {
		k, v, _ := strings.Cut(e, "=")
		if k == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(k, "PATH") {
			path = v
		}
	}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			dir = spec.Cwd
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(spec.Cwd, dir)
		}
		candidate := filepath.Join(dir, name)
		candidates := []string{candidate}
		if runtime.GOOS == "windows" && filepath.Ext(candidate) == "" {
			candidates = append(candidates, candidate+".exe", candidate+".com")
		}
		for _, p := range candidates {
			info, err := os.Stat(p)
			if err == nil && !info.IsDir() && (runtime.GOOS == "windows" || info.Mode()&0111 != 0) {
				return p, nil
			}
		}
	}
	return "", refusal("executable", "executable is not in explicit child PATH")
}

func validateSignal(s string) error {
	switch s {
	case "INT", "TERM", "KILL", "HUP", "QUIT":
		return platformSignal(s)
	default:
		return refusal("unsupported_signal", "unknown signal")
	}
}

// suspendedLaunch is the portable Windows ownership transaction. The native
// backend creates only suspended children with restricted handles. Every stage
// before Resume can fail without permitting a descendant to escape. Once Create
// succeeds Abort must terminate, wait exactly once and close process/thread/Job
// and pipe handles; ReleaseThread closes the primary thread after Resume.
// This contract is tested on all hosts, separately from native Windows tests.
type suspendedLaunch interface {
	CreateJob() error
	CreateSuspended() error
	Assign() error
	Resume() error
	ReleaseThread()
	Abort()
}

func ownSuspended(t suspendedLaunch) error {
	if err := t.CreateJob(); err != nil {
		t.Abort()
		return err
	}
	if err := t.CreateSuspended(); err != nil {
		t.Abort()
		return err
	}
	if err := t.Assign(); err != nil {
		t.Abort()
		return err
	}
	if err := t.Resume(); err != nil {
		t.Abort()
		return err
	}
	t.ReleaseThread()
	return nil
}

// Job notifications are hints, not authoritative completion. In particular
// ACTIVE_PROCESS_ZERO can be dropped. Reconcile the held Job's accounting after
// each bounded kernel wait; these are exit-path handle queries, never files or
// PID enumeration. A caller's stop budget can expire while this waiter retains
// ownership, and eventual completion still wakes service cleanup.
type jobCompletion interface {
	ActiveProcesses() (uint32, error)
	WaitHint(time.Duration) error
}

func waitJobEmpty(j jobCompletion) error {
	for {
		active, err := j.ActiveProcesses()
		if err != nil {
			return err
		}
		if active == 0 {
			return nil
		}
		if err = j.WaitHint(100 * time.Millisecond); err != nil {
			return err
		}
	}
}

func retryCleanupEvent() <-chan struct{} {
	ready := make(chan struct{})
	// Only failed OS cleanup uses this bounded retry event. No state files or
	// periodic discovery scan is involved, and at most one timer exists per tree.
	time.AfterFunc(100*time.Millisecond, func() { close(ready) })
	return ready
}
