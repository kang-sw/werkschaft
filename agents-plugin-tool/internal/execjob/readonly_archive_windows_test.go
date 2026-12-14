//go:build windows

package execjob

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestConfineTarOperandsWindowsDriveLetters(t *testing.T) {
	t.Parallel()
	fx := newConfineFixture(t)
	granted := filepath.Join(fx.extra, "bundle.zip")
	outside := filepath.Join(fx.outside, "secret.tar")
	writeConfineFile(t, granted)
	writeConfineFile(t, outside)

	for _, archive := range []string{granted, filepath.ToSlash(granted)} {
		ops, err := tarOperands([]string{"-tf", archive})
		if err != nil {
			t.Fatalf("tarOperands(%q): %v", archive, err)
		}
		if !slices.Equal(ops, []string{archive}) {
			t.Fatalf("tarOperands(%q) = %q, want [%q]", archive, ops, archive)
		}
		got, err := confineOperands(fx.root, fx.root, fx.reach, ops)
		if err != nil {
			t.Fatalf("confineOperands(%q): %v", archive, err)
		}
		if len(got) != 1 || got[0].source != sourceReadRoot || !strings.EqualFold(got[0].path, comparablePath(granted)) {
			t.Fatalf("confineOperands(%q) = %+v, want read root %q", archive, got, granted)
		}
	}

	ops, err := tarOperands([]string{"-tf", outside})
	if err != nil {
		t.Fatalf("tarOperands(%q): %v", outside, err)
	}
	_, err = confineOperands(fx.root, fx.root, fx.reach, ops)
	wantOperandRefusal(t, err, outside)

	_, err = parseTarArgs("windows", []string{"-tf", "C:a.tar"})
	requireArchiveRefusal(t, err, "remote host:path")
}

func TestResolveWindowsBuiltInTarRealSystemRoot(t *testing.T) {
	t.Parallel()
	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = os.Getenv("WINDIR")
	}
	if sysRoot == "" {
		t.Skip("SystemRoot/WINDIR unset")
	}
	want := strings.TrimRight(sysRoot, `\/`) + `\System32\tar.exe`
	info, err := os.Stat(want)
	if err != nil || info.IsDir() {
		t.Skipf("built-in tar.exe absent at %q: %v", want, err)
	}
	for _, name := range []string{"tar", "tar.exe"} {
		got, ok := resolveWindowsBuiltInTar("windows", name, os.Environ(), os.Stat)
		if !ok || !strings.EqualFold(got, want) {
			t.Fatalf("resolveWindowsBuiltInTar(%q) = (%q, %v), want %q", name, got, ok, want)
		}
		if _, err := checkReadOnlyExecutable(name, got); err != nil {
			t.Fatalf("checkReadOnlyExecutable(%q, %q): %v", name, got, err)
		}
	}
}
