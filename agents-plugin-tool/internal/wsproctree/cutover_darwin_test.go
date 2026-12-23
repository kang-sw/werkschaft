//go:build darwin

package wsproctree

// Darwin-tagged synthetic KERN_PROCARGS2 coverage. Every fixture is
// a hand-built byte buffer fed to the pure parser; no sysctl is ever
// issued for a real process.

import (
	"encoding/binary"
	"reflect"
	"testing"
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
