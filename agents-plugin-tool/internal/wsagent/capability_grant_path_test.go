package wsagent

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Windows 8.3 short names (C:\Users\RUNNER~1\AppData\Local\Temp on hosted
// runners) carry '~' mid-element and are not home shorthand.
func TestGrantTildeRefused(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		windows        bool
		raw, canonical string
		want           bool
	}{
		{"unix plain", false, "/tmp/work", "", false},
		{"unix any tilde", false, "/tmp/a~b", "", true},
		{"unix tilde element", false, "/tmp/~user", "", true},
		{"windows plain", true, `C:\work`, "", false},
		{"windows short name before resolution", true, `C:\Users\RUNNER~1\Temp`, "", false},
		{"windows short name expanded", true, `C:\Users\RUNNER~1\Temp`, `C:\Users\runneradmin\Temp`, false},
		{"windows slash short name expanded", true, `C:/Users/RUNNER~1/Temp`, `C:\Users\runneradmin\Temp`, false},
		{"windows tilde survives resolution", true, `C:\Users\RUNNER~1\Temp`, `C:\Users\RUNNER~1\Temp`, true},
		{"windows home shorthand element", true, `C:\~\work`, "", true},
		{"windows user shorthand element", true, `C:\work\~user`, `C:\work\~user`, true},
		// A link without '~' is not narrowed by its target's spelling.
		{"windows tilde only in target", true, `C:\link`, `C:\a~b`, false},
	} {
		if got := grantTildeRefused(tc.windows, tc.raw, tc.canonical); got != tc.want {
			t.Errorf("%s: grantTildeRefused(%v, %q, %q) = %v, want %v", tc.name, tc.windows, tc.raw, tc.canonical, got, tc.want)
		}
	}
}

func TestCanonicalGrantPathTilde(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{Dir: t.TempDir()})
	dir := t.TempDir()
	want, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	// t.TempDir is a short-name path on hosted Windows runners.
	if got, err := r.canonicalGrantPath(dir); err != nil || got != want {
		t.Fatalf("canonicalGrantPath(%q) = %q, %v; want %q", dir, got, err, want)
	}
	home := filepath.Join(dir, "~home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	var reqErr *requestError
	if _, err := r.canonicalGrantPath(home); !errors.As(err, &reqErr) || reqErr.status != 400 {
		t.Fatalf("tilde element %q: err = %v", home, err)
	}
	if runtime.GOOS != "windows" {
		mid := filepath.Join(dir, "a~b")
		if err := os.Mkdir(mid, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := r.canonicalGrantPath(mid); !errors.As(err, &reqErr) || reqErr.status != 400 {
			t.Fatalf("unix tilde %q: err = %v", mid, err)
		}
	}
}
