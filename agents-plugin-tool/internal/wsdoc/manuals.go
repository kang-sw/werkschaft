package wsdoc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// errNotManualsDir is ManualsList's error for an ai-docs/manuals that exists
// but is not a directory.
var errNotManualsDir = errors.New("not a directory")

// ManualInfo is one entry under ai-docs/manuals/: a flat, one-line-schema doc
// tier. Unlike MentalModelInfo it carries no domain/sources/spec_refs — the
// manuals schema is deliberately just `summary:`, no applicability predicate.
type ManualInfo struct {
	Path    string `json:"path"`
	Summary string `json:"summary,omitempty"`
}

// ManualsList walks ai-docs/manuals/ (flat glob, no nested subdirectories per
// the ticket's literal `ai-docs/manuals/*.md` wording) and returns one
// ManualInfo per .md file, sorted by path. A manual with no `summary:`
// frontmatter line is still returned with Summary == "" — callers must report
// it, not drop it. Lead announcements and child instruction snapshots render
// these entries without including manual bodies.
//
// Unlike scanMentalModels, a missing ai-docs/manuals/ directory is not an
// error: it returns (nil, nil), the expected steady state until Phase 2
// migrates content into this tier.
func ManualsList(root string) ([]ManualInfo, error) {
	manualRoot := filepath.Join(root, "ai-docs", "manuals")
	// Only a missing path is the empty steady state. os.ReadDir's answer for a
	// non-directory differs by platform (on Windows a regular file read as a
	// directory has come back empty, or as not-exist, instead of ENOTDIR), so
	// the opened handle is checked: a file at ai-docs/manuals is an error.
	// The handle's Stat adds no path lookup to os.ReadDir's open and read.
	dir, err := os.Open(manualRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer dir.Close()
	if info, err := dir.Stat(); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, &fs.PathError{Op: "readdir", Path: manualRoot, Err: errNotManualsDir}
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}

	out := []ManualInfo{}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".md" {
			continue
		}
		path := filepath.Join(manualRoot, entry.Name())
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil, err
		}
		fm := frontmatter(path)
		summary, _ := fm["summary"].(string)
		out = append(out, ManualInfo{
			Path:    filepath.ToSlash(rel),
			Summary: summary,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}
