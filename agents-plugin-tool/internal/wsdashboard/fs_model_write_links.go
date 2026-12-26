package wsdashboard

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wscred"
)

const (
	// modelLinkWalkBudget bounds the directory entries one write operation
	// inspects to prove a multiply linked destination is no protected cache
	// or daemon state file. A cache larger than this refuses such writes.
	modelLinkWalkBudget = 65536
	// modelLinkWalkDepth bounds the directory nesting of that walk.
	modelLinkWalkDepth = 32
)

// modelLinkVerdict memoizes one destination's walk for the operation.
type modelLinkVerdict struct {
	info os.FileInfo
	err  error
}

// checkLinked proves that a regular destination with another directory entry
// is not also a file under a protected root. Only that rare case of a full
// write, which truncates the shared file in place, pays for the walk; a
// single-link destination or a scoped replacement never reaches it.
func (g *modelCacheGuard) checkLinked(target os.FileInfo) error {
	for _, verdict := range g.links {
		if os.SameFile(verdict.info, target) {
			return verdict.err
		}
	}
	err := g.walkLinks(target)
	g.links = append(g.links, modelLinkVerdict{info: target, err: err})
	return err
}

func (g *modelCacheGuard) walkLinks(target os.FileInfo) error {
	if err := g.load(); err != nil {
		return err
	}
	w := modelLinkWalk{target: target, budget: g.walkBudget}
	if w.budget <= 0 {
		w.budget = modelLinkWalkBudget
	}
	// State directories first: one that is a link out of its cache is walked
	// at its target, and the cache walks then skip it.
	for _, state := range []bool{true, false} {
		// The caller may write its own scratch folder anyway. Counting it
		// walked only after the state directories skips it under whichever
		// cache spelling reaches it, but never skips a state directory.
		if !state && g.scratch != "" && g.scratchIntact() {
			if info, err := os.Lstat(g.scratch); err == nil && info.IsDir() {
				w.walked = append(w.walked, info)
			}
		}
		for _, root := range g.roots {
			if root.state != state || root.info == nil || sameDeniedFile(root.info, w.walked) {
				continue
			}
			w.walked = append(w.walked, root.info)
			if err := w.dir(root.path, state, "", 0); err != nil {
				return err
			}
		}
	}
	return nil
}

// modelLinkWalk visits only real directories below the protected roots:
// symbolic links and reparse points are neither followed nor compared, and a
// directory already walked, or the exempt scratch folder, is skipped.
type modelLinkWalk struct {
	target os.FileInfo
	budget int
	walked []os.FileInfo
}

func (w *modelLinkWalk) dir(dir string, state bool, area string, depth int) error {
	if depth >= modelLinkWalkDepth {
		return modelLinkUnproven("directory depth limit reached")
	}
	directory, err := os.Open(dir)
	if err != nil {
		return modelLinkUnproven(err.Error())
	}
	defer directory.Close()
	for {
		entries, readErr := directory.ReadDir(128)
		for _, entry := range entries {
			if w.budget--; w.budget < 0 {
				return modelLinkUnproven("entry budget exhausted")
			}
			name := filepath.Join(dir, entry.Name())
			if entry.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
				continue
			}
			info, err := entry.Info()
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return modelLinkUnproven(err.Error())
			}
			if wscred.CredentialNameIsLink(info) || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
				continue
			}
			sub := area
			if depth == 0 {
				sub = entry.Name()
			}
			switch {
			case info.Mode().IsRegular():
				if os.SameFile(info, w.target) {
					if state {
						return errModelDaemonState
					}
					return modelCacheAreaError(sub)
				}
			case info.IsDir() && !sameDeniedFile(info, w.walked):
				if err := w.dir(name, state, sub, depth+1); err != nil {
					return err
				}
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return modelLinkUnproven(readErr.Error())
		}
	}
}

func modelLinkUnproven(reason string) error {
	return fmt.Errorf("%w: the destination has another hard link, and it could not be proven to lie outside the protected ws cache (%s). Copy the file to break the hard link, then write it again", errModelDaemonState, reason)
}
