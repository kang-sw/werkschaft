package wsfspipe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Streaming commands count bytes without retaining them. Record-oriented
// commands additionally bound line size, retained bytes, and record metadata.
const (
	textLineLimit   = 4 << 20
	textRecordLimit = 65536
	textRetainLimit = MaxInput
)

func textLimit(b Budget, code string) error {
	b.Fail(code)
	return fmt.Errorf("text resource limit: %s", code)
}

type textReader struct {
	ctx         context.Context
	src         io.Reader
	budget      Budget
	read, empty int
}

func (r *textReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	if r.read == MaxInput {
		var probe [1]byte
		n, err := r.src.Read(probe[:])
		if n > 0 {
			return 0, textLimit(r.budget, "text_input_limit")
		}
		return n, err
	}
	if len(p) > MaxInput-r.read {
		p = p[:MaxInput-r.read]
	}
	n, err := r.src.Read(p)
	r.read += n
	if n == 0 && err == nil {
		r.empty++
		if r.empty >= 100 {
			return 0, io.ErrNoProgress
		}
	} else {
		r.empty = 0
	}
	return n, err
}

func textWrite(ctx context.Context, out io.Writer, s string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n, err := io.WriteString(out, s)
	if err == nil && n != len(s) {
		err = io.ErrShortWrite
	}
	return err
}

func textInputs(ctx context.Context, vfs VFS, stdin io.Reader, budget Budget, paths []string, consume func(string, io.Reader) error) (int, error) {
	if len(paths) == 0 {
		paths = []string{"-"}
	}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return 1, err
		}
		src := stdin
		var file io.ReadCloser
		if path != "-" {
			var err error
			file, err = vfs.Open(path)
			if err != nil {
				return 1, err
			}
			src = file
		}
		err := consume(path, &textReader{ctx: ctx, src: src, budget: budget})
		if file != nil {
			closeErr := file.Close()
			if err == nil {
				err = closeErr
			}
		}
		if err != nil {
			return 1, err
		}
	}
	return 0, nil
}

type textOption struct {
	flag  byte
	value string
}

// Options stop at the first operand, as in POSIX utility syntax. -- admits
// operands beginning with a dash; short options can be bundled or attached.
func textOptions(args []string, flags, values string) ([]textOption, []string, error) {
	var opts []textOption
	for at := 0; at < len(args); at++ {
		arg := args[at]
		if arg == "--" {
			return opts, args[at+1:], nil
		}
		if len(arg) < 2 || arg[0] != '-' {
			return opts, args[at:], nil
		}
		for i := 1; i < len(arg); i++ {
			f := arg[i]
			if !strings.ContainsRune(flags+values, rune(f)) {
				return nil, nil, errors.New("unsupported text option")
			}
			opt := textOption{flag: f}
			if strings.ContainsRune(values, rune(f)) {
				if i+1 < len(arg) {
					opt.value = arg[i+1:]
				} else {
					at++
					if at == len(args) {
						return nil, nil, errors.New("text option requires an argument")
					}
					opt.value = args[at]
				}
				i = len(arg)
			}
			if len(opts) >= 4096 {
				return nil, nil, errors.New("text option count exceeds limit")
			}
			opts = append(opts, opt)
		}
	}
	return opts, nil, nil
}

func textWriteBytes(ctx context.Context, out io.Writer, data []byte) error {
	for len(data) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		piece := data[:min(len(data), 32<<10)]
		n, err := out.Write(piece)
		if err != nil {
			return err
		}
		if n != len(piece) {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return ctx.Err()
}
