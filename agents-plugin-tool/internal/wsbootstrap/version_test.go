package wsbootstrap

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestParseTemplateVersionTag(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantVer int
		wantOK  bool
	}{
		{
			name:    "standard four-digit tag",
			input:   "# AGENTS\n\n<!-- Template Version: v0052 -->\n",
			wantVer: 52,
			wantOK:  true,
		},
		{
			name:    "flexible whitespace",
			input:   "<!--Template Version:   v7  -->",
			wantVer: 7,
			wantOK:  true,
		},
		{
			name:    "zero accepted",
			input:   "<!-- Template Version: v0000 -->",
			wantVer: 0,
			wantOK:  true,
		},
		{
			name:    "non-numeric rejected",
			input:   "<!-- Template Version: vNEXT -->",
			wantVer: 0,
			wantOK:  false,
		},
		{
			name:    "missing prefix v rejected",
			input:   "<!-- Template Version: 0052 -->",
			wantVer: 0,
			wantOK:  false,
		},
		{
			name:    "empty",
			input:   "",
			wantVer: 0,
			wantOK:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotVer, gotOK := ParseTemplateVersionTag(tc.input)
			if gotVer != tc.wantVer || gotOK != tc.wantOK {
				t.Fatalf("ParseTemplateVersionTag(%q) = (%d, %v), want (%d, %v)", tc.input, gotVer, gotOK, tc.wantVer, tc.wantOK)
			}
			gotBytesVer, gotBytesOK := ParseTemplateVersionTagBytes([]byte(tc.input))
			if gotBytesVer != tc.wantVer || gotBytesOK != tc.wantOK {
				t.Fatalf("ParseTemplateVersionTagBytes(%q) = (%d, %v), want (%d, %v)", tc.input, gotBytesVer, gotBytesOK, tc.wantVer, tc.wantOK)
			}
		})
	}
}

func TestParseInstalledVersionStateBytes(t *testing.T) {
	ver, parsed, marker := ParseInstalledVersionStateBytes([]byte("<!-- Template Version: v0050 -->"))
	if ver != 50 || !parsed || !marker {
		t.Fatalf("got (%d, %v, %v), want (50, true, true)", ver, parsed, marker)
	}

	ver, parsed, marker = ParseInstalledVersionStateBytes([]byte("<!-- Template Version: draft -->"))
	if ver != 0 || parsed || !marker {
		t.Fatalf("got (%d, %v, %v), want (0, false, true)", ver, parsed, marker)
	}

	ver, parsed, marker = ParseInstalledVersionStateBytes([]byte("# Plain AGENTS"))
	if ver != 0 || parsed || marker {
		t.Fatalf("got (%d, %v, %v), want (0, false, false)", ver, parsed, marker)
	}
}

func TestReadInstalledVersionState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(path, []byte("# AGENTS\n<!-- Template Version: v0049 -->\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ver, parsed, marker := ReadInstalledVersionState(path)
	if ver != 49 || !parsed || !marker {
		t.Fatalf("ReadInstalledVersionState = (%d, %v, %v), want (49, true, true)", ver, parsed, marker)
	}
	missingVer, missingParsed, missingMarker := ReadInstalledVersionState(filepath.Join(dir, "missing.md"))
	if missingVer != 0 || missingParsed || missingMarker {
		t.Fatalf("missing ReadInstalledVersionState = (%d, %v, %v), want (0, false, false)", missingVer, missingParsed, missingMarker)
	}
}

func TestLatestKnownTemplateVersionAndShipped(t *testing.T) {
	fsys := fstest.MapFS{
		TemplateRelPath: {Data: []byte("<!-- Template Version: v0061 -->\n")},
	}
	ver, ok := LatestKnownTemplateVersion(fsys)
	if !ok || ver != 61 {
		t.Fatalf("LatestKnownTemplateVersion = (%d, %v), want (61, true)", ver, ok)
	}
	if got := FormatVersion(52); got != "v0052" {
		t.Fatalf("FormatVersion(52) = %q, want v0052", got)
	}
	if got := FormatVersion(0); got != "v0000" {
		t.Fatalf("FormatVersion(0) = %q, want v0000", got)
	}

	t.Setenv("WS_RSRC_DEV_CHECKOUT", filepath.Join("..", "..", ".."))
	shipped, ok := ShippedTemplateVersion()
	if !ok || shipped <= 0 {
		t.Fatalf("ShippedTemplateVersion() = (%d, %v), want > 0", shipped, ok)
	}
}
