package codexshard

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestVirtualInputFailureIsLocal(t *testing.T) {
	for _, bad := range []string{"invalid\n", strings.Repeat("x", maxChildLine+1)} {
		f := newServer(t)
		a, b := f.start(t, "a"), f.start(t, "b")
		f.handshake(t, a, b)
		if _, err := io.WriteString(a.Stdin(), bad); err == nil {
			t.Fatal("accepted bad input")
		}
		if exit := await(t, "bad child exit", a.Wait); exit.Code == 0 {
			t.Fatal("bad input succeeded")
		}
		if _, err := io.WriteString(a.Stdin(), "x"); !errors.Is(err, io.ErrClosedPipe) {
			t.Fatal("stopped child accepted data")
		}
		// Reusing the ID must not give the old process access to its successor.
		nextA := f.start(t, "a")
		_ = a.Close()
		send(t, nextA.Stdin(), `{"method":"initialize","id":9}`+"\n")
		if string(next(t, bufio.NewReader(nextA.Stdout()), "")["id"]) != "9" {
			t.Fatal("cached handshake failed")
		}
		send(t, b.Stdin(), `{"method":"model/list","id":1}`)
		if err := b.Stdin().Close(); err != nil {
			t.Fatal(err)
		}
		next(t, f.reader, "model/list")
		if exit := await(t, "sibling EOF", b.Wait); exit.Code != 0 || f.kills.Load() != 0 {
			t.Fatal("failed sibling")
		}
	}
}

func TestOutputFrameBudget(t *testing.T) {
	// Exercise the byte limits with slices of one untouched backing array.
	const largest = (64 << 20) + maxIDBytes + 1
	frame := make([]byte, largest+1)
	var q outputFrames
	if q.push(frame) {
		t.Fatal("accepted a frame beyond the remapped response limit")
	}
	ordinary, large := frame[:(16<<20)+1], frame[:largest]
	if !q.push(ordinary) || !q.push(large) {
		t.Fatal("full backlog prevented one maximum-size reply")
	}
	if q.push(frame[:1]) {
		t.Fatal("ordinary backlog exceeded its byte limit")
	}
	q.pop()
	if q.push(large) || !q.push(ordinary) {
		t.Fatal("draining ordinary bytes released the wrong budget")
	}
	q.pop()
	if !q.push(large) {
		t.Fatal("draining the large reply did not release its budget")
	}
}

func TestVirtualSlowReader(t *testing.T) {
	f := newServer(t)
	a, b := f.start(t, "a"), f.start(t, "b")
	r := f.handshake(t, a, b)
	send(t, a.Stdin(), `{"method":"thread/start","id":1}`+"\n")
	open := next(t, f.reader, "thread/start")
	send(t, f.output, fmt.Sprintf(`{"id":%s,"result":{"thread":{"id":"A"}}}`+"\n", open["id"]))
	next(t, r[0], "")
	const frame = `{"method":"turn/started","params":{"threadId":"A"}}` + "\n"
	send(t, f.output, strings.Repeat(frame, maxOutputLines+1))
	if exit := await(t, "slow reader exit", a.Wait); exit.Reason != "output_overflow" || exit.Code == 0 {
		t.Fatal("slow reader did not fail")
	}
	next(t, f.reader, "thread/unsubscribe")
	got := await(t, "drain queued output", func() string {
		var sb strings.Builder
		// Force partial reads of each queued frame.
		_, _ = io.CopyBuffer(&sb, a.Stdout(), make([]byte, 7))
		return sb.String()
	})
	if got != strings.Repeat(frame, maxOutputLines) {
		t.Fatal("queued frames lost or corrupted")
	}
	send(t, f.output, `{"method":"account/rateLimits/updated"}`+"\n")
	next(t, r[1], "account/rateLimits/updated")
	if err := b.Close(); err != nil || f.kills.Load() != 0 {
		t.Fatal("sibling did not survive overflow")
	}
}

func TestVirtualBackpressure(t *testing.T) {
	for _, action := range []string{"release", "stop", "eof", "close_host"} {
		t.Run(action, func(t *testing.T) {
			f := newServer(t)
			a, b := f.start(t, "a"), f.start(t, "b")
			f.handshake(t, a, b)
			// The physical io.Pipe has no reader until this test allows one.
			// One in flight plus a full queue forces the next Write to wait.
			const req = `{"method":"model/list","id":1}` + "\n"
			send(t, a.Stdin(), strings.Repeat(req, maxInputLines+1))
			send(t, a.Stdin(), `{"method":"model/list","id":2,"params":{"last":true}}`)
			done := make(chan struct{})
			var err error
			go func() {
				_, err = io.WriteString(a.Stdin(), "\n")
				close(done)
			}()
			wstestutil.Wait(t, "last line parsed and waiting for space", func() (bool, string) {
				f.h.mu.Lock()
				defer f.h.mu.Unlock()
				return a.partial == nil && len(f.h.input.lines) == maxInputLines, "partial line still pending"
			})
			switch action {
			case "release":
				for range maxInputLines + 1 {
					if next(t, f.reader, "model/list")["params"] != nil {
						t.Fatal("request overtook queue")
					}
				}
				if string(next(t, f.reader, "model/list")["params"]) != `{"last":true}` {
					t.Fatal("pending frame lost")
				}
			case "stop":
				if err := a.SignalTree("TERM"); err != nil {
					t.Fatal(err)
				}
			case "eof":
				if err := a.Stdin().Close(); err != nil {
					t.Fatal(err)
				}
			case "close_host":
				f.failKill.Store(true)
				f.failClose.Store(true)
				for _, want := range []error{io.ErrUnexpectedEOF, io.ErrClosedPipe, nil, nil} {
					if got := await(t, "host cleanup attempt", f.h.CloseHost); !errors.Is(got, want) {
						t.Fatalf("CloseHost = %v, want %v", got, want)
					}
				}
				if f.waits.Load() != 1 || f.kills.Load() != 1 || f.closes.Load() != 2 {
					t.Fatal("cleanup lost ownership or repeated Wait")
				}
			}
			wstestutil.WaitSignal(t, "write released", done)
			if action == "release" && err != nil || action != "release" && !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("pending write = %v", err)
			}
			if action != "close_host" {
				if err := b.SignalTree("KILL"); err != nil || f.kills.Load() != 0 {
					t.Fatal("virtual KILL reached physical host")
				}
			}
		})
	}
}

func TestHostCloseDuringStart(t *testing.T) {
	f := newServer(t)
	native := f.h.native
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	f.h.native = wsholdergo.StartFunc(func(ctx context.Context, s wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
		close(entered)
		<-release
		return native.Start(ctx, s)
	})
	s := f.spec
	s.ChildID = "first"
	started, closed := make(chan struct{}), make(chan struct{})
	var startErr, closeErr error
	go func() { _, startErr = f.h.Start(context.Background(), s); close(started) }()
	wstestutil.WaitSignal(t, "native launch entered", entered)
	go func() { closeErr = f.h.CloseHost(); close(closed) }()
	wstestutil.Wait(t, "admission closed", func() (bool, string) {
		f.h.mu.Lock()
		defer f.h.mu.Unlock()
		return f.h.stopped, "still accepting"
	})
	unblock()
	wstestutil.WaitSignal(t, "rejected late launch", started)
	wstestutil.WaitSignal(t, "joined late launch", closed)
	if !errors.Is(startErr, io.ErrClosedPipe) || closeErr != nil || f.waits.Load() != 1 || f.closes.Load() != 1 {
		t.Fatalf("late launch not joined: start=%v close=%v", startErr, closeErr)
	}
}
