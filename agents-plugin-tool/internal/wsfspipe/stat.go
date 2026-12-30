package wsfspipe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
)

func init() { registerCoreBuiltin("stat", statBuiltin) }

func statBuiltin(ctx context.Context, vfs VFS, _ io.Reader, out, _ io.Writer, budget Budget, argv, _ []string) (int, error) {
	if err := checkArgumentBounds(argv); err != nil {
		return 2, err
	}
	format, custom, at := "", false, 1
	for at < len(argv) {
		arg := argv[at]
		if arg == "--" {
			at++
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			break
		}
		switch {
		case arg == "-L": // Stat always verifies the opened target through VFS.
		case arg == "-c" || arg == "--format":
			at++
			if at == len(argv) {
				return 2, errors.New("stat format requires a value")
			}
			format, custom = argv[at], true
		case strings.HasPrefix(arg, "--format="):
			format, custom = strings.TrimPrefix(arg, "--format="), true
		case strings.HasPrefix(arg, "-c"):
			format, custom = arg[2:], true
		default:
			return 2, errors.New("unsupported stat option")
		}
		at++
	}
	if at == len(argv) {
		return 2, errors.New("stat requires a path")
	}
	if custom {
		if _, err := statFormat(format, "", nil); err != nil {
			return 2, err
		}
	}
	var work filesWork
	for _, name := range argv[at:] {
		if err := work.charge(ctx, budget, name); err != nil {
			return 1, err
		}
		info, err := vfs.Stat(name)
		if err != nil {
			return 1, err
		}
		var result string
		if custom {
			result, err = statFormat(format, name, info)
		} else {
			result = fmt.Sprintf("  File: %s\n  Size: %d\tType: %s\n  Mode: %s", name, info.Size(), filesType(info.Mode()), info.Mode().String())
		}
		if err != nil {
			return 1, err
		}
		if err := textWrite(ctx, out, result+"\n"); err != nil {
			return 1, err
		}
	}
	return 0, nil
}

// nil info validates the format before any filesystem access. Formatting work
// is capped while building, including repeated %n expansions of a long path.
func statFormat(format, name string, info fs.FileInfo) (string, error) {
	var result strings.Builder
	for at := 0; at < len(format); at++ {
		value := format[at : at+1]
		if format[at] == '%' {
			at++
			if at == len(format) || !strings.ContainsRune("%nsFaAY", rune(format[at])) {
				return "", errors.New("unsupported stat format; use %n %s %F %a %A %Y or %%")
			}
			value = ""
			if info != nil {
				switch format[at] {
				case '%':
					value = "%"
				case 'n':
					value = name
				case 's':
					value = strconv.FormatInt(info.Size(), 10)
				case 'F':
					value = filesType(info.Mode())
				case 'a':
					value = strconv.FormatUint(uint64(info.Mode().Perm()), 8)
				case 'A':
					value = info.Mode().String()
				case 'Y':
					value = strconv.FormatInt(info.ModTime().Unix(), 10)
				}
			}
		}
		if len(value) > maxExpandedBytes-result.Len() {
			return "", errors.New("stat output exceeds work limit")
		}
		result.WriteString(value)
	}
	return result.String(), nil
}
