package wsdashboard

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func BenchmarkDaemonHotPathCredentialMiss(b *testing.B) {
	root := b.TempDir()
	// Both constructors enumerate environment-derived locations. Keep all
	// locations fixture-owned, including relocated native credential homes.
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME",
		"APPDATA", "LOCALAPPDATA", "WS_CACHE_HOME", "WS_CONFIG_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR",
		"PI_CODING_AGENT_DIR", "GH_CONFIG_DIR", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "KUBECONFIG"} {
		b.Setenv(key, filepath.Join(root, key))
	}
	miss := filepath.Join(root, "workspace", "src", "ordinary.go")
	for _, fixture := range []struct {
		name string
		new  func() *ProviderCredentialProtection
	}{
		{"Provider", NewProviderCredentialProtection},
		{"File", NewFileCredentialProtection},
	} {
		b.Run(fixture.name, func(b *testing.B) {
			protection := fixture.new()
			if protection.DeniesName(miss) {
				b.Fatal("ordinary fixture path denied")
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if protection.DeniesName(miss) {
					b.Fatal("ordinary fixture path denied")
				}
			}
		})
	}
	b.Run("ContainsBasePath", func(b *testing.B) {
		deny := denySetFor([]string{filepath.Join(root, "home-one"), filepath.Join(root, "home-two")})
		deny.load()
		if deny.containsBasePath(miss) {
			b.Fatal("ordinary fixture path denied")
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if deny.containsBasePath(miss) {
				b.Fatal("ordinary fixture path denied")
			}
		}
	})
}

func BenchmarkDaemonHotPathLiveObserved(b *testing.B) {
	dir, id := b.TempDir(), "benchobserved"
	sessionDir := SessionDir(dir, id)
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		b.Fatal(err)
	}
	for _, name := range []string{wslive.ObservedLogName, wslive.ObservedLogPreviousName} {
		if err := os.WriteFile(filepath.Join(sessionDir, name), []byte("{}\n"), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(sessionDir, wslive.ObservedDirName), 0o700); err != nil {
		b.Fatal(err)
	}
	now := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	cache := &SnapshotCache{now: func() time.Time { return now }}
	// A live RAM snapshot makes the total wrapper deltas below exclusively
	// evidence I/O: readLiveStoresClock never stats a snapshot file.
	cache.SetLive(dir, id, wslive.Snapshot{SchemaVersion: 1, UpdatedAt: now.UnixMilli()})
	previous, _, _ := cache.ReadLiveStoresClock(io.Discard, dir, id, now, LiveStoreFingerprint{}, LiveObserved)
	// The cold read initializes every fingerprint; subsequent reads request
	// only LiveObserved and retain the previous ring/inbox fingerprints.
	before := wsstate.FileIOCounters()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		previous, _, _ = cache.ReadLiveStoresClock(io.Discard, dir, id, now, previous, LiveObserved)
	}
	b.StopTimer()
	after := wsstate.FileIOCounters()
	b.ReportMetric(float64(after["file_io_stat"]-before["file_io_stat"])/float64(b.N), "stat/op")
	b.ReportMetric(float64(after["file_io_read_file"]-before["file_io_read_file"])/float64(b.N), "read_file/op")
}

func BenchmarkDaemonHotPathRegistrationFillFresh(b *testing.B) {
	dir := b.TempDir()
	row := Registration{ReplyID: "benchregistration", Project: "/fixture/project", Hosted: true, HostPID: 4242}
	if err := WriteRegistration(dir, row); err != nil {
		b.Fatal(err)
	}
	path := RegistrationPath(dir, row.ReplyID)
	// A settled mtime permits parsed-row reuse without changing lease==0.
	settled := time.Unix(946684800, 0)
	if err := os.Chtimes(path, settled, settled); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { forgetRegistration(path) })
	if got, err := ReadRegistrationFresh(dir, row.ReplyID); err != nil || got.Project != row.Project {
		b.Fatalf("warm registration=%+v, err=%v", got, err)
	}
	stats, reads := registryIO("stat"), registryIO("read_file")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// One operation is a cold fill followed by a fresh authoritative read
		// on this same file. The lead's overlay inserts an unrelated forget
		// before cacheRegistration in both builds; no private cache layout
		// or fill-token signature is assumed here.
		forgetRegistration(path)
		if got, err := ReadRegistrationFresh(dir, row.ReplyID); err != nil || got.Project != row.Project {
			b.Fatalf("cold registration=%+v, err=%v", got, err)
		}
		if got, err := ReadRegistrationFresh(dir, row.ReplyID); err != nil || got.Project != row.Project {
			b.Fatalf("fresh registration=%+v, err=%v", got, err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(registryIO("stat")-stats)/float64(b.N), "stat/op")
	b.ReportMetric(float64(registryIO("read_file")-reads)/float64(b.N), "read_file/op")
}
