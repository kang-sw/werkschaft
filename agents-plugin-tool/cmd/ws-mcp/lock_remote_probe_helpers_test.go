//go:build linux || windows

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var probeFixtureBurnSink atomic.Uint64

func init() {
	if len(os.Args) < 3 || os.Args[1] != "probe-fixture" {
		return
	}
	if os.Args[2] == "burn" {
		fmt.Fprintln(os.Stdout, os.Getpid())
		for {
			probeFixtureBurnSink.Add(1)
		}
	}
	mode := "burn"
	if os.Args[2] == "root" {
		mode = "child"
	}
	child := exec.Command(os.Args[0], "probe-fixture", mode)
	out, err := child.StdoutPipe()
	if err != nil || child.Start() != nil {
		os.Exit(94)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		os.Exit(95)
	}
	if os.Args[2] == "child" {
		fmt.Fprintf(os.Stdout, "%d %s", os.Getpid(), line)
		_ = child.Wait()
		os.Exit(96)
	}
	fmt.Fprintf(os.Stdout, "TREE %d %s", os.Getpid(), line)
	_ = child.Wait()
	os.Exit(99)
}

type probeCPUClock struct {
	ticks   chan time.Time
	cpu     atomic.Int64
	samples chan struct{}
	fail    bool
}
type probeCPUTicker struct{ ticks <-chan time.Time }

func (c *probeCPUClock) Now() time.Time                           { return time.Unix(1000, 0) }
func (c *probeCPUClock) NewTicker(time.Duration) cpubudget.Ticker { return probeCPUTicker{c.ticks} }
func (t probeCPUTicker) C() <-chan time.Time                      { return t.ticks }
func (probeCPUTicker) Stop()                                      {}
func (c *probeCPUClock) CPUTime() (time.Duration, error) {
	v := time.Duration(c.cpu.Load())
	c.samples <- struct{}{}
	if c.fail {
		return 0, errors.New("injected CPU accounting failure")
	}
	return v, nil
}
func (c *probeCPUClock) step(t *testing.T, seconds int, cpu time.Duration) {
	t.Helper()
	c.cpu.Store(int64(cpu))
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case c.ticks <- c.Now().Add(time.Duration(seconds) * time.Second):
	case <-timer.C:
		t.Fatal("CPU clock sample not consumed")
	}
	wstestutil.WaitSignal(t, "CPU sample", c.samples)
}

func directProbe(t *testing.T, s wslockremote.Control, deps remoteProbeDeps) *remoteWorkerProcess {
	t.Helper()
	a, b := net.Pipe()
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	client := wslockremote.NewConn(a, a, nonce, wslockremote.ConnOptions{})
	server := wslockremote.NewConn(b, b, nonce, wslockremote.ConnOptions{})
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := server.Start(ctx); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 16)
	p := &remoteWorkerProcess{c: client, done: make(chan struct{}), ctx: ctx, lines: lines}
	go func() {
		scanner := bufio.NewScanner(client.Channel(wslockremote.ChanStdout))
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	go func() { _, _ = io.Copy(io.Discard, client.Channel(wslockremote.ChanStderr)) }()
	go func() {
		code := runRemoteProbe(ctx, server, s, deps)
		if code != 0 {
			p.err = fmt.Errorf("probe worker exit %d", code)
		}
		close(p.done)
		_ = server.Close()
	}()
	t.Cleanup(func() {
		cancel()
		_ = client.Close()
		wstestutil.WaitSignal(t, "direct probe join", p.done)
	})
	return p
}

func probeTreePIDs(t *testing.T, line string) []int {
	t.Helper()
	fields := strings.Fields(line)
	if len(fields) != 4 || fields[0] != "TREE" {
		t.Fatalf("tree ready: %q", line)
	}
	var pids []int
	for _, v := range fields[1:] {
		n, err := strconv.Atoi(v)
		if err != nil {
			t.Fatal(err)
		}
		pids = append(pids, n)
	}
	return pids
}
