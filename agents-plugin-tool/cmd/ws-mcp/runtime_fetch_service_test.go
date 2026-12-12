package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsruntimeupdate"
)

func TestRuntimeFetchServiceMatchesCLIJSON(t *testing.T) {
	dir := filepath.Join("..", "..", "internal", "wsruntimeupdate", "testdata", "nodefeed")
	pubkey, err := os.ReadFile(filepath.Join(dir, "pubkey"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(wsruntimeupdate.PubkeyEnv, strings.TrimSpace(string(pubkey)))
	server := httptest.NewTLSServer(http.FileServer(http.Dir(dir)))
	defer server.Close()
	old := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	defer func() { http.DefaultTransport = old }()
	d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: t.TempDir(), Home: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	into := t.TempDir()
	manifest := server.URL + "/ws-mcp-runtime.json"
	body := []byte(`{"channel":"stable","into":` + quotedRuntimePath(t, into) + `,"shell_api":1,"current_version":"0.55.1","manifest_url":` + quotedRuntimePath(t, manifest) + `}`)
	req := httptest.NewRequest("POST", "http://localhost"+wsdashboard.RuntimeFetchPath, bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:1000"
	req.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
	rec := httptest.NewRecorder()
	d.Handler().ServeHTTP(rec, req)
	code, stdout, stderr := runRuntimeFetch(t, map[string]string{wsruntimeupdate.PubkeyEnv: strings.TrimSpace(string(pubkey))}, "--json", "--into", into, "--manifest-url", manifest, "--current-version", "0.55.1")
	if code != 0 || rec.Code != 200 || stdout != rec.Body.String() {
		t.Fatalf("CLI exit %d stderr %s stdout %s; HTTP %d body %s", code, stderr, stdout, rec.Code, rec.Body)
	}
}

func quotedRuntimePath(t *testing.T, value string) string {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
