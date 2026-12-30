package wsfspipe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
)

func init() { registerCoreBuiltin("ls", lsBuiltin) }

func lsBuiltin(ctx context.Context, vfs VFS, _ io.Reader, out, _ io.Writer, budget Budget, argv, _ []string) (int, error) {
	if err := checkArgumentBounds(argv); err != nil {
		return 2, err
	}
	all, long, directory := false, false, false
	flags, paths, err := textOptions(argv[1:], "al1dA", "")
	if err != nil {
		return 2, err
	}
	for _, flag := range flags {
		switch flag.flag {
		case 'a', 'A':
			all = true // VFS never synthesizes . or .. outside its visibility policy.
		case 'l':
			long = true
		case '1':
			// Output already uses one entry per line.
		case 'd':
			directory = true
		}
	}
	if len(paths) == 0 {
		paths = []string{"."}
	}
	var work filesWork
	for index, name := range paths {
		if err := work.charge(ctx, budget, name); err != nil {
			return 1, err
		}
		info, err := vfs.Stat(name)
		if err != nil {
			return 1, err
		}
		if !info.IsDir() || directory {
			if err := lsWrite(ctx, out, name, info.Mode(), info.Size(), long); err != nil {
				return 1, err
			}
			continue
		}
		if len(paths) > 1 {
			prefix := ""
			if index > 0 {
				prefix = "\n"
			}
			if err := textWrite(ctx, out, prefix+name+":\n"); err != nil {
				return 1, err
			}
		}
		entries, err := vfs.ReadDir(name)
		if err != nil {
			return 1, err
		}
		for _, entry := range entries {
			child, err := filesChild(name, entry.Name)
			if err != nil {
				return 1, err
			}
			if err := work.charge(ctx, budget, child); err != nil {
				return 1, err
			}
			if !all && strings.HasPrefix(entry.Name, ".") {
				continue
			}
			mode, size := entry.Type, int64(-1)
			// Entry metadata does not expose a link's target. Do not dereference
			// links just to produce a long listing; '-' denotes unavailable size.
			if long && mode&fs.ModeSymlink == 0 {
				info, err := vfs.Stat(child)
				if err != nil {
					return 1, err
				}
				mode, size = info.Mode(), info.Size()
			}
			if err := lsWrite(ctx, out, entry.Name, mode, size, long); err != nil {
				return 1, err
			}
		}
	}
	return 0, nil
}

func lsWrite(ctx context.Context, out io.Writer, name string, mode fs.FileMode, size int64, long bool) error {
	if strings.IndexByte(name, 0) >= 0 {
		return errors.New("invalid file name")
	}
	if long {
		if size < 0 {
			return textWrite(ctx, out, fmt.Sprintf("%s - %s\n", mode.String(), name))
		}
		return textWrite(ctx, out, fmt.Sprintf("%s %d %s\n", mode.String(), size, name))
	}
	return textWrite(ctx, out, name+"\n")
}
