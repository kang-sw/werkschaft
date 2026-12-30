package wsfspipe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"mvdan.cc/sh/v3/syntax"
)

// Run admits the entire bounded script before creating any invocation resources
// or running a command. Runtime failures use Result; admission failures use error.
func Run(ctx context.Context, opts Options) (Result, error) {
	table, err := snapshotCommands(opts.Extensions)
	if err != nil {
		return Result{}, err
	}
	script, err := admitScript(opts.Script, table)
	if err != nil {
		return Result{}, err
	}
	i, err := newInvocation(ctx, opts)
	if err != nil {
		return Result{}, err
	}
	ctx = context.WithValue(i.ctx, commandTableKey{}, table)
	state := shellState{vfs: i.vfs, home: i.vfs.Dir()}
	executor := pipeExecutor{inv: i, table: table}
	status := 0
	for _, stmt := range script.Stmts {
		if ctx.Err() != nil {
			break
		}
		status = executor.statement(ctx, &state, stmt)
	}
	return i.finish(status), nil
}

type shellState struct {
	vfs  VFS
	home string
}

type pipeExecutor struct {
	inv   *invocation
	table commandTable
}

func (e *pipeExecutor) statement(ctx context.Context, state *shellState, stmt *syntax.Stmt) int {
	if ctx.Err() != nil {
		return 1
	}
	if binary, ok := stmt.Cmd.(*syntax.BinaryCmd); ok {
		switch binary.Op {
		case syntax.Pipe:
			return e.pipeline(ctx, *state, stmt)
		case syntax.AndStmt:
			status := e.statement(ctx, state, binary.X)
			if status == 0 {
				return e.statement(ctx, state, binary.Y)
			}
			return status
		case syntax.OrStmt:
			status := e.statement(ctx, state, binary.X)
			if status != 0 && ctx.Err() == nil {
				return e.statement(ctx, state, binary.Y)
			}
			return status
		}
		return 2
	}
	return e.simple(ctx, state, stmt, strings.NewReader(""), e.inv.stdout)
}

func flattenPipeline(stmt *syntax.Stmt, stages *[]*syntax.Stmt) {
	if binary, ok := stmt.Cmd.(*syntax.BinaryCmd); ok && binary.Op == syntax.Pipe {
		flattenPipeline(binary.X, stages)
		flattenPipeline(binary.Y, stages)
		return
	}
	*stages = append(*stages, stmt)
}

func (e *pipeExecutor) pipeline(ctx context.Context, state shellState, stmt *syntax.Stmt) int {
	var stages []*syntax.Stmt
	flattenPipeline(stmt, &stages)
	readers := make([]*io.PipeReader, len(stages)-1)
	writers := make([]*io.PipeWriter, len(stages)-1)
	for at := range readers {
		readers[at], writers[at] = io.Pipe()
	}
	// Closing both ends wakes writers blocked by an early consumer as well as
	// readers blocked by a cancelled producer. Join the callback too: stop=false
	// means it may already be running, not that it has finished.
	callbackDone := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(callbackDone)
		for at := range readers {
			readers[at].CloseWithError(ctx.Err())
			writers[at].CloseWithError(ctx.Err())
		}
	})
	statuses := make([]int, len(stages))
	var joined sync.WaitGroup
	for at, stage := range stages {
		joined.Add(1)
		go func(at int, stage *syntax.Stmt) {
			defer joined.Done()
			local := state
			var stdin io.Reader = strings.NewReader("")
			var stdout io.Writer = e.inv.stdout
			if at > 0 {
				stdin = readers[at-1]
				defer readers[at-1].Close()
			}
			if at < len(writers) {
				stdout = writers[at]
				defer writers[at].Close()
			}
			statuses[at] = e.simple(ctx, &local, stage, stdin, stdout)
		}(at, stage)
	}
	joined.Wait()
	if !stop() {
		<-callbackDone
	}
	for at := range readers {
		readers[at].Close()
		writers[at].Close()
	}
	return statuses[len(statuses)-1]
}

func (e *pipeExecutor) simple(ctx context.Context, state *shellState, stmt *syntax.Stmt, stdin io.Reader, stdout io.Writer) int {
	call, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok {
		commandError(e.inv.stderr, "pipeline", errors.New("invalid admitted command"))
		return 2
	}
	env := sanitizedEnv(state.home, state.vfs.Dir())
	argv, err := expandCommand(ctx, state.vfs, call, env)
	if err != nil {
		commandError(e.inv.stderr, "pipeline", err)
		return 1
	}
	if len(stmt.Redirs) != 0 {
		fields, err := expandWord(ctx, state.vfs, stmt.Redirs[0].Word, env, true)
		if err != nil || len(fields) != 1 {
			if err == nil {
				err = errors.New("ambiguous pipeline input redirection")
			}
			commandError(e.inv.stderr, argv[0], err)
			return 1
		}
		file, err := state.vfs.Open(fields[0])
		if err != nil {
			commandError(e.inv.stderr, argv[0], err)
			return 1
		}
		defer file.Close()
		stdin = file
	}
	if err := ctx.Err(); err != nil {
		return 1
	}
	var status int
	if shellCommand(argv[0]) {
		var next VFS
		next, status, err = runPlumbing(ctx, state.vfs, stdout, e.inv.stderr, argv, env)
		if status == 0 {
			state.vfs = next
		}
	} else if builtin := e.table[argv[0]]; builtin != nil {
		status, err = builtin(ctx, state.vfs, stdin, stdout, e.inv.stderr, e.inv, argv, env)
	} else {
		status, err = 2, errors.New("pipeline command is unavailable")
	}
	if err != nil {
		// A downstream head/grep may deliberately finish before its producer.
		// Only interpreter-owned pipe outputs make that close an expected event.
		_, pipeOutput := stdout.(*io.PipeWriter)
		if !pipeOutput || ctx.Err() != nil || !errors.Is(err, io.ErrClosedPipe) {
			commandError(e.inv.stderr, argv[0], err)
		}
		if status == 0 {
			status = 1
		}
	}
	if status < 0 || status > 255 {
		status = 1
	}
	return status
}

func commandError(stderr io.Writer, name string, err error) {
	if err != nil {
		fmt.Fprintln(stderr, name+": "+utf8Prefix(err.Error(), 256))
	}
}
