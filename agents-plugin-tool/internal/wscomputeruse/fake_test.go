package wscomputeruse

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fakeEvent struct {
	Kind            string
	Args            []string
	WorkDir, OutEnv string
}

func fakeNotify(kind string) {
	addr := os.Getenv("WS_COMPUTER_USE_FAKE_ADDR")
	if addr == "" {
		return
	}
	c, err := net.Dial("tcp", addr)
	if err != nil {
		os.Exit(92)
	}
	defer c.Close()
	cwd, _ := os.Getwd()
	_ = json.NewEncoder(c).Encode(fakeEvent{Kind: kind, Args: os.Args[1:], WorkDir: cwd, OutEnv: os.Getenv("GOTTO_HANDO_OUT")})
	var ack [1]byte
	_, _ = c.Read(ack[:])
}
func init() {
	// The fake ssh (remote_fake_test.go) reuses this test binary under another
	// name and inherits this harness's environment.
	if os.Getenv("WS_COMPUTER_USE_FAKE") != "1" || fakeSSHMode() {
		return
	}
	args := os.Args[1:]
	if len(args) == 1 && args[0] == "--version" {
		fakeNotify("version")
		fmt.Println("gotto-hando 0.2.1")
		os.Exit(0)
	}
	fakeNotify("run")
	line := ""
	for _, a := range args {
		switch a {
		case "wait", "ignore", "session", "permission", "qinfo", "input", "timeout", "captures", "tail", "ok":
			line = a
		}
	}
	switch line {
	case "qinfo":
		fakeNotify("qinfo")
		fmt.Println("qinfo: GUI ready")
		os.Exit(0)
	case "session":
		fmt.Println("abort E_SESSION")
		os.Exit(4)
	case "permission":
		fmt.Println("abort E_PERMISSION")
		os.Exit(4)
	case "input":
		fmt.Println("abort E_INPUT")
		os.Exit(4)
	case "timeout":
		fmt.Println("err E_TIMEOUT\nskip\nwarn releaseAll\ndone")
		os.Exit(1)
	case "wait":
		fmt.Println("op completed before cancel")
		fakeNotify("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		fakeNotify("eof")
		fmt.Println("err E_CANCELED\nskip\nwarn releaseAll\ndone")
		os.Exit(1)
	case "ignore":
		fmt.Println("op completed before hard kill")
		fakeNotify("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		fakeNotify("eof")
		// A live network read deliberately prevents graceful exit, so the host's
		// WaitDelay must kill this process. There is no fixture sleep or timer.
		c, err := net.Dial("tcp", os.Getenv("WS_COMPUTER_USE_FAKE_ADDR"))
		if err != nil {
			os.Exit(93)
		}
		_ = json.NewEncoder(c).Encode(fakeEvent{Kind: "blocked"})
		_, _ = io.Copy(io.Discard, c)
	case "tail":
		fmt.Print(strings.Repeat("x", 100000) + "stdout end")
		fmt.Fprint(os.Stderr, strings.Repeat("y", 100000)+"stderr end")
	case "captures":
		dir := ""
		for i, a := range args {
			if a == "--out" && i+1 < len(args) {
				dir = args[i+1]
			}
		}
		for i := 0; i < 6; i++ {
			p := filepath.Join(dir, fmt.Sprintf("%03d-cap.png", i))
			_ = os.WriteFile(p, append([]byte("\x89PNG\r\n\x1a\n"), byte(i)), 0600)
			fmt.Println("cap", p)
		}
	}
	fmt.Println("done")
	os.Exit(0)
}

type fakeHarness struct {
	t        *testing.T
	events   chan fakeEvent
	listener *net.TCPListener
	mu       sync.Mutex
	held     []net.Conn
	wg       sync.WaitGroup
}

func newFake(t *testing.T) (*fakeHarness, string) {
	t.Helper()
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	h := &fakeHarness{t: t, events: make(chan fakeEvent, 100), listener: listener}
	t.Setenv("WS_COMPUTER_USE_FAKE", "1")
	t.Setenv("WS_COMPUTER_USE_FAKE_ADDR", listener.Addr().String())
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		for {
			c, e := listener.Accept()
			if e != nil {
				return
			}
			var ev fakeEvent
			if json.NewDecoder(c).Decode(&ev) != nil {
				c.Close()
				continue
			}
			if ev.Kind == "blocked" {
				h.mu.Lock()
				h.held = append(h.held, c)
				h.mu.Unlock()
				continue
			}
			h.events <- ev
			_, _ = c.Write([]byte{1})
			c.Close()
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		h.wg.Wait()
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, c := range h.held {
			c.Close()
		}
	})
	return h, bin
}
func (h *fakeHarness) next(kind string) fakeEvent {
	h.t.Helper()
	deadline := wstestutil.Deadline(h.t, 0)
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for {
		select {
		case ev := <-h.events:
			if ev.Kind == kind {
				return ev
			}
		case <-timer.C:
			h.t.Fatalf("waiting for fake event %q", kind)
			return fakeEvent{}
		}
	}
}
func request(t *testing.T, bin, line string) Request {
	t.Helper()
	return Request{ConversationID: "lead", BinaryPath: bin, WorkDir: t.TempDir(), StateRoot: t.TempDir(), CacheRoot: t.TempDir(), Args: []string{"local", line}}
}

type runOutcome struct {
	result Result
	err    error
}

func runAsync(m *Manager, ctx context.Context, r Request) (<-chan runOutcome, <-chan struct{}) {
	result := make(chan runOutcome, 1)
	done := make(chan struct{})
	go func() { defer close(done); res, err := m.Run(ctx, r); result <- runOutcome{res, err} }()
	return result, done
}
func joined(t *testing.T, ch <-chan runOutcome, done <-chan struct{}) runOutcome {
	t.Helper()
	wstestutil.WaitSignal(t, "computer use completion", done)
	return <-ch
}
