//go:build wsdev

package execjob

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsgocache"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Development builds share Go build cache entries across pooled worktrees
// (-trimpath in GOFLAGS) and give each local Hosted job its own GOTMPDIR under
// <ExitDir>/gotmp/<id>, so a killed job's compiled test binaries cannot pile up
// in the shared OS temp directory. Remote payloads keep the env their worker
// computes; the caller never passes them here.

const devGoTmpName = "gotmp"

// Legacy launches know only the state options; the daemon's ExitDir is
// <cache root>/dashboard/exec-exits (wsdashboard.Dir, cmd/ws-mcp
// hostedExecExitsName).
const devLegacyExitsRel = "dashboard/exec-exits"

// errDevGoTmpForeign: the path is not a direct child of the gotmp root this
// daemon created, or that root was replaced since. Such a path is never
// removed and its cleanup is abandoned rather than retried.
var errDevGoTmpForeign = errors.New("not inside this daemon's Go temp root")

type devHostedState struct {
	// owned is <ExitDir>/gotmp: an inherited GOTMPDIR under it is ws-owned.
	// root equals owned once its directory was set up; "" disables per-job
	// directories. Both, and rootInfo, are immutable after NewHosted.
	owned, root string
	rootInfo    os.FileInfo
	// remove is an unexported test seam replacing os.RemoveAll after the
	// root identity check.
	remove      func(string) error
	mkdirLogged atomic.Bool
}

// devJobState.gotmp is the job's owned directory awaiting removal; it moves
// to a claimed devArtifact under the job's scriptCleaning token.
type devJobState struct{ gotmp string }

type devArtifact struct{ gotmp string }

// devInit sets up the gotmp root once, before the Hosted is shared. A missing
// or relative ExitDir, or a root that is not a plain directory, disables
// per-job directories; -trimpath injection is unaffected.
func (h *Hosted) devInit() {
	exits := h.opts.ExitDir
	if exits == "" || !filepath.IsAbs(exits) {
		return
	}
	owned := filepath.Join(filepath.Clean(exits), devGoTmpName)
	h.dev.owned = owned
	if err := os.MkdirAll(owned, 0o700); err != nil {
		h.logf("prepare Go temp root %s: %v; per-job GOTMPDIR disabled", owned, err)
		return
	}
	info, err := os.Lstat(owned)
	if err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
		err = errors.New("not a plain directory")
	}
	if err != nil {
		h.logf("prepare Go temp root %s: %v; per-job GOTMPDIR disabled", owned, err)
		return
	}
	h.dev.root, h.dev.rootInfo = owned, info
}

func (h *Hosted) devStart() { h.sweepDevGoTmp() }

// sweepDevGoTmp settles directories a predecessor left, with the sweepScripts
// predicate: no job removes it, a terminal job claims it through its cleanup
// token, and a running job keeps it for its own end.
//
//go:noinline
func (h *Hosted) sweepDevGoTmp() {
	if h.dev.root == "" {
		return
	}
	entries, _ := os.ReadDir(h.dev.root)
	for _, entry := range entries {
		id := entry.Name()
		dir := filepath.Join(h.dev.root, id)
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
// has no per-job directory: an inherited ws-owned GOTMPDIR is unset. The cache
// root resolves only when GOTMPDIR is set.
func devLegacyLaunchEnv(environ []string, state wsstate.Options) []string {
	owned := ""
	if devEnvLast(environ, "GOTMPDIR") != "" {
		if cache, err := wsstate.CacheRoot(state); err == nil {
			owned = filepath.Join(cache, filepath.FromSlash(devLegacyExitsRel), devGoTmpName)
		}
	}
	return devGoEnv(environ, owned, "")
}

// devGoEnv returns environ with -trimpath appended to the effective GOFLAGS
// (unless present in any form, or WS_LOCK_DISABLE_TRIMPATH=1) and GOTMPDIR set
// to dir when the effective value is empty or ws-owned (under owned). With no
// dir, a ws-owned value is unset; a caller-set value is always kept. Keys
// match case-insensitively with the last value winning, and a written key
// replaces every spelling. environ itself is never modified.
//
//go:noinline
func devGoEnv(environ []string, owned, dir string) []string {
	out := environ
	if devEnvLast(out, "WS_LOCK_DISABLE_TRIMPATH") != "1" {
		if flags := devEnvLast(out, "GOFLAGS"); !wsgocache.GoFlagsTrimpath(flags) {
			if flags = strings.TrimSpace(flags); flags != "" {
				flags += " "
			}
			out = devEnvCanonical(out, "GOFLAGS", flags+"-trimpath", true)
		}
	}
	tmp := devEnvLast(out, "GOTMPDIR")
	if tmp == "" || devGoTmpOwned(tmp, owned, goruntime.GOOS == "windows") {
		if dir != "" {
			out = devEnvCanonical(out, "GOTMPDIR", dir, true)
		} else if tmp != "" {
			out = devEnvCanonical(out, "GOTMPDIR", "", false)
		}
	}
	return out
}

func devCallerGoTmp(environ []string, owned string) bool {
	tmp := devEnvLast(environ, "GOTMPDIR")
	return tmp != "" && !devGoTmpOwned(tmp, owned, goruntime.GOOS == "windows")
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

// removeDevGoTmp removes dir, a direct child of the gotmp root, only while
// that root is still the plain directory devInit created: a root replaced by
// a symlink or another directory (or a redirected ancestor) is foreign. A
// vanished root took its entries with it.
func (h *Hosted) removeDevGoTmp(dir string) error {
	root, name := h.dev.root, filepath.Base(dir)
	if root == "" || filepath.Dir(dir) != root || name == "." || name == ".." || name == string(filepath.Separator) {
		return errDevGoTmpForeign
	}
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !os.SameFile(info, h.dev.rootInfo) {
		return errDevGoTmpForeign
	}
	if h.dev.remove != nil {
		err = h.dev.remove(dir)
	} else {
		err = os.RemoveAll(dir)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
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
