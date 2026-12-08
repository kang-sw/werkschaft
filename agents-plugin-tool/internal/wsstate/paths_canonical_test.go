package wsstate

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCacheRootCanonicalBeforeAndAfterCreation(t *testing.T) {
	real := wstestutil.CanonicalTempDir(t)
	alias := real
	if runtime.GOOS != "windows" {
		alias = filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(real, alias); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(alias, "missing", "cache")
	want := filepath.Join(real, "missing", "cache")
	before, err := CacheRoot(Options{CacheHome: path})
	if err != nil || before != want {
		t.Fatalf("missing cache root = %q, %v; want %q", before, err, want)
	}
	if _, cached := cacheHomeCanonical.Load(path); cached {
		t.Fatal("a missing cache home was memoized")
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	after, err := CacheRoot(Options{CacheHome: path})
	if err != nil || after != before {
		t.Fatalf("created cache root = %q, %v; want %q", after, err, before)
	}
	if cached, ok := cacheHomeCanonical.Load(path); !ok || cached != want {
		t.Fatalf("created cache home was not memoized: %v, %v", cached, ok)
	}
}
