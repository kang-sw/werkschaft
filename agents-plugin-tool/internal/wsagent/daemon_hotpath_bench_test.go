package wsagent

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsexec"
)

func BenchmarkDaemonHotPathHarnessBinaryStatus(b *testing.B) {
	root := b.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME",
		"APPDATA", "LOCALAPPDATA", "WS_CACHE_HOME", "WS_CONFIG_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR",
		"PI_CODING_AGENT_DIR"} {
		b.Setenv(key, filepath.Join(root, key))
	}
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		b.Fatal(err)
	}
	name := BackendCodex
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	selected, candidate := filepath.Join(binDir, "selected-"+name), filepath.Join(binDir, name)
	for _, path := range []string{selected, candidate} {
		// Status reads inspect metadata and never execute this fixture.
		if err := os.WriteFile(path, []byte("fixture executable\n"), 0o755); err != nil {
			b.Fatal(err)
		}
	}
	b.Setenv("PATH", binDir)
	b.Setenv("PATHEXT", ".EXE")
	cfg := wsconfig.Options{ConfigHome: filepath.Join(root, "config"), CacheHome: filepath.Join(root, "cache")}
	configPath, err := wsconfig.GlobalPath(cfg)
	if err != nil {
		b.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		b.Fatal(err)
	}
	reg := builtinRegistration(BackendCodex)
	raw, err := json.Marshal(map[string]any{
		"schema_version": 1,
		"overrides":      map[string]string{reg.Binary.ConfigKey: selected},
	})
	if err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(configPath, raw, 0o600); err != nil {
		b.Fatal(err)
	}

	lookup := func(command string) (string, error) {
		if command == BackendCodex {
			return candidate, nil
		}
		if command == selected || command == candidate {
			return command, nil
		}
		return "", exec.ErrNotFound
	}
	var stats atomic.Int64
	frozen := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	resolver := wsexec.NewHarnessResolver(wsexec.HarnessResolverConfig{
		GOOS:   runtime.GOOS,
		Lookup: func(command string, _ []string) (string, error) { return lookup(command) },
		Stat: func(path string) (os.FileInfo, error) {
			stats.Add(1)
			if path == selected || path == candidate {
				return os.Stat(path)
			}
			// Generic-directory discovery must never inspect host files.
			return nil, os.ErrNotExist
		},
		EvalSymlinks: func(path string) (string, error) {
			if path == selected || path == candidate {
				return filepath.EvalSymlinks(path)
			}
			return "", os.ErrNotExist
		},
		ReadRegistryPath: func() ([]string, error) { return nil, nil },
		Environ: func() []string {
			return []string{"PATH=" + binDir, "PATHEXT=.EXE", "HOME=" + root, "USERPROFILE=" + root}
		},
		Now: func() time.Time { return frozen },
	})
	oldResolver, oldLookup := harnessBinaryResolver, lookPath
	harnessBinaryResolver, lookPath = resolver, lookup
	InvalidateHarnessBinaries()
	b.Cleanup(func() {
		InvalidateHarnessBinaries()
		harnessBinaryResolver, lookPath = oldResolver, oldLookup
	})
	identity := candidateBinaryIdentity(BackendCodex, candidate)
	if identity == "" || strings.HasPrefix(identity, harnessUnresolved) || strings.Contains(identity, "|missing") {
		b.Fatalf("fixture candidate has no valid identity: %q", identity)
	}
	warm := harnessBinaryStatus(BackendCodex, reg, cfg, nil)
	if warm.ConfiguredOverride != selected || warm.BinaryPath != selected ||
		warm.BinarySource != string(wsexec.BinarySourceExplicit) || warm.BinaryError != "" ||
		len(warm.DiscoveredBinaries) == 0 {
		b.Fatalf("invalid warm status: %+v", warm)
	}
	found := false
	for _, discovered := range warm.DiscoveredBinaries {
		found = found || discovered.Path == candidate
	}
	if !found {
		b.Fatalf("fixture Auto candidate absent: %+v", warm.DiscoveredBinaries)
	}

	before := stats.Load()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		status := harnessBinaryStatus(BackendCodex, reg, cfg, nil)
		if status.BinaryPath != selected || status.BinaryError != "" || len(status.DiscoveredBinaries) == 0 {
			b.Fatalf("invalid status: %+v", status)
		}
	}
	b.StopTimer()
	// Resolver validation/discovery calls only. Raw os.Stat/EvalSymlinks in
	// candidateBinaryIdentity are deliberately left for the lead's overlay
	// counter; reporting this as total stat/op would undercount those calls.
	b.ReportMetric(float64(stats.Load()-before)/float64(b.N), "resolver_stat/op")
}
