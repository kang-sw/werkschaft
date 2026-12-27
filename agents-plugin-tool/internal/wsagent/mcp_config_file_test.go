package wsagent

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const mcpConfigTestToken = "synthetic-mcp-config-token"

var mcpConfigTestPayload = []byte(`{"mcpServers":{"ws":{"headers":{"Authorization":"Bearer ` + mcpConfigTestToken + `"}}}}`)

// mcpConfigNames lists dir's entries, none for a missing dir.
func mcpConfigNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, entry := range entries {
		out = append(out, entry.Name())
	}
	return out
}

func mcpConfigExists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func mustWriteTestFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMCPConfigFileCreatePermissionsAndContent(t *testing.T) {
	t.Parallel()
	dir := mcpConfigTempDir(t.TempDir())
	log := &logBuffer{}
	h, err := writePrivateMCPConfigFile(dir, "inst01", mcpConfigTestPayload, log)
	if err != nil {
		t.Fatal(err)
	}
	if !sameDir(filepath.Dir(h.path), dir) || !regexp.MustCompile(`^mcp-cfg-inst01-[0-9a-f]+\.json$`).MatchString(filepath.Base(h.path)) {
		t.Fatalf("path = %q", h.path)
	}
	data, err := os.ReadFile(h.path)
	if err != nil || !bytes.Equal(data, mcpConfigTestPayload) {
		t.Fatalf("content differs: %v", err)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{dir: 0o700, h.path: 0o600} {
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != want {
				t.Fatalf("%s mode = %04o, want %04o", path, got, want)
			}
			// Reflection keeps this file free of the unix-only Stat_t.
			uid := reflect.ValueOf(info.Sys()).Elem().FieldByName("Uid").Uint()
			if uid != uint64(os.Geteuid()) {
				t.Fatalf("%s uid = %d, want %d", path, uid, os.Geteuid())
			}
		}
	}
	h.Cleanup("system_init")
	if mcpConfigExists(t, h.path) {
		t.Fatal("cleanup left the file")
	}
	h.remove = func(string) error {
		t.Error("a second cleanup removed again")
		return nil
	}
	h.Cleanup("close")
	if log.String() != "" {
		t.Fatalf("log = %q", log.String())
	}
}

func TestMCPConfigFileFailClosedGuards(t *testing.T) {
	t.Parallel()
	refused := func(t *testing.T, dir string) {
		t.Helper()
		h, err := writePrivateMCPConfigFile(dir, "inst01", mcpConfigTestPayload, &logBuffer{})
		if err == nil || h != nil {
			t.Fatalf("write was not refused: %v", err)
		}
		if strings.Contains(err.Error(), mcpConfigTestToken) {
			t.Fatal("the error carries the token")
		}
	}
	symlink := func(t *testing.T, target, link string) {
		t.Helper()
		if err := os.Symlink(target, link); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlink needs privilege: %v", err)
			}
			t.Fatal(err)
		}
	}
	t.Run("empty", func(t *testing.T) {
		t.Parallel()
		refused(t, "")
		refused(t, mcpConfigTempDir(""))
	})
	t.Run("regular file", func(t *testing.T) {
		t.Parallel()
		dir := mcpConfigTempDir(t.TempDir())
		mustWriteTestFile(t, dir)
		refused(t, dir)
	})
	t.Run("symlinked directory", func(t *testing.T) {
		t.Parallel()
		base, target := t.TempDir(), t.TempDir()
		dir := mcpConfigTempDir(base)
		symlink(t, target, dir)
		refused(t, dir)
		if names := mcpConfigNames(t, target); len(names) != 0 {
			t.Fatalf("wrote through the link: %v", names)
		}
	})
	t.Run("symlinked parent", func(t *testing.T) {
		t.Parallel()
		base, target := t.TempDir(), t.TempDir()
		link := filepath.Join(base, "link")
		symlink(t, target, link)
		h, err := writePrivateMCPConfigFile(mcpConfigTempDir(link), "inst01", mcpConfigTestPayload, &logBuffer{})
		if err != nil {
			t.Fatal(err)
		}
		if !sameDir(filepath.Dir(h.path), mcpConfigTempDir(target)) {
			t.Fatalf("path = %q", h.path)
		}
		if runtime.GOOS != "windows" {
			for path, want := range map[string]os.FileMode{mcpConfigTempDir(target): 0o700, h.path: 0o600} {
				info, err := os.Lstat(path)
				if err != nil || info.Mode().Perm() != want {
					t.Fatalf("%s mode, want %04o: %v", path, want, err)
				}
			}
		}
		h.Cleanup("close")
		if names := mcpConfigNames(t, mcpConfigTempDir(target)); len(names) != 0 {
			t.Fatalf("cleanup left %v", names)
		}
	})
	t.Run("symlinked directory in symlinked parent", func(t *testing.T) {
		t.Parallel()
		base, target, elsewhere := t.TempDir(), t.TempDir(), t.TempDir()
		link := filepath.Join(base, "link")
		symlink(t, target, link)
		symlink(t, elsewhere, mcpConfigTempDir(target))
		refused(t, mcpConfigTempDir(link))
		if names := mcpConfigNames(t, elsewhere); len(names) != 0 {
			t.Fatalf("wrote through the link: %v", names)
		}
	})
	t.Run("dangling symlinked parent", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		target, link := filepath.Join(base, "missing"), filepath.Join(base, "link")
		symlink(t, target, link)
		refused(t, mcpConfigTempDir(link))
		if mcpConfigExists(t, target) {
			t.Fatal("the dangling target was created")
		}
	})
	t.Run("permissive directory", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("POSIX permission bits; the DACL form is in the windows test")
		}
		dir := mcpConfigTempDir(t.TempDir())
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		refused(t, dir)
		if names := mcpConfigNames(t, dir); len(names) != 0 {
			t.Fatalf("wrote into a permissive directory: %v", names)
		}
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != 0o755 {
			t.Fatalf("the directory was silently chmodded: %v %v", info.Mode(), err)
		}
	})
}

func TestMCPConfigFileCleanupRetryOnTransientError(t *testing.T) {
	t.Parallel()
	t.Run("sequential", func(t *testing.T) {
		t.Parallel()
		log := &logBuffer{}
		h, err := writePrivateMCPConfigFile(mcpConfigTempDir(t.TempDir()), "inst01", mcpConfigTestPayload, log)
		if err != nil {
			t.Fatal(err)
		}
		calls := 0
		h.remove = func(path string) error {
			if calls++; calls == 1 {
				return errors.New("synthetic transient error")
			}
			return os.Remove(path)
		}
		h.Cleanup("initialize")
		out := log.String()
		if !strings.Contains(out, filepath.Base(h.path)) || !strings.Contains(out, "initialize") || strings.Contains(out, mcpConfigTestToken) {
			t.Fatalf("diagnostic = %q", out)
		}
		if h.removed || !mcpConfigExists(t, h.path) {
			t.Fatal("a failed removal was marked removed")
		}
		h.Cleanup("close")
		if !h.removed || mcpConfigExists(t, h.path) {
			t.Fatal("the retry did not remove the file")
		}
		h.Cleanup("exit")
		if calls != 2 {
			t.Fatalf("remove calls = %d", calls)
		}
	})
	t.Run("concurrent", func(t *testing.T) {
		t.Parallel()
		log := &logBuffer{}
		h, err := writePrivateMCPConfigFile(mcpConfigTempDir(t.TempDir()), "inst01", mcpConfigTestPayload, log)
		if err != nil {
			t.Fatal(err)
		}
		var calls atomic.Int32
		h.remove = func(path string) error {
			if calls.Add(1) == 1 {
				return errors.New("synthetic transient error")
			}
			return os.Remove(path)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 16 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				h.Cleanup("close")
			}()
		}
		close(start)
		wg.Wait()
		if calls.Load() != 2 || mcpConfigExists(t, h.path) {
			t.Fatalf("remove calls = %d", calls.Load())
		}
	})
}

func TestMCPConfigFileOrphanSweep(t *testing.T) {
	t.Parallel()
	const stale = "mcp-cfg-oldinst-aaaa.json"
	privateDir := func(t *testing.T, base string) string {
		t.Helper()
		dir := mcpConfigTempDir(base)
		if _, err := ensurePrivateMCPConfigDir(dir); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	t.Run("removes only stale files", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		dir := privateDir(t, base)
		for _, name := range []string{stale, "mcp-cfg-direct-bbbb.json", "mcp-cfg-curinst-cccc.json", "keep.txt"} {
			mustWriteTestFile(t, filepath.Join(dir, name))
		}
		if err := os.Mkdir(filepath.Join(dir, "mcp-cfg-oldinst-dir.json"), 0o700); err != nil {
			t.Fatal(err)
		}
		want := []string{"keep.txt", "mcp-cfg-curinst-cccc.json", "mcp-cfg-oldinst-dir.json"}
		outside := filepath.Join(base, "outside")
		mustWriteTestFile(t, outside)
		// Without symlink privilege only the link entry goes unchecked.
		if err := os.Symlink(outside, filepath.Join(dir, "mcp-cfg-oldinst-link.json")); err == nil {
			want = append(want, "mcp-cfg-oldinst-link.json")
		} else if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		log := &logBuffer{}
		sweepOrphanMCPConfigFiles(base, "curinst", log)
		if got := mcpConfigNames(t, dir); !slices.Equal(got, want) || !mcpConfigExists(t, outside) || log.String() != "" {
			t.Fatalf("left %v, want %v; log %q", got, want, log.String())
		}
	})
	refused := func(t *testing.T, base, target string) {
		t.Helper()
		log := &logBuffer{}
		sweepOrphanMCPConfigFiles(base, "curinst", log)
		if !mcpConfigExists(t, target) || !strings.Contains(log.String(), "refused") {
			t.Fatalf("sweep was not refused: %q", log.String())
		}
	}
	t.Run("symlinked directory", func(t *testing.T) {
		t.Parallel()
		base, real := t.TempDir(), privateDir(t, t.TempDir())
		mustWriteTestFile(t, filepath.Join(real, stale))
		if err := os.Symlink(real, mcpConfigTempDir(base)); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlink needs privilege: %v", err)
			}
			t.Fatal(err)
		}
		refused(t, base, filepath.Join(real, stale))
	})
	t.Run("symlinked parent", func(t *testing.T) {
		t.Parallel()
		target := t.TempDir()
		dir := privateDir(t, target)
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(target, link); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlink needs privilege: %v", err)
			}
			t.Fatal(err)
		}
		mustWriteTestFile(t, filepath.Join(dir, stale))
		mustWriteTestFile(t, filepath.Join(dir, "mcp-cfg-curinst-cccc.json"))
		log := &logBuffer{}
		sweepOrphanMCPConfigFiles(link, "curinst", log)
		want := []string{"mcp-cfg-curinst-cccc.json"}
		if got := mcpConfigNames(t, dir); !slices.Equal(got, want) || log.String() != "" {
			t.Fatalf("left %v, want %v; log %q", got, want, log.String())
		}
	})
	t.Run("dangling symlinked parent", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		link := filepath.Join(base, "link")
		if err := os.Symlink(filepath.Join(base, "missing"), link); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlink needs privilege: %v", err)
			}
			t.Fatal(err)
		}
		log := &logBuffer{}
		sweepOrphanMCPConfigFiles(link, "curinst", log)
		if !strings.Contains(log.String(), "refused") {
			t.Fatalf("sweep was not refused: %q", log.String())
		}
	})
	t.Run("permissive directory", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("POSIX permission bits; the DACL form is in the windows test")
		}
		base := t.TempDir()
		dir := privateDir(t, base)
		mustWriteTestFile(t, filepath.Join(dir, stale))
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		refused(t, base, filepath.Join(dir, stale))
	})
	t.Run("nothing to sweep", func(t *testing.T) {
		t.Parallel()
		log := &logBuffer{}
		base := t.TempDir()
		sweepOrphanMCPConfigFiles("", "curinst", log)
		sweepOrphanMCPConfigFiles(base, "curinst", log)
		if log.String() != "" || mcpConfigExists(t, mcpConfigTempDir(base)) {
			t.Fatalf("log = %q", log.String())
		}
	})
}
