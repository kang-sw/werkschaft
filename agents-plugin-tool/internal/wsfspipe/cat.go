package wsfspipe

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

func catBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	number, nonblank, squeeze := false, false, false
	at := 1
	for at < len(argv) && strings.HasPrefix(argv[at], "-") && argv[at] != "-" {
		arg := argv[at]
		at++
		if arg == "--" {
			break
		}
		for _, flag := range arg[1:] {
			switch flag {
			case 'u': // reads/writes already stream without an output buffer
			case 'n':
				number = true
			case 'b':
				number, nonblank = true, true
			case 's':
				squeeze = true
			default:
				return 2, errors.New("unsupported cat option")
			}
		}
	}
	paths := argv[at:]
	if len(paths) == 0 {
		paths = []string{"-"}
	}
	line, lineStart, blankRun := uint64(1), true, 0
	consume := func(src io.Reader) error {
		if !number && !squeeze {
			return copyPipe(ctx, stdout, src)
		}
		reader := bufio.NewReaderSize(src, 32<<10)
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			fragment, err := reader.ReadSlice('\n')
			if len(fragment) > 0 {
				blank := lineStart && len(fragment) == 1 && fragment[0] == '\n'
				if blank {
					blankRun++
				} else if lineStart {
					blankRun = 0
				}
				if !squeeze || !blank || blankRun <= 1 {
					if number && lineStart && (!nonblank || !blank) {
						if _, writeErr := fmt.Fprintf(stdout, "%6d\t", line); writeErr != nil {
							return writeErr
						}
						line++
					}
					n, writeErr := stdout.Write(fragment)
					if writeErr != nil {
						return writeErr
					}
					if n != len(fragment) {
						return io.ErrShortWrite
					}
				}
				lineStart = fragment[len(fragment)-1] == '\n'
			}
			if err == io.EOF {
				return nil
			}
			if err != nil && err != bufio.ErrBufferFull {
				return err
			}
		}
	}
	status := 0
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return 1, err
		}
		if path == "-" {
			if err := consume(stdin); err != nil {
				return 1, err
			}
			continue
		}
		file, err := vfs.Open(path)
		if err != nil {
			commandError(stderr, "cat", err)
			status = 1
			continue
		}
		err = consume(file)
		closeErr := file.Close()
		if err != nil {
			return 1, err
		}
		if closeErr != nil {
			return 1, closeErr
		}
	}
	return status, nil
}
