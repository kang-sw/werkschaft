package wscomputeruse

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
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
	if err = os.Remove(target); err != nil {
		t.Fatal(err)
	}
	name := "gotto-hando"
	if strings.HasSuffix(bin, ".exe") {
		name += ".exe"
	}
	pathBinary := filepath.Join(root, name)
	if err = os.WriteFile(pathBinary, data, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	b, err = m.Resolve(context.Background(), "", root)
	if err != nil || b.Source != "PATH" || b.Path != pathBinary {
		t.Fatalf("%+v %v", b, err)
	}
	h.next("version")
}
