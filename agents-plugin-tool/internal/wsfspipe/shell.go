package wsfspipe

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

// runStock only receives already-expanded, single-quoted arguments. No user AST,
// stdin, redirection, substitution or cwd operation enters the stock runner.
func runStock(ctx context.Context, vfs VFS, stdout, stderr io.Writer, argv, env []string) (int, error) {
	if err := checkArgumentBounds(argv); err != nil {
		return 2, err
	}
	switch argv[0] {
	case "echo", "printf", "true", "false":
	default:
		return 2, errors.New("unsupported stock pipeline builtin")
	}
	if err := checkStockArgs(argv); err != nil {
		return 2, err
	}
	out, errOut := &checkedWriter{ctx: ctx, dst: stdout}, &checkedWriter{ctx: ctx, dst: stderr}
	closed := errors.New("stock pipeline filesystem and exec handlers are closed")
	runner, err := interp.New(
		// Arguments are already expanded. Supply every host-sensitive default
		// even for a trusted dispatch caller that supplied an empty env.
		interp.Env(expand.ListEnviron(sanitizedEnv(vfs.Dir(), vfs.Dir())...)),
		// interp.Dir calls os.Stat and cleans link/.. . The VFS has already
		// admitted this cwd; a custom option avoids all host lookup here.
		func(r *interp.Runner) error { r.Dir = vfs.Dir(); return nil },
		interp.StdIO(nil, out, errOut), // non-file stdin would allocate an OS pipe
		interp.ExecHandler(func(context.Context, []string) error { return closed }),
		interp.OpenHandler(func(context.Context, string, int, os.FileMode) (io.ReadWriteCloser, error) { return nil, closed }),
		interp.StatHandler(func(context.Context, string, bool) (fs.FileInfo, error) { return nil, closed }),
		interp.ReadDirHandler2(func(context.Context, string) ([]fs.DirEntry, error) { return nil, closed }),
		interp.CallHandler(func(_ context.Context, got []string) ([]string, error) {
			if len(got) == 0 || got[0] != argv[0] {
				return nil, closed
			}
			return got, nil
		}),
	)
	if err != nil {
		return 1, errors.New("pipeline builtin initialization failed")
	}
	call := &syntax.CallExpr{}
	for _, arg := range argv {
		call.Args = append(call.Args, &syntax.Word{Parts: []syntax.WordPart{&syntax.SglQuoted{Value: arg}}})
	}
	err = runner.Run(ctx, &syntax.Stmt{Cmd: call})
	if out.err != nil {
		return 1, out.err
	}
	if errOut.err != nil {
		return 1, errOut.err
	}
	if err == nil {
		return 0, nil
	}
	var status interp.ExitStatus
	if errors.As(err, &status) {
		return int(status), nil
	}
	return 1, errors.New("pipeline builtin failed")
}

type checkedWriter struct {
	ctx context.Context
	dst io.Writer
	err error
}

func (w *checkedWriter) Write(p []byte) (int, error) {
	if w.err == nil {
		w.err = w.ctx.Err()
	}
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.dst.Write(p)
	if n != len(p) && err == nil {
		err = io.ErrShortWrite
	}
	w.err = err
	return n, err
}
