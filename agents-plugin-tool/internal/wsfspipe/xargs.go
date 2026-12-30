package wsfspipe

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
)

func init() { registerCoreBuiltin("xargs", xargsBuiltin) }

func xargsBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, out, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	if err := checkArgumentBounds(argv); err != nil {
		return 2, err
	}
	opts, err := parseXargs(argv)
	if err != nil {
		return 2, err
	}
	table, ok := ctx.Value(commandTableKey{}).(commandTable)
	if !ok || ctx.Value(literalDispatchKey{}) != nil || opts.Args[0] == "xargs" || opts.Args[0] == "cd" || !table.accepts(opts.Args[0]) {
		return 2, errors.New("unsupported literal xargs target")
	}
	if opts.Args[0] == "printf" {
		if len(opts.Args) < 2 {
			return 2, errors.New("xargs printf requires a fixed format")
		}
		if err := checkFormat(opts.Args[1]); err != nil {
			return 2, err
		}
	}
	fixedBytes := 0
	for _, arg := range opts.Args {
		fixedBytes += len(arg)
	}
	maxArgs := min(opts.MaxArgs, maxArguments-len(opts.Args))
	if maxArgs < 1 {
		return 2, errors.New("xargs fixed arguments leave no input capacity")
	}
	reader := xargsReader{ctx: ctx, reader: bufio.NewReaderSize(&textReader{ctx: ctx, src: stdin, budget: budget}, 32<<10), zero: opts.Zero}
	var batch []string
	batchBytes, runs, status := fixedBytes, 0, 0
	run := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if runs >= maxArguments {
			budget.Fail("xargs_invocation_limit")
			return errors.New("xargs invocation count exceeds limit")
		}
		runs++
		args := append(append([]string(nil), opts.Args...), batch...)
		// Child commands receive EOF; they can never consume tokenizer input.
		code, err := dispatchLiteral(ctx, vfs, strings.NewReader(""), out, stderr, budget, args, env)
		status = max(status, code)
		batch, batchBytes = nil, fixedBytes
		return err
	}
	for {
		arg, err := reader.next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 1, err
		}
		if len(arg) > maxExpandedBytes-fixedBytes {
			return 1, errors.New("xargs argument exceeds byte limit")
		}
		if len(batch) > 0 && (len(batch) == maxArgs || len(arg) > maxExpandedBytes-batchBytes) {
			if err := run(); err != nil {
				return max(1, status), err
			}
		}
		batch = append(batch, arg)
		batchBytes += len(arg)
	}
	if len(batch) > 0 || runs == 0 && !opts.NoRunIfEmpty {
		if err := run(); err != nil {
			return max(1, status), err
		}
	}
	return status, nil
}

type xargsReader struct {
	ctx    context.Context
	reader *bufio.Reader
	zero   bool
}

// Quotes and backslash only delimit literal arguments. Shell metacharacters,
// dollars, newlines in quotes, and command-looking input are never evaluated.
func (r *xargsReader) next() (string, error) {
	var token []byte
	var quote byte
	started, escaped := false, false
	for {
		if err := r.ctx.Err(); err != nil {
			return "", err
		}
		c, err := r.reader.ReadByte()
		if err != nil {
			if err != io.EOF {
				return "", err
			}
			if quote != 0 || escaped {
				return "", errors.New("unterminated xargs quote or escape")
			}
			if started {
				return string(token), nil
			}
			return "", io.EOF
		}
		if !r.zero && c == 0 {
			return "", errors.New("xargs NUL input requires -0")
		}
		switch {
		case r.zero:
			if c == 0 {
				return string(token), nil
			}
		case escaped:
			escaped = false
		case c == '\\' && quote != '\'':
			escaped, started = true, true
			continue
		case quote != 0:
			if c == quote {
				quote = 0
				continue
			}
		case c == '\'' || c == '"':
			quote, started = c, true
			continue
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if started {
				return string(token), nil
			}
			continue
		}
		if len(token) >= maxWordBytes {
			return "", errors.New("xargs argument exceeds size limit")
		}
		token = append(token, c)
		started = true
	}
}
