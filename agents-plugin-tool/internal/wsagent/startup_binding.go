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
	resolved := map[string]bool{}
	s := &startupBindingScan{r: r}
	s.canonical = memoizeStartupPath(func(path string) string {
		canonical := canonicalWorktreePath(path)
		key := releaseKey(canonical)
		if canonical != "" && !resolved[key] {
			resolved[key] = true
			phase.Count("binding_paths", 1)
		}
		return canonical
	})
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
	root, cwd := s.canonical(rec.Root), s.canonical(rec.workDir())
	var checkouts []string
	if releaseBound(rec) {
		checkouts = bindingCheckoutsWith(root, cwd, s.checkouts)
	}
	binding := resolvedAgentBinding{root: root, cwd: cwd, checkouts: checkouts, released: s.r.releasedBy(rec, checkouts, s.release)}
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
