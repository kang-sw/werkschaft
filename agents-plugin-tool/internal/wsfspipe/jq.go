package wsfspipe

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/itchyny/gojq"
)

var _ ExtensionBuiltin = jqBuiltin

var (
	errJQHalt       = errors.New("jq halted")
	errJQInput      = errors.New("jq input read failed")
	errJQInputLimit = errors.New("jq input limit exceeded")
)

// jqBuiltin runs stock gojq without module, environment or input-function
// loaders. Stock has no per-VM step/allocation quotas: the shared deadline,
// heap watchdog and I/O budgets apply with cooperative VM cancellation.
// Legitimate JSON exceeding the input budget is rejected, including minified
// single values. The supported options are -r, -c and -n (also bundled).
func jqBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	if err := checkArgumentBounds(argv); err != nil {
		return 2, errors.New("invalid jq arguments")
	}
	opts, args, err := textOptions(argv[1:], "rcn", "")
	if err != nil || len(args) == 0 {
		return 2, errors.New("jq requires an inline query and supports -r, -c and -n")
	}
	var raw, compact, null bool
	for _, opt := range opts {
		switch opt.flag {
		case 'r':
			raw = true
		case 'c':
			compact = true
		case 'n':
			null = true
		}
	}
	// Parse independently so the refusal definitions cannot complete or alter
	// a malformed query, or hide its normal import/include validation.
	query, err := gojq.Parse(args[0])
	if err != nil {
		return 2, errors.New("invalid jq query")
	}
	// In v0.12.17 localtime/strflocaltime use time.Local; strptime calls
	// timefmt.Parse, whose %Z handling also uses time.Local. Go initializes
	// that location lazily using host TZ/files. Lexical refusals avoid that
	// path without changing process globals. UTC parsing through strptime is
	// unavailable too. User-defined replacements remain ordinary jq code.
	refusals, err := gojq.Parse(`
		def localtime: error("jq local timezone functions unavailable");
		def strflocaltime($format): error("jq local timezone functions unavailable");
		def strptime($format): error("jq timezone parsing unavailable");
		null`)
	if err != nil {
		return 1, errors.New("jq initialization failed")
	}
	query.FuncDefs = append(refusals.FuncDefs, query.FuncDefs...)
	code, err := gojq.Compile(query)
	if err != nil {
		return 2, errors.New("jq query compilation failed")
	}
	status := 1
	output := jqOutput{ctx: ctx, dst: stdout, budget: budget, compact: compact}
	run := func(value any) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		iter := code.RunWithContext(ctx, value)
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			value, ok := iter.Next()
			if !ok {
				return ctx.Err()
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if halt, ok := value.(*gojq.HaltError); ok {
				if halt.Value() == nil && halt.ExitCode() == 0 {
					// Propagate successful termination through the stream and
					// operand loops without cancelling the invocation budget.
					return errJQHalt
				}
				if code := halt.ExitCode(); code > 0 && code <= 255 {
					status = code
				}
				return jqFailure(budget, "jq_runtime_error", "jq execution failed")
			}
			if _, isError := value.(error); isError {
				return jqFailure(budget, "jq_runtime_error", "jq execution failed")
			}
			if text, ok := value.(string); raw && ok {
				err = output.write(text)
			} else {
				err = output.value(value, 0)
			}
			if err != nil {
				return err
			}
			if err := output.write("\n"); err != nil {
				return err
			}
		}
	}
	if null {
		err = run(nil)
	} else {
		// One counter for ALL operands (including stdin), separate from the
		// invocation-wide VFS content counter. A new decoder does not reset it.
		input := jqInputBudget{ctx: ctx, budget: budget}
		paths := args[1:]
		if len(paths) == 0 {
			paths = []string{"-"}
		}
		for _, path := range paths {
			if err = ctx.Err(); err != nil {
				break
			}
			src := stdin
			var file io.ReadCloser
			if path != "-" {
				file, err = vfs.Open(path)
				if err != nil {
					err = jqFailure(budget, "jq_input_error", "jq input access failed")
					break
				}
				src = file
			}
			err = jqStream(ctx, &jqReader{shared: &input, src: src}, budget, run)
			if file != nil {
				closeErr := file.Close()
				if (err == nil || errors.Is(err, errJQHalt)) && closeErr != nil {
					err = jqFailure(budget, "jq_input_error", "jq input close failed")
				}
			}
			if err != nil {
				break
			}
		}
	}
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			budget.Fail(reasonTimeout)
		} else {
			budget.Fail(reasonCancelled)
		}
		// Fail cancels this context too. Preserve a fixed, already-sanitized
		// resource/decoder/output error instead of replacing it with cancellation.
		if err != nil && !errors.Is(err, errJQHalt) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			return status, err
		}
		return 1, errors.New("jq cancelled")
	}
	if err != nil && !errors.Is(err, errJQHalt) {
		// The executor recognizes this signal for an early head/grep consumer.
		if errors.Is(err, io.ErrClosedPipe) {
			return 1, io.ErrClosedPipe
		}
		// All source/stock errors have already been replaced with fixed text.
		return status, err
	}
	return 0, nil
}

func jqFailure(budget Budget, code, message string) error {
	budget.Fail(code)
	return errors.New(message)
}

func jqStream(ctx context.Context, src io.Reader, budget Budget, run func(any) error) error {
	decoder := json.NewDecoder(src)
	decoder.UseNumber() // gojq normalizes recursively, preserving big integers.
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var value any
		err := decoder.Decode(&value)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			if errors.Is(err, errJQInput) || errors.Is(err, errJQInputLimit) {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Unexpected EOF is malformed JSON, never successful truncation.
			return jqFailure(budget, "jq_invalid_json", "jq input is not valid JSON")
		}
		if err := run(value); err != nil {
			return err
		}
	}
}

type jqInputBudget struct {
	ctx    context.Context
	budget Budget
	read   int
}

type jqReader struct {
	shared *jqInputBudget
	src    io.Reader
	empty  int
}

func (r *jqReader) Read(p []byte) (int, error) {
	b := r.shared
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	room := MaxInput - b.read
	if room == 0 {
		// Exact-boundary EOF is valid. VFS probes still pass through its own
		// shared meter, preserving input_limit if that budget is exhausted.
		var probe [1]byte
		n, err := r.src.Read(probe[:])
		if n > 0 {
			b.budget.Fail("jq_input_limit")
			return 0, errJQInputLimit
		}
		return 0, r.readError(n, err)
	}
	n, err := r.src.Read(p[:min(len(p), room, 32<<10)])
	b.read += n
	return n, r.readError(n, err)
}

func (r *jqReader) readError(n int, err error) error {
	if err != nil && err != io.EOF {
		if !errors.Is(err, errInputLimit) && r.shared.ctx.Err() != nil {
			return r.shared.ctx.Err()
		}
		r.shared.budget.Fail("jq_input_error")
		return errJQInput
	}
	if n == 0 && err == nil {
		r.empty++
		if r.empty == 100 {
			return jqFailure(r.shared.budget, "jq_input_error", "jq input made no progress")
		}
	} else {
		r.empty = 0
	}
	return err
}
