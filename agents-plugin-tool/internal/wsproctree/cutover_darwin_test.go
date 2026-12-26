//go:build darwin

package wsproctree

// Darwin-tagged synthetic KERN_PROCARGS2 coverage. Every fixture is
// a hand-built byte buffer fed to the pure parser; no sysctl is ever
// issued for a real process.

import (
	"encoding/binary"
	"reflect"
	"testing"

	"golang.org/x/sys/unix"
)

func buildKernProcArgs2(argc uint32, execPath string, padding int, argv ...string) []byte {
	buf := make([]byte, 4)
	binary.LittleEndian.PutUint32(buf, argc)
	buf = append(buf, execPath...)
	buf = append(buf, 0)
	for range padding {
		buf = append(buf, 0)
	}
	for _, arg := range argv {
		buf = append(buf, arg...)
		buf = append(buf, 0)
	}
	return buf
}

func TestCutoverDarwinKernProcArgs2ExactParse(t *testing.T) {
	execPath := "/opt/werkschaft/bin/ws-mcp-dashboard"
	argv := []string{execPath, "holder", "serve", "--kind=core"}
	// NUL padding after the executable path must be skipped whole,
	// never counted as empty argv elements (the historical bug read
	// the padding as argv and lost the real arguments).
	for _, padding := range []int{0, 1, 3, 17} {
		gotPath, gotArgv, err := parseKernProcArgs2(buildKernProcArgs2(4, execPath, padding, argv...))
		if err != nil {
			t.Fatalf("padding %d: parse: %v", padding, err)
		}
		if gotPath != execPath {
			t.Fatalf("padding %d: exec path = %q, want %q", padding, gotPath, execPath)
		}
		if !reflect.DeepEqual(gotArgv, argv) {
			t.Fatalf("padding %d: argv = %q, want %q", padding, gotArgv, argv)
		}
	}
	// Environment strings trailing argv are not part of argv.
	buf := append(buildKernProcArgs2(2, "/usr/bin/python3", 2, "python3", "-u"), "FOO=bar\x00"...)
	_, gotArgv, err := parseKernProcArgs2(buf)
	if err != nil {
		t.Fatalf("env tail: parse: %v", err)
	}
	if want := []string{"python3", "-u"}; !reflect.DeepEqual(gotArgv, want) {
		t.Fatalf("env tail: argv = %q, want %q", gotArgv, want)
	}
	// A legitimately empty argv element after the padding survives.
	_, gotArgv, err = parseKernProcArgs2(buildKernProcArgs2(3, "/usr/bin/python3", 4, "python3", "", "x"))
	if err != nil {
		t.Fatalf("empty element: parse: %v", err)
	}
	if want := []string{"python3", "", "x"}; !reflect.DeepEqual(gotArgv, want) {
		t.Fatalf("empty element: argv = %q, want %q", gotArgv, want)
	}
}

func TestCutoverDarwinKernProcArgs2RejectsTruncated(t *testing.T) {
	cases := map[string][]byte{
		"empty buffer":      {},
		"argc zero":         buildKernProcArgs2(0, "/bin/x", 0),
		"unterminated exec": []byte{2, 0, 0, 0, '/', 'b', 'i', 'n'},
		"missing argv":      buildKernProcArgs2(3, "/bin/x", 0, "only-one"),
		"huge argc":         buildKernProcArgs2(0xffffffff, "/bin/x", 0, "a"),
		"padding only":      append([]byte{1, 0, 0, 0}, "/bin/x\x00\x00\x00\x00"...),
	}
	for name, buf := range cases {
		if _, _, err := parseKernProcArgs2(buf); err == nil {
			t.Errorf("%s: parse succeeded, want error", name)
		}
	}
}

func TestCutoverDarwinApplyProcArgsPrefersExecPath(t *testing.T) {
	// comm truncates "ws-mcp-dashboard-extra" to the canonical-looking
	// "ws-mcp-dashboard"; the actual executable path must win so the
	// lookalike is not a cutover root.
	p := ProcInfo{PID: 700, Image: "ws-mcp-dashboard"}
	applyDarwinProcArgs(&p, "/opt/bin/ws-mcp-dashboard-extra", []string{"/opt/bin/ws-mcp-dashboard-extra"})
	if p.Image != "ws-mcp-dashboard-extra" || p.ImagePath != "/opt/bin/ws-mcp-dashboard-extra" {
		t.Fatalf("applied identity = image %q path %q, want the exec-path identity", p.Image, p.ImagePath)
	}
	if canonicalFamilyImage(p) {
		t.Fatal("ws-mcp-dashboard-extra matched the canonical family via truncated comm")
	}
	// The exact canonical name at the same truncated comm stays a root.
	p = ProcInfo{PID: 701, Image: "ws-mcp-dashboard"}
	applyDarwinProcArgs(&p, "/opt/bin/ws-mcp-dashboard", []string{"/opt/bin/ws-mcp-dashboard", "holder", "serve"})
	if !canonicalFamilyImage(p) {
		t.Fatal("canonical exec path did not match the family")
	}
	if !p.CmdlineKnown || len(p.Cmdline) != 3 {
		t.Fatalf("cmdline = %q known=%v, want recorded argv", p.Cmdline, p.CmdlineKnown)
	}
}

// TestCutoverDarwinAmbiguousCommAndFailurePaths pins the pure
// Darwin adapter failure paths: a buffer-filling 16-byte comm is
// truncation-ambiguous, a procargs failure leaves it unverified
// (never a canonical root), argv[0] never clears that ambiguity,
// and only a kernel executable path replaces the identity. No
// sysctl is issued for a real process.
func TestCutoverDarwinAmbiguousCommAndFailurePaths(t *testing.T) {
	// Comm decoding: no NUL means the name filled the 16-byte field.
	full := make([]byte, 16)
	copy(full, "ws-mcp-dashboard")
	if name, trunc := darwinCommImage(full); name != "ws-mcp-dashboard" || !trunc {
		t.Fatalf("full comm = %q trunc=%v, want ws-mcp-dashboard true", name, trunc)
	}
	short := make([]byte, 16)
	copy(short, "ws-mcp")
	if name, trunc := darwinCommImage(short); name != "ws-mcp" || trunc {
		t.Fatalf("nul-terminated comm = %q trunc=%v, want ws-mcp false", name, trunc)
	}

	// Procargs failure on the ambiguous comm: unverified, not a root.
	p := ProcInfo{PID: 810, Image: "ws-mcp-dashboard"}
	applyDarwinProcArgsFailure(&p)
	if !p.ImageTruncatedUnverified {
		t.Fatal("procargs failure on a 16-byte comm did not mark it unverified")
	}
	if p.CmdlineAccessDenied {
		t.Fatal("non-python procargs failure set the python denied hint")
	}
	if canonicalFamilyImage(p) {
		t.Fatal("ambiguous truncated comm matched the canonical family")
	}
	if _, isRoot := osRootKind(p, nil); isRoot {
		t.Fatal("ambiguous truncated comm became a cutover root")
	}
	// Procargs failure on a Python image keeps the denied hint.
	py := ProcInfo{PID: 811, Image: "python3"}
	applyDarwinProcArgsFailure(&py)
	if !py.CmdlineAccessDenied || py.ImageTruncatedUnverified {
		t.Fatalf("python failure = denied %v unverified %v, want true false", py.CmdlineAccessDenied, py.ImageTruncatedUnverified)
	}

	// Empty execPath: argv[0] claims never establish identity.
	for _, argv0 := range []string{"/opt/bin/ws-mcp-dashboard", "/opt/bin/ws-mcp-dashboard-extra"} {
		q := ProcInfo{PID: 812, Image: "ws-mcp-dashboard", ImageTruncatedUnverified: true}
		applyDarwinProcArgs(&q, "", []string{argv0})
		if !q.ImageTruncatedUnverified || q.ImagePath != "" || q.Image != "ws-mcp-dashboard" {
			t.Fatalf("argv0 %q: image=%q path=%q unverified=%v, want unchanged truncated comm", argv0, q.Image, q.ImagePath, q.ImageTruncatedUnverified)
		}
		if canonicalFamilyImage(q) {
			t.Fatalf("argv0 %q authorized an unverified truncated comm", argv0)
		}
		if _, isRoot := osRootKind(q, nil); isRoot {
			t.Fatalf("argv0 %q made an unverified truncated comm a root", argv0)
		}
	}

	// Verified exec path for a lookalike: identity replaced, flag
	// cleared, still not canonical (excluded, not blocked).
	r := ProcInfo{PID: 813, Image: "ws-mcp-dashboard", ImageTruncatedUnverified: true}
	applyDarwinProcArgs(&r, "/opt/bin/ws-mcp-dashboard-extra", []string{"/opt/bin/ws-mcp-dashboard-extra"})
	if r.ImageTruncatedUnverified || r.Image != "ws-mcp-dashboard-extra" {
		t.Fatalf("lookalike exec path: image=%q unverified=%v, want extra false", r.Image, r.ImageTruncatedUnverified)
	}
	if canonicalFamilyImage(r) {
		t.Fatal("verified lookalike exec path matched the canonical family")
	}

	// Verified exec path for the canonical name clears and roots.
	s := ProcInfo{PID: 814, Image: "ws-mcp-dashboard", ImageTruncatedUnverified: true}
	applyDarwinProcArgs(&s, "/opt/bin/ws-mcp-dashboard", []string{"/opt/bin/ws-mcp-dashboard"})
	if s.ImageTruncatedUnverified || !canonicalFamilyImage(s) {
		t.Fatalf("canonical exec path: unverified=%v canonical=%v, want false true", s.ImageTruncatedUnverified, canonicalFamilyImage(s))
	}
	if kind, isRoot := osRootKind(s, nil); !isRoot || kind != rootImage {
		t.Fatalf("canonical verified row root = %v kind %v, want rootImage", isRoot, kind)
	}
}

// TestCutoverDarwinAmbiguousKinfoCommPaths builds a synthetic
// unix.KinfoProc whose P_comm is the real [17]byte layout (16 chars
// + NUL) and drives darwinProcInfo through both failure exits: a
// procargs error and a successful parse with an empty executable
// path. The exactly-16 NUL-terminated comm must stay unverified
// and non-authorizing on both paths; a shorter exact comm must
// not be flagged. The fixture is hand-built; no sysctl is issued.
func TestCutoverDarwinAmbiguousKinfoCommPaths(t *testing.T) {
	makeKP := func(pid int32, comm string) unix.KinfoProc {
		var kp unix.KinfoProc
		copy(kp.Proc.P_comm[:], comm)
		kp.Proc.P_pid = pid
		kp.Eproc.Ppid = 1
		kp.Eproc.Ucred.Uid = 501
		kp.Proc.P_starttime.Sec = 1700000000
		kp.Proc.P_starttime.Usec = 123456
		return kp
	}

	// Exactly 16 chars + NUL at [16]: ambiguous despite the NUL.
	kp := makeKP(820, "ws-mcp-dashboard")
	if kp.Proc.P_comm[16] != 0 {
		t.Fatal("fixture P_comm[16] is not the NUL terminator")
	}
	p := darwinProcInfo(&kp)
	if p.Image != "ws-mcp-dashboard" || p.PID != 820 || p.PPID != 1 || p.UID != "uid:501" {
		t.Fatalf("darwinProcInfo = %+v, want the synthetic 16-char comm row", p)
	}
	if !p.ImageTruncatedUnverified {
		t.Fatal("exactly-16 NUL-terminated comm was not flagged unverified")
	}
	if canonicalFamilyImage(p) {
		t.Fatal("exactly-16 comm matched the canonical family before verification")
	}
	if _, isRoot := osRootKind(p, nil); isRoot {
		t.Fatal("exactly-16 comm became a root from darwinProcInfo alone")
	}
	// darwinCommImage agrees on the raw [17]byte field.
	if name, trunc := darwinCommImage(kp.Proc.P_comm[:]); name != "ws-mcp-dashboard" || !trunc {
		t.Fatalf("darwinCommImage([17]byte) = %q trunc=%v, want ws-mcp-dashboard true", name, trunc)
	}

	// Error path: procargs failure keeps the row unverified.
	failed := p
	applyDarwinProcArgsFailure(&failed)
	if !failed.ImageTruncatedUnverified || failed.ImagePath != "" {
		t.Fatalf("error path: unverified=%v path=%q, want true empty", failed.ImageTruncatedUnverified, failed.ImagePath)
	}
	if _, isRoot := osRootKind(failed, nil); isRoot {
		t.Fatal("error path authorized an unverified 16-char comm")
	}

	// Empty-execPath path: a successful parse with no kernel
	// executable path must not clear (or bypass) the ambiguity,
	// even when argv[0] claims the canonical path.
	empty := p
	applyDarwinProcArgs(&empty, "", []string{"/opt/bin/ws-mcp-dashboard"})
	if !empty.ImageTruncatedUnverified || empty.ImagePath != "" || empty.Image != "ws-mcp-dashboard" {
		t.Fatalf("empty execPath: image=%q path=%q unverified=%v, want unchanged unverified comm", empty.Image, empty.ImagePath, empty.ImageTruncatedUnverified)
	}
	if _, isRoot := osRootKind(empty, nil); isRoot {
		t.Fatal("empty execPath authorized an unverified 16-char comm")
	}
	// The bypass in isolation: a row whose flag was never set still
	// becomes unverified on the empty-execPath path at >=16 chars.
	bare := ProcInfo{PID: 821, Image: "ws-mcp-dashboard"}
	applyDarwinProcArgs(&bare, "", []string{"/opt/bin/ws-mcp-dashboard"})
	if !bare.ImageTruncatedUnverified {
		t.Fatal("empty execPath on an unflagged 16-char image did not mark it unverified")
	}

	// Shorter exact comms are not flagged and keep their identity.
	for _, comm := range []string{"ws-mcp", "python3"} {
		kpShort := makeKP(822, comm)
		got := darwinProcInfo(&kpShort)
		if got.Image != comm || got.ImageTruncatedUnverified {
			t.Fatalf("short comm %q: image=%q unverified=%v, want exact unflagged", comm, got.Image, got.ImageTruncatedUnverified)
		}
	}
	kpShort := makeKP(822, "ws-mcp")
	if got := darwinProcInfo(&kpShort); !canonicalFamilyImage(got) {
		t.Fatal("exact short ws-mcp comm lost its canonical identity")
	}

	// A verified kernel exec path is the only exit from unverified:
	// canonical clears and roots, lookalike clears but is excluded.
	verified := p
	applyDarwinProcArgs(&verified, "/opt/bin/ws-mcp-dashboard", []string{"/opt/bin/ws-mcp-dashboard"})
	if verified.ImageTruncatedUnverified || !canonicalFamilyImage(verified) {
		t.Fatalf("verified canonical: unverified=%v canonical=%v, want false true", verified.ImageTruncatedUnverified, canonicalFamilyImage(verified))
	}
	lookalike := p
	applyDarwinProcArgs(&lookalike, "/opt/bin/ws-mcp-dashboard-extra", []string{"/opt/bin/ws-mcp-dashboard-extra"})
	if lookalike.ImageTruncatedUnverified || canonicalFamilyImage(lookalike) {
		t.Fatalf("verified lookalike: unverified=%v canonical=%v, want false false", lookalike.ImageTruncatedUnverified, canonicalFamilyImage(lookalike))
	}
}

// A staged starter ws-mcp-<16 hex> fills the 16-byte P_comm as
// ws-mcp-<9 hex>; every ws-mcp-prefixed comm must fetch procargs so a
// relay-attested starter can be proven from its real executable path.
func TestCutoverRelayDarwinFamilyShapedComm(t *testing.T) {
	for _, comm := range []string{"ws-mcp", "ws-mcp-dashboard", "ws-mcp-dashboar", "ws-mcp-012345678", "WS-MCP-0123", " ws-mcp "} {
		if !darwinFamilyShapedComm(comm) {
			t.Errorf("darwinFamilyShapedComm(%q) = false, want true", comm)
		}
	}
	for _, comm := range []string{"", "bash", "python3", "ws-mc", "xws-mcp", "launchd"} {
		if darwinFamilyShapedComm(comm) {
			t.Errorf("darwinFamilyShapedComm(%q) = true, want false", comm)
		}
	}
	starter := ProcInfo{PID: 299, Image: "ws-mcp-012345678", ImageTruncatedUnverified: true}
	applyDarwinProcArgs(&starter, "/x/bin/ws-mcp-0123456789abcdef", []string{"/x/bin/ws-mcp-0123456789abcdef", "daemon-start"})
	if starter.ImageTruncatedUnverified || !canonicalFamilyImage(starter) {
		t.Fatalf("procargs-proven staged starter: unverified=%v canonical=%v, want false true", starter.ImageTruncatedUnverified, canonicalFamilyImage(starter))
	}
}
