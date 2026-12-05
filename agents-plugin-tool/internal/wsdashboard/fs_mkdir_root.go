package wsdashboard

import (
	"os"
	"path/filepath"
	"strings"
)

type pinnedMkdirRoot struct{ *os.File }

// openMkdirRoot pins every component without following symlinks or Windows
// reparse points. Even the initial absolute root is traversed by handles.
func openMkdirRoot(path string) (mkdirRoot, error) {
	volume := filepath.VolumeName(path)
	base := volume + string(filepath.Separator)
	f, err := openCompanionDirAt(nil, base)
	if err != nil {
		return nil, err
	}
	rest := strings.TrimPrefix(path, base)
	for _, name := range strings.Split(rest, string(filepath.Separator)) {
		if name == "" {
			continue
		}
		child, err := openCompanionDirAt(f, name)
		f.Close()
		if err != nil {
			return nil, err
		}
		f = child
	}
	return &pinnedMkdirRoot{f}, nil
}

// Mkdir traverses the parent through pinned, non-link directory handles and
// creates exactly one leaf relative to its final handle. No pathname lookup
// can follow a parent swapped to an outside symlink after validation.
func (r *pinnedMkdirRoot) Mkdir(rel string, _ os.FileMode) error {
	if !filepath.IsLocal(rel) || rel == "." {
		return os.ErrInvalid
	}
	parent := r.File
	var owned *os.File
	defer func() {
		if owned != nil {
			owned.Close()
		}
	}()
	parts := strings.Split(rel, string(filepath.Separator))
	for _, name := range parts[:len(parts)-1] {
		child, err := openCompanionDirAt(parent, name)
		if err != nil {
			return err
		}
		if owned != nil {
			owned.Close()
		}
		parent, owned = child, child
	}
	return mkdirCompanionAt(parent, parts[len(parts)-1])
}
