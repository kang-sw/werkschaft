// Package wspiruntime resolves the bundled Pi SDK and its JavaScript host.
package wspiruntime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const PinnedVersion = "1.5.2"

// Options requires an explicit Probe before any process can run. A nil
// LookPath disables system Node discovery. The daemon uses SystemOptions.
type Options struct {
	CacheRoot string
	LookPath  func(string) (string, error)
	Probe     func(context.Context, string, bool) (string, error)

	BaseURL string // Deprecated: remove with the legacy installer fixtures.
}

// SystemOptions enables system host discovery and bounded version probes.
func SystemOptions() Options {
	return Options{
		LookPath: func(name string) (string, error) { return wsexec.LookPath(name, nil) },
		Probe:    probeHost,
	}
}

// RuntimeStatus keeps the account API's version and readiness fields. A
// launcher needs both BinaryPath and EntryPath and must use Env for the host.
type RuntimeStatus struct {
	Installed  bool   `json:"installed"`
	Version    string `json:"version"`
	BinaryPath string `json:"binary_path"`
	InstallDir string `json:"install_dir"`
	Installing bool   `json:"installing"`
	Error      string `json:"error,omitempty"`

	EntryPath string `json:"-"`
	Electron  bool   `json:"-"`
}

type Manager struct {
	opts Options

	mu      sync.Mutex
	status  RuntimeStatus
	expires time.Time
	host    validatedHost
}

func NewManager(opts Options) *Manager {
	m := &Manager{opts: opts}
	// Desktop may close before the first Pi request. Remember only a
	// validated host here and defer all SDK work until Pi is queried.
	if path := os.Getenv(desktopBinaryEnv); path != "" && opts.Probe != nil {
		if root, err := m.root(); err == nil && m.validateHost(path, true) {
			rememberDesktop(root, path)
		}
	}
	return m
}

func (m *Manager) root() (string, error) {
	cache, err := wsstate.CacheRoot(wsstate.Options{CacheHome: m.opts.CacheRoot})
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(cache, "runtimes", "pi-sdk"))
}

// Status coalesces account and availability polls, including failures.
// Expire both so that an external install or removal eventually shows up.
func (m *Manager) Status() RuntimeStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	if time.Now().Before(m.expires) {
		return m.status
	}
	return m.refresh()
}

// Resolve rechecks the host and the complete SDK before each new launch.
func (m *Manager) Resolve() (RuntimeStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.refresh()
	if !st.Installed {
		return st, errors.New(st.Error)
	}
	return st, nil
}

func (m *Manager) Invalidate() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expires = time.Time{}
	m.host = validatedHost{}
}

func (m *Manager) refresh() RuntimeStatus {
	st := RuntimeStatus{Version: PinnedVersion}
	if err := m.resolve(&st); err != nil {
		st.Error = err.Error()
	} else {
		st.Installed = true
	}
	m.status = st
	m.expires = time.Now().Add(30 * time.Second)
	return st
}

func (m *Manager) resolve(st *RuntimeStatus) error {
	if m.opts.Probe == nil {
		return errNoHost
	}
	root, err := m.root()
	if err != nil {
		return fmt.Errorf("resolve Pi SDK cache: %w", err)
	}
	if !m.selectHost(root) {
		return errNoHost
	}
	dir, err := ensureSDK(root)
	if err != nil {
		return fmt.Errorf("prepare bundled Pi SDK in %s (check cache permissions and free space): %w", root, err)
	}
	st.BinaryPath = m.host.path
	st.Electron = m.host.electron
	st.InstallDir = dir
	st.EntryPath = filepath.Join(dir, sdkEntry)
	return nil
}
