package wsdashboard

import (
	"errors"
	"os"
	"sync"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// projectProbe memoizes "does this project root still exist" for the length of
// one Refresh sweep. Hundreds of registrations share a handful of project
// roots, and every sweep stat-ed the root once per registration (ended, cold
// and re-read alike): on a scanned Windows machine each stat is a file touch.
// Only os.ErrNotExist means removed, as before; any other error keeps the row.
//
// The answer is at most one sweep old. A root removed after the sweep first
// probed it is dropped by the next sweep, the same bound the 5-minute polling
// backstop already gives every other external change.
type projectProbe struct {
	mu   sync.Mutex
	seen map[string]bool // path -> removed
}

func (p *projectProbe) removed(path string) bool {
	p.mu.Lock()
	gone, ok := p.seen[path]
	p.mu.Unlock()
	if ok {
		return gone
	}
	gone = projectStatRemoved(path)
	p.mu.Lock()
	if p.seen == nil {
		p.seen = map[string]bool{}
	}
	p.seen[path] = gone
	p.mu.Unlock()
	return gone
}

func projectStatRemoved(path string) bool {
	_, err := wsstate.Stat(path)
	return errors.Is(err, os.ErrNotExist)
}

// projectRemoved reports whether a registration's project root was removed.
// During a Refresh sweep it consults the sweep's memo; otherwise (a nudge or
// resume read outside any sweep) it stats the root.
func (x *Index) projectRemoved(path string) bool {
	if p := x.sweepProbe.Load(); p != nil {
		return p.removed(path)
	}
	return projectStatRemoved(path)
}
