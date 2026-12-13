package wsfs

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func strictlyWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	return err == nil && rel != "." && within(root, target)
}

// CheckScratchBoundary reports an error when any existing component of
// boundary below the canonical cache root base is a link, reparse point or
// non-directory. Missing trailing components are fine.
func CheckScratchBoundary(base, boundary string) error {
	return checkScratchBoundary(base, boundary)
}

// Inspect only the lexical boundary below the canonical cache root. Never
// resolve a boundary link: its target cannot redefine the admitted folder.
func checkScratchBoundary(base, boundary string) error {
	rel, err := filepath.Rel(filepath.Clean(base), boundary)
	if err != nil {
		return err
	}
	cur := filepath.Clean(base)
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 || !info.IsDir() || scratchReparsePoint(info) {
			return fmt.Errorf("scratch boundary component %s is not an ordinary directory", cur)
		}
	}
	return nil
}
