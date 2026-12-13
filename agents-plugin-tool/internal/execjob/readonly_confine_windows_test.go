//go:build windows

package execjob

import (
	"path/filepath"
	"strings"
	"testing"
)

// msysSpelling is p (C:\x\y) as Git Bash's MSYS runtime spells it (/c/x/y).
func msysSpelling(p string) string {
	vol := filepath.VolumeName(p)
	return "/" + strings.ToLower(strings.TrimSuffix(vol, ":")) + filepath.ToSlash(p[len(vol):])
}

// flipDriveCase is p with its drive letter's case inverted.
func flipDriveCase(p string) string {
	if len(p) < 2 || p[1] != ':' {
		return p
	}
	d := p[:1]
	if strings.ToUpper(d) == d {
		d = strings.ToLower(d)
	} else {
		d = strings.ToUpper(d)
	}
	return d + p[1:]
}

func TestConfineOperandsWindowsSpellings(t *testing.T) {
	fx := newConfineFixture(t)
	outsideFile := filepath.Join(fx.outside, "secret")
	secret := filepath.Join(fx.cache, "dashboard", "localhost-secret")
	vol := filepath.VolumeName(fx.root)
	for _, op := range []string{
		outsideFile,
		flipDriveCase(outsideFile),
		filepath.ToSlash(outsideFile),
		`\\?\` + outsideFile,
		`//?/` + filepath.ToSlash(outsideFile),
		`\\.\` + outsideFile,
		`\??\` + outsideFile,
		msysSpelling(outsideFile),
		outsideFile[len(vol):],
		filepath.ToSlash(outsideFile[len(vol):]),
		vol + "secret",
		secret,
		flipDriveCase(secret),
		filepath.ToSlash(secret),
		`\\?\` + secret,
		msysSpelling(secret),
		"/etc/hosts",
		`..\..\x`,
		"../../x",
		// A rooted or prefixed spelling is refused even of a workspace file:
		// admission cannot place it the way the launched program will.
		`\\?\` + filepath.Join(fx.root, "README.md"),
		msysSpelling(filepath.Join(fx.root, "README.md")),
	} {
		_, err := confineOperands(fx.root, fx.root, fx.reach, []string{op})
		wantOperandRefusal(t, err, op)
	}
}

func TestConfineOperandsWindowsAdmitsSlashSpellings(t *testing.T) {
	fx := newConfineFixture(t)
	for _, tc := range []struct{ op, path string }{
		{filepath.ToSlash(filepath.Join(fx.root, "sub", "f.txt")), filepath.Join(fx.root, "sub", "f.txt")},
		{"sub/f.txt", filepath.Join(fx.root, "sub", "f.txt")},
		{`sub\f.txt`, filepath.Join(fx.root, "sub", "f.txt")},
		{"sub/missing.txt", filepath.Join(fx.root, "sub", "missing.txt")},
	} {
		got, err := confineOperands(fx.root, fx.root, fx.reach, []string{tc.op})
		if err != nil || len(got) != 1 || !strings.EqualFold(got[0].path, tc.path) || got[0].source != sourceWorkspace {
			t.Fatalf("confineOperands(%q) = %+v, %v; want %q", tc.op, got, err, tc.path)
		}
	}
}
