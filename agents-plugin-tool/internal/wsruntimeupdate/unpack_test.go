package wsruntimeupdate

import (
	"archive/tar"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEntryPath(t *testing.T) {
	for name, want := range map[string]string{
		"a.txt": "a.txt", "./a.txt": "a.txt", "dir/": "dir", "./": "", ".": "", "rsrc/x/y.md": "rsrc/x/y.md",
	} {
		got, err := entryPath(name)
		if err != nil || got != want {
			t.Errorf("entryPath(%q) = %q, %v; want %q", name, got, err, want)
		}
	}
	for _, name := range []string{
		"../a", "a/../../b", "/etc/passwd", "a\\b", "C:/x", "a//b", "a/./b", "a/..", "nul\x00", strings.Repeat("a", 1025),
	} {
		if _, err := entryPath(name); err == nil {
			t.Errorf("entryPath(%q) accepted", name)
		}
	}
}

func TestEntryPathWindowsReservedNames(t *testing.T) {
	for _, name := range []string{
		"CON", "con", "Con.txt", "nul.tar.gz", "aux", "PRN.md", "rsrc/NUL", "rsrc/com1/x", "COM9.log",
		"lpt1", "LPT9.txt", "com¹", "LPT³.txt", "conin$", "CONOUT$.x", "NUL .txt", "dir/a.", "a ", "rsrc/x./y",
	} {
		if _, err := entryPath(name); err == nil {
			t.Errorf("entryPath(%q) accepted", name)
		}
	}
	for _, name := range []string{
		"console", "CONx.txt", "nul_file", "com0", "COM10", "lpt", "LPT0.txt", "auxiliary/a", "a.con", "x/prn-y.md",
		".hidden", "a b", "com´",
	} {
		if _, err := entryPath(name); err != nil {
			t.Errorf("entryPath(%q) = %v", name, err)
		}
	}
	files := []pkgFile{{name: "ok", body: []byte("1")}, {name: "rsrc/Aux.json", body: []byte("2")}}
	for _, format := range []string{formatTarGz, formatZip} {
		data := buildTarGz(t, files)
		if format == formatZip {
			data = buildZip(t, files)
		}
		err := unpackArchive(writeArchive(t, data), format, t.TempDir(), defaultUnpackLimits)
		if err == nil || !strings.Contains(err.Error(), "not portable to Windows") {
			t.Errorf("%s: unpack of a reserved name = %v", format, err)
		}
	}
}

func writeArchive(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "archive")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUnpackRejectsLinksDevicesAndDuplicates(t *testing.T) {
	cases := map[string]struct {
		format string
		data   []byte
	}{
		"tar hardlink":  {formatTarGz, buildTarGz(t, []pkgFile{{name: "h", typeflag: tar.TypeLink, linkname: "x"}})},
		"tar device":    {formatTarGz, buildTarGz(t, []pkgFile{{name: "d", typeflag: tar.TypeChar}})},
		"tar fifo":      {formatTarGz, buildTarGz(t, []pkgFile{{name: "f", typeflag: tar.TypeFifo}})},
		"tar symlink":   {formatTarGz, buildTarGz(t, []pkgFile{{name: "s", typeflag: tar.TypeSymlink, linkname: "../../x"}})},
		"zip symlink":   {formatZip, buildZip(t, []pkgFile{{name: "s", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}})},
		"zip traversal": {formatZip, buildZip(t, []pkgFile{{name: "../escape", body: []byte("x")}})},
		"tar duplicate": {formatTarGz, buildTarGz(t, []pkgFile{{name: "a", body: []byte("1")}, {name: "a", body: []byte("2")}})},
	}
	for name, tc := range cases {
		root := t.TempDir()
		if err := unpackArchive(writeArchive(t, tc.data), tc.format, root, defaultUnpackLimits); err == nil {
			t.Errorf("%s: unpack accepted", name)
		}
	}
}

func TestUnpackLimits(t *testing.T) {
	files := []pkgFile{{name: "a", body: []byte("12345")}, {name: "b", body: []byte("67890")}}
	for _, format := range []string{formatTarGz, formatZip} {
		data := buildTarGz(t, files)
		if format == formatZip {
			data = buildZip(t, files)
		}
		archive := writeArchive(t, data)
		if err := unpackArchive(archive, format, t.TempDir(), unpackLimits{maxBytes: 10, maxEntries: 2}); err != nil {
			t.Errorf("%s within limits: %v", format, err)
		}
		err := unpackArchive(archive, format, t.TempDir(), unpackLimits{maxBytes: 9, maxEntries: 10})
		if err == nil || !strings.Contains(err.Error(), "expands beyond") {
			t.Errorf("%s byte cap: %v", format, err)
		}
		err = unpackArchive(archive, format, t.TempDir(), unpackLimits{maxBytes: 100, maxEntries: 1})
		if err == nil || !strings.Contains(err.Error(), "more than 1 entries") {
			t.Errorf("%s entry cap: %v", format, err)
		}
	}
}
