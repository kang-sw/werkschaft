//go:build darwin

// Command relaylive is the TestRelayLiveLaunchd helper. The test builds it as
// ws-mcp with one random relay label scope linked into both
// wsdashboard.relayLabelScopeForTest and main.relayScope; every role refuses
// to run unless the two match a valid scope, so an unscoped build can never
// submit a production-labelled launchd job. Every role reports to the test
// over the WS_RELAYLIVE_CTL socket and exits as soon as that connection ends,
// so a failed or killed test leaves no worker behind.
//
// Roles (exact argv[1], as production dispatches them):
//
//	daemon-start --mode cold|replace|sibling  starter (or disposable sibling)
//	dashboard-relay <socket> <nonce> <label>  wsdashboard.DashboardRelayMain
//	dashboard ...                             relay intake, identity, report
//	grandchild                                detached Setsid worker
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sync"
	"syscall"
	"time"
	_ "unsafe" // go:linkname reads the linked wsdashboard scope

	"golang.org/x/sys/unix"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"github.com/kang-sw/devenv/internal/wsproctree"
)

// relayScope is linker-injected together with the wsdashboard scope.
var relayScope string

//go:linkname linkedRelayScope github.com/kang-sw/devenv/internal/wsdashboard.relayLabelScopeForTest
var linkedRelayScope string

var scopePattern = regexp.MustCompile(`^[a-z0-9]{1,16}$`)

// darwinSZOMB is the kinfo_proc p_stat value of a zombie.
const darwinSZOMB = 5

// msg is the line-delimited JSON control record (mirrored by the test).
type msg struct {
	Role, Mode, Event, Cmd, Err   string
	PID, PPID, SID                int
	Starter, Sibling              int
	Birth                         string
	Args, ParentArgv              []string
	ParentImage, Image            string
	Preflight                     bool
	Census, Survivors, After      []wsproctree.Survivor
	CensusErr, ForceErr, AfterErr string
	Terminated                    []int
	Denied                        []string
}

func main() {
	if !scopePattern.MatchString(relayScope) || linkedRelayScope != relayScope {
		fmt.Fprintln(os.Stderr, "relaylive: refusing to run without a verified relay label scope")
		os.Exit(2)
	}
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	args := os.Args[2:]
	switch os.Args[1] {
	case "dashboard":
		daemon(args)
	case wsproctree.DashboardRelayCommand:
		relay(args)
	case "daemon-start":
		starter(args)
	case "grandchild":
		grandchild()
	}
	os.Exit(2)
}

// relay runs the real relay only for a label inside this build's scope.
func relay(args []string) {
	label := regexp.MustCompile(`^dev\.ws\.dashboard-test\.` + relayScope + `\.[0-9a-f]{32}$`)
	if len(args) < 3 || !label.MatchString(args[2]) {
		fmt.Fprintln(os.Stderr, "relaylive: relay label is outside the test scope")
		os.Exit(2)
	}
	if wsdashboard.DashboardRelayMain(args) != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func starter(args []string) {
	mode := ""
	if len(args) == 2 && args[0] == "--mode" {
		mode = args[1]
	}
	c := dial(msg{Role: "starter", Mode: mode})
	exe, err := os.Executable()
	dir := os.Getenv("WS_RELAYLIVE_DIR")
	daemonArgs := wsdashboard.DaemonArgs(0, false, 0)
	switch {
	case mode == "sibling":
	case err != nil || dir == "":
		c.send(msg{Event: "error", Err: fmt.Sprintf("starter setup: dir=%q err=%v", dir, err)})
	case mode == "cold":
		done, err := wsdashboard.SpawnDetachedContextWithExit(context.Background(), exe, daemonArgs, dir, false)
		c.send(msg{Event: "spawned", Err: errString(err)})
		if err == nil {
			go func() { c.send(msg{Event: "done", Err: errString(<-done)}) }()
		}
	case mode == "replace":
		admit, err := wsdashboard.PrepareDetachedSuccessor(context.Background(), exe, daemonArgs, dir, false)
		c.send(msg{Event: "prepared", Err: errString(err)})
		if err == nil {
			c.send(msg{Event: "admitted", Err: errString(admit(true))})
		}
	default:
		c.send(msg{Event: "error", Err: "unknown starter mode " + mode})
	}
	c.serve(nil)
}

func daemon(args []string) {
	// Production order: relay intake first, then the identity line.
	args = wsdashboard.AcceptDashboardRelay(args)
	if err := wsexecidentity.VerifyEnvironment(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	hello := msg{Role: "daemon", PPID: os.Getppid(), Args: args}
	// Read-only targeted proof of the kernel parent (the relay is still held
	// at the test's launchctl gate). No cutover backend is installed yet.
	if p, found, err := wsproctree.InspectRelayProcess(context.Background(), hello.PPID); err == nil && found {
		hello.ParentArgv, hello.ParentImage = p.Cmdline, p.ImagePath
	}
	hello.Image, _ = os.Executable()
	if slices.Contains(args, "--desktop-preflight") {
		// Nothing else is ever written to stdout: its reader may be gone.
		hello.Preflight = wsdashboard.AwaitDesktopPreflight(os.Stdin, os.Stdout)
	}
	c := dial(hello)
	c.serve(func(m msg) {
		switch m.Cmd {
		case "grandchild":
			c.send(spawnGrandchild())
		case "forcestop":
			c.send(scopedForceStop(c, m))
		}
	})
}

func spawnGrandchild() msg {
	out := msg{Event: "grandchild"}
	self, err := os.Executable()
	if err != nil {
		out.Err = err.Error()
		return out
	}
	cmd := exec.Command(self, "grandchild")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		out.Err = err.Error()
		return out
	}
	go func() { _ = cmd.Wait() }()
	out.PID = cmd.Process.Pid
	return out
}

func grandchild() {
	sid, _ := unix.Getsid(0)
	dial(msg{Role: "grandchild", PPID: os.Getppid(), SID: sid}).serve(nil)
}

// scopedForceStop runs the real Census/ForceStop core against a universe of
// known test processes only. Kernel identity snapshots are taken through the
// production targeted Inspect before the scoped backend is installed (after
// the real relay intake committed this daemon's ancestry); from then on every
// row is re-proven by pid and start time, and only the disposable sibling may
// be terminated. The detached grandchild is deliberately outside the universe.
func scopedForceStop(c *ctl, m msg) msg {
	out := msg{Event: "forcestop"}
	ctx := context.Background()
	dir := os.Getenv("WS_RELAYLIVE_DIR")
	if os.Getppid() != 1 || dir == "" {
		out.Err = fmt.Sprintf("relay still parents the daemon (ppid %d) or no state dir", os.Getppid())
		return out
	}
	snap := map[int]wsproctree.ProcInfo{}
	for _, pid := range []int{os.Getpid(), m.Starter} {
		if err := snapshotChain(ctx, snap, pid); err != nil {
			out.Err = err.Error()
			return out
		}
	}
	sib, found, err := wsproctree.InspectRelayProcess(ctx, m.Sibling)
	_, inChain := snap[m.Sibling]
	switch {
	case err != nil || !found:
		out.Err = fmt.Sprintf("sibling %d: found=%t err=%v", m.Sibling, found, err)
	case inChain:
		out.Err = fmt.Sprintf("sibling %d is inside a protected chain", m.Sibling)
	case !starterShaped(sib) || !starterShaped(snap[m.Starter]):
		out.Err = "starter or sibling is not a daemon-start process"
	}
	if out.Err != "" {
		return out
	}
	snap[sib.PID] = sib
	b := &scopedBackend{self: os.Getpid(), user: fmt.Sprintf("uid:%d", os.Geteuid()), snap: snap, allow: sib, ctl: c}
	wsproctree.InstallCutoverBackend(b)
	// This harness tests relay attestation, not cache-root isolation. The
	// sibling runs <top>/tool/ws-mcp, which names no cache root, and dir is a
	// non-default temp directory, so the default cache-isolated scope would
	// spare it as Unknown. The global scope is safe here: the backend knows
	// only the snapshotted test processes and may end only the sibling.
	opts := wsproctree.CutoverOptions{Scope: wsproctree.ScopeGlobalSameUser, Action: "relaylive"}
	out.Census, err = wsproctree.CensusWithOptions(ctx, dir, opts)
	out.CensusErr = errString(err)
	out.Survivors, err = wsproctree.ForceStopWithOptions(ctx, dir, opts)
	out.ForceErr = errString(err)
	out.After, err = wsproctree.CensusWithOptions(ctx, dir, opts)
	out.AfterErr = errString(err)
	b.mu.Lock()
	out.Terminated, out.Denied = b.terminated, b.denied
	b.mu.Unlock()
	return out
}

func starterShaped(p wsproctree.ProcInfo) bool {
	return p.CmdlineKnown && len(p.Cmdline) >= 2 && p.Cmdline[1] == "daemon-start"
}

// snapshotChain records pid and its kernel ancestors up to a parentless
// process (launchd).
func snapshotChain(ctx context.Context, snap map[int]wsproctree.ProcInfo, pid int) error {
	for range 64 {
		if _, ok := snap[pid]; ok {
			return nil
		}
		p, found, err := wsproctree.InspectRelayProcess(ctx, pid)
		if err != nil || !found {
			return fmt.Errorf("snapshot pid %d: found=%t err=%v", pid, found, err)
		}
		snap[pid] = p
		if p.PPID <= 0 || p.PPID == pid {
			return nil
		}
		pid = p.PPID
	}
	return errors.New("ancestor chain is too deep")
}

type scopedBackend struct {
	self  int
	user  string
	snap  map[int]wsproctree.ProcInfo
	allow wsproctree.ProcInfo
	ctl   *ctl

	mu         sync.Mutex
	terminated []int
	denied     []string
}

func (b *scopedBackend) SelfPID() int                                { return b.self }
func (b *scopedBackend) CurrentUser(context.Context) (string, error) { return b.user, nil }

func (b *scopedBackend) List(context.Context) ([]wsproctree.ProcInfo, error) {
	var out []wsproctree.ProcInfo
	for pid := range b.snap {
		p, found, err := b.fresh(pid)
		if err != nil {
			return nil, err
		}
		if found {
			out = append(out, p)
		}
	}
	return out, nil
}

func (b *scopedBackend) Inspect(_ context.Context, pid int) (wsproctree.ProcInfo, bool, error) {
	return b.fresh(pid)
}

// fresh re-reads one snapshotted pid from the kernel; it is the same
// incarnation only while its start time still matches. Unknown pids fail.
func (b *scopedBackend) fresh(pid int) (wsproctree.ProcInfo, bool, error) {
	p, ok := b.snap[pid]
	if !ok {
		return wsproctree.ProcInfo{}, false, fmt.Errorf("pid %d is outside the test scope", pid)
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		if errors.Is(err, unix.ESRCH) || errors.Is(unix.Kill(pid, 0), unix.ESRCH) {
			return wsproctree.ProcInfo{}, false, nil
		}
		return wsproctree.ProcInfo{}, false, err
	}
	st := kp.Proc.P_starttime
	if kp.Proc.P_stat == darwinSZOMB || !time.Unix(st.Sec, int64(st.Usec)*1000).Equal(p.BirthTime) {
		return wsproctree.ProcInfo{}, false, nil
	}
	p.PPID = int(kp.Eproc.Ppid)
	return p, true, nil
}

// Terminate permits exactly the disposable sibling incarnation and asks the
// test, its parent, to end it over the control connection. Every other
// request, the attested starter included, is refused and recorded.
func (b *scopedBackend) Terminate(_ context.Context, p wsproctree.ProcInfo, _ bool) error {
	fresh, found, err := b.fresh(p.PID)
	if err == nil && !found {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil || p.PID != b.allow.PID || p.Birth != b.allow.Birth || !fresh.BirthTime.Equal(b.allow.BirthTime) {
		b.denied = append(b.denied, fmt.Sprintf("pid %d birth %q", p.PID, p.Birth))
		return fmt.Errorf("relaylive: termination of pid %d refused outside the disposable sibling", p.PID)
	}
	b.ctl.send(msg{Event: "terminate", PID: p.PID, Birth: p.Birth})
	if r := <-b.ctl.replies; r.Cmd != "terminated" {
		return errors.New("relaylive: the test refused the sibling termination")
	}
	b.terminated = append(b.terminated, p.PID)
	return nil
}

type ctl struct {
	mu      sync.Mutex
	conn    net.Conn
	cmds    chan msg
	replies chan msg
}

func dial(hello msg) *ctl {
	conn, err := net.Dial("unix", os.Getenv("WS_RELAYLIVE_CTL"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "relaylive: control connection:", err)
		os.Exit(3)
	}
	c := &ctl{conn: conn, cmds: make(chan msg, 8), replies: make(chan msg, 1)}
	go c.read()
	hello.PID = os.Getpid()
	c.send(hello)
	return c
}

// read is the worker lifeline: any end of the test connection exits.
func (c *ctl) read() {
	dec := json.NewDecoder(c.conn)
	for {
		var m msg
		if err := dec.Decode(&m); err != nil {
			os.Exit(3)
		}
		if m.Cmd == "terminated" || m.Cmd == "refused" {
			c.replies <- m
			continue
		}
		c.cmds <- m
	}
}

func (c *ctl) send(m msg) {
	b, err := json.Marshal(m)
	if err != nil {
		os.Exit(3)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.conn.Write(append(b, '\n')); err != nil {
		os.Exit(3)
	}
}

// serve answers ping and exit and hands other commands to handle; it never
// returns (the lifeline exits the process).
func (c *ctl) serve(handle func(msg)) {
	for m := range c.cmds {
		switch m.Cmd {
		case "exit":
			os.Exit(0)
		case "ping":
			c.send(msg{Event: "pong", PPID: os.Getppid()})
		default:
			if handle != nil {
				handle(m)
			}
		}
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
