package wscomputeruse

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func testInstaller(client *http.Client, data []byte) *installer {
	return &installer{client: client, goos: "darwin", goarch: "arm64", digests: map[string]string{"gotto-hando-darwin-arm64": fmt.Sprintf("%x", sha256.Sum256(data))}}
}
func TestInstallerHTTPSAtomicPinnedAndPrunesOldVersions(t *testing.T) {
	data := []byte("pinned executable fixture")
	root := t.TempDir()
	old := filepath.Join(root, "tools", "gotto-hando", "0.2.0")
	if err := os.MkdirAll(old, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "tools", "gotto-hando", PinnedVersion, "gotto-hando-darwin-arm64")
	var requests atomic.Int32
	var sawPrematurePublish atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if !strings.HasPrefix(r.URL.Path, "/mirror/") {
			http.NotFound(w, r)
			return
		}
		if _, err := os.Stat(target); err == nil {
			sawPrematurePublish.Store(true)
		}
		if strings.HasSuffix(r.URL.Path, "SHA256SUMS") {
			fmt.Fprintf(w, "%x  gotto-hando-darwin-arm64\n", sha256.Sum256(data))
		} else {
			_, _ = w.Write(data)
		}
	}))
	defer server.Close()
	m := NewManager()
	m.installer = testInstaller(server.Client(), data)
	status, err := m.Install(context.Background(), root, server.URL+"/mirror")
	if err != nil || !status.Available || status.Path != target {
		t.Fatalf("%+v %v", status, err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != string(data) {
		t.Fatalf("published=%q %v", got, err)
	}
	if sawPrematurePublish.Load() {
		t.Fatal("binary visible before verification")
	}
	if _, err = os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old version retained: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(filepath.Dir(target)))
	if len(entries) != 1 || entries[0].Name() != PinnedVersion {
		t.Fatalf("staging leaked: %v", entries)
	}
	_, err = m.Install(context.Background(), root, server.URL+"/mirror")
	if err != nil || requests.Load() != 2 {
		t.Fatalf("cached install requests=%d err=%v", requests.Load(), err)
	}
}

func TestInstallerRejectsHTTPAndDowngradeRedirects(t *testing.T) {
	var hits atomic.Int32
	insecure := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer insecure.Close()
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, insecure.URL, http.StatusFound) }))
	defer tls.Close()
	for _, base := range []string{insecure.URL, tls.URL} {
		m := NewManager()
		m.installer = testInstaller(tls.Client(), []byte("binary"))
		if _, err := m.Install(context.Background(), t.TempDir(), base); err == nil || !strings.Contains(err.Error(), "HTTPS") {
			t.Fatalf("base=%s err=%v", base, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatal("followed insecure HTTP hop")
	}
	for _, raw := range []string{"http://127.0.0.1/file", "file:///tmp/file", "https://user:pass@mirror.example/", "https://mirror/#fragment"} {
		if _, err := secureURL(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}

func TestInstallerCrossHostHTTPSRedirect(t *testing.T) {
	data := []byte("binary")
	destination := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/SHA256SUMS" {
			fmt.Fprintf(w, "%x *gotto-hando-darwin-arm64\n", sha256.Sum256(data))
		} else {
			_, _ = w.Write(data)
		}
	}))
	defer destination.Close()
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL+r.URL.Path, http.StatusFound)
	}))
	defer source.Close()
	m := NewManager()
	m.installer = testInstaller(destination.Client(), data)
	// httptest's TLS servers use the same localhost certificate, trusted by the
	// destination client. The different listener ports exercise a cross-host hop.
	if _, err := m.Install(context.Background(), t.TempDir(), source.URL); err != nil {
		t.Fatal(err)
	}
}
func TestInstallerRejectsChecksumMismatchWithoutPublishing(t *testing.T) {
	for _, mode := range []string{"manifest", "binary", "missing", "duplicate", "truncated"} {
		t.Run(mode, func(t *testing.T) {
			good := []byte("pinned binary")
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/SHA256SUMS" {
					switch mode {
					case "manifest":
						fmt.Fprintf(w, "%064d  gotto-hando-darwin-arm64\n", 0)
					case "missing":
						fmt.Fprintf(w, "%x  another-file\n", sha256.Sum256(good))
					case "duplicate":
						for i := 0; i < 2; i++ {
							fmt.Fprintf(w, "%x  gotto-hando-darwin-arm64\n", sha256.Sum256(good))
						}
					default:
						fmt.Fprintf(w, "%x  gotto-hando-darwin-arm64\n", sha256.Sum256(good))
					}
				} else if mode == "binary" {
					fmt.Fprint(w, "malicious binary")
				} else if mode == "truncated" {
					w.Header().Set("Content-Length", "100")
					fmt.Fprint(w, "short")
				} else {
					_, _ = w.Write(good)
				}
			}))
			defer server.Close()
			m := NewManager()
			m.installer = testInstaller(server.Client(), good)
			root := t.TempDir()
			if _, err := m.Install(context.Background(), root, server.URL); err == nil {
				t.Fatal("bad checksum accepted")
			}
			target := filepath.Join(root, "tools", "gotto-hando", PinnedVersion)
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatalf("failed install published %v", err)
			}
			entries, _ := os.ReadDir(filepath.Dir(target))
			if len(entries) != 0 {
				t.Fatalf("failed install staging leaked: %v", entries)
			}
			t.Setenv("PATH", "")
			status := m.Status(context.Background(), "", root)
			if status.Available || !strings.Contains(status.Error, "install:") {
				t.Fatalf("lost install failure: %+v", status)
			}
		})
	}
}
func TestEmbeddedPinsAndDefaultURL(t *testing.T) {
	if PinnedVersion != "0.2.1" || !strings.HasSuffix(defaultBaseURL, "/v0.2.1/") {
		t.Fatal("unexpected version pin")
	}
	if len(embeddedDigests) != 3 {
		t.Fatal("unexpected platform pins")
	}
	for name, digest := range embeddedDigests {
		if len(digest) != 64 {
			t.Errorf("%s: %q", name, digest)
		}
	}
}
func TestResolveConfiguredCachePATHPrecedence(t *testing.T) {
	h, bin := newFake(t)
	m := NewManager()
	// Fresh copies of the Go test executable pay cold-start/security scanning
	// costs on loaded CI hosts. This tests selection order, not probe latency.
	m.probeTimeout = time.Until(wstestutil.Deadline(t, 0))
	root := t.TempDir()
	target := cachedPath(root)
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(target, data, 0700); err != nil {
		t.Fatal(err)
	}
	b, err := m.Resolve(context.Background(), bin, root)
	if err != nil || b.Source != "configured" || b.Path != bin {
		t.Fatalf("%+v %v", b, err)
	}
	h.next("version")
	b, err = m.Resolve(context.Background(), "", root)
	if err != nil || b.Source != "cache" || b.Path != target {
		t.Fatalf("%+v %v", b, err)
	}
	h.next("version")
	if _, err = m.Resolve(context.Background(), filepath.Join(root, "missing"), root); err == nil {
		t.Fatal("invalid override silently fell through")
	}
	// Use a separate empty cache for PATH selection: the executed cached
	// image can remain open briefly on Windows after its probe exits.
	pathCache := t.TempDir()
	name := "gotto-hando"
	if strings.HasSuffix(bin, ".exe") {
		name += ".exe"
	}
	pathBinary := filepath.Join(root, name)
	if err = os.WriteFile(pathBinary, data, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	b, err = m.Resolve(context.Background(), "", pathCache)
	if err != nil || b.Source != "PATH" || b.Path != pathBinary {
		t.Fatalf("%+v %v", b, err)
	}
	h.next("version")
}

func seedInstallCache(t *testing.T, root string, data []byte, mode os.FileMode) string {
	t.Helper()
	target := filepath.Join(root, "tools", "gotto-hando", PinnedVersion, "gotto-hando-darwin-arm64")
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, mode); err != nil {
		t.Fatal(err)
	}
	return target
}
func TestInstallerRepairsDamagedCacheBeforeReportingAvailable(t *testing.T) {
	good := []byte("pinned executable fixture")
	for _, damaged := range []struct {
		name string
		data []byte
	}{
		{"modified", []byte("replaced binary fixture!")},
		{"truncated", good[:len(good)/2]},
		{"empty", nil},
	} {
		t.Run(damaged.name, func(t *testing.T) {
			root := t.TempDir()
			target := seedInstallCache(t, root, damaged.data, 0700)
			var requests atomic.Int32
			var replacedBeforeVerification atomic.Bool
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				current, err := os.ReadFile(target)
				if err != nil || string(current) != string(damaged.data) {
					replacedBeforeVerification.Store(true)
				}
				if r.URL.Path == "/SHA256SUMS" {
					fmt.Fprintf(w, "%x  gotto-hando-darwin-arm64\n", sha256.Sum256(good))
				} else {
					_, _ = w.Write(good)
				}
			}))
			defer server.Close()
			m := NewManager()
			m.installer = testInstaller(server.Client(), good)
			status, err := m.Install(context.Background(), root, server.URL)
			if err != nil || !status.Available || status.Path != target {
				t.Fatalf("repair=%+v err=%v", status, err)
			}
			actual, err := os.ReadFile(target)
			if err != nil || string(actual) != string(good) {
				t.Fatalf("repair bytes=%q err=%v", actual, err)
			}
			if replacedBeforeVerification.Load() {
				t.Fatal("original cache changed during verification")
			}
			if requests.Load() != 2 {
				t.Fatalf("repair requests=%d", requests.Load())
			}
			status, err = m.Install(context.Background(), root, server.URL)
			if err != nil || !status.Available || requests.Load() != 2 {
				t.Fatalf("valid cache redownloaded: requests=%d status=%+v err=%v", requests.Load(), status, err)
			}
			entries, err := os.ReadDir(filepath.Dir(filepath.Dir(target)))
			if err != nil || len(entries) != 1 || entries[0].Name() != PinnedVersion {
				t.Fatalf("repair staging/backup leaked: %v %v", entries, err)
			}
		})
	}
}
func TestInstallerRestoresCachedExecutablePermissionWithoutDownload(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows execution does not use Unix execute permission bits")
	}
	good := []byte("pinned executable fixture")
	root := t.TempDir()
	target := seedInstallCache(t, root, good, 0600)
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Error(w, "unexpected download", http.StatusInternalServerError)
	}))
	defer server.Close()
	m := NewManager()
	m.installer = testInstaller(server.Client(), good)
	status, err := m.Install(context.Background(), root, server.URL)
	if err != nil || !status.Available || requests.Load() != 0 {
		t.Fatalf("permission repair: %+v %v requests=%d", status, err, requests.Load())
	}
	info, err := os.Stat(target)
	if err != nil || info.Mode().Perm()&0100 == 0 {
		t.Fatalf("owner execute permission absent: %v %v", info, err)
	}
	actual, err := os.ReadFile(target)
	if err != nil || string(actual) != string(good) {
		t.Fatalf("permission repair altered bytes: %q %v", actual, err)
	}
}
func TestInstallerFailedRepairPreservesOriginalDirectory(t *testing.T) {
	for _, failure := range []string{"manifest", "binary", "truncated"} {
		t.Run(failure, func(t *testing.T) {
			good := []byte("pinned executable fixture")
			bad := []byte("original damaged bytes")
			root := t.TempDir()
			target := seedInstallCache(t, root, bad, 0700)
			sidecar := filepath.Join(filepath.Dir(target), "original-sidecar")
			if err := os.WriteFile(sidecar, []byte("retained"), 0600); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/SHA256SUMS" {
					digest := fmt.Sprintf("%x", sha256.Sum256(good))
					if failure == "manifest" {
						digest = strings.Repeat("0", 64)
					}
					fmt.Fprintf(w, "%s  gotto-hando-darwin-arm64\n", digest)
				} else if failure == "binary" {
					fmt.Fprint(w, "malicious bytes")
				} else {
					w.Header().Set("Content-Length", "100")
					fmt.Fprint(w, "truncated")
				}
			}))
			defer server.Close()
			m := NewManager()
			m.installer = testInstaller(server.Client(), good)
			status, err := m.Install(context.Background(), root, server.URL)
			if err == nil || status.Available || status.Error == "" {
				t.Fatalf("failed repair claimed success: %+v %v", status, err)
			}
			actual, readErr := os.ReadFile(target)
			if readErr != nil || string(actual) != string(bad) {
				t.Fatalf("original lost: %q %v", actual, readErr)
			}
			marker, readErr := os.ReadFile(sidecar)
			if readErr != nil || string(marker) != "retained" {
				t.Fatalf("sidecar lost: %q %v", marker, readErr)
			}
			entries, readErr := os.ReadDir(filepath.Dir(filepath.Dir(target)))
			if readErr != nil || len(entries) != 1 || entries[0].Name() != PinnedVersion {
				t.Fatalf("failed repair staging leaked: %v %v", entries, readErr)
			}
		})
	}
}
func TestPublishVerifiedHandlesLockedReplacementAndRollback(t *testing.T) {
	for _, failure := range []string{"original-locked", "publish-locked", "rollback-locked"} {
		t.Run(failure, func(t *testing.T) {
			parent := t.TempDir()
			final := filepath.Join(parent, PinnedVersion)
			stage := filepath.Join(parent, ".install-fixture")
			if err := os.MkdirAll(final, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(stage, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(final, "binary"), []byte("original"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(stage, "binary"), []byte("verified replacement"), 0700); err != nil {
				t.Fatal(err)
			}
			renames := 0
			err := publishVerified(stage, final, func(from, to string) error {
				renames++
				if renames == 1 && failure == "original-locked" || renames == 2 && failure != "original-locked" || renames == 3 && failure == "rollback-locked" {
					return errors.New("file is locked")
				}
				return os.Rename(from, to)
			})
			if err == nil || !strings.Contains(err.Error(), "close running gotto-hando processes") {
				t.Fatalf("no actionable locked-file error: %v", err)
			}
			original := final
			entries, readErr := os.ReadDir(parent)
			if readErr != nil {
				t.Fatal(readErr)
			}
			backups := 0
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".replaced-") {
					backups++
					original = filepath.Join(parent, e.Name())
				}
			}
			if failure == "rollback-locked" {
				if backups != 1 || !strings.Contains(err.Error(), original) {
					t.Fatalf("backup location missing: %v %v", entries, err)
				}
			} else if backups != 0 {
				t.Fatalf("rolled-back backup leaked: %v", entries)
			}
			actual, readErr := os.ReadFile(filepath.Join(original, "binary"))
			if readErr != nil || string(actual) != "original" {
				t.Fatalf("original not preserved: %q %v", actual, readErr)
			}
			replacement, readErr := os.ReadFile(filepath.Join(stage, "binary"))
			if readErr != nil || string(replacement) != "verified replacement" {
				t.Fatalf("staging lost: %q %v", replacement, readErr)
			}
		})
	}
}
