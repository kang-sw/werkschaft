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
	return sourceStateUntil(root, starts, nil)
}

func stopped(stop <-chan struct{}) bool {
	select {
	case <-stop:
		return true
	default:
		return false
	}
}

func sourceStateUntil(root *Root, starts []string, stop <-chan struct{}) (string, []string) {
	return sourceStateWalk(root, starts, stop, filepath.WalkDir)
}

func sourceStateWalk(root *Root, starts []string, stop <-chan struct{}, walkDir func(string, fs.WalkDirFunc) error) (string, []string) {
	return sourceStateCollect(root, starts, stop, walkDir, nil)
}

// sourceStateCollect is sourceStateWalk that also appends every regular file
// it visits (including confined symlink targets) to files when non-nil, so
// the conflict scan reuses the fingerprint walk instead of walking again.
func sourceStateCollect(root *Root, starts []string, stop <-chan struct{}, walkDir func(string, fs.WalkDirFunc) error, files *[]fileMeta) (string, []string) {
	var state strings.Builder
	var links []string
	seen := make(map[string]bool)
	var walk func(string)
	walk = func(start string) {
		if stopped(stop) || seen[start] {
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
		err = walkDir(start, func(path string, entry fs.DirEntry, err error) error {
			if stopped(stop) {
				return fs.SkipAll
			}
			if err != nil {
				fmt.Fprintf(&state, "%s:%v;", path, err)
				return nil
			}
			if stopped(stop) {
				return fs.SkipAll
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
				if files != nil && info.Mode().IsRegular() {
					*files = append(*files, fileMeta{path: path, mtimeNs: info.ModTime().UnixNano(), size: info.Size(), mode: uint32(info.Mode())})
				}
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
