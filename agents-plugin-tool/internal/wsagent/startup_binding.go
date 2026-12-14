package wsagent

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// startupBindingScan freezes path evidence only for this restore scan. It is
// never stored on Runner or a conversation: a later cold wake must see releases
// and removals that happened after startup, including previously absent markers.
// Release timestamps are cached; the binding-time comparison remains per record.
type startupBindingScan struct {
	r         *Runner
	canonical func(string) string
	// resolve is canonical with whether EvalSymlinks resolved the path; it
	// shares canonical's memo.
	resolve   func(string) (string, bool)
	checkouts func(string) []string
	release   func(string) checkoutRelease
	gone      func(string) bool
	removed   func(string) bool
	refusal   func(string) *admissionRefusal
	retained  func(string) bool
}

func memoizeStartupPath[T any](read func(string) T) func(string) T {
	values := map[string]T{}
	return func(path string) T {
		key := strings.TrimSpace(path)
		if key != "" {
			key = filepath.Clean(key)
		}
		key = releaseKey(key)
		if value, ok := values[key]; ok {
			return value
		}
		value := read(path)
		values[key] = value
		return value
	}
}

func newStartupBindingScan(r *Runner, phase wsstate.StartupPhase) *startupBindingScan {
	type resolution struct {
		path     string
		resolved bool
	}
	counted := map[string]bool{}
	s := &startupBindingScan{r: r}
	resolve := memoizeStartupPath(func(path string) resolution {
		canonical, ok := resolveWorktreePath(path)
		key := releaseKey(canonical)
		if canonical != "" && !counted[key] {
			counted[key] = true
			phase.Count("binding_paths", 1)
		}
		return resolution{path: canonical, resolved: ok}
	})
	s.resolve = func(path string) (string, bool) {
		res := resolve(path)
		return res.path, res.resolved
	}
	s.canonical = func(path string) string { return resolve(path).path }
	s.checkouts = memoizeStartupPath(wsgit.ContainingCheckouts)
	s.release = memoizeStartupPath(r.readCheckoutRelease)
	s.gone = memoizeStartupPath(wsgit.CheckoutRegistrationGone)
	s.removed = memoizeStartupPath(removedDir)
	s.refusal = memoizeStartupPath(func(checkout string) *admissionRefusal {
		if _, err := wsstate.Lstat(checkout); os.IsNotExist(err) || s.gone(checkout) {
			return checkoutGoneRefusal(checkout)
		}
		return checkoutReleasedRefusal(checkout)
	})
	s.retained = memoizeStartupPath(func(checkout string) bool {
		info, err := wsstate.Stat(checkout)
		return !os.IsNotExist(err) && (err != nil || info.IsDir())
	})
	return s
}

func (s *startupBindingScan) resolveAgentBinding(rec Record) resolvedAgentBinding {
	binding := resolveBindingPaths(rec, s.resolve)
	root, cwd := binding.root, binding.cwd
	var checkouts []string
	if releaseBound(rec) {
		checkouts = bindingCheckoutsWith(root, cwd, s.checkouts)
	}
	binding.checkouts, binding.released = checkouts, s.r.releasedBy(rec, checkouts, s.release)
	if binding.released == "" {
		binding.gone = goneBindingWith(rec, root, cwd, checkouts, s.gone, s.removed)
	}
	return binding
}

func (s *startupBindingScan) deadBindingRefusal(rec Record, checkout string) *admissionRefusal {
	if checkout != "" {
		return s.refusal(checkout)
	}
	return s.r.deadBindingRefusal(rec, checkout)
}
