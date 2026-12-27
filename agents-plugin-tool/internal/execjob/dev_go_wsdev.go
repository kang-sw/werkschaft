//go:build wsdev

package execjob

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsgocache"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Development builds share Go build cache entries across pooled worktrees
// (-trimpath in GOFLAGS) and give each local Hosted job its own GOTMPDIR under
// <os.TempDir()>/ws-gotmp-<hash of ExitDir>/<id>, so a killed job's compiled
// test binaries cannot pile up in the shared OS temp directory. The root stays
// outside the daemon cache: Go's testing package roots t.TempDir() at
// GOTMPDIR, and the fs cache guard refuses fixtures beneath the cache. Remote
// payloads keep the env their worker computes; the caller never passes them
// here.

// devGoTmpName names the pre-relocation root <ExitDir>/gotmp. It stays
// ws-owned so inherited values are replaced and its leftovers are reclaimed.
const devGoTmpName = "gotmp"

// devGoTmpPrefix and devGoTmpHashLen shape the root's name in the OS temp
// directory.
const (
	devGoTmpPrefix  = "ws-gotmp-"
	devGoTmpHashLen = 12
)

// Legacy launches know only the state options; the daemon's ExitDir is
// <cache root>/dashboard/exec-exits (wsdashboard.Dir, cmd/ws-mcp
// hostedExecExitsName).
const devLegacyExitsRel = "dashboard/exec-exits"

// devTempDir is an unexported test seam for the OS temp directory that holds
// the gotmp root.
var devTempDir = os.TempDir

// errDevGoTmpForeign: the path is not a direct child of a gotmp root this
// daemon set up, or that root was replaced since. Such a path is never
// removed and its cleanup is abandoned rather than retried.
var errDevGoTmpForeign = errors.New("not inside this daemon's Go temp root")

type devHostedState struct {
	// owned lists the ws-owned roots, the OS-temp root and the old
	// <ExitDir>/gotmp: an inherited GOTMPDIR under either is ws-owned.
	// root is the OS-temp root once accepted; "" disables per-job
	// directories. legacy is the old root when it already existed as a plain
	// directory, swept but never created; "" leaves it alone. All of these
	// and their identities are immutable after NewHosted.
	owned         []string
	root, legacy  string
	rootID, oldID wsgocache.FileID
	// remove is an unexported test seam replacing os.RemoveAll after the
	// root identity check.
	remove      func(string) error
	mkdirLogged atomic.Bool
}

// devJobState.gotmp is the job's owned directory awaiting removal; it moves
// to a claimed devArtifact under the job's scriptCleaning token.
type devJobState struct{ gotmp string }

type devArtifact struct{ gotmp string }

// devGoTmpRoots returns the gotmp roots for an absolute ExitDir: the OS-temp
// root <temp>/ws-gotmp-<sha256(clean ExitDir)[:12]> ("" when the temp
// directory is not absolute) and the old <ExitDir>/gotmp. Hosted (from
// ExitDir) and legacy launches (from the cache root) derive the same roots for
// the same daemon cache.
func devGoTmpRoots(exits string) (root, old string) {
	exits = filepath.Clean(exits)
	old = filepath.Join(exits, devGoTmpName)
	tmp := devTempDir()
	if tmp == "" || !filepath.IsAbs(tmp) {
		return "", old
	}
	key := exits
	if goruntime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(filepath.Clean(tmp), devGoTmpPrefix+hex.EncodeToString(sum[:])[:devGoTmpHashLen]), old
}

// devOwnedRoots lists the ws-owned roots: an inherited GOTMPDIR under either
// is replaced or unset.
func devOwnedRoots(exits string) []string {
	root, old := devGoTmpRoots(exits)
	if root == "" {
		return []string{old}
	}
	return []string{root, old}
}

// devInit sets up the gotmp root once, before the Hosted is shared. A missing
// or relative ExitDir disables everything. A refused root (not a plain
// directory, beneath a protected cache root, or on Unix not private to the
// effective user) disables per-job directories with one log line, while an
// inherited ws-owned GOTMPDIR is still unset. -trimpath injection is
// unaffected.
func (h *Hosted) devInit() {
	exits := h.opts.ExitDir
	if exits == "" || !filepath.IsAbs(exits) {
		return
	}
	exits = filepath.Clean(exits)
	root, old := devGoTmpRoots(exits)
	h.dev.owned = devOwnedRoots(exits)
	// A linked ExitDir is never entered, and refuses the new root too: its
	// derivation would name a directory the daemon does not own.
	if info, err := os.Lstat(exits); err == nil && !devPlainDir(exits, info) {
		h.logf("prepare Go temp root %s: ExitDir %s is not a plain directory; per-job GOTMPDIR disabled", root, exits)
		return
	}
	h.devCaptureLegacy(exits, old)
	if root == "" {
		h.logf("prepare Go temp root: temp directory %q is not absolute; per-job GOTMPDIR disabled", devTempDir())
		return
	}
	id, err := devPrepareRoot(root, devGuardedRoots(exits))
	if err != nil {
		h.logf("prepare Go temp root %s: %v; per-job GOTMPDIR disabled", root, err)
		return
	}
	h.dev.root, h.dev.rootID = root, id
}

// devCaptureLegacy records the old <ExitDir>/gotmp for sweeping when it exists
// as a plain directory; it is never created, and a linked one is left alone.
func (h *Hosted) devCaptureLegacy(exits, old string) {
	info, id, err := wsgocache.LstatIdentity(old)
	if err != nil || !devPlainDir(old, info) {
		return
	}
	// Re-check ExitDir so the captured identity was reached through it.
	if info, err := os.Lstat(exits); err != nil || !devPlainDir(exits, info) {
		return
	}
	h.dev.legacy, h.dev.oldID = old, id
}

// devPrepareRoot creates root (0700) outside every guarded cache root and
// returns its eagerly captured identity (os.SameFile loads Windows file ids
// lazily and would compare a replacement with itself). Nothing is created when
// the literal or resolved spelling falls beneath a guarded root.
func devPrepareRoot(root string, guarded []string) (wsgocache.FileID, error) {
	if g := devUnderGuard(root, guarded); g != "" {
		return wsgocache.FileID{}, fmt.Errorf("beneath protected cache root %s", g)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return wsgocache.FileID{}, err
	}
	info, id, err := wsgocache.LstatIdentity(root)
	if err != nil {
		return wsgocache.FileID{}, err
	}
	if !devPlainDir(root, info) {
		return wsgocache.FileID{}, errors.New("not a plain directory")
	}
	if g := devUnderGuard(root, guarded); g != "" {
		return wsgocache.FileID{}, fmt.Errorf("resolves beneath protected cache root %s", g)
	}
	if err := devCheckRootOwner(info); err != nil {
		return wsgocache.FileID{}, err
	}
	return id, nil
}

// devGuardedRoots lists the cache roots the fs cache guard protects for this
// daemon: ExitDir itself, the cache root above <cache>/dashboard/exec-exits,
// the default cache root, and the home default cache root.
func devGuardedRoots(exits string) []string {
	guarded := []string{exits}
	dash := filepath.Dir(exits)
	if strings.EqualFold(filepath.Base(exits), path.Base(devLegacyExitsRel)) && strings.EqualFold(filepath.Base(dash), path.Dir(devLegacyExitsRel)) {
		guarded = append(guarded, filepath.Dir(dash))
	}
	if cache, err := wsstate.CacheRoot(wsstate.Options{}); err == nil {
		guarded = append(guarded, cache)
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		guarded = append(guarded, filepath.Join(home, ".cache", wsstate.DefaultCacheDirName))
	}
	return guarded
}

// devUnderGuard returns the guarded root that p lies at or beneath, comparing
// the literal and symlink-resolved spellings of both as internal/mcp's fs
// cache guard does (darwin firmlink prefix dropped, segments compared without
// case). "" means none.
func devUnderGuard(p string, guarded []string) string {
	if !filepath.IsAbs(p) {
		return ""
	}
	p = filepath.Clean(p)
	spellings := [][]string{devGuardSegments(p), devGuardSegments(devGuardResolve(p))}
	for _, g := range guarded {
		if g == "" || !filepath.IsAbs(g) {
			continue
		}
		g = filepath.Clean(g)
		for _, gs := range [][]string{devGuardSegments(g), devGuardSegments(devGuardResolve(g))} {
			for _, ps := range spellings {
				if devGuardPrefix(gs, ps) {
					return g
				}
			}
		}
	}
	return ""
}

// devGuardSegments mirrors internal/mcp fsGuardSegments, which this package
// cannot import (internal/mcp imports execjob).
func devGuardSegments(p string) []string {
	p = filepath.ToSlash(filepath.Clean(wsstate.LocalDrivePath(p)))
	if goruntime.GOOS == "darwin" {
		const firmlink = "/System/Volumes/Data"
		if len(p) > len(firmlink) && strings.EqualFold(p[:len(firmlink)], firmlink) && p[len(firmlink)] == '/' {
			p = p[len(firmlink):]
		}
	}
	return strings.Split(strings.TrimSuffix(p, "/"), "/")
}

func devGuardPrefix(root, p []string) bool {
	if len(root) > len(p) {
		return false
	}
	for i, segment := range root {
		if !strings.EqualFold(segment, p[i]) {
			return false
		}
	}
	return true
}

// devGuardResolve mirrors internal/mcp fsGuardResolve: p with its symlinks
// resolved or, when p does not exist, its deepest existing ancestor resolved
// (following a dangling link's target a bounded number of times).
func devGuardResolve(p string) string {
	p = filepath.Clean(p)
	current := p
	var suffix []string
	for hops := 0; ; {
		if real, err := filepath.EvalSymlinks(current); err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				real = filepath.Join(real, suffix[i])
			}
			return filepath.Clean(real)
		}
		if info, err := os.Lstat(current); err == nil && info.Mode()&os.ModeSymlink != 0 && hops < 40 {
			if target, err := os.Readlink(current); err == nil {
				hops++
				if !filepath.IsAbs(target) {
					target = filepath.Join(filepath.Dir(current), target)
				}
				current = filepath.Clean(target)
				continue
			}
		}
		parent := filepath.Dir(current)
		if parent == current {
			return p
		}
		suffix = append(suffix, filepath.Base(current))
		current = parent
	}
}

// devPlainDir reports a directory that is neither a symlink nor a reparse
// point.
func devPlainDir(path string, info os.FileInfo) bool {
	return info != nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 &&
		!wslockremote.IsReparsePoint(path, info)
}

func (h *Hosted) devStart() { h.sweepDevGoTmp() }

// sweepDevGoTmp settles directories a predecessor left in either root, with
// the sweepScripts predicate: no job removes it, a terminal job claims it
// through its cleanup token, and a running job keeps it for its own end. The
// emptied old root is removed afterwards.
//
//go:noinline
func (h *Hosted) sweepDevGoTmp() {
	for _, root := range []string{h.dev.root, h.dev.legacy} {
		if root == "" {
			continue
		}
		entries, _ := os.ReadDir(root)
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			id := entry.Name()
			dir := filepath.Join(root, id)
			var cleanup *scriptCleanup
			h.mu.Lock()
			j := h.jobs[id]
			if j != nil {
				if !j.scriptCleaning {
					j.dev.gotmp = dir
				}
				if j.row.Terminal() {
					cleanup = h.claimScriptLocked(j)
				}
			}
			h.mu.Unlock()
			h.finishScriptCleanup(cleanup)
			if j == nil {
				if err := h.removeDevGoTmp(dir); err != nil {
					h.logf("remove orphaned Go temp directory %s: %v", dir, err)
				}
			}
		}
	}
	h.removeDevLegacyRoot()
}

// removeDevLegacyRoot removes the old root once it is empty, only while it is
// still the plain directory devInit captured; failures are ignored.
func (h *Hosted) removeDevLegacyRoot() {
	old := h.dev.legacy
	if old == "" {
		return
	}
	if info, err := os.Lstat(old); err == nil && devPlainDir(old, info) && wsgocache.SameIdentity(old, info, h.dev.oldID) {
		_ = os.Remove(old)
	}
}

// devPrepareLaunch returns the local payload's environment. Without a
// caller-set GOTMPDIR it creates the job's directory (one mkdir; the root
// exists since NewHosted) and records it on the job under h.mu, so the job's
// terminal cleanup owns it from there. A job that ended meanwhile gets its
// directory claimed at once and reports closed (true).
func (h *Hosted) devPrepareLaunch(j *hostedJob, id string, environ []string) ([]string, bool) {
	dir := ""
	if h.dev.root != "" && !devCallerGoTmp(environ, h.dev.owned) {
		candidate := filepath.Join(h.dev.root, id)
		if err := os.Mkdir(candidate, 0o700); err != nil {
			if h.dev.mkdirLogged.CompareAndSwap(false, true) {
				h.logf("create Go temp directory for job %s: %v; launching without GOTMPDIR (later failures are not logged)", id, err)
			}
		} else {
			dir = candidate
		}
	}
	if dir != "" {
		h.mu.Lock()
		j.dev.gotmp = dir
		if j.row.Terminal() {
			cleanup := h.claimScriptLocked(j)
			h.mu.Unlock()
			h.finishScriptCleanup(cleanup)
			return nil, true
		}
		h.mu.Unlock()
	}
	return devGoEnv(environ, h.dev.owned, dir), false
}

// devLegacyLaunchEnv applies -trimpath to a file-backed legacy launch, which
// has no per-job directory: an inherited GOTMPDIR under either ws-owned root
// (derived from <cache root>/dashboard/exec-exits as Hosted derives them from
// ExitDir) is unset. The cache root resolves only when GOTMPDIR is set.
func devLegacyLaunchEnv(environ []string, state wsstate.Options) []string {
	var owned []string
	if devEnvLast(environ, "GOTMPDIR") != "" {
		if cache, err := wsstate.CacheRoot(state); err == nil {
			owned = devOwnedRoots(filepath.Join(cache, filepath.FromSlash(devLegacyExitsRel)))
		}
	}
	return devGoEnv(environ, owned, "")
}

// devGoEnv returns environ with -trimpath appended to the effective GOFLAGS
// (unless present in any form, or WS_LOCK_DISABLE_TRIMPATH=1) and GOTMPDIR set
// to dir when the effective value is empty or ws-owned (under any owned
// root). With no dir, a ws-owned value is unset; a caller-set value is always
// kept. Keys match case-insensitively with the last value winning, and a
// written key replaces every spelling. environ itself is never modified.
//
//go:noinline
func devGoEnv(environ []string, owned []string, dir string) []string {
	out := environ
	flags := devEnvLast(out, "GOFLAGS")
	if devEnvLast(out, "WS_LOCK_DISABLE_TRIMPATH") != "1" && !wsgocache.GoFlagsTrimpath(flags) {
		if flags = strings.TrimSpace(flags); flags != "" {
			flags += " "
		}
		flags += "-trimpath"
		out = devEnvCanonical(out, "GOFLAGS", flags, true)
	} else if devEnvCount(out, "GOFLAGS") > 0 {
		// Collapse spellings so the effective (last) value is the only one.
		out = devEnvCanonical(out, "GOFLAGS", flags, true)
	}
	tmp := devEnvLast(out, "GOTMPDIR")
	switch {
	case (tmp == "" || devGoTmpOwnedAny(tmp, owned)) && dir != "":
		out = devEnvCanonical(out, "GOTMPDIR", dir, true)
	case tmp != "" && devGoTmpOwnedAny(tmp, owned):
		out = devEnvCanonical(out, "GOTMPDIR", "", false)
	case devEnvCount(out, "GOTMPDIR") > 0:
		out = devEnvCanonical(out, "GOTMPDIR", tmp, true)
	}
	return out
}

func devEnvCount(environ []string, key string) int {
	n := 0
	for _, kv := range environ {
		if k, _, _ := strings.Cut(kv, "="); strings.EqualFold(k, key) {
			n++
		}
	}
	return n
}

func devCallerGoTmp(environ []string, owned []string) bool {
	tmp := devEnvLast(environ, "GOTMPDIR")
	return tmp != "" && !devGoTmpOwnedAny(tmp, owned)
}

func devEnvLast(environ []string, key string) string {
	value := ""
	for _, kv := range environ {
		if k, v, _ := strings.Cut(kv, "="); strings.EqualFold(k, key) {
			value = v
		}
	}
	return value
}

// devEnvCanonical returns a fresh slice without any spelling of key, plus
// key=value when set.
func devEnvCanonical(environ []string, key, value string, set bool) []string {
	out := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		if k, _, _ := strings.Cut(kv, "="); !strings.EqualFold(k, key) {
			out = append(out, kv)
		}
	}
	if set {
		out = append(out, key+"="+value)
	}
	return out
}

// devGoTmpOwnedAny reports whether value names any owned root or a path under
// one.
func devGoTmpOwnedAny(value string, owned []string) bool {
	for _, root := range owned {
		if devGoTmpOwned(value, root, goruntime.GOOS == "windows") {
			return true
		}
	}
	return false
}

// devGoTmpOwned reports whether value names root or a path under it. Windows
// compares with either separator and without case.
func devGoTmpOwned(value, root string, windows bool) bool {
	if value == "" || root == "" {
		return false
	}
	if windows {
		v := path.Clean(strings.ReplaceAll(value, `\`, "/"))
		r := path.Clean(strings.ReplaceAll(root, `\`, "/"))
		return strings.EqualFold(v, r) ||
			len(v) > len(r) && v[len(r)] == '/' && strings.EqualFold(v[:len(r)], r)
	}
	v, r := filepath.Clean(value), filepath.Clean(root)
	return v == r || strings.HasPrefix(v, r+string(filepath.Separator))
}

// removeDevGoTmp removes dir, a direct child of either gotmp root, only while
// that root is still the plain directory devInit captured: a root replaced by
// a symlink or another directory (or a redirected ancestor) is foreign. A
// vanished root took its entries with it. Removing an old-root child also
// removes the old root once empty.
func (h *Hosted) removeDevGoTmp(dir string) error {
	parent, name := filepath.Dir(dir), filepath.Base(dir)
	var root string
	var rootID wsgocache.FileID
	switch {
	case name == "." || name == ".." || name == string(filepath.Separator):
	case h.dev.root != "" && parent == h.dev.root:
		root, rootID = h.dev.root, h.dev.rootID
	case h.dev.legacy != "" && parent == h.dev.legacy:
		root, rootID = h.dev.legacy, h.dev.oldID
	}
	if root == "" {
		return errDevGoTmpForeign
	}
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !devPlainDir(root, info) || !wsgocache.SameIdentity(root, info, rootID) {
		return errDevGoTmpForeign
	}
	if h.dev.remove != nil {
		err = h.dev.remove(dir)
	} else {
		err = os.RemoveAll(dir)
	}
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err == nil && root == h.dev.legacy {
		h.removeDevLegacyRoot()
	}
	return err
}

func devPendingLocked(j *hostedJob) bool { return j.dev.gotmp != "" }

func devClaimLocked(j *hostedJob, c *scriptCleanup) {
	c.dev.gotmp, j.dev.gotmp = j.dev.gotmp, ""
}

// removeDevArtifact runs outside h.mu. It returns a retryable failure only;
// a foreign path is logged and abandoned.
func (h *Hosted) removeDevArtifact(c *scriptCleanup) error {
	if c.dev.gotmp == "" {
		return nil
	}
	err := h.removeDevGoTmp(c.dev.gotmp)
	if errors.Is(err, errDevGoTmpForeign) {
		h.logf("leave Go temp directory %s of job %s: %v", c.dev.gotmp, c.job.row.ID, err)
		return nil
	}
	return err
}

// devHandbackLocked returns a failed directory to its still-retained job,
// which stays retention-guarded until a later claim (retryScripts) succeeds.
func devHandbackLocked(c *scriptCleanup, err error) {
	if err != nil && c.job.dev.gotmp == "" {
		c.job.dev.gotmp = c.dev.gotmp
	}
}

func (h *Hosted) devCleanupFailed(c *scriptCleanup, err error, retained bool) {
	if err != nil {
		h.logf("remove Go temp directory for job %s: %v; retained cleanup owner=%t, path=%s", c.job.row.ID, err, retained, c.dev.gotmp)
	}
}
