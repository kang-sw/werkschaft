package wsfspipe

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/benhoyt/goawk/interp"
	"github.com/benhoyt/goawk/lexer"
	"github.com/benhoyt/goawk/parser"
)

var _ ExtensionBuiltin = awkBuiltin

// awkBuiltin uses stock GoAWK's contextual VM. There are no per-VM step or
// allocation quotas: the shared deadline, heap watchdog, I/O and handle budgets
// apply, with cooperative VM cancellation (not preemption of each operation).
func awkBuiltin(ctx context.Context, vfs VFS, stdin io.Reader, stdout, stderr io.Writer, budget Budget, argv, env []string) (int, error) {
	if err := checkArgumentBounds(argv); err != nil {
		return 2, errors.New("invalid awk arguments")
	}
	opts, args, err := textOptions(argv[1:], "", "Fv")
	if err != nil || len(args) == 0 {
		return 2, errors.New("awk requires an inline program and supports -F and -v")
	}
	vars := make([]string, 0, 2*len(opts))
	for _, opt := range opts {
		name, value := "FS", opt.value
		if opt.flag == 'v' {
			var ok bool
			name, value, ok = strings.Cut(value, "=")
			if !ok || !awkVariable(name) {
				return 2, errors.New("invalid awk variable assignment")
			}
		}
		value, err = lexer.Unescape(value)
		if err != nil {
			return 2, errors.New("invalid awk option escape")
		}
		vars = append(vars, name, value)
	}
	program, err := parser.ParseProgram([]byte(args[0]), nil)
	if err != nil {
		// Parser errors may quote arbitrary source, including protected paths.
		return 2, errors.New("invalid awk program")
	}
	vm, err := interp.New(program)
	if err != nil {
		return 1, errors.New("awk initialization failed")
	}
	files := newAwkFS(ctx, vfs, budget)
	out := &checkedWriter{ctx: ctx, dst: stdout}
	stockError := &awkErrorWriter{ctx: ctx, budget: budget}
	// Environ takes alternating name/value pairs, NOT KEY=VALUE strings. Keep
	// it non-nil even for an empty sanitized env, preventing host inheritance.
	environ := make([]string, 0, 2*len(env))
	for _, entry := range env {
		if name, value, ok := strings.Cut(entry, "="); ok {
			environ = append(environ, name, value)
		}
	}
	status, runErr := vm.ExecuteContext(ctx, &interp.Config{
		Stdin: &textReader{ctx: ctx, src: stdin, budget: budget}, Output: out, Error: stockError,
		Argv0: "awk", Args: args[1:], Vars: vars, Environ: environ,
		NoExec: true, NoFileWrites: true, FileSystem: files,
		// v1.34.0 exposes only NewlineOutput. Input bytes pass unchanged to
		// stock's record splitter, which strips CR before LF for RS="\n".
		NewlineOutput: interp.RawNewlineMode,
	})
	// Observe a deadline before a deferred guard failure can win the latch.
	// The shared watchdog also observes it, but may not yet be scheduled.
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			budget.Fail(reasonTimeout)
		} else {
			budget.Fail(reasonCancelled)
		}
	}
	if files.denials != 0 {
		// Guard callbacks already supplied the structured reason. Emit one
		// bounded summary before cancelling, so getline's -1 stays observable
		// but neither a later shell statement nor exit 0 can erase the denial.
		fmt.Fprintf(stderr, "awk: file access refused (occurrences: %d%s)\n", files.denials, files.countSuffix())
		budget.Fail("")
		return 1, nil
	}
	if out.err != nil {
		// Preserve the engine's expected early-consumer signal; arbitrary
		// writer error text is still never returned to commandError.
		if errors.Is(out.err, io.ErrClosedPipe) {
			return 1, io.ErrClosedPipe
		}
		return 1, errors.New("awk output failed")
	}
	if stockError.seen {
		budget.Fail("awk_runtime_error")
		return 1, errors.New("awk runtime diagnostic suppressed")
	}
	if runErr != nil {
		// Only recognize exact, fixed stock errors. Never interpolate a stock
		// error, an ERRNO-like message, filename, command, or source fragment.
		code, message := "awk_runtime_error", "awk execution failed"
		var stock *interp.Error
		if errors.As(runErr, &stock) {
			switch stock.Error() {
			case "can't call system() due to NoExec", "can't read from pipe due to NoExec", "can't write to pipe due to NoExec":
				code, message = "awk_noexec", "awk command execution refused (NoExec)"
			case "can't write to file due to NoFileWrites":
				code, message = "awk_no_file_writes", "awk file write refused (NoFileWrites)"
			}
		}
		if ctx.Err() == nil {
			budget.Fail(code)
		}
		return 1, errors.New(message)
	}
	return status, nil
}

func awkVariable(name string) bool {
	if name == "" {
		return false
	}
	for at, c := range name {
		if c != '_' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (at == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

const (
	awkDeniedCacheSize = 128
	awkDeniedCountMax  = 1_000_000_000
	awkStockErrorLimit = 4096
)

type awkFS struct {
	ctx    context.Context
	vfs    VFS
	budget Budget
	// Fixed-size hashes avoid retaining long AWK-generated filenames. FIFO
	// replacement bounds memory while repeated denials avoid all OS/guard work.
	denied  map[[sha256.Size]byte]bool
	keys    [awkDeniedCacheSize][sha256.Size]byte
	next    int
	denials int
}

func newAwkFS(ctx context.Context, vfs VFS, budget Budget) *awkFS {
	if original, ok := vfs.(*guardedVFS); ok {
		local := *original
		local.deferGuardDenial = true
		i := original.inv
		i.callbacks.Lock()
		if provider, ok := original.commandGuard().(interface{ RedactedGuard() Guard }); ok {
			local.guard = provider.RedactedGuard()
		}
		i.callbacks.Unlock()
		vfs = &local
	}
	return &awkFS{ctx: ctx, vfs: vfs, budget: budget, denied: make(map[[sha256.Size]byte]bool)}
}

func (f *awkFS) countDenial() {
	if f.denials < awkDeniedCountMax {
		f.denials++
	}
}

func (f *awkFS) countSuffix() string {
	if f.denials == awkDeniedCountMax {
		return "+"
	}
	return ""
}

func (f *awkFS) Open(name string) (fs.File, error) {
	if err := f.ctx.Err(); err != nil {
		return nil, err
	}
	key := sha256.Sum256([]byte(name))
	if f.denied[key] {
		f.countDenial()
		return nil, errGuardDenied
	}
	// Stock GoAWK fsName path.Cleans names when the result is fs.ValidPath
	// (e.g. link/../data -> data); invalid/absolute names pass through raw.
	// Guard and open exactly THIS supplied name. Reconstructing the original
	// operand here would check a different file from the one stock AWK reads.
	r, err := f.vfs.Open(name)
	if err != nil {
		if errors.Is(err, errGuardDenied) {
			f.countDenial()
			if len(f.denied) == awkDeniedCacheSize {
				delete(f.denied, f.keys[f.next])
			}
			f.keys[f.next] = key
			f.next = (f.next + 1) % awkDeniedCacheSize
			f.denied[key] = true
		}
		return nil, safeFSError(err)
	}
	return &awkFile{ReadCloser: r, reader: textReader{ctx: f.ctx, src: r, budget: f.budget}}, nil
}

type awkFile struct {
	io.ReadCloser
	reader textReader
}

func (f *awkFile) Read(p []byte) (int, error) { return f.reader.Read(p) }

// GoAWK reads and closes fs.File without Stat. Avoid a second open or exposing
// host metadata just to satisfy fs.File's unused method.
func (*awkFile) Stat() (fs.FileInfo, error) { return nil, fs.ErrInvalid }

// Stock nonfatal stderr can contain arbitrary filenames (e.g. fflush(name))
// and ignores write errors. Retain no bytes, cancel at a fixed byte bound, and
// emit one sanitized error after execution instead of forwarding stock text.
type awkErrorWriter struct {
	ctx    context.Context
	budget Budget
	bytes  int
	seen   bool
}

func (w *awkErrorWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) != 0 {
		w.seen = true
	}
	if len(p) > awkStockErrorLimit-w.bytes {
		w.budget.Fail("awk_stderr_limit")
		return 0, errors.New("awk diagnostic limit exceeded")
	}
	w.bytes += len(p)
	return len(p), nil
}
