package wsruntimeupdate

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// nodeFeedDir is the feed desktop/scripts/runtime-manifest.cjs produced
// (regenerate with `node scripts/runtime-manifest-e2e.cjs --write-go-fixture
// ../internal/wsruntimeupdate/testdata/nodefeed` from agents-plugin-tool/desktop;
// desktop/test/runtime-manifest.test.cjs pins it byte for byte).
var nodeFeedDir = filepath.Join("testdata", "nodefeed")

// nodeFeedClient serves nodeFeedDir for any loopback URL under /feed/.
func nodeFeedClient(t *testing.T) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		name := strings.TrimPrefix(req.URL.Path, "/feed/")
		data, err := os.ReadFile(filepath.Join(nodeFeedDir, name))
		if err != nil || name == "" || strings.ContainsAny(name, `/\`) {
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data)),
			ContentLength: int64(len(data)), Header: http.Header{}, Request: req}, nil
	})}
}

func readNodeFeed(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(nodeFeedDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestNodeGeneratedFeed: a feed signed and laid out by the Node release tooling
// verifies here and stages both its tar.gz and zip packages.
func TestNodeGeneratedFeed(t *testing.T) {
	pubkey := strings.TrimSpace(string(readNodeFeed(t, "pubkey")))
	raw, sig := readNodeFeed(t, "ws-mcp-runtime.json"), string(readNodeFeed(t, "ws-mcp-runtime.json.sig"))
	key, err := ParsePublicKey(pubkey)
	if err != nil {
		t.Fatal(err)
	}
	if err := key.Verify(sig, raw, "0.55.1"); err != nil {
		t.Fatalf("node signature: %v", err)
	}
	if err := key.Verify(sig, raw, "0.55.2"); err == nil {
		t.Fatal("node signature binds a version it does not name")
	}
	for _, platform := range []string{"darwin-arm64", "windows-amd64"} {
		t.Run(platform, func(t *testing.T) {
			opts := Options{Channel: "stable", Into: t.TempDir(), ManifestURL: "http://127.0.0.1/feed/ws-mcp-runtime.json",
				Pubkey: pubkey, ShellAPI: 1, MCPProtocol: testProtocol, Platform: platform, HTTPClient: nodeFeedClient(t)}
			res := fetchOK(t, opts, StatusInstalled)
			if res.Version != "0.55.1" || !strings.HasPrefix(filepath.Base(res.Dir), "0.55.1-") {
				t.Fatalf("result %+v", res)
			}
			for _, name := range []string{binaryName(platform), MarkerName, "runtime.json", ".claude-plugin/plugin.json", "rsrc/manifest.json"} {
				if _, err := os.Stat(filepath.Join(res.Dir, filepath.FromSlash(name))); err != nil {
					t.Fatalf("staged package lacks %s: %v", name, err)
				}
			}
			fetchOK(t, opts, StatusPresent)
		})
	}
}

// TestDefaultPubkeyLDFlag: DefaultPubkeyLDFlag names this package's variable,
// and a build with -ldflags -X on it embeds the key.
func TestDefaultPubkeyLDFlag(t *testing.T) {
	if got := reflect.TypeOf(Options{}).PkgPath() + ".DefaultPubkey"; got != DefaultPubkeyLDFlag {
		t.Fatalf("DefaultPubkeyLDFlag = %q, want %q", DefaultPubkeyLDFlag, got)
	}
	if testing.Short() {
		t.Skip("builds a helper binary")
	}
	pub := newTestSigner(t).pubkey()
	out, err := exec.Command("go", "run", "-ldflags", "-X "+DefaultPubkeyLDFlag+"="+pub, "./testdata/printpubkey").CombinedOutput()
	if err != nil || string(out) != pub {
		t.Fatalf("go run -X: err %v output %q, want %q", err, out, pub)
	}
	if _, err := ParsePublicKey(string(out)); err != nil {
		t.Fatal(err)
	}
}
