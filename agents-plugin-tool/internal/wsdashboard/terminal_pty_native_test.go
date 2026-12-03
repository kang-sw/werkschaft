//go:build linux || darwin || windows

package wsdashboard

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

// The private argv selects a real executable attached to the native PTY/ConPTY.
// Normal suite discovery never consumes stdin or exits the test process.
func TestTerminalPTYNativeChild(t *testing.T) {
	if os.Args[len(os.Args)-1] != "--terminal-pty-child" {
		return
	}
	rows, cols, err := terminalNativeSize()
	if err != nil {
		fmt.Printf("size-error:%v", err)
		os.Exit(4)
	}
	cwd, _ := os.Getwd()
	fmt.Printf("READY[%d,%d]\nPID[%d]\nCWD_HASH[%s]\nENV[%s]\n", rows, cols, os.Getpid(), terminalCwdHash(cwd), os.Getenv("TERM_FIXTURE"))
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		line := input.Text()
		switch line {
		case "size":
			rows, cols, err = terminalNativeSize()
			if err != nil {
				os.Exit(5)
			}
			fmt.Printf("SIZE[%d,%d]\n", rows, cols)
		case "exit":
			fmt.Print("final-42")
			os.Exit(7)
		case "LOGIN":
			raw := []byte(`{"openai":{"type":"api_key","key":"fixture-secret"}}`)
			if err := os.WriteFile(filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "auth.json"), raw, 0600); err != nil {
				os.Exit(6)
			}
			fmt.Print("AUTH_WRITTEN")
		case "binary":
			_, _ = os.Stdout.Write([]byte{0, 0xff, 0x80})
		default:
			fmt.Printf("REPLY[%s]\n", line)
		}
	}
	os.Exit(0)
}
func terminalNativeShell(t *testing.T) terminalShell {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return terminalShell{Argv: []string{exe, "-test.run=^TestTerminalPTYNativeChild$", "--", "--terminal-pty-child"}, Env: map[string]string{"SYSTEMROOT": os.Getenv("SYSTEMROOT"), "TERM_FIXTURE": "kept"}}
}
func terminalNativeSend(t *testing.T, c *termClient, line string) {
	t.Helper()
	raw, _ := json.Marshal(termInput{T: "in", Bin: terminalNativeLine(line)})
	if err := websocket.Message.Send(c.conn, string(raw)); err != nil {
		t.Fatal(err)
	}
}
func terminalNativeFixture(t *testing.T, dir string, tap *termPTYTransport) *termFixture {
	t.Helper()
	h := newTermGoHub(t, dir, 0, tap)
	shell := terminalNativeShell(t)
	f := startPageFixture(t, withHolders(h), func(o *DaemonOptions) { o.terminalShell = func() terminalShell { return shell } })
	return &termFixture{pageFixture: f, manager: h}
}
func terminalChild(t *testing.T, h TerminalHost, id string) wsholder.ChildStatus {
	t.Helper()
	for _, v := range h.List().Holders {
		if v.ID == id && v.Child != nil {
			return *v.Child
		}
	}
	t.Fatalf("missing child %s", id)
	return wsholder.ChildStatus{}
}
func nativeTermWait(t *testing.T, label string, p func() bool) {
	t.Helper()
	wstestutil.Wait(t, label, func() (bool, string) { return p(), label })
}

func TestTerminalGoPTYNativeRoutesReconnectReplacementAndDrain(t *testing.T) {
	dir := filepath.Join(t.TempDir(), wsholder.DirName)
	tap := &termPTYTransport{}
	f := terminalNativeFixture(t, dir, tap)
	info := f.create(t, `{"rows":31,"cols":97}`)
	if info.State != "running" || info.StartedAt <= 0 {
		t.Fatalf("spawn returned placeholder: %+v", info)
	}
	if !holderhub.IsPTYID(info.ID) {
		t.Fatalf("new child id %q", info.ID)
	}
	child := terminalChild(t, f.manager, info.ID)
	code, body := f.do(t, http.MethodGet, "/holders", "")
	var listing holderList
	if code != http.StatusOK || json.Unmarshal([]byte(body), &listing) != nil || len(listing.Holders) != 1 || listing.Holders[0].ID != info.ID || listing.Holders[0].PID != child.PID {
		t.Fatalf("gp holders list %d %s", code, body)
	}
	code, body = f.do(t, http.MethodGet, "/holders/metrics", "")
	var metrics holderMetrics
	if code != http.StatusOK || json.Unmarshal([]byte(body), &metrics) != nil {
		t.Fatalf("gp metrics %d %s", code, body)
	}
	if metrics.Supported && metrics.Holders[info.ID].PID != child.PID {
		t.Fatalf("gp metrics missing child pid: %+v", metrics)
	}
	sibling := f.create(t, `{}`)
	a, b := f.open(t, info.ID, 0), f.open(t, info.ID, 0)
	a.waitText(t, "READY[31,97]")
	b.waitText(t, "READY[31,97]")
	a.waitText(t, "ENV[kept]")
	cwd, err := filepath.EvalSymlinks(f.project)
	if err != nil {
		t.Fatal(err)
	}
	a.waitText(t, "CWD_HASH["+terminalCwdHash(cwd)+"]")
	terminalNativeSend(t, a, "hello")
	a.waitText(t, "REPLY[hello]")
	b.waitText(t, "REPLY[hello]")
	if runtime.GOOS != "windows" {
		terminalNativeSend(t, a, "binary")
		a.waitText(t, string([]byte{0, 0xff, 0x80}))
	}
	for _, size := range [][2]int{{41, 105}, {23, 88}, {41, 105}} {
		raw, _ := json.Marshal(termInput{T: "size", Rows: size[0], Cols: size[1]})
		if err := websocket.Message.Send(a.conn, string(raw)); err != nil {
			t.Fatal(err)
		}
		terminalNativeSend(t, a, "size")
		a.waitText(t, fmt.Sprintf("SIZE[%d,%d]", size[0], size[1]))
	}
	tap.disconnect()
	nativeTermWait(t, "transport detached", func() bool { return errors.Is(f.manager.Input(info.ID, nil, false), wsholder.ErrDetached) })
	f.manager.Scan()
	if got := terminalChild(t, f.manager, info.ID).PID; got != child.PID {
		t.Fatalf("reconnect pid %d want %d", got, child.PID)
	}
	// Lost-holder UX closes a browser socket during the transport outage.
	// Reconnect the viewer to the same hub and child after its census.
	_ = a.conn.Close()
	_ = b.conn.Close()
	a = f.open(t, info.ID, 0)
	terminalNativeSend(t, a, "resumed")
	a.waitText(t, "REPLY[resumed]")
	late := f.open(t, info.ID, 0)
	late.waitText(t, "REPLY[resumed]")
	late.assertContiguous(t, "reconnect replay", 1)
	f.d.Close()
	next := terminalNativeFixture(t, dir, tap)
	nativeTermWait(t, "replacement imports terminal", func() bool { return len(next.list(t, "livesession").Terminals) == 2 })
	if got := terminalChild(t, next.manager, info.ID).PID; got != child.PID {
		t.Fatalf("replacement pid %d want %d", got, child.PID)
	}
	c := next.open(t, info.ID, 0)
	c.waitText(t, "REPLY[resumed]")
	terminalNativeSend(t, c, "size")
	c.waitText(t, "SIZE[41,105]")
	term := next.d.terminals.get(info.ID)
	hold := term.join(0)
	defer term.leave(hold)
	terminalNativeSend(t, c, "exit")
	nativeTermWait(t, "exit retained for all viewers", func() bool { term.mu.Lock(); defer term.mu.Unlock(); return term.exited })
	d := next.open(t, info.ID, 0)
	nativeTermWait(t, "late viewer wrote replayed exit", func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.exit != nil })
	if terminalChild(t, next.manager, info.ID).State != "exited" {
		t.Fatal("exit not retained")
	}
	probe := term.join(1)
	if probe == nil {
		t.Fatal("join sealed before pending viewer drained")
	}
	term.leave(probe)
	term.leave(hold)
	terminalExitReceived(t, c)
	terminalExitReceived(t, d)
	nativeTermWait(t, "only exited terminal reaped", func() bool {
		list := next.manager.List().Holders
		return len(list) == 1 && list[0].ID == sibling.ID && list[0].Child.State == "running"
	})
	if code, body := next.do(t, http.MethodPost, "/holders/"+sibling.ID+"/stop", ""); code != http.StatusNoContent {
		t.Fatalf("gp stop route %d %s", code, body)
	}
}

type terminalListingHost struct {
	TerminalHost
	listing wsholder.Listing
}

func (h *terminalListingHost) List() wsholder.Listing { return h.listing }
func TestTerminalIncompleteCensusPreservesBindings(t *testing.T) {
	h := &terminalListingHost{listing: wsholder.Listing{Holders: []wsholder.Info{{ID: "gp-known-1", Attached: true, Session: json.RawMessage(`{"kind":"terminal"}`)}}}}
	ts := newTerminals(h, io.Discard)
	term := ts.get("gp-known-1")
	v := term.join(0)
	h.listing = wsholder.Listing{Incomplete: true}
	ts.sync()
	if ts.get(term.id) != term || term.ended || v.last {
		t.Fatal("incomplete inventory ended binding")
	}
	h.listing = wsholder.Listing{}
	ts.sync()
	if ts.get(term.id) != nil || !term.ended {
		t.Fatal("complete inventory did not end missing terminal")
	}
}

var _ TerminalHost = (*holderhub.Hub)(nil)

type terminalOperationHost struct {
	TerminalHost
	inputErr, resizeErr error
	input               []byte
	resizes             [][2]int
}

func (h *terminalOperationHost) Input(_ string, b []byte, _ bool) error {
	h.input = append([]byte(nil), b...)
	return h.inputErr
}
func (h *terminalOperationHost) Resize(_ string, r, c int) error {
	h.resizes = append(h.resizes, [2]int{r, c})
	return h.resizeErr
}
func TestTerminalAndPiLoginMapOnlyDetachedAndCacheSuccessfulSizes(t *testing.T) {
	other := errors.New("input refused")
	for _, pi := range []bool{false, true} {
		t.Run(fmt.Sprintf("pi=%v", pi), func(t *testing.T) {
			h := &terminalOperationHost{}
			term := &terminal{id: "gp-operations-1", host: h, viewers: map[*termViewer]struct{}{}}
			login := &piLoginAttempt{holderID: term.id, host: h, viewers: map[*termViewer]struct{}{}}
			viewer := &termViewer{}
			input := func(b []byte) error {
				if pi {
					return login.input(viewer, b)
				}
				return term.input(viewer, b)
			}
			size := func(r, c int) {
				if pi {
					login.resize(viewer, r, c)
				} else {
					term.resize(viewer, r, c)
				}
			}
			dims := func() (int, int) {
				if pi {
					return login.rows, login.cols
				}
				return term.rows, term.cols
			}
			raw := []byte{0, 0xff, 0x80, 0x1b, 13}
			if err := input(raw); err != nil || !bytes.Equal(h.input, raw) {
				t.Fatalf("binary input %x %v", h.input, err)
			}
			for _, err := range []error{other, fmt.Errorf("transport: %w", wsholder.ErrDetached)} {
				h.inputErr = err
				got := input(raw)
				if errors.Is(err, wsholder.ErrDetached) {
					if !errors.Is(got, errTerminalLost) {
						t.Fatalf("detached error %v", got)
					}
				} else if got != other {
					t.Fatalf("refusal lost: %v", got)
				}
			}
			h.resizeErr = other
			size(31, 97)
			if r, c := dims(); r != 0 || c != 0 {
				t.Fatalf("failed size cached %d,%d", r, c)
			}
			h.resizeErr = nil
			size(31, 97)
			size(31, 97)
			if r, c := dims(); r != 31 || c != 97 || len(h.resizes) != 2 {
				t.Fatalf("successful size/cache %d,%d calls=%v", r, c, h.resizes)
			}
		})
	}
}

func terminalCwdHash(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	sum := sha256.Sum256([]byte(path))
	return fmt.Sprintf("%x", sum[:8])
}
