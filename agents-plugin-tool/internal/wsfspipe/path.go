package wsfspipe

import (
	"context"
	"errors"
	"io"
	"strings"
)

func init() {
	registerCoreBuiltin("basename", basenameBuiltin)
	registerCoreBuiltin("dirname", dirnameBuiltin)
}

// Lexical POSIX paths do not clean link/.. or interpret Unix backslashes.
func lexicalBase(name string) string {
	if name == "" {
		return ""
	}
	name = strings.TrimRight(name, "/")
	if name == "" {
		return "/"
	}
	return name[strings.LastIndexByte(name, '/')+1:]
}

func lexicalDir(name string) string {
	name = strings.TrimRight(name, "/")
	if name == "" {
		return "/"
	}
	at := strings.LastIndexByte(name, '/')
	if at < 0 {
		return "."
	}
	name = strings.TrimRight(name[:at], "/")
	if name == "" {
		return "/"
	}
	return name
}

func basenameBuiltin(ctx context.Context, _ VFS, _ io.Reader, out, _ io.Writer, _ Budget, argv, _ []string) (int, error) {
	if err := checkArgumentBounds(argv); err != nil {
		return 2, err
	}
	flags, names, err := textOptions(argv[1:], "az", "s")
	if err != nil {
		return 2, err
	}
	multiple, suffix, separator := false, "", "\n"
	for _, flag := range flags {
		switch flag.flag {
		case 'a':
			multiple = true
		case 's':
			multiple, suffix = true, flag.value
		case 'z':
			separator = "\x00"
		}
	}
	if len(names) == 0 || !multiple && len(names) > 2 {
		return 2, errors.New("basename requires a name and optional suffix")
	}
	if !multiple && len(names) == 2 {
		suffix, names = names[1], names[:1]
	}
	for _, name := range names {
		base := lexicalBase(name)
		if base != suffix {
			base = strings.TrimSuffix(base, suffix)
		}
		if err := textWrite(ctx, out, base+separator); err != nil {
			return 1, err
		}
	}
	return 0, nil
}

func dirnameBuiltin(ctx context.Context, _ VFS, _ io.Reader, out, _ io.Writer, _ Budget, argv, _ []string) (int, error) {
	if err := checkArgumentBounds(argv); err != nil {
		return 2, err
	}
	flags, names, err := textOptions(argv[1:], "z", "")
	if err != nil {
		return 2, err
	}
	if len(names) == 0 {
		return 2, errors.New("dirname requires a name")
	}
	separator := "\n"
	if len(flags) > 0 {
		separator = "\x00"
	}
	for _, name := range names {
		dir := "."
		if name != "" {
			dir = lexicalDir(name)
		}
		if err := textWrite(ctx, out, dir+separator); err != nil {
			return 1, err
		}
	}
	return 0, nil
}
