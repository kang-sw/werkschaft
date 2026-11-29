package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsruntimeupdate"
)

type runtimeFeedFixture struct {
	pubkey      string
	manifestURL string
	archiveSHA  string
	archiveHits atomic.Int32
}

func runtimeSHA(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func runtimeTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(files[name])), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(files[name]); err != nil {
			t.Fatal(err)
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

// newRuntimeFeed serves a minisign-signed manifest for one linux-amd64 package.
func newRuntimeFeed(t *testing.T) *runtimeFeedFixture {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := []byte("keyid-01")
	enc := base64.StdEncoding.EncodeToString
	binary := []byte("fake ws-mcp")
	meta, _ := json.Marshal(map[string]any{"schema_version": 1, "version": "0.55.1",
		"binary_sha256": runtimeSHA(binary), "mcp_protocol": mcp.ProtocolVersion})
	archive := runtimeTarGz(t, map[string][]byte{"ws-mcp": binary, "ws-mcp.metadata.json": meta,
		"runtime.json": []byte(`{"plugin":"ws","plugin_version":"0.55.1"}`)})
	fx := &runtimeFeedFixture{archiveSHA: runtimeSHA(archive)}
	fx.pubkey = enc([]byte("untrusted comment: minisign public key\n" + enc(append(append([]byte("Ed"), id...), pub...))))
	var manifest []byte
	var sig string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/feed.json":
			w.Write(manifest)
		case "/feed.json.sig":
			w.Write([]byte(sig))
		case "/pkg.tar.gz":
			fx.archiveHits.Add(1)
			w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	manifest, _ = json.Marshal(map[string]any{"schema_version": 1, "channel": "stable", "version": "0.55.1",
		"mcp_protocol": mcp.ProtocolVersion, "min_shell_api": 1, "platforms": map[string]any{"linux-amd64": map[string]any{
			"url": srv.URL + "/pkg.tar.gz", "sha256": fx.archiveSHA, "size": len(archive), "format": "tar.gz"}}})
	digest := wsruntimeupdate.Blake2b512(manifest)
	raw := ed25519.Sign(priv, digest[:])
	comment := "timestamp:1\tfile:feed.json\tversion:0.55.1"
	global := ed25519.Sign(priv, append(append([]byte{}, raw...), comment...))
	sig = enc([]byte("untrusted comment: signature\n" + enc(append(append([]byte("ED"), id...), raw...)) +
		"\ntrusted comment: " + comment + "\n" + enc(global)))
	fx.manifestURL = srv.URL + "/feed.json"
	return fx
}

func runRuntimeFetch(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := runtimeFetchCommand(context.Background(), args, &stdout, &stderr, func(key string) string { return env[key] })
	return code, stdout.String(), stderr.String()
}

func decodeRuntimeFetchLine(t *testing.T, stdout string) map[string]any {
	t.Helper()
	if strings.Count(stdout, "\n") != 1 || !strings.HasSuffix(stdout, "\n") {
		t.Fatalf("stdout is not exactly one line: %q", stdout)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v (%q)", err, stdout)
	}
	keys := make([]string, 0, len(got))
	for key := range got {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	want := []string{"archive_sha256", "channel", "dir", "error", "mcp_protocol", "min_shell_api", "status", "version"}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("JSON keys = %v, want %v", keys, want)
	}
	return got
}

func TestRuntimeFetchCommandJSON(t *testing.T) {
	fx := newRuntimeFeed(t)
	into := t.TempDir()
	env := map[string]string{wsruntimeupdate.PubkeyEnv: fx.pubkey}
	args := []string{"--into", into, "--manifest-url", fx.manifestURL, "--platform", "linux-amd64", "--current-version", "0.55.0", "--json"}

	code, stdout, stderr := runRuntimeFetch(t, env, args...)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	got := decodeRuntimeFetchLine(t, stdout)
	wantDir := filepath.Join(into, "0.55.1-"+fx.archiveSHA[:16])
	want := map[string]any{"status": "installed", "channel": "stable", "version": "0.55.1", "dir": wantDir,
		"archive_sha256": fx.archiveSHA, "min_shell_api": float64(1), "mcp_protocol": mcp.ProtocolVersion, "error": ""}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("JSON = %v, want %v", got, want)
	}

	code, stdout, _ = runRuntimeFetch(t, env, args...)
	if got := decodeRuntimeFetchLine(t, stdout); code != 0 || got["status"] != "present" || got["dir"] != wantDir || fx.archiveHits.Load() != 1 {
		t.Fatalf("second fetch exit %d JSON %v archive hits %d", code, got, fx.archiveHits.Load())
	}

	code, stdout, _ = runRuntimeFetch(t, nil, append(args, "--pubkey", fx.pubkey, "--current-version", "0.55.1")...)
	if got := decodeRuntimeFetchLine(t, stdout); code != 0 || got["status"] != "up-to-date" || got["dir"] != "" {
		t.Fatalf("up-to-date exit %d JSON %v", code, got)
	}

	code, stdout, _ = runRuntimeFetch(t, nil, args...)
	got = decodeRuntimeFetchLine(t, stdout)
	if code != 1 || got["status"] != "error" || got["error"] != "no runtime update public key configured" {
		t.Fatalf("missing key exit %d JSON %v", code, got)
	}
}

// TestRuntimeFetchEmbeddedKeyIgnoresEnv: a build with an embedded key ignores
// $WS_RUNTIME_UPDATE_PUBKEY (saying so on stderr) but honours --pubkey.
func TestRuntimeFetchEmbeddedKeyIgnoresEnv(t *testing.T) {
	fx := newRuntimeFeed(t)
	other := newRuntimeFeed(t)
	saved := wsruntimeupdate.DefaultPubkey
	wsruntimeupdate.DefaultPubkey = other.pubkey
	t.Cleanup(func() { wsruntimeupdate.DefaultPubkey = saved })
	env := map[string]string{wsruntimeupdate.PubkeyEnv: fx.pubkey}
	args := []string{"--into", t.TempDir(), "--manifest-url", fx.manifestURL, "--platform", "linux-amd64", "--json"}

	code, stdout, stderr := runRuntimeFetch(t, env, args...)
	got := decodeRuntimeFetchLine(t, stdout)
	if code != 1 || got["status"] != "error" || !strings.Contains(stderr, "ignoring $"+wsruntimeupdate.PubkeyEnv) {
		t.Fatalf("embedded key with env: exit %d JSON %v stderr %q", code, got, stderr)
	}
	code, stdout, stderr = runRuntimeFetch(t, env, append(args, "--pubkey", fx.pubkey)...)
	if got := decodeRuntimeFetchLine(t, stdout); code != 0 || got["status"] != "installed" || stderr != "" {
		t.Fatalf("explicit --pubkey: exit %d JSON %v stderr %q", code, got, stderr)
	}
}

func TestRuntimeFetchCommandTextAndUsage(t *testing.T) {
	fx := newRuntimeFeed(t)
	into := t.TempDir()
	code, stdout, stderr := runRuntimeFetch(t, nil, "--into", into, "--manifest-url", fx.manifestURL,
		"--platform", "linux-amd64", "--pubkey", fx.pubkey, "--shell-api", "1")
	if code != 0 || !strings.HasPrefix(stdout, "installed 0.55.1 ") || stderr != "" {
		t.Fatalf("text fetch exit %d stdout %q stderr %q", code, stdout, stderr)
	}
	code, stdout, stderr = runRuntimeFetch(t, nil, "--into", into, "--manifest-url", fx.manifestURL,
		"--platform", "linux-amd64", "--pubkey", fx.pubkey, "--mcp-protocol", "1999-01-01")
	if code != 0 || stdout != "incompatible 0.55.1\n" || !strings.Contains(stderr, "MCP protocol") {
		t.Fatalf("incompatible exit %d stdout %q stderr %q", code, stdout, stderr)
	}
	code, _, stderr = runRuntimeFetch(t, nil, "--into", into, "--channel", "nightly", "--pubkey", fx.pubkey)
	if code != 1 || !strings.Contains(stderr, "unknown runtime channel") {
		t.Fatalf("bad channel exit %d stderr %q", code, stderr)
	}
	if code, _, _ := runRuntimeFetch(t, nil, "--bogus"); code != 2 {
		t.Fatalf("unknown flag exit %d, want 2", code)
	}
	if code, _, _ := runRuntimeFetch(t, nil, "--into", into, "extra"); code != 2 {
		t.Fatalf("extra argument exit %d, want 2", code)
	}
	code, _, stderr = runRuntimeFetch(t, nil, "-h")
	if code != 0 || !strings.Contains(stderr, "usage: ws-mcp runtime fetch") {
		t.Fatalf("help exit %d stderr %q", code, stderr)
	}
}

// TestHostedRuntimeUsageListsFetch: a bare or unknown runtime subcommand, and a
// "runtime fetch" argv that reaches the hosted CLI instead of its own process
// entry, print the runtime usage naming fetch rather than the top-level line.
func TestHostedRuntimeUsageListsFetch(t *testing.T) {
	hello := cliHello(t)
	for _, args := range [][]string{{"runtime"}, {"runtime", "bogus"}, {"runtime", "fetch", "--into", "x"}} {
		out, stderr, code := hostedCLIResult(t, hello, args...)
		if code != 2 || out != "" || !strings.HasPrefix(stderr, "usage: ws-mcp runtime <info|capabilities|fetch>\n") ||
			!strings.Contains(stderr, "ws-mcp runtime fetch --into <dir>") {
			t.Fatalf("%v: code %d out %q stderr %q", args, code, out, stderr)
		}
	}
}
