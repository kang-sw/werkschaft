package main

import (
	"io"
	"os"
	"reflect"
	"sync"

	"github.com/kang-sw/devenv/internal/wslock"
)

// lockAnchorIO keeps payload descriptors as files: Anchor.Wait must never
// inherit exec.Cmd's copier waits, since descendants may keep streams open.
// Output copies are joined only after fencing. An arbitrary input reader
// belongs to the caller: closing our pipe interrupts its next Write, but cannot
// interrupt Read. Production callers supply *os.File and need no input copier.
type lockAnchorIO struct {
	child   []*os.File
	input   []*os.File
	output  []*os.File
	outputs sync.WaitGroup
	once    sync.Once
}

func (b *lockAnchorIO) reader(r io.Reader) (*os.File, error) {
	if r == nil {
		return nil, nil
	}
	if f, ok := r.(*os.File); ok {
		return f, nil
	}
	rd, wr, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	b.child = append(b.child, rd)
	b.input = append(b.input, wr)
	go func() { defer wr.Close(); _, _ = io.Copy(wr, r) }()
	return rd, nil
}

func (b *lockAnchorIO) writer(w io.Writer) (*os.File, error) {
	if w == nil || w == io.Discard {
		return nil, nil
	}
	if f, ok := w.(*os.File); ok {
		return f, nil
	}
	rd, wr, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	b.child = append(b.child, wr)
	b.output = append(b.output, rd)
	b.outputs.Add(1)
	go func() { defer b.outputs.Done(); defer rd.Close(); _, _ = io.Copy(w, rd) }()
	return wr, nil
}

// interruptOutputs avoids waiting for descendants when containment proof fails.
func (b *lockAnchorIO) interruptOutputs() {
	for _, f := range b.output {
		_ = f.Close()
	}
}

// close runs after fencing (or before an anchor started); retained parent
// copies are closed here so EOF precedes joining outputs.
func (b *lockAnchorIO) close() {
	b.once.Do(func() {
		for _, f := range b.child {
			_ = f.Close()
		}
		for _, f := range b.input {
			_ = f.Close()
		}
		b.outputs.Wait()
		for _, f := range b.output {
			_ = f.Close()
		}
	})
}

func (b *lockAnchorIO) spec(argv []string, dir string, env []string, stdin io.Reader, stdout, stderr io.Writer) (wslock.AnchorSpec, error) {
	s := wslock.AnchorSpec{Argv: argv, Dir: dir, Env: env}
	var err error
	if s.Stdin, err = b.reader(stdin); err != nil {
		return s, err
	}
	if s.Stdout, err = b.writer(stdout); err != nil {
		return s, err
	}
	if stdout != nil && reflect.TypeOf(stdout).Comparable() && stdout == stderr {
		s.Stderr = s.Stdout
	} else if s.Stderr, err = b.writer(stderr); err != nil {
		return s, err
	}
	return s, nil
}
