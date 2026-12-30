package wsfspipe

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
)

// Width is bounded before stock Format builds a string. Precision and dynamic
// width, floating point, time and recursive %b formats are outside this subset.
func checkFormat(format string) error {
	if len(format) > maxWordBytes {
		return errors.New("printf format exceeds limit")
	}
	for at := 0; at < len(format); at++ {
		switch format[at] {
		case '\\':
			at++
			if at == len(format) {
				return errors.New("incomplete printf escape")
			}
			// Stock formatInto's escape scanner assumes enough remaining
			// bytes. Accept only the fixed, single-character escape subset.
			if !strings.ContainsRune("abefnrtv\\'\"?", rune(format[at])) {
				return errors.New("unsupported printf escape")
			}
		case '%':
			at++
			if at == len(format) {
				return errors.New("incomplete printf format")
			}
			if format[at] == '%' {
				continue
			}
			if strings.ContainsRune("+- ", rune(format[at])) {
				at++
			}
			start := at
			for at < len(format) && format[at] >= '0' && format[at] <= '9' {
				at++
			}
			if at > start {
				if _, err := boundedDecimal(format[start:at], 1024); err != nil {
					return errors.New("printf width exceeds limit")
				}
			}
			if at == len(format) || !strings.ContainsRune("sdiuoxc", rune(format[at])) {
				return errors.New("unsupported printf format")
			}
		}
	}
	return nil
}

func checkStockArgs(argv []string) error {
	switch argv[0] {
	case "printf":
		if len(argv) < 2 {
			return errors.New("printf requires a format")
		}
		return checkPrintfArgs(argv)
	case "echo":
		for _, arg := range argv[1:] {
			if arg == "-e" {
				return errors.New("echo escape expansion is unsupported; use printf")
			}
			if arg != "-n" && arg != "-E" {
				break
			}
		}
	}
	return nil
}

func runPlumbing(ctx context.Context, vfs VFS, stdout, stderr io.Writer, argv, env []string) (VFS, int, error) {
	switch argv[0] {
	case "echo", "printf", "true", "false":
		status, err := runStock(ctx, vfs, stdout, stderr, argv, env)
		return vfs, status, err
	case "pwd":
		if len(argv) != 1 {
			return vfs, 2, errors.New("pwd does not accept options")
		}
		_, err := io.WriteString(stdout, vfs.Dir()+"\n")
		if err != nil {
			return vfs, 1, err
		}
		return vfs, 0, nil
	case "cd":
		if len(argv) != 2 || argv[1] == "" || argv[1] == "-" {
			return vfs, 2, errors.New("cd requires one directory")
		}
		next, err := changeDir(vfs, argv[1])
		if err != nil {
			return vfs, 1, err
		}
		return next, 0, nil
	case "test", "[":
		args, err := testArguments(argv)
		if err != nil {
			return vfs, 2, err
		}
		ok, err := testValue(vfs, args, false, 0)
		if err != nil {
			return vfs, 2, err
		}
		if ok {
			return vfs, 0, nil
		}
		return vfs, 1, nil
	}
	return vfs, 2, errors.New("unsupported pipeline plumbing")
}

func testArguments(argv []string) ([]string, error) {
	args := argv[1:]
	if argv[0] == "[" {
		if len(args) == 0 || args[len(args)-1] != "]" {
			return nil, errors.New("missing closing test bracket")
		}
		args = args[:len(args)-1]
	}
	return args, nil
}

// Access predicates describe VFS capabilities, never host UID/unix.Access:
// readable objects have passed guarded open, writes are unavailable, and regular
// executable bits are metadata only. Directories support virtual traversal.
func testValue(vfs VFS, args []string, validate bool, depth int) (bool, error) {
	if depth > maxASTDepth {
		return false, errors.New("test exceeds depth limit")
	}
	if len(args) > 1 && args[0] == "!" {
		value, err := testValue(vfs, args[1:], validate, depth+1)
		return !value, err
	}
	switch len(args) {
	case 0:
		return false, nil
	case 1:
		return args[0] != "", nil
	case 2:
		switch args[0] {
		case "-n":
			return args[1] != "", nil
		case "-z":
			return args[1] == "", nil
		case "-e", "-f", "-d", "-s", "-r", "-w", "-x":
			if validate {
				return false, nil
			}
			info, err := vfs.Stat(args[1])
			if err != nil {
				// Missing files are a false predicate. Guard refusals remain
				// sticky and cannot be converted into success by ! or ||.
				if errors.Is(err, errGuardDenied) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return false, err
				}
				return false, nil
			}
			switch args[0] {
			case "-e", "-r":
				return true, nil
			case "-f":
				return info.Mode().IsRegular(), nil
			case "-d":
				return info.IsDir(), nil
			case "-s":
				return info.Size() > 0, nil
			case "-w":
				return false, nil
			case "-x":
				return info.IsDir() || info.Mode().Perm()&0o111 != 0, nil
			}
		}
	case 3:
		switch args[1] {
		case "=", "==":
			return args[0] == args[2], nil
		case "!=":
			return args[0] != args[2], nil
		case "<":
			return args[0] < args[2], nil
		case ">":
			return args[0] > args[2], nil
		case "-eq", "-ne", "-lt", "-le", "-gt", "-ge":
			a, errA := strconv.ParseInt(args[0], 10, 64)
			b, errB := strconv.ParseInt(args[2], 10, 64)
			if errA != nil || errB != nil {
				return false, errors.New("test requires bounded integers")
			}
			switch args[1] {
			case "-eq":
				return a == b, nil
			case "-ne":
				return a != b, nil
			case "-lt":
				return a < b, nil
			case "-le":
				return a <= b, nil
			case "-gt":
				return a > b, nil
			case "-ge":
				return a >= b, nil
			}
		}
	}
	return false, errors.New("unsupported test expression")
}

func copyPipe(ctx context.Context, dst io.Writer, src io.Reader) error {
	var buf [32 << 10]byte
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := src.Read(buf[:])
		if n > 0 {
			written, writeErr := dst.Write(buf[:n])
			if writeErr != nil {
				return writeErr
			}
			if written != n {
				return io.ErrShortWrite
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func checkPrintfArgs(argv []string) error {
	format := argv[1]
	if err := checkFormat(format); err != nil {
		return err
	}
	conversions, widths := 0, 0
	for at := 0; at < len(format); at++ {
		if format[at] == '\\' {
			at++
			continue
		}
		if format[at] != '%' {
			continue
		}
		at++
		if format[at] == '%' {
			continue
		}
		if strings.ContainsRune("+- ", rune(format[at])) {
			at++
		}
		start := at
		for format[at] >= '0' && format[at] <= '9' {
			at++
		}
		if at > start {
			width, _ := boundedDecimal(format[start:at], 1024)
			widths += width
		}
		conversions++
	}
	repetitions := 1
	if conversions > 0 && len(argv) > 2 {
		repetitions = (len(argv) - 2 + conversions - 1) / conversions
	}
	// This bounds work even though stock printf does not stop its repeat loop
	// on a failed Write. Numeric conversions use at most 64 bytes each, and
	// string arguments together contribute at most the expanded argv budget.
	estimated := (len(format)+widths)*repetitions + 64*max(conversions, len(argv)-2)
	for _, arg := range argv[2:] {
		estimated += len(arg)
	}
	if estimated > maxExpandedBytes {
		return errors.New("printf repeated output exceeds work limit")
	}
	return nil
}
