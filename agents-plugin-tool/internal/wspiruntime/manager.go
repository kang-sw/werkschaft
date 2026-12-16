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

const statusTTL = 30 * time.Second

// Options requires an explicit Probe before any process can run. A nil
// LookPath disables system Node discovery. The daemon uses SystemOptions.
type Options struct {
	CacheRoot string
	LookPath  func(string) (string, error)
	Probe     func(context.Context, string, bool) (string, error)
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
	opts      Options
	openAsset func(string) (*os.File, error)

	mu       sync.Mutex
	status   RuntimeStatus
	expires  time.Time
	host     validatedHost
	verified sdkVerification
	startup  *desktopProbe
	failed   []desktopFailure
	probeMu  sync.Mutex
	probeGen uint64
}

func NewManager(opts Options) *Manager {
	m := &Manager{opts: opts, openAsset: os.Open}
	if path := os.Getenv(desktopBinaryEnv); path != "" && opts.Probe != nil {
		if root, err := m.root(); err == nil && m.validateHost(path, true) {
			rememberDesktop(root, path)
		}
	}
	return m
}

// NewDaemonManager remembers the Desktop host even without a Pi request.
// Only Pi resolution waits for the probe. Stop cancels and joins it before
// the daemon releases ownership of the cache.
func NewDaemonManager(opts Options) (m *Manager, stop func()) {
	m = &Manager{opts: opts, openAsset: os.Open}
	path := os.Getenv(desktopBinaryEnv)
	if path == "" || opts.Probe == nil {
		return m, func() {}
	}
	p := &desktopProbe{path: path, done: make(chan struct{})}
	m.startup = p
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	gen := m.probeGen
	go func() {
		defer close(p.done)
		defer cancel()
		root, err := m.root()
		if err != nil {
			return
		}
		p.root = root
		p.info = hostInfo(path)
		if p.info != nil && m.probeVersion(ctx, path, true, p.info) {
			m.probeMu.Lock()
			if m.probeGen == gen {
				rememberDesktop(root, path)
				p.valid = true
			}
			m.probeMu.Unlock()
		} else {
			p.retryAfter = time.Now().Add(statusTTL)
		}
	}()
	return m, func() {
		cancel()
		<-p.done
	}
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
	m.verified = sdkVerification{}
	p := m.startup
	m.startup = nil
	m.failed = nil
	m.probeMu.Lock()
	m.probeGen++
	m.probeMu.Unlock()
	if p != nil {
		if p.cancel != nil {
			p.cancel()
		}
		<-p.done
	}
}

func (m *Manager) refresh() RuntimeStatus {
	st := RuntimeStatus{Version: PinnedVersion}
	if err := m.resolve(&st); err != nil {
		st.Error = err.Error()
	} else {
		st.Installed = true
	}
	m.status = st
	m.expires = time.Now().Add(statusTTL)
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
	dir, err := m.ensureSDK(root)
	if err != nil {
		return fmt.Errorf("prepare bundled Pi SDK in %s (check cache permissions and free space): %w", root, err)
	}
	st.BinaryPath = m.host.path
	st.Electron = m.host.electron
	st.InstallDir = dir
	st.EntryPath = filepath.Join(dir, sdkEntry)
	return nil
}
