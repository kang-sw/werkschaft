package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/gitbatch"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const workspaceGitInitRoute = "/rail/workspaces/git-init"

// railPlainFolder resolves only a plain-folder workspace already shown by the
// rail, never a new path supplied by the browser. Git membership is checked
// again at submit time, including ancestors and symlink targets.
func (d *Daemon) railPlainFolder(path string) (string, bool) {
	if path == "" || !filepath.IsAbs(path) {
		return "", false
	}
	path = filepath.Clean(path)
	for _, ws := range d.workspaces.workspaces() {
		if !ws.Repo && samePath(ws.Path, path) {
			return ws.Path, true
		}
	}
	if d.index != nil {
		for _, s := range d.index.Sessions() {
			if !s.Unlisted && railRepoRoot(s.Registration) == "" && samePath(s.Registration.Project, path) {
				return s.Registration.Project, true
			}
		}
	}
	return "", false
}

func gitInitCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, wsgit.Executable(), args...)
	cmd.Dir = path
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	gitbatch.Bound(cmd)
	return cmd
}

func gitInitError(lang string, ctx context.Context, out []byte, err error) string {
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return wsi18n.T(lang, "rail.gitinit.nogit")
	}
	if ctx.Err() != nil {
		return ctx.Err().Error()
	}
	return gitActionErrText(string(out), err)
}

// carryPlainBootstrapDismissal keeps a dismissed bootstrap prompt dismissed
// across `git init`: when the folder's plain key is dismissed, the new
// repository's canonical <root>/.git key is inserted too (store and memory),
// leaving the plain row in place so a re-run or downgrade stays idempotent.
// Either way the root's cached check is dropped. A store failure is logged
// only: the worst case is the card showing once more.
func (d *Daemon) carryPlainBootstrapDismissal(ctx context.Context, canonical string) {
	defer d.bootstrap.invalidate(canonical)
	plainKey := bootstrapPlainKey(canonical)
	if plainKey == "" {
		return
	}
	at, dismissed := d.bootstrap.dismissedAt(plainKey)
	staleVers := d.bootstrap.staleDismissalsFor(plainKey)
	if !dismissed && len(staleVers) == 0 {
		return
	}
	gitKey := bootstrapRepoKey(Registration{GitCommonDir: filepath.Join(canonical, ".git")}, canonical)
	if gitKey == "" {
		return
	}
	if dismissed {
		if d.meta != nil {
			if err := d.meta.PutBootstrapDismissal(ctx, gitKey, at); err != nil {
				fmt.Fprintf(d.log, "dashboard: carry bootstrap dismissal: %v\n", err)
				return
			}
		}
		d.bootstrap.mu.Lock()
		if d.bootstrap.dismissed == nil {
			d.bootstrap.dismissed = map[string]int64{}
		}
		if _, kept := d.bootstrap.dismissed[gitKey]; !kept {
			d.bootstrap.dismissed[gitKey] = at
		}
		d.bootstrap.mu.Unlock()
	}
	for ver, staleAt := range staleVers {
		if d.meta != nil {
			if err := d.meta.PutBootstrapStaleDismissal(ctx, gitKey, ver, staleAt); err != nil {
				fmt.Fprintf(d.log, "dashboard: carry stale bootstrap dismissal: %v\n", err)
				return
			}
		}
		d.bootstrap.mu.Lock()
		if d.bootstrap.staleDismissed == nil {
			d.bootstrap.staleDismissed = map[string]map[int]int64{}
		}
		byVer := d.bootstrap.staleDismissed[gitKey]
		if byVer == nil {
			byVer = map[int]int64{}
			d.bootstrap.staleDismissed[gitKey] = byVer
		}
		if _, kept := byVer[ver]; !kept {
			byVer[ver] = staleAt
		}
		d.bootstrap.mu.Unlock()
	}
}

// handleWorkspaceGitInit is an additive, local-only write with the same gate
// as worktree deletion. The only mutation is exactly `git init` in the listed
// folder: no branch options, staging, commits, or configuration writes.
func (d *Daemon) handleWorkspaceGitInit(w http.ResponseWriter, r *http.Request) {
	var req workspacePathRequest
	if !worktreeDeleteBody(w, r, &req) {
		return
	}
	lang, _ := requestLang(r)
	path, ok := d.railPlainFolder(req.Path)
	if !ok {
		http.Error(w, wsi18n.T(lang, "js.rail.unknown"), http.StatusNotFound)
		return
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	info, err := os.Stat(canonical)
	if err != nil || !info.IsDir() {
		http.Error(w, wsi18n.T(lang, "rail.ws.refuse.notdir", path), http.StatusConflict)
		return
	}
	release, ok := d.beginGitAction(canonical)
	if !ok {
		http.Error(w, wsi18n.T(lang, "git.busy"), http.StatusConflict)
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), gitActionTimeout)
	defer cancel()
	out, err := gitInitCommand(ctx, canonical, "rev-parse", "--is-inside-work-tree").CombinedOutput()
	if err == nil {
		http.Error(w, wsi18n.T(lang, "rail.gitinit.already"), http.StatusConflict)
		return
	}
	// Only Git's explicit non-repository diagnostic permits initialization.
	// Other failures (including unsafe ownership or an invalid gitdir) fail
	// closed, rather than creating a nested repository over them.
	var exit *exec.ExitError
	notRepo := errors.As(err, &exit) && exit.ExitCode() == 128 &&
		strings.HasPrefix(string(out), "fatal: not a git repository (or any")
	if !notRepo {
		http.Error(w, gitInitError(lang, ctx, out, err), http.StatusBadGateway)
		return
	}
	out, err = gitInitCommand(ctx, canonical, "init").CombinedOutput()
	if err != nil {
		http.Error(w, gitInitError(lang, ctx, out, err), http.StatusBadGateway)
		return
	}
	// The folder's state keys equal the ones a plain folder already had, so
	// nothing moves. Drop plain/Git identities and top-level mode aliases so
	// the next resolution reports Git at once instead of after its window.
	wsstate.ForgetPlainRoot(canonical)
	// A session registered while the folder was plain has no git common dir
	// and resolves its repository through the memoized fallback, which still
	// says "none": drop it so that session finds <folder>/.git, the key the
	// dismissal is carried to.
	forgetRailFallbacks(canonical)
	d.carryPlainBootstrapDismissal(ctx, canonical)
	d.workspaces.sweep()
	d.rail.reread(path)
	d.broker.wake(railListRepoKey)
	writeJSON(w, http.StatusOK, workspaceAddAnswer{Root: path, Repo: true, Message: wsi18n.T(lang, "rail.gitinit.done", lastElem(path))})
}
