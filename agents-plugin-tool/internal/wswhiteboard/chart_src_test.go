package wswhiteboard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChartSourceBoundsAndEncoding(t *testing.T) {
	for _, tc := range []struct{ name, path, body, want, problem string }{
		{"json", "a.json", "{}", "{}", ""},
		{"case", "a.JSON", "[]", "[]", ""},
		{"bom", "a.json", "\ufeff{}", "{}", ""},
		{"extension", "a.md", "{}", "", ".json"},
		{"utf8", "a.json", string([]byte{0xff}), "", "UTF-8"},
		{"limit", "a.json", strings.Repeat(" ", chartMaxBytes), strings.Repeat(" ", chartMaxBytes), ""},
		{"over", "a.json", strings.Repeat(" ", chartMaxBytes+1), "", "256 KiB"},
		{"raw BOM cap", "a.json", "\ufeff" + strings.Repeat(" ", chartMaxBytes-2), "", "256 KiB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newSrcBoard(t)
			b.write(t, tc.path, tc.body)
			got, err := readChartSource(b.env, tc.path)
			if tc.problem != "" {
				if err == nil || !strings.Contains(err.Error(), tc.problem) || got != "" {
					t.Fatalf("got %d bytes, %v; want %s", len(got), err, tc.problem)
				}
			} else if err != nil || got != tc.want {
				t.Fatalf("got %d bytes, %v; want %d bytes", len(got), err, len(tc.want))
			}
		})
	}
}

func TestChartSourceReservationRelease(t *testing.T) {
	for _, mode := range []string{"success", "missing", "extension", "utf8", "oversize", "resolver error"} {
		t.Run(mode, func(t *testing.T) {
			b := newSrcBoard(t)
			name, body := "a.json", "{}"
			switch mode {
			case "extension":
				name = "a.md"
			case "utf8":
				body = string([]byte{0xff})
			case "oversize":
				body = strings.Repeat(" ", chartMaxBytes+1)
			}
			if mode != "missing" {
				b.write(t, name, body)
			}
			released := 0
			sentinel := errors.New("reservation refused")
			b.env.ResolvePanelSource = func(string) (string, string, func(), error) { t.Fatal("panel resolver used"); return "", "", nil, nil }
			b.env.ResolveChartSource = func(path string) (string, string, func(), error) {
				if path != "requested" {
					t.Fatalf("resolver path %q", path)
				}
				var err error
				if mode == "resolver error" {
					err = sentinel
				}
				return b.root, name, func() { released++ }, err
			}
			_, err := readChartSource(b.env, "requested")
			if released != 1 {
				t.Fatalf("released %d times", released)
			}
			if (err == nil) != (mode == "success") {
				t.Fatalf("error = %v", err)
			}
			if mode == "resolver error" && !errors.Is(err, sentinel) {
				t.Fatalf("lost resolver error: %v", err)
			}
		})
	}
}

func TestChartSourceConfinement(t *testing.T) {
	b := newSrcBoard(t)
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.json")
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.env.ResolvePanelSource = func(string) (string, string, func(), error) { t.Fatal("panel resolver used"); return "", "", nil, nil }
	for _, path := range []string{secret, "../secret.json", "", "a\x00.json"} {
		if got, err := readChartSource(b.env, path); err == nil || got != "" {
			t.Fatalf("%q: %q, %v", path, got, err)
		}
	}
	link := filepath.Join(b.root, "link.json")
	if err := os.Symlink(secret, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	dirLink := filepath.Join(b.root, "linked")
	if err := os.Symlink(outside, dirLink); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"link.json", "linked/secret.json"} {
		if got, err := readChartSource(b.env, path); err == nil || got != "" {
			t.Fatalf("%q: %q, %v", path, got, err)
		}
	}
}

func TestChartSourceSwaps(t *testing.T) {
	for _, kind := range []string{"file link", "directory link", "replacement"} {
		t.Run(kind, func(t *testing.T) {
			b := newSrcBoard(t)
			target := b.write(t, "sub/a.json", "safe")
			outside := t.TempDir()
			secret := filepath.Join(outside, "a.json")
			if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
				t.Fatal(err)
			}
			replacement := b.write(t, "replacement.json", "changed")
			if kind != "replacement" {
				probe := filepath.Join(b.root, "probe")
				if err := os.Symlink(outside, probe); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
				if err := os.Remove(probe); err != nil {
					t.Fatal(err)
				}
			}
			original := panelSrcBeforeOpen
			t.Cleanup(func() { panelSrcBeforeOpen = original })
			released := 0
			b.env.ResolveChartSource = func(string) (string, string, func(), error) { return b.root, "sub/a.json", func() { released++ }, nil }
			panelSrcBeforeOpen = func() {
				switch kind {
				case "directory link":
					sub := filepath.Join(b.root, "sub")
					if err := os.Rename(sub, filepath.Join(b.root, "parked")); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(outside, sub); err != nil {
						t.Fatal(err)
					}
				default:
					if err := os.Remove(target); err != nil {
						t.Fatal(err)
					}
					if kind == "file link" {
						if err := os.Symlink(secret, target); err != nil {
							t.Fatal(err)
						}
					} else if err := os.Rename(replacement, target); err != nil {
						t.Fatal(err)
					}
				}
			}
			if got, err := readChartSource(b.env, "request"); err == nil || got != "" {
				t.Fatalf("swap accepted: %q, %v", got, err)
			}
			if released != 1 {
				t.Fatalf("released %d times", released)
			}
		})
	}
}
