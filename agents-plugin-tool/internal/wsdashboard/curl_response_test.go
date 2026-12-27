package wsdashboard

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsfs"
)

func TestCurlResponseInline(t *testing.T) {
	session, _ := curlFixture(t)
	p := curlPrepare(t, session, CurlRequest{})
	secret := "managed-secret-key"
	raw := `{"text":"managed-secret-key","usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3,"cost":0}}`
	out, err := curlReceive(p, 200, "application/json", strings.NewReader(raw), secret)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Body, secret) || !strings.Contains(out.Body, "[REDACTED]") || out.Truncated || out.Binary || out.Usage == nil || out.Usage.TotalTokens == nil || *out.Usage.TotalTokens != 3 || out.Usage.Cost == nil || *out.Usage.Cost != 0 {
		t.Fatalf("inline envelope = %+v", out)
	}
	for name, raw := range map[string]string{
		"invalid-utf8": "\xff\xfe",
		"nul":          "a\x00b",
		"control":      "\x01\x02",
	} {
		t.Run(name, func(t *testing.T) {
			out, err := curlReceive(p, 200, "", strings.NewReader(raw), "")
			if err != nil || !out.Binary || out.Body != "" || !strings.Contains(out.Hint, "output_path") || out.Bytes != int64(len(raw)) {
				t.Fatalf("binary envelope = %+v, %v", out, err)
			}
		})
	}
	out, err = curlReceive(p, 200, "image/png", strings.NewReader("ascii-but-media"), "")
	if err != nil || !out.Binary || out.Body != "" {
		t.Fatalf("declared binary envelope = %+v, %v", out, err)
	}
}

func TestCurlResponseInlineBoundaries(t *testing.T) {
	session, _ := curlFixture(t)
	p := curlPrepare(t, session, CurlRequest{})
	secret := "secret-abcdef-12345"
	raw := strings.Repeat("a", curlInlineCap-5) + secret + strings.Repeat("z", 100)
	out, err := curlReceive(p, 200, "text/plain", strings.NewReader(raw), secret)
	if err != nil || !out.Truncated || len(out.Body) > curlInlineCap || strings.Contains(out.Body, "secre") || !utf8.ValidString(out.Body) {
		t.Fatalf("secret cutoff leaked or malformed: len %d, tail %q, err %v", len(out.Body), out.Body[len(out.Body)-10:], err)
	}
	raw = strings.Repeat("a", curlInlineCap-1) + "€" + strings.Repeat("z", 100)
	out, err = curlReceive(p, 200, "text/plain", strings.NewReader(raw), "")
	if err != nil || !out.Truncated || out.Binary || !utf8.ValidString(out.Body) || len(out.Body) != curlInlineCap-1 {
		t.Fatalf("UTF-8 cap = len %d, binary %v, %v", len(out.Body), out.Binary, err)
	}
	// Earlier redaction shrinks enough that the read-edge suffix becomes visible.
	raw = strings.Repeat(secret, 100) + strings.Repeat("a", curlInlineCap-100*len(secret)+len(secret)+3) + secret
	out, err = curlReceive(p, 200, "text/plain", strings.NewReader(raw), secret)
	if err != nil || strings.HasSuffix(out.Body, "secret-") {
		t.Fatalf("read-edge prefix leak: %v", err)
	}
}

func TestCurlResponseRawAtomic(t *testing.T) {
	session, root := curlFixture(t)
	path := filepath.Join(root, "out.bin")
	curlPut(t, path, "before")
	p := curlPrepare(t, session, CurlRequest{OutputPath: path})
	raw := []byte{0, 1, 2, 255, 128, 3}
	out, err := curlReceive(p, 200, "application/octet-stream", bytes.NewReader(raw), "")
	if err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(actual, raw) || out.Bytes != int64(len(raw)) || out.OutputPath != path || !out.Binary || out.Body != "" || out.Usage != nil {
		t.Fatalf("raw envelope = %+v, file %v, %v", out, actual, err)
	}
	curlAssertNoStaging(t, root)
	// Small raw JSON can still contribute usage without buffering media streams.
	p = curlPrepare(t, session, CurlRequest{OutputPath: path})
	out, err = curlReceive(p, 200, "application/json", strings.NewReader("{\"usage\":{\"total_tokens\":7}}"), "")
	if err != nil || out.Usage == nil || *out.Usage.TotalTokens != 7 {
		t.Fatalf("saved JSON usage = %+v, %v", out, err)
	}
}

func TestCurlResponseErrorStatusDoesNotWrite(t *testing.T) {
	session, root := curlFixture(t)
	path := filepath.Join(root, "out")
	curlPut(t, path, "before")
	for _, status := range []int{301, 302, 400, 404, 500} {
		for _, extract := range []string{"", "data[0]"} {
			p := curlPrepare(t, session, CurlRequest{OutputPath: path, ExtractBase64Path: extract})
			out, err := curlReceive(p, status, "text/plain", strings.NewReader("provider rejected request"), "")
			if err != nil || out.Status != status || out.Body != "provider rejected request" || out.OutputPath != "" {
				t.Fatalf("HTTP %d envelope = %+v, %v", status, out, err)
			}
			actual, err := os.ReadFile(path)
			if err != nil || string(actual) != "before" {
				t.Fatalf("HTTP %d wrote output: %q, %v", status, actual, err)
			}
		}
	}
}

type curlHookReader struct {
	in   io.Reader
	hook func()
}

func (r *curlHookReader) Read(p []byte) (int, error) {
	if r.hook != nil {
		hook := r.hook
		r.hook = nil
		hook()
	}
	return r.in.Read(p)
}

type curlFailedReader struct{ sent bool }

func (r *curlFailedReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, "partial"), nil
	}
	return 0, errors.New("stream failure")
}

func TestCurlResponseRollbackAndRevocation(t *testing.T) {
	for _, mode := range []string{"stream-error", "secret", "revoke", "authority", "grant", "parent-swap", "target-swap", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "parent-swap" && runtime.GOOS == "windows" {
				t.Skip("Windows cannot rename a directory holding open staging and target files")
			}
			session, root := curlFixture(t)
			path := filepath.Join(root, "dir", "out")
			curlPut(t, path, "before")
			authorized := true
			level := wsfs.AuthorityWorkdirWrite
			session.Authorize = func() error {
				if !authorized {
					return errors.New("revoked")
				}
				return nil
			}
			session.Files.LiveAuthority = true
			session.Files.CurrentAuthority = func() wsfs.Authority { return level }
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := curlPrepare(t, session, CurlRequest{OutputPath: path})
			var reader io.Reader = &curlHookReader{in: strings.NewReader("after"), hook: func() {
				switch mode {
				case "revoke":
					authorized = false
				case "authority":
					level = wsfs.AuthorityReadOnly
				case "parent-swap":
					parent := filepath.Dir(path)
					if err := os.Rename(parent, parent+"-saved"); err != nil {
						t.Fatal(err)
					}
					curlPut(t, path, "other")
				case "target-swap":
					if err := os.Rename(path, path+"-saved"); err != nil {
						t.Fatal(err)
					}
					curlPut(t, path, "other")
				case "grant":
					session.Files.Root = filepath.Dir(root)
				case "cancel":
					cancel()
				}
			}}
			secret := ""
			if mode == "stream-error" {
				reader = &curlFailedReader{}
			}
			if mode == "secret" {
				secret = "managed-secret-key"
				reader = io.MultiReader(strings.NewReader("prefix managed-"), strings.NewReader("secret-key suffix"))
			}
			out := CurlResponse{}
			resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(reader)}
			err := p.receive(ctx, resp, &out, nil, secret)
			resp.Body.Close()
			if err == nil || out.OutputPath != "" || (secret != "" && strings.Contains(err.Error(), secret)) {
				t.Fatalf("unsafe response published: %+v, %v", out, err)
			}
			want := "before"
			if mode == "parent-swap" || mode == "target-swap" {
				want = "other"
			}
			actual, err := os.ReadFile(path)
			if err != nil || string(actual) != want {
				t.Fatalf("rollback output = %q, want %q, %v", actual, want, err)
			}
			curlAssertNoStaging(t, root)
		})
	}
}

func TestCurlResponsePermissionHoldAfterTransfer(t *testing.T) {
	session, root := curlFixture(t)
	held := false
	session.Files.PerCallAuthority = func(hold bool) (wsfs.Authority, func()) {
		if held {
			t.Fatal("nested permission acquisition")
		}
		held = hold
		return wsfs.AuthorityWorkdirWrite, func() { held = false }
	}
	p := curlPrepare(t, session, CurlRequest{OutputPath: filepath.Join(root, "out")})
	reader := &curlHookReader{in: strings.NewReader("after"), hook: func() {
		if held {
			t.Fatal("permission lock held over network read")
		}
	}}
	if _, err := curlReceive(p, 200, "text/plain", reader, ""); err != nil {
		t.Fatal(err)
	}
	if held {
		t.Fatal("permission lock leaked")
	}
}

func TestCurlResponseMetadataRedaction(t *testing.T) {
	session, _ := curlFixture(t)
	p := curlPrepare(t, session, CurlRequest{})
	out := CurlResponse{StatusText: "secret-key", Headers: map[string]string{"secret-key": "secret-key"}}
	resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("secret-key"))}
	defer resp.Body.Close()
	if err := p.receive(context.Background(), resp, &out, func(s string) string { return strings.ReplaceAll(s, "provider-token", "[REDACTED]") }, "secret-key"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.StatusText+out.Body, "secret-key") {
		t.Fatal("secret in response metadata")
	}
	for key, value := range out.Headers {
		if strings.Contains(key+value, "secret-key") {
			t.Fatal("secret in header")
		}
	}
}

func TestCurlBoundOutputWriter(t *testing.T) {
	var out bytes.Buffer
	guard := &curlOutputWriter{out: &out, limit: 6, scan: newCurlSecretSet("secret").scanner()}
	if n, err := guard.Write([]byte("sec")); err != nil || n != 3 {
		t.Fatalf("first chunk = %d, %v", n, err)
	}
	if _, err := guard.Write([]byte("ret")); err == nil {
		t.Fatal("split secret accepted")
	}
	if out.Len() != 0 {
		t.Fatal("secret prefix written")
	}
	guard = &curlOutputWriter{out: &out, limit: 6}
	if _, err := guard.Write([]byte("1234567")); err == nil || out.Len() != 0 {
		t.Fatal("output cap ignored")
	}
}

func curlAssertNoStaging(t *testing.T, root string) {
	t.Helper()
	if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && (strings.HasPrefix(entry.Name(), ".ws-write-") || strings.HasPrefix(entry.Name(), ".ws-stage-")) {
			t.Errorf("staging file leaked: %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

type curlFillReader struct{}

func (curlFillReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

func TestCurlBoundResponseStreamingCap(t *testing.T) {
	session, root := curlFixture(t)
	path := filepath.Join(root, "out")
	curlPut(t, path, "before")
	p := curlPrepare(t, session, CurlRequest{OutputPath: path})
	out, err := curlReceive(p, 200, "text/plain", io.LimitReader(curlFillReader{}, curlFileCap+1), "")
	if err == nil || !strings.Contains(err.Error(), "100 MiB") || out.OutputPath != "" {
		t.Fatalf("streaming cap: %+v, %v", out, err)
	}
	actual, err := os.ReadFile(path)
	if err != nil || string(actual) != "before" {
		t.Fatalf("cap failure changed output: %q, %v", actual, err)
	}
	curlAssertNoStaging(t, root)
}

func TestCurlResponseSingleScanInlineBody(t *testing.T) {
	session, _ := curlFixture(t)
	p := curlPrepare(t, session, CurlRequest{})
	body := `{"echo":"secret-value","n":1}`
	var bodyCalls int
	redact := func(s string) string {
		if s == body {
			bodyCalls++
		}
		return strings.ReplaceAll(s, "secret-value", "[REDACTED]")
	}
	out := CurlResponse{
		Status:     200,
		StatusText: "OK",
		Headers:    map[string]string{"Content-Length": "1", "Set-Cookie": "[REDACTED]"},
	}
	resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	defer resp.Body.Close()
	if err := p.receive(context.Background(), resp, &out, redact, ""); err != nil {
		t.Fatal(err)
	}
	if bodyCalls != 1 {
		t.Fatalf("inline body scanned %d times, want 1", bodyCalls)
	}
	if out.Headers["Content-Length"] != "1" || out.Headers["Set-Cookie"] != "[REDACTED]" {
		t.Fatalf("headers modified: %+v", out.Headers)
	}
}

func TestCurlResponsePostRedactionInlineCap(t *testing.T) {
	session, _ := curlFixture(t)
	p := curlPrepare(t, session, CurlRequest{})
	// Expanding a 1-byte secret to [REDACTED] right at curlInlineCap must remain capped.
	body := strings.Repeat("x", curlInlineCap-1) + "q"
	redact := func(s string) string {
		return strings.ReplaceAll(s, "q", "[REDACTED]")
	}
	out := CurlResponse{Status: 200, StatusText: "OK", Headers: map[string]string{}}
	resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
	defer resp.Body.Close()
	if err := p.receive(context.Background(), resp, &out, redact, ""); err != nil {
		t.Fatal(err)
	}
	if len(out.Body) > curlInlineCap || !out.Truncated {
		t.Fatalf("inline body exceeded cap: len=%d truncated=%v", len(out.Body), out.Truncated)
	}
}
