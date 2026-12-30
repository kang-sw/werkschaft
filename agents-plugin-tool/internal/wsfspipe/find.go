package wsfspipe

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
)

func init() { registerCoreBuiltin("find", findBuiltin) }

type findOptions struct {
	roots []string
	names []string
	types []string
	depth int
	zero  bool
}

func parseFind(argv []string) (findOptions, error) {
	opts := findOptions{depth: filesDepthLimit + 1}
	at := 1
	for at < len(argv) && !strings.HasPrefix(argv[at], "-") {
		opts.roots = append(opts.roots, argv[at])
		at++
	}
	if at < len(argv) && argv[at] == "--" {
		at++
		for at < len(argv) && !strings.HasPrefix(argv[at], "-") {
			opts.roots = append(opts.roots, argv[at])
			at++
		}
	}
	if len(opts.roots) == 0 {
		opts.roots = []string{"."}
	}
	for ; at < len(argv); at++ {
		flag := argv[at]
		switch flag {
		case "-print", "-print0":
			opts.zero = flag == "-print0"
		case "-name", "-type", "-maxdepth":
			at++
			if at == len(argv) {
				return opts, errors.New("find option requires a value")
			}
			value := argv[at]
			switch flag {
			case "-name":
				if _, err := path.Match(value, ""); err != nil {
					return opts, errors.New("invalid find name pattern")
				}
				opts.names = append(opts.names, value)
			case "-type":
				if value != "f" && value != "d" && value != "l" {
					return opts, errors.New("find type must be f, d or l")
				}
				opts.types = append(opts.types, value)
			case "-maxdepth":
				n, err := boundedDecimal(value, filesDepthLimit)
				if err != nil {
					return opts, errors.New("invalid find depth")
				}
				opts.depth = n
			}
		default:
			return opts, errors.New("unsupported find option")
		}
	}
	return opts, nil
}

func (opts findOptions) matches(name string, mode fs.FileMode) bool {
	for _, pattern := range opts.names {
		if ok, _ := path.Match(pattern, name); !ok {
			return false
		}
	}
	for _, kind := range opts.types {
		if !(kind == "l" && mode&fs.ModeSymlink != 0 || kind == "d" && mode.IsDir() || kind == "f" && mode.IsRegular()) {
			return false
		}
	}
	return true
}

type findNode struct {
	path, name string
	mode       fs.FileMode
	depth      int
}

func findBuiltin(ctx context.Context, vfs VFS, _ io.Reader, out, _ io.Writer, budget Budget, argv, _ []string) (int, error) {
	if err := checkArgumentBounds(argv); err != nil {
		return 2, err
	}
	opts, err := parseFind(argv)
	if err != nil {
		return 2, err
	}
	var work filesWork
	separator := "\n"
	if opts.zero {
		separator = "\x00"
	}
	for _, root := range opts.roots {
		if err := work.charge(ctx, budget, root); err != nil {
			return 1, err
		}
		// Explicit roots follow guarded Stat semantics (find -H). Enumerated
		// symlinks retain their entry type and are never followed, even to dirs.
		info, err := vfs.Stat(root)
		if err != nil {
			return 1, err
		}
		stack := []findNode{{path: root, name: lexicalBase(root), mode: info.Mode()}}
		for len(stack) > 0 {
			if err := ctx.Err(); err != nil {
				return 1, err
			}
			node := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if opts.matches(node.name, node.mode) {
				if err := textWrite(ctx, out, node.path+separator); err != nil {
					return 1, err
				}
			}
			if !node.mode.IsDir() || node.mode&fs.ModeSymlink != 0 || node.depth >= opts.depth {
				continue
			}
			if node.depth >= filesDepthLimit {
				budget.Fail("files_depth_limit")
				return 1, errors.New("find traversal exceeds depth limit; use -maxdepth")
			}
			entries, err := vfs.ReadDir(node.path)
			if err != nil {
				return 1, err
			}
			for at := len(entries) - 1; at >= 0; at-- {
				e := entries[at]
				child, err := filesChild(node.path, e.Name)
				if err != nil {
					return 1, err
				}
				if err := work.charge(ctx, budget, child); err != nil {
					return 1, err
				}
				stack = append(stack, findNode{path: child, name: e.Name, mode: e.Type, depth: node.depth + 1})
			}
		}
	}
	return 0, nil
}
