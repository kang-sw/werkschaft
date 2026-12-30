package mcp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsfspipe"
)

// The engine serializes all callbacks for one invocation, including Report.
// The collector is independent of Result and uses ws/do's existing aggregation.
type fsPipeGuard struct {
	protection  *fsProtection
	diagnostics *fsReadDiagnostics
	root        string
	redacted    bool
}

var _ wsfspipe.Guard = (*fsPipeGuard)(nil)

// RedactedGuard is an optional command-local provider used for AWK file
// opens. The engine holds its callback lock during creation and use. Policy
// and the real requested path remain shared; only diagnostic paths change.
func (g *fsPipeGuard) RedactedGuard() wsfspipe.Guard {
	copy := *g
	copy.redacted = true
	return &copy
}

func (g *fsPipeGuard) reach() *fsReadReach { return g.protection.guard.reach }

func (g *fsPipeGuard) CheckPath(path string) error {
	if r := g.reach(); r != nil {
		// Every runtime operand is explicit here. Only HideEntry emits walk
		// issues, so aggregate skips cannot displace explicit refusals.
		r.requested, r.requestedRaw = path, path
		if g.redacted {
			r.requestedRaw = ""
		}
	}
	err := g.protection.CheckPath(path)
	if err == nil && g.reach() == nil {
		// Leads/full keep the reach exemption, but raw link/.. must still
		// receive unconditional protection checks on its physical spelling.
		if real, ok := fsReadPhysicalPath(path); ok {
			err = g.protection.CheckPath(real)
		}
	}
	return g.denial(path, err)
}

func (g *fsPipeGuard) CheckOpened(file *os.File, info fs.FileInfo) (string, error) {
	if r := g.reach(); r != nil {
		r.requested, r.requestedRaw = file.Name(), file.Name()
		if g.redacted {
			r.requestedRaw = ""
		}
	}
	if err := g.protection.CheckOpened(file, info); err != nil {
		return "", g.denial(file.Name(), err)
	}
	return g.protection.OpenedPath(file), nil
}

func (g *fsPipeGuard) denial(path string, err error) error {
	if err != nil && !errors.Is(err, errFSReadConfinement) {
		// Reach refusals have already recorded their specific reason. These
		// mandatory denials must also be visible without a reach object.
		if g.redacted {
			path = ""
		}
		g.diagnostics.addPipe(g.root, path, "protection_denied")
	}
	return err
}

func (g *fsPipeGuard) HideEntry(dir, openedDir string, entry fs.DirEntry) bool {
	p := g.protection
	path := filepath.Join(dir, entry.Name())
	// Protected names are silently absent, even when openedDir differs.
	if p.cred.DeniesName(path) || p.guard.hidesEntry(path) {
		return true
	}
	if openedDir != "" {
		real := filepath.Join(openedDir, entry.Name())
		if p.cred.DeniesName(real) || p.guard.hidesEntry(real) {
			return true
		}
	}
	if entry.Type()&fs.ModeSymlink != 0 {
		real, ok := fsReadPhysicalPath(path)
		if ok && (p.cred.CheckPath(real) != nil || p.guard.checkPath(real) != nil) {
			return true
		}
		if r := g.reach(); r != nil {
			return r.check(path, real, ok, true) != nil
		}
		return false
	}
	return p.DeniesEntry(dir, openedDir, entry.Name())
}

// heap_limit is a GC-confirmed process-wide delta: unrelated daemon
// allocations can cancel an otherwise legitimate invocation.
func (g *fsPipeGuard) report(reason string) {
	g.diagnostics.addPipe(g.root, "", reason)
}
