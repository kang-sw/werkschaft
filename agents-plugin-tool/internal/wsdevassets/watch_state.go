package wsdevassets

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func assetPaths(root *Root) []string {
	paths := make([]string, 0, len(AssetDirs))
	for _, dir := range AssetDirs {
		paths = append(paths, filepath.Join(root.real, dir))
	}
	return paths
}

// sourceState fingerprints metadata, following only confined symlink targets.
// Native watchers cover ordinary asset trees; their linked targets can live
// elsewhere under the source root. Remember link paths (including broken ones)
// so a later repair, retarget, or target edit is detected without request I/O.
func sourceState(root *Root, starts []string) (string, []string) {
	var state strings.Builder
	var links []string
	seen := make(map[string]bool)
	var walk func(string)
	walk = func(start string) {
		if seen[start] {
			return
		}
		seen[start] = true
		wsstate.CountFileIO("eval_symlinks")
		real, err := filepath.EvalSymlinks(start)
		if err != nil || !within(root.real, real) {
			fmt.Fprintf(&state, "%s:%s:%v;", start, real, err)
			return
		}
		wsstate.CountFileIO("walk_dir")
		err = filepath.WalkDir(start, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				fmt.Fprintf(&state, "%s:%v;", path, err)
				return nil
			}
			wsstate.CountFileIO("stat")
			info, err := entry.Info()
			if err != nil {
				fmt.Fprintf(&state, "%s:%v;", path, err)
				return nil
			}
			if info.IsDir() {
				// NTFS may finish directory timestamps after a copy's handles
				// close. Names/modes and child metadata describe source changes;
				// a directory timestamp alone changes no compiled asset.
				fmt.Fprintf(&state, "%s:%d;", path, info.Mode())
			} else {
				fmt.Fprintf(&state, "%s:%d:%d:%d;", path, info.ModTime().UnixNano(), info.Size(), info.Mode())
			}
			if info.Mode()&fs.ModeSymlink != 0 {
				links = append(links, path)
				wsstate.CountFileIO("eval_symlinks")
				target, err := filepath.EvalSymlinks(path)
				fmt.Fprintf(&state, "%s:%v;", target, err)
				if err == nil && within(root.real, target) {
					walk(target)
				}
			}
			return nil
		})
		fmt.Fprintf(&state, "%s:%v;", start, err)
	}
	for _, start := range starts {
		walk(start)
	}
	return state.String(), links
}
