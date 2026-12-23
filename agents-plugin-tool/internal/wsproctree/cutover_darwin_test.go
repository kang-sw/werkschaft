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
