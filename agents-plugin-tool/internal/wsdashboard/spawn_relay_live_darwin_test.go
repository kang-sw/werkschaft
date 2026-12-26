//go:build darwin

package wsdashboard

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/kang-sw/devenv/internal/wsproctree"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// relayLiveMsg mirrors the control record of testdata/relaylive.
type relayLiveMsg struct {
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

// TestRelayLiveLaunchd is the ticket 261224 Phase 2 gate on the real gui
// launchd domain. Its helper is built with one random relay label scope, so
// the only jobs it can submit are dev.ws.dashboard-test.<scope>.<32hex>; the
// test's launchctl wrapper forwards nothing else, and cleanup boots out only
// labels the wrapper logged. Every helper exits when its control connection
// to this test ends, and the gate FIFO reaches EOF when this test exits.
func TestRelayLiveLaunchd(t *testing.T) {
	if testing.Short() {
		t.Skip("real launchd gate")
	}
	if err := exec.Command("/bin/launchctl", "print", fmt.Sprintf("gui/%d", os.Getuid())).Run(); err != nil {
		t.Skipf("no gui launchd domain: %v", err)
	}
	var rnd [5]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		t.Fatal(err)
	}
	scope := "rl" + hex.EncodeToString(rnd[:])
	base := os.TempDir()
	if len(base) > 40 {
		base = "/tmp" // keep every relay and control socket under sun_path
	}
	top, err := os.MkdirTemp(base, "wsrl-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(top); err != nil {
			t.Errorf("remove %s: %v", top, err)
		}
	})
	if top, err = filepath.EvalSymlinks(top); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { relayLiveNoScopedJobs(t, scope) })
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go toolchain unavailable: %v", err)
	}
	helper := filepath.Join(top, "tool", "ws-mcp")
	ldflags := fmt.Sprintf("-X github.com/kang-sw/devenv/internal/wsdashboard.relayLabelScopeForTest=%s -X main.relayScope=%s", scope, scope)
	if out, err := exec.Command(goBin, "build", "-o", helper, "-ldflags", ldflags, "./testdata/relaylive").CombinedOutput(); err != nil {
		t.Fatalf("build scoped helper: %v\n%s", err, out)
	}
	t.Logf("relay label scope %s, helper %s", scope, helper)

	t.Run("ColdInteractive", func(t *testing.T) {
		r := newRelayLiveRig(t, top, "c", scope, helper, true)
		starter, starterReaped := r.start(true, "cold")
		st := r.peer("starter")
		if st.hello.PID != starter.Process.Pid {
			t.Fatalf("starter pid %d, taskpolicy pid %d: taskpolicy did not exec in place", st.hello.PID, starter.Process.Pid)
		}
		if m := st.recv("spawned"); m.Err != "" {
			t.Fatalf("cold relay start: %s", m.Err)
		}
		d := r.peer("daemon")
		label, relay := r.checkRelayDaemon(d, st, DaemonArgs(0, false, 0)[1:])

		// (c) a detached Setsid grandchild started while the relay still
		// parents the daemon.
		d.send(relayLiveMsg{Cmd: "grandchild"})
		if m := d.recv("grandchild"); m.Err != "" {
			t.Fatalf("grandchild: %s", m.Err)
		}
		g := r.peer("grandchild")
		if g.hello.PPID != d.hello.PID || g.hello.SID != g.hello.PID {
			t.Fatalf("grandchild ppid %d sid %d, want ppid %d sid %d", g.hello.PPID, g.hello.SID, d.hello.PID, g.hello.PID)
		}
		// (a) priority: the clamped starter vs the launchd-started tree.
		sp, dp, gp := relayLivePri(t, st.hello.PID), relayLivePri(t, d.hello.PID), relayLivePri(t, g.hello.PID)
		t.Logf("cold: label %s relay pid %d daemon pid %d grandchild pid %d; pri starter %d daemon %d grandchild %d", label, relay, d.hello.PID, g.hello.PID, sp, dp, gp)
		if sp >= 31 || dp < 31 || gp < 31 {
			t.Fatalf("pri starter %d (want clamped <31), daemon %d and grandchild %d (want >=31)", sp, dp, gp)
		}
		r.releaseRelay(label, relay)
		if ppid := d.ping(); ppid != 1 {
			t.Fatalf("daemon ppid after relay exit = %d, want launchd", ppid)
		}
		g.ping()
		r.checkRealLog(label)

		// (b) in-daemon ForceStop: the accepted attestation protects the
		// starter while the unattested sibling is terminated.
		_, siblingReaped := r.start(false, "sibling")
		sib := r.peer("starter")
		if sib.hello.Mode != "sibling" {
			t.Fatalf("second starter-role peer is %q, want sibling", sib.hello.Mode)
		}
		d.send(relayLiveMsg{Cmd: "forcestop", Starter: st.hello.PID, Sibling: sib.hello.PID})
		m := d.recv("")
		if m.Event != "terminate" {
			t.Fatalf("forcestop asked no termination: %+v", m)
		}
		if m.PID != sib.hello.PID || m.Birth != r.procs[sib.hello.PID] {
			d.send(relayLiveMsg{Cmd: "refused"})
			t.Fatalf("termination requested for pid %d birth %q, want sibling %d birth %q", m.PID, m.Birth, sib.hello.PID, r.procs[sib.hello.PID])
		}
		sib.send(relayLiveMsg{Cmd: "exit"})
		wstestutil.WaitSignal(t, "sibling reaped", siblingReaped)
		d.send(relayLiveMsg{Cmd: "terminated"})
		res := d.recv("forcestop")
		t.Logf("forcestop: census %+v survivors %+v after %+v terminated %v denied %v", res.Census, res.Survivors, res.After, res.Terminated, res.Denied)
		want := []wsproctree.Survivor{{PID: sib.hello.PID, Image: "ws-mcp"}}
		if res.Err != "" || res.CensusErr != "" || res.ForceErr != "" || res.AfterErr != "" ||
			!slices.Equal(res.Census, want) || len(res.Survivors) != 0 || len(res.After) != 0 ||
			!slices.Equal(res.Terminated, []int{sib.hello.PID}) || len(res.Denied) != 0 {
			t.Fatalf("scoped ForceStop = %+v", res)
		}
		if st.ping() <= 1 {
			t.Fatal("attested starter lost its parent")
		}

		// Exit EOF: the starter learns the daemon exit through the
		// exit-notify pipe while the detached grandchild survives.
		d.send(relayLiveMsg{Cmd: "exit"})
		if m := st.recv("done"); m.Err != errRelayDaemonExited.Error() {
			t.Fatalf("starter done = %q, want %q", m.Err, errRelayDaemonExited)
		}
		t.Logf("grandchild survives daemon exit with ppid %d", g.ping())
		g.send(relayLiveMsg{Cmd: "exit"})
		st.send(relayLiveMsg{Cmd: "exit"})
		wstestutil.WaitSignal(t, "starter reaped", starterReaped)
		r.checkStderr(false)
	})

	t.Run("ReplaceInteractive", func(t *testing.T) {
		r := newRelayLiveRig(t, top, "r", scope, helper, true)
		_, starterReaped := r.start(true, "replace")
		st := r.peer("starter")
		if m := st.recv("prepared"); m.Err != "" {
			t.Fatalf("replace relay prepare: %s", m.Err)
		}
		if m := st.recv("admitted"); m.Err != "" {
			t.Fatalf("replace admission: %s", m.Err)
		}
		d := r.peer("daemon")
		if !d.hello.Preflight {
			t.Fatal("successor did not pass the desktop preflight admission")
		}
		wantArgs := append(DaemonArgs(0, false, 0)[1:], "--lock-wait", SuccessorLockWait.String(), "--desktop-preflight")
		label, relay := r.checkRelayDaemon(d, st, wantArgs)
		sp, dp := relayLivePri(t, st.hello.PID), relayLivePri(t, d.hello.PID)
		t.Logf("replace: label %s relay pid %d daemon pid %d; pri starter %d daemon %d", label, relay, d.hello.PID, sp, dp)
		if sp >= 31 || dp < 31 {
			t.Fatalf("pri starter %d (want clamped <31), daemon %d (want >=31)", sp, dp)
		}
		r.releaseRelay(label, relay)
		if ppid := d.ping(); ppid != 1 {
			t.Fatalf("daemon ppid after relay exit = %d, want launchd", ppid)
		}
		r.checkRealLog(label)
		d.send(relayLiveMsg{Cmd: "exit"})
		birth := r.procs[d.hello.PID]
		wstestutil.Wait(t, "replace daemon exit", func() (bool, string) {
			return !relayLiveAlive(d.hello.PID, birth), "daemon alive"
		})
		st.send(relayLiveMsg{Cmd: "exit"})
		wstestutil.WaitSignal(t, "starter reaped", starterReaped)
		r.checkStderr(false)
	})

	t.Run("FallbackClamped", func(t *testing.T) {
		r := newRelayLiveRig(t, top, "f", scope, helper, false)
		_, starterReaped := r.start(true, "cold")
		st := r.peer("starter")
		if m := st.recv("spawned"); m.Err != "" {
			t.Fatalf("fallback start: %s", m.Err)
		}
		d := r.peer("daemon")
		if d.hello.PPID != st.hello.PID || len(d.hello.ParentArgv) < 2 || d.hello.ParentArgv[1] != "daemon-start" {
			t.Fatalf("fallback daemon ppid %d parent argv %q, want the starter %d", d.hello.PPID, d.hello.ParentArgv, st.hello.PID)
		}
		if !slices.Equal(d.hello.Args, DaemonArgs(0, false, 0)[1:]) || d.hello.Image != r.canonical() {
			t.Fatalf("fallback daemon args %q image %q", d.hello.Args, d.hello.Image)
		}
		sp, dp := relayLivePri(t, st.hello.PID), relayLivePri(t, d.hello.PID)
		t.Logf("fallback: daemon pid %d; pri starter %d daemon %d", d.hello.PID, sp, dp)
		if sp >= 31 || dp >= 31 {
			t.Fatalf("direct fallback pri starter %d daemon %d, want both clamped <31", sp, dp)
		}
		lines := r.logLines()
		if len(lines) != 2 || !strings.HasPrefix(lines[0], fmt.Sprintf("bootstrap gui/%d /", os.Getuid())) ||
			!r.labelRE("bootout gui/"+strconv.Itoa(os.Getuid())+"/").MatchString(lines[1]) {
			t.Fatalf("fake launchctl calls %q, want one bootstrap and one scoped bootout", lines)
		}
		d.send(relayLiveMsg{Cmd: "exit"})
		if m := st.recv("done"); m.Err != "" {
			t.Fatalf("direct daemon exit = %q, want clean", m.Err)
		}
		st.send(relayLiveMsg{Cmd: "exit"})
		wstestutil.WaitSignal(t, "starter reaped", starterReaped)
		r.checkStderr(true)
	})
}

type relayLiveRig struct {
	t                                *testing.T
	scope, helper, root, state, logp string
	env                              []string
	ln                               *net.UnixListener
	gate                             *os.File
	conns                            []net.Conn
	pending                          []*relayLivePeer
	procs                            map[int]string // tracked pid -> birth
}

type relayLivePeer struct {
	t     *testing.T
	conn  net.Conn
	dec   *json.Decoder
	hello relayLiveMsg
}

const relayLiveRealLaunchctl = `#!/bin/sh
echo "$*" >> '@LOG@'
lbl='dev\.ws\.dashboard-test\.@SCOPE@\.[0-9a-f]{32}'
case "$1" in
bootstrap)
  [ $# -eq 3 ] && [ "$2" = gui/@UID@ ] || exit 64
  case "$3" in */wsr-*/job.plist) ;; *) exit 64 ;; esac
  label=$(/usr/bin/plutil -extract Label raw -o - "$3") || exit 64
  printf '%s\n' "$label" | /usr/bin/grep -Eqx "$lbl" || exit 64
  echo "label $label" >> '@LOG@'
  exec /bin/launchctl "$@" ;;
print|bootout)
  [ $# -eq 2 ] || exit 64
  printf '%s\n' "$2" | /usr/bin/grep -Eqx "gui/@UID@/$lbl" || exit 64
  [ "$1" = print ] && read -r _ < '@GATE@'
  exec /bin/launchctl "$@" ;;
esac
exit 64
`

const relayLiveFakeLaunchctl = `#!/bin/sh
echo "$*" >> '@LOG@'
[ "$1" = bootout ] && exit 0
exit 1
`

func newRelayLiveRig(t *testing.T, top, name, scope, helper string, real bool) *relayLiveRig {
	root := filepath.Join(top, name)
	r := &relayLiveRig{t: t, scope: scope, helper: helper, root: root, state: filepath.Join(root, "state"), logp: filepath.Join(root, "launchctl.log"), procs: map[int]string{}}
	for _, d := range []string{"home", "cache", "t", "state", "bin"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	gatePath := filepath.Join(root, "gate")
	if err := unix.Mkfifo(gatePath, 0o600); err != nil {
		t.Fatal(err)
	}
	script := relayLiveFakeLaunchctl
	if real {
		script = relayLiveRealLaunchctl
	}
	script = strings.NewReplacer("@LOG@", r.logp, "@GATE@", gatePath, "@SCOPE@", scope, "@UID@", strconv.Itoa(os.Getuid())).Replace(script)
	if err := os.WriteFile(filepath.Join(root, "bin", "launchctl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(root, "ctl.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	r.ln = ln
	// Held read-write so neither side blocks on open; closing it (or this
	// process dying) hands every gated launchctl print an EOF.
	if r.gate, err = os.OpenFile(gatePath, os.O_RDWR, 0); err != nil {
		ln.Close()
		t.Fatal(err)
	}
	r.env = []string{
		"PATH=" + filepath.Join(root, "bin") + ":/usr/bin:/bin:/usr/sbin:/sbin",
		"HOME=" + filepath.Join(root, "home"),
		"TMPDIR=" + filepath.Join(root, "t"),
		"WS_CACHE_HOME=" + filepath.Join(root, "cache"),
		"WS_RELAYLIVE_CTL=" + sock,
		"WS_RELAYLIVE_DIR=" + r.state,
	}
	// Cleanups run last-registered first: close lifelines, boot out exact
	// logged labels, wait for every tracked worker, then kill by identity.
	t.Cleanup(r.killLeftovers)
	t.Cleanup(func() {
		wstestutil.Wait(t, "tracked test workers exit", func() (bool, string) {
			for pid, birth := range r.procs {
				if relayLiveAlive(pid, birth) {
					return false, fmt.Sprintf("pid %d alive", pid)
				}
			}
			return true, ""
		})
	})
	t.Cleanup(r.bootoutLogged)
	t.Cleanup(r.close)
	return r
}

func (r *relayLiveRig) close() {
	for _, c := range r.conns {
		_ = c.Close()
	}
	_ = r.ln.Close()
	_ = r.gate.Close()
}

func (r *relayLiveRig) killLeftovers() {
	for pid, birth := range r.procs {
		if relayLiveAlive(pid, birth) {
			_ = unix.Kill(pid, unix.SIGKILL)
			r.t.Errorf("killed leftover test worker pid %d birth %s", pid, birth)
		}
	}
}

// bootoutLogged boots out only labels this rig's wrapper accepted, and only
// while launchd still has them.
func (r *relayLiveRig) bootoutLogged() {
	for _, line := range r.logLines() {
		label, ok := strings.CutPrefix(line, "label ")
		if !ok || !r.labelRE("").MatchString(label) {
			continue
		}
		target := fmt.Sprintf("gui/%d/%s", os.Getuid(), label)
		if exec.Command("/bin/launchctl", "print", target).Run() == nil {
			out, err := exec.Command("/bin/launchctl", "bootout", target).CombinedOutput()
			r.t.Logf("cleanup booted out %s: %v %s", target, err, out)
		}
	}
	relayLiveNoScopedJobs(r.t, r.scope)
}

func relayLiveNoScopedJobs(t *testing.T, scope string) {
	out, err := exec.Command("/bin/launchctl", "list").Output()
	if err != nil {
		t.Errorf("launchctl list: %v", err)
		return
	}
	if strings.Contains(string(out), "dev.ws.dashboard-test."+scope+".") {
		t.Errorf("launchd still lists scope %s jobs:\n%s", scope, out)
	}
}

func (r *relayLiveRig) labelRE(prefix string) *regexp.Regexp {
	return regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `dev\.ws\.dashboard-test\.` + r.scope + `\.[0-9a-f]{32}$`)
}

func (r *relayLiveRig) canonical() string {
	return filepath.Join(r.state, stagedBinDir, stableDaemonName)
}

func (r *relayLiveRig) logLines() []string {
	b, err := os.ReadFile(r.logp)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// start launches the helper's daemon-start role, through a utility clamp
// when clamped, and closes the returned channel once it is reaped.
func (r *relayLiveRig) start(clamped bool, mode string) (*exec.Cmd, <-chan struct{}) {
	r.t.Helper()
	argv := []string{r.helper, "daemon-start", "--mode", mode}
	if clamped {
		argv = append([]string{"/usr/sbin/taskpolicy", "-c", "utility"}, argv...)
	}
	errLog, err := os.Create(filepath.Join(r.root, mode+".stderr"))
	if err != nil {
		r.t.Fatal(err)
	}
	defer errLog.Close()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env, cmd.Dir, cmd.Stderr = r.env, r.root, errLog
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	r.track(cmd.Process.Pid)
	reaped := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(reaped)
	}()
	return cmd, reaped
}

func (r *relayLiveRig) track(pid int) {
	if _, ok := r.procs[pid]; ok {
		return
	}
	birth, ok := relayLiveBirth(pid)
	if !ok {
		r.t.Fatalf("pid %d vanished before it could be tracked", pid)
	}
	r.procs[pid] = birth
}

// peer returns the next control connection whose hello names role.
func (r *relayLiveRig) peer(role string) *relayLivePeer {
	r.t.Helper()
	for i, p := range r.pending {
		if p.hello.Role == role {
			r.pending = slices.Delete(r.pending, i, i+1)
			return p
		}
	}
	for {
		_ = r.ln.SetDeadline(wstestutil.WaitDeadline(r.t))
		c, err := r.ln.Accept()
		if err != nil {
			r.t.Fatalf("waiting for %s: %v\n%s", role, err, r.diagnostics())
		}
		r.conns = append(r.conns, c)
		p := &relayLivePeer{t: r.t, conn: c, dec: json.NewDecoder(c)}
		p.hello = p.recv("")
		r.track(p.hello.PID)
		if p.hello.Role == role {
			return p
		}
		r.pending = append(r.pending, p)
	}
}

// checkRelayDaemon proves the daemon's kernel parent is the scoped relay
// job, run from the canonical image by launchd, and returns its label and pid.
func (r *relayLiveRig) checkRelayDaemon(d, st *relayLivePeer, wantArgs []string) (string, int) {
	r.t.Helper()
	h := d.hello
	relay := h.PPID
	if relay <= 1 || relay == st.hello.PID || len(h.ParentArgv) < 5 || h.ParentArgv[1] != "dashboard-relay" {
		r.t.Fatalf("daemon ppid %d parent argv %q: not relay-launched\n%s", relay, h.ParentArgv, r.diagnostics())
	}
	r.track(relay)
	label := h.ParentArgv[4]
	if !r.labelRE("").MatchString(label) {
		r.t.Fatalf("relay label %q outside scope %s", label, r.scope)
	}
	if h.ParentImage != r.canonical() || h.Image != r.canonical() {
		r.t.Fatalf("relay image %q daemon image %q, want %q", h.ParentImage, h.Image, r.canonical())
	}
	if kp, err := unix.SysctlKinfoProc("kern.proc.pid", relay); err != nil || kp.Eproc.Ppid != 1 {
		r.t.Fatalf("relay %d is not a launchd child: %v", relay, err)
	}
	if !slices.Equal(h.Args, wantArgs) {
		r.t.Fatalf("daemon args after relay intake %q, want %q", h.Args, wantArgs)
	}
	return label, relay
}

// releaseRelay opens the gate of the relay's self-bootout print and waits
// for the relay exit and its exact label to leave launchd.
func (r *relayLiveRig) releaseRelay(label string, relay int) {
	r.t.Helper()
	if _, err := r.gate.Write([]byte("go\n")); err != nil {
		r.t.Fatal(err)
	}
	birth := r.procs[relay]
	target := fmt.Sprintf("gui/%d/%s", os.Getuid(), label)
	wstestutil.Wait(r.t, "relay exit and label bootout", func() (bool, string) {
		if relayLiveAlive(relay, birth) {
			return false, "relay alive"
		}
		if exec.Command("/bin/launchctl", "print", target).Run() == nil {
			return false, "label still loaded"
		}
		return true, ""
	})
}

func (r *relayLiveRig) checkRealLog(label string) {
	r.t.Helper()
	lines := r.logLines()
	uid := strconv.Itoa(os.Getuid())
	want := []string{"label " + label, "print gui/" + uid + "/" + label, "bootout gui/" + uid + "/" + label}
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "bootstrap gui/"+uid+" /") || !strings.HasSuffix(lines[0], "/job.plist") || !slices.Equal(lines[1:], want) {
		r.t.Fatalf("launchctl calls %q, want bootstrap then %q", lines, want)
	}
}

func (r *relayLiveRig) checkStderr(fallback bool) {
	r.t.Helper()
	log := r.diagnostics()
	if got := strings.Contains(log, "dashboard relay unavailable, started directly"); got != fallback {
		r.t.Fatalf("direct-start diagnostic present=%t, want %t:\n%s", got, fallback, log)
	}
	for _, bad := range []string{"dashboard-relay:", "rejected", "cutover kills disabled"} {
		if strings.Contains(log, bad) {
			r.t.Fatalf("dashboard stderr reports %q:\n%s", bad, log)
		}
	}
}

func (r *relayLiveRig) diagnostics() string {
	var b strings.Builder
	for _, name := range []string{"state/dashboard.stderr.log.1", "state/dashboard.stderr.log", "cold.stderr", "replace.stderr", "sibling.stderr", "launchctl.log"} {
		if data, err := os.ReadFile(filepath.Join(r.root, name)); err == nil && len(data) > 0 {
			fmt.Fprintf(&b, "== %s\n%s", name, data)
		}
	}
	return b.String()
}

func (p *relayLivePeer) recv(event string) relayLiveMsg {
	p.t.Helper()
	_ = p.conn.SetReadDeadline(wstestutil.WaitDeadline(p.t))
	var m relayLiveMsg
	if err := p.dec.Decode(&m); err != nil {
		p.t.Fatalf("read %q from %s %d: %v", event, p.hello.Role, p.hello.PID, err)
	}
	if event != "" && m.Event != event {
		p.t.Fatalf("%s %d sent %+v, want event %q", p.hello.Role, p.hello.PID, m, event)
	}
	return m
}

func (p *relayLivePeer) send(m relayLiveMsg) {
	p.t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		p.t.Fatal(err)
	}
	_ = p.conn.SetWriteDeadline(wstestutil.WaitDeadline(p.t))
	if _, err := p.conn.Write(append(b, '\n')); err != nil {
		p.t.Fatalf("send %q to %s: %v", m.Cmd, p.hello.Role, err)
	}
}

// ping proves the peer is alive and returns its current parent pid.
func (p *relayLivePeer) ping() int {
	p.t.Helper()
	p.send(relayLiveMsg{Cmd: "ping"})
	return p.recv("pong").PPID
}

// relayLiveBirth reads pid's kernel start time in the cutover Birth format;
// a missing or zombie process has none.
func relayLiveBirth(pid int) (string, bool) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(kp.Proc.P_pid) != pid || kp.Proc.P_stat == 5 {
		return "", false
	}
	st := kp.Proc.P_starttime
	return fmt.Sprintf("%d.%06d", st.Sec, st.Usec), true
}

func relayLiveAlive(pid int, birth string) bool {
	b, ok := relayLiveBirth(pid)
	return ok && b == birth
}

func relayLivePri(t *testing.T, pid int) int {
	t.Helper()
	out, err := exec.Command("/bin/ps", "-o", "pri=", "-p", strconv.Itoa(pid)).Output()
	n, perr := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || perr != nil {
		t.Fatalf("ps pri of %d: %v %v %q", pid, err, perr, out)
	}
	return n
}
