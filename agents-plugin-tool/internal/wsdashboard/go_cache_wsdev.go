//go:build wsdev

package wsdashboard

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsgocache"
)

// Development daemons trim the local Go build cache (GOCACHE): continuous
// agent go test runs grow it while the daemon stays up, and the dev-build
// pre-prune (scripts/go-build-cache-prune.py) runs only before builds. Each
// pass is a wsgocache.Trim mtime-LRU eviction of ordinary cache entries on this
// background loop only; nothing here runs "go clean -cache".

const (
	devGoCacheStartDelay = 5 * time.Minute
	devGoCacheInterval   = time.Hour
	devGoCacheMaxBytes   = int64(15) << 30
	devGoCacheProtect    = 6 * time.Hour
	// devGoCacheReadmeMark opens the README Go writes into every build cache
	// it creates (scripts/go-build-cache-prune.py README_MARK).
	devGoCacheReadmeMark = "This directory holds cached build artifacts from the Go build system"
	// devGoCacheEntryLen is a cache entry name: the 64-hex action or output
	// id, "-", and the "a" (action) or "d" (data) key.
	devGoCacheEntryLen = 66
)

// devGoCacheOptions is the package-internal test seam (DaemonOptions
// devGoCache). The zero value runs the production pass with the fixed limits
// above. A go test binary runs the loop only when root is set, so a test
// daemon never resolves or trims the real cache.
type devGoCacheOptions struct {
	// root returns the raw GOCACHE value to resolve; nil reads the daemon's
	// GOCACHE, falling back to Go's default <user cache dir>/go-build.
	root func() string
	// home returns the home directory the root must not be; nil is
	// os.UserHomeDir.
	home func() (string, error)
	// now anchors the protect window; nil is time.Now.
	now func() time.Time
	// ticks replaces the start-delay and interval timer: each receive runs
	// one pass. Nil uses devGoCacheStartDelay, then devGoCacheInterval.
	ticks <-chan time.Time
	// maxBytes and protect replace devGoCacheMaxBytes and devGoCacheProtect
	// when positive.
	maxBytes int64
	protect  time.Duration
	// remove replaces os.Remove for each eviction.
	remove func(string) error
	// passed observes every pass after its diagnostics, on the loop goroutine.
	passed func(devGoCachePass)
}

// devGoCachePass is one pass's outcome. Skip is non-empty when the pass did not
// trim (an empty, off, relative, missing, inaccessible, linked, unsafe, or
// non-Go-cache root); Root is the resolved root that was trimmed or validated.
type devGoCachePass struct {
	Raw   string
	Root  string
	Skip  string
	Stats wsgocache.Stats
	Err   error
}

// devGoCacheState is set before Serve and immutable afterward, except
// lastSkip, which only the loop goroutine touches. done is nil when the loop
// is off and is closed when devGoCacheLoop returns; Close waits for it.
type devGoCacheState struct {
	opts     devGoCacheOptions
	done     chan struct{}
	lastSkip string
}

// devGoCacheSkip is a ValidateRoot refusal: the root is not trimmed and the
// pass reports reason as its skip.
type devGoCacheSkip struct{ reason string }

func (e *devGoCacheSkip) Error() string { return "go cache prune skipped: " + e.reason }

// prepareDevGoCache decides the loop and publishes its done channel before
// Serve can call Close. Like the cache GC, only a daemon on a canonical
// <root>/dashboard state dir trims, so scratch daemons leave the shared cache
// alone.
func (d *Daemon) prepareDevGoCache(dir string, o devGoCacheOptions) {
	if _, ok := cacheRootOf(dir); !ok {
		return
	}
	if o.root == nil && devGoTestBinary() {
		return
	}
	d.devGoCache = devGoCacheState{opts: o, done: make(chan struct{})}
}

// startDevGoCache starts the loop prepareDevGoCache decided on.
func (d *Daemon) startDevGoCache() {
	if d.devGoCache.done != nil {
		go d.devGoCacheLoop()
	}
}

// waitDevGoCache joins the loop after Close closed the stop channel.
func (d *Daemon) waitDevGoCache() {
	if d.devGoCache.done != nil {
		<-d.devGoCache.done
	}
}

// devGoCacheLoop runs one pass after the start delay and then every interval,
// never on a request path, and ends with the daemon's stop. It is a named
// non-inlined entry point so the release symbol check can assert its absence.
//
//go:noinline
func (d *Daemon) devGoCacheLoop() {
	defer close(d.devGoCache.done)
	ticks := d.devGoCache.opts.ticks
	var timer *time.Timer
	if ticks == nil {
		timer = time.NewTimer(devGoCacheStartDelay)
		defer timer.Stop()
		ticks = timer.C
	}
	for {
		select {
		case <-d.stop:
			return
		case _, ok := <-ticks:
			if !ok {
				// A closed injected channel would spin; wait for stop instead.
				ticks = nil
				continue
			}
		}
		select {
		case <-d.stop:
			return
		default:
		}
		d.runDevGoCachePass()
		if timer != nil {
			timer.Reset(devGoCacheInterval)
		}
	}
}

// runDevGoCachePass resolves, validates, and trims the cache once. A closed
// stop channel aborts the trim promptly (wsgocache.ErrStopped).
func (d *Daemon) runDevGoCachePass() devGoCachePass {
	o := d.devGoCache.opts
	var p devGoCachePass
	if o.root != nil {
		p.Raw = o.root()
	} else {
		p.Raw = devGoCacheEnvRoot()
	}
	p.Root, p.Skip = devGoCacheRoot(p.Raw)
	if p.Skip == "" {
		home := o.home
		if home == nil {
			home = os.UserHomeDir
		}
		now := time.Now
		if o.now != nil {
			now = o.now
		}
		maxBytes := devGoCacheMaxBytes
		if o.maxBytes > 0 {
			maxBytes = o.maxBytes
		}
		protect := devGoCacheProtect
		if o.protect > 0 {
			protect = o.protect
		}
		root := p.Root
		p.Stats, p.Err = wsgocache.Trim(root, wsgocache.Options{
			MaxBytes:     maxBytes,
			Protect:      protect,
			Now:          now(),
			RemoveFile:   o.remove,
			Include:      devGoCacheInclude(root),
			ParentMtime:  devGoCacheExecFile(root),
			ValidateRoot: func(r string) error { return validateDevGoCacheRoot(r, home) },
			Stop:         d.stop,
		})
		var skip *devGoCacheSkip
		if errors.As(p.Err, &skip) {
			p.Skip, p.Err = skip.reason, nil
		}
	}
	d.logDevGoCachePass(p)
	if o.passed != nil {
		o.passed(p)
	}
	return p
}

// logDevGoCachePass writes one line when the skip reason changes and one per
// pass that removed entries or hit errors. A pass that only stopped is quiet.
func (d *Daemon) logDevGoCachePass(p devGoCachePass) {
	skipChanged := p.Skip != d.devGoCache.lastSkip
	d.devGoCache.lastSkip = p.Skip
	if d.log == nil {
		return
	}
	if p.Skip != "" {
		if skipChanged {
			fmt.Fprintf(d.log, "dashboard: go cache prune skipped: %s (%q)\n", p.Skip, p.Raw)
		}
		return
	}
	failed := p.Err != nil && !(errors.Is(p.Err, wsgocache.ErrStopped) && p.Stats.Errors == 0)
	if p.Stats.Removed == 0 && p.Stats.Errors == 0 && !failed {
		return
	}
	errCount := p.Stats.Errors
	if errCount == 0 && failed {
		errCount = 1 // a setup error returns zero Stats
	}
	line := fmt.Sprintf("dashboard: go cache prune %s: %d -> %d bytes, removed %d, errors %d",
		p.Root, p.Stats.Before, p.Stats.After, p.Stats.Removed, errCount)
	if p.Err != nil {
		line += ": " + strings.ReplaceAll(p.Err.Error(), "\n", "; ")
	}
	fmt.Fprintln(d.log, line)
}

// devGoCacheEnvRoot is the cache the daemon's own go commands would use:
// GOCACHE when set, else Go's default <user cache dir>/go-build. It never
// reads GOENV files or runs go; "" means no cache directory is known.
func devGoCacheEnvRoot() string {
	if v := os.Getenv("GOCACHE"); v != "" {
		return v
	}
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "go-build")
}

// devGoCacheRoot resolves raw to a clean absolute real directory, or returns
// why the pass skips. The final component must itself be a plain directory,
// never a symlink, Windows reparse point, or file; ancestors resolve once
// here, and wsgocache.Trim rechecks the resolved root's identity per eviction.
func devGoCacheRoot(raw string) (string, string) {
	switch {
	case raw == "":
		return "", "empty"
	case raw == "off":
		return "", "off"
	case !filepath.IsAbs(raw):
		return "", "relative path"
	}
	info, err := os.Lstat(raw)
	if os.IsNotExist(err) {
		return "", "missing"
	}
	if err != nil {
		return "", "inaccessible"
	}
	if info.Mode().Type() != fs.ModeDir {
		return "", "not a real directory"
	}
	root, err := filepath.EvalSymlinks(raw)
	if os.IsNotExist(err) {
		return "", "missing"
	}
	if err != nil || !filepath.IsAbs(root) {
		return "", "inaccessible"
	}
	return filepath.Clean(root), ""
}

// validateDevGoCacheRoot is the wsgocache ValidateRoot check, run after Trim
// captured the root's no-follow identity: never a filesystem or home root, and
// only a directory carrying Go's README or trim.txt plus a hex bucket
// (scripts/go-build-cache-prune.py check_cache_dir).
func validateDevGoCacheRoot(root string, home func() (string, error)) error {
	if filepath.Dir(root) == root {
		return &devGoCacheSkip{"filesystem root"}
	}
	if h, err := home(); err == nil && h != "" && devGoCacheSameDir(root, h) {
		return &devGoCacheSkip{"home directory"}
	}
	if devGoCacheReadme(root) || devGoCacheTrimBuckets(root) {
		return nil
	}
	return &devGoCacheSkip{"not a go build cache"}
}

func devGoCacheSameDir(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

func devGoCacheReadme(root string) bool {
	path := filepath.Join(root, "README")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, len(devGoCacheReadmeMark))
	if _, err := io.ReadFull(f, buf); err != nil {
		return false
	}
	return bytes.Equal(buf, []byte(devGoCacheReadmeMark))
}

// devGoCacheTrimBuckets reports a regular trim.txt beside at least one real
// two-hex bucket directory, reading the root in batches until one is found.
func devGoCacheTrimBuckets(root string) bool {
	info, err := os.Lstat(filepath.Join(root, "trim.txt"))
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(root)
	if err != nil {
		return false
	}
	defer f.Close()
	for {
		batch, err := f.ReadDir(64)
		for _, e := range batch {
			if e.Type() == fs.ModeDir && devGoCacheBucket(e.Name()) {
				return true
			}
		}
		if err != nil {
			return false
		}
	}
}

// devGoCacheInclude limits Trim to ordinary cache entries: two-hex bucket
// directories directly under root, regular <64 hex>-a / -d files directly
// inside them, and the one executable layout Go's cache uses for cached
// binaries: a <64 hex>-d directory holding regular files, never deeper. Every
// root-level file (README, trim.txt, testexpire.txt, prune stamps) and every
// other directory (fuzz corpora, unrelated content) is neither sized nor
// evicted.
func devGoCacheInclude(root string) func(string, bool) bool {
	return func(path string, isDir bool) bool {
		parent := filepath.Dir(path)
		name := filepath.Base(path)
		if parent == root {
			return isDir && devGoCacheBucket(name)
		}
		if filepath.Dir(parent) == root {
			return devGoCacheBucket(filepath.Base(parent)) && devGoCacheEntry(name) && (!isDir || name[65] == 'd')
		}
		return !isDir && devGoCacheExecFile(root)(path) && devGoCacheEntry(filepath.Base(parent)) &&
			filepath.Base(parent)[65] == 'd' && devGoCacheBucket(filepath.Base(filepath.Dir(parent)))
	}
}

// devGoCacheExecFile reports a file at <root>/<bucket>/<entry>-d/<file>, whose
// use Go records only on the entry directory's mtime.
func devGoCacheExecFile(root string) func(string) bool {
	return func(path string) bool {
		return filepath.Dir(filepath.Dir(filepath.Dir(path))) == root
	}
}

func devGoCacheBucket(name string) bool {
	return len(name) == 2 && devLowerHex(name)
}

func devGoCacheEntry(name string) bool {
	if len(name) != devGoCacheEntryLen || name[64] != '-' || (name[65] != 'a' && name[65] != 'd') {
		return false
	}
	return devLowerHex(name[:64])
}

func devLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// devGoTestBinary mirrors wsproctree's go test detection: an executable named
// *.test or *.test.exe, or -test.* flags. Production code never imports
// testing to ask, and a false positive only turns the pruner off.
func devGoTestBinary() bool {
	if len(os.Args) == 0 {
		return false
	}
	name := strings.ToLower(filepath.Base(os.Args[0]))
	if strings.HasSuffix(name, ".test") || strings.HasSuffix(name, ".test.exe") {
		return true
	}
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "-test.") {
			return true
		}
	}
	return false
}
