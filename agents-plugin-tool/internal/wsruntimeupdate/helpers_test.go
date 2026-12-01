package wsruntimeupdate

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
)

const testProtocol = "2025-03-26"

// testSigner produces minisign key and prehashed signature text the same way
// the release tooling does, from an Ed25519 key generated in the test.
type testSigner struct {
	id   [8]byte
	pub  ed25519.PublicKey
	priv ed25519.PrivateKey
}

func newTestSigner(t *testing.T) *testSigner {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s := &testSigner{pub: pub, priv: priv}
	if _, err := rand.Read(s.id[:]); err != nil {
		t.Fatal(err)
	}
	return s
}

func b64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

func (s *testSigner) pubkey() string {
	packet := append(append([]byte("Ed"), s.id[:]...), s.pub...)
	return b64([]byte("untrusted comment: minisign public key: " + hex.EncodeToString(s.id[:]) + "\n" + b64(packet) + "\n"))
}

func (s *testSigner) signComment(payload []byte, comment string) string {
	digest := blake2b512(payload)
	raw := ed25519.Sign(s.priv, digest[:])
	global := ed25519.Sign(s.priv, append(append([]byte{}, raw...), comment...))
	packet := append(append([]byte("ED"), s.id[:]...), raw...)
	return b64([]byte("untrusted comment: signature from test key\n" + b64(packet) +
		"\ntrusted comment: " + comment + "\n" + b64(global) + "\n"))
}

func (s *testSigner) sign(payload []byte, version string) string {
	return s.signComment(payload, "timestamp:1791649051\tfile:ws-mcp-runtime.json\tversion:"+version)
}

type pkgFile struct {
	name     string
	body     []byte
	mode     int64
	typeflag byte
	linkname string
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// runtimePackage is a minimal daemon package root for platform.
func runtimePackage(t *testing.T, version, platform string) []pkgFile {
	binary := []byte("#!/bin/sh\necho fake ws-mcp " + version + "\n")
	name := binaryName(platform)
	meta := mustJSON(t, map[string]any{"schema_version": 1, "version": version,
		"binary_sha256": sha256Hex(binary), "mcp_protocol": testProtocol})
	contract := mustJSON(t, map[string]any{"plugin": "ws", "plugin_version": version, "mcp_protocol": testProtocol})
	return []pkgFile{
		{name: "rsrc/", typeflag: tar.TypeDir},
		{name: "rsrc/readme.md", body: []byte("# rsrc\n")},
		{name: name, body: binary, mode: 0o644},
		{name: name + ".metadata.json", body: meta},
		{name: "runtime.json", body: contract},
	}
}

func buildTarGz(t *testing.T, files []pkgFile) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		hdr := &tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.body)), Typeflag: f.typeflag, Linkname: f.linkname}
		if hdr.Typeflag == 0 {
			hdr.Typeflag = tar.TypeReg
		}
		if hdr.Mode == 0 {
			hdr.Mode = 0o644
		}
		if hdr.Typeflag != tar.TypeReg {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if hdr.Size > 0 {
			if _, err := tw.Write(f.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildZip(t *testing.T, files []pkgFile) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		hdr := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
		switch f.typeflag {
		case tar.TypeDir:
			hdr.SetMode(os.ModeDir | 0o755)
		case tar.TypeSymlink:
			hdr.SetMode(os.ModeSymlink | 0o777)
		default:
			hdr.SetMode(0o644)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		body := f.body
		if f.typeflag == tar.TypeSymlink {
			body = []byte(f.linkname)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// testFeed serves a manifest, its signature and one archive over loopback http.
type testFeed struct {
	t           *testing.T
	srv         *httptest.Server
	signer      *testSigner
	mu          sync.Mutex
	manifest    []byte
	sig         string
	archive     []byte
	archiveHits atomic.Int32
}

func newTestFeed(t *testing.T) *testFeed {
	f := &testFeed{t: t, signer: newTestSigner(t)}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/ws-mcp-runtime.json":
			w.Write(f.manifest)
		case "/ws-mcp-runtime.json.sig":
			w.Write([]byte(f.sig))
		case "/pkg":
			f.archiveHits.Add(1)
			w.Write(f.archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *testFeed) manifestURL() string { return f.srv.URL + "/ws-mcp-runtime.json" }

// publish serves archive described by a manifest that edit may change before
// it is signed for the manifest's version.
func (f *testFeed) publish(archive []byte, platform, format string, edit func(m map[string]any)) {
	entry := map[string]any{"url": f.srv.URL + "/pkg", "sha256": sha256Hex(archive), "size": len(archive), "format": format}
	m := map[string]any{"schema_version": 1, "channel": "stable", "version": "0.55.1", "mcp_protocol": testProtocol,
		"min_shell_api": 1, "published_at": "2026-11-29T00:00:00Z", "platforms": map[string]any{platform: entry}}
	if edit != nil {
		edit(m)
	}
	raw := mustJSON(f.t, m)
	version, _ := m["version"].(string)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.manifest, f.archive, f.sig = raw, archive, f.signer.sign(raw, version)
}

func (f *testFeed) setSig(sig string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sig = sig
}

func (f *testFeed) rawManifest() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.manifest
}

func (f *testFeed) options(into, platform string) Options {
	return Options{Channel: "stable", Into: into, ManifestURL: f.manifestURL(), Pubkey: f.signer.pubkey(),
		ShellAPI: 1, MCPProtocol: testProtocol, Platform: platform}
}
