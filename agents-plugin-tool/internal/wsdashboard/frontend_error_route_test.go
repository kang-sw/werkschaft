package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const validFrontendError = `{"kind":"boot","message":"bundle unavailable"}`

type frontendErrorFixture struct {
	d    *Daemon
	now  time.Time
	path string
}

func newFrontendErrorFixture(t *testing.T) *frontendErrorFixture {
	t.Helper()
	dir := wstestutil.CanonicalTempDir(t)
	f := &frontendErrorFixture{
		d:    &Daemon{dir: dir, log: io.Discard},
		now:  time.UnixMilli(1700000000123),
		path: filepath.Join(dir, "frontend-errors.log"),
	}
	f.d.frontendErrors.now = func() time.Time { return f.now }
	wstestutil.CloseBeforeTempDir(t, func() error {
		f.d.frontendErrors.close()
		return nil
	})
	return f
}

func frontendErrorRequest(body string) *http.Request {
	r := authRequest(http.MethodPost, frontendErrorRoute, body)
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	r.Header.Set("Origin", "http://"+r.Host)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	return r
}

func checkFrontendError(t *testing.T, d *Daemon, r *http.Request, want int) {
	t.Helper()
	w := httptest.NewRecorder()
	d.handleFrontendError(w, r)
	if w.Code != want || want == http.StatusNoContent && w.Body.Len() != 0 {
		t.Fatalf("frontend error response = %d %q, want %d", w.Code, w.Body.String(), want)
	}
}

func (f *frontendErrorFixture) post(t *testing.T, body string, want int) {
	t.Helper()
	checkFrontendError(t, f.d, frontendErrorRequest(body), want)
}

func frontendErrorBytes(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestFrontendErrorHTTPAndDaemonClose(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	d := startTestDaemon(t, dir, "1.0.0")
	base := endpointURL(d.Endpoint(), "")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	for _, tc := range []struct {
		cookie *http.Cookie
		origin string
		want   int
	}{
		{nil, base, http.StatusUnauthorized},
		{&http.Cookie{Name: localhostCookieName, Value: "wrong"}, base, http.StatusUnauthorized},
		{localhostTestCookie(t, d), "http://other.invalid", http.StatusForbidden},
		{localhostTestCookie(t, d), base, http.StatusNoContent},
	} {
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/frontend-errors", strings.NewReader(validFrontendError))
		if err != nil {
			t.Fatal(err)
		}
		if tc.cookie != nil {
			r.AddCookie(tc.cookie)
		}
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Content-Type", "application/json")
		res, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != tc.want {
			t.Fatalf("cookie present=%t, origin=%q: got %d, want %d", tc.cookie != nil, tc.origin, res.StatusCode, tc.want)
		}
	}
	d.Close()
	waitDone(t, d)
	checkFrontendError(t, d, frontendErrorRequest(validFrontendError), http.StatusServiceUnavailable)
	if got := bytes.Count(frontendErrorBytes(t, filepath.Join(dir, "frontend-errors.log")), []byte("\n")); got != 1 {
		t.Fatalf("saved %d reports, want one authorized write", got)
	}
}

func TestFrontendErrorGuardsAndGlobalWindow(t *testing.T) {
	f := newFrontendErrorFixture(t)
	if frontendErrorBurst != 30 || frontendErrorWindow != time.Minute {
		t.Fatal("expected 30 attempts per minute")
	}
	for _, tc := range []struct {
		change func(*http.Request)
		want   int
	}{
		{func(r *http.Request) { r.RemoteAddr = "192.0.2.1:12345" }, 404},
		{func(r *http.Request) { r.Host = "other.invalid" }, 404},
		{func(r *http.Request) { r.Method = http.MethodGet }, 405},
		{func(r *http.Request) { r.Header.Del("Origin") }, 403},
		{func(r *http.Request) { r.Header.Set("Origin", "null") }, 403},
		{func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:43211") }, 403},
		{func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		{func(r *http.Request) { r.Header.Del("Content-Type") }, 415},
		{func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, 415},
		{func(r *http.Request) { r.ContentLength = frontendErrorMaxBytes + 1 }, 413},
	} {
		r := frontendErrorRequest(validFrontendError)
		tc.change(r)
		checkFrontendError(t, f.d, r, tc.want)
	}
	// Only attempts admitted to the body reader spend the shared window.
	f.post(t, "{", 400)
	stream := frontendErrorRequest(strings.Repeat(" ", frontendErrorMaxBytes+1))
	stream.ContentLength = -1
	checkFrontendError(t, f.d, stream, 413)
	for i := 2; i < frontendErrorBurst; i++ {
		f.post(t, validFrontendError, 204)
	}
	f.now = f.now.Add(frontendErrorWindow - time.Millisecond)
	other := frontendErrorRequest(`{"kind":"error","message":"different","session":"second"}`)
	other.RemoteAddr = "[::1]:1234"
	checkFrontendError(t, f.d, other, 429)
	f.now = f.now.Add(time.Millisecond)
	f.post(t, validFrontendError, 204)
	if got := bytes.Count(frontendErrorBytes(t, f.path), []byte("\n")); got != frontendErrorBurst-1 {
		t.Fatalf("saved %d reports across the window boundary", got)
	}
}

func TestFrontendErrorStreamLimit(t *testing.T) {
	f := newFrontendErrorFixture(t)
	if frontendErrorMaxBytes != 65536 {
		t.Fatalf("body limit = %d", frontendErrorMaxBytes)
	}
	body := validFrontendError + strings.Repeat(" ", frontendErrorMaxBytes-len(validFrontendError))
	for _, tc := range []struct {
		extra int
		want  int
	}{{0, 204}, {1, 413}} {
		r := frontendErrorRequest(body + strings.Repeat(" ", tc.extra))
		r.ContentLength = -1
		checkFrontendError(t, f.d, r, tc.want)
	}
}

func TestFrontendErrorRejectsMalformedReports(t *testing.T) {
	f := newFrontendErrorFixture(t)
	const item = `{"seq":1,"t":1,"kind":"console.error","message":""}`
	for _, body := range []string{
		"", "null", "[]", "{}", validFrontendError + "{}", validFrontendError + "!",
		"{\"kind\":\"error\",\"message\":\"\xff\"}",
		`{"kind":"error"}`, `{"message":"oops"}`, `{"kind":"error","message":" \t\n"}`,
		`{"kind":"error","message":null}`, `{"kind":"error","message":{"text":"raw"}}`,
		`{"kind":"error","message":"a","message":"b"}`, `{"kind":"error","message":"a","\u006dessage":"b"}`,
		`{"kind":"error","message":"a","Message":"b"}`, `{"kind":"error","message":"a","data":[]}`,
		`{"kind":"error","message":"a","seq":1}`, `{"kind":"error","message":"a","timestamp":1}`,
		`{"kind":"error","message":"a","stack":null}`, `{"kind":"console.warn","message":"a"}`,
		`{"kind":"lifecycle","message":"a"}`, `{"kind":"unknown","message":"a"}`,
		`{"kind":"error","message":"a","breadcrumbs":null}`,
	} {
		f.post(t, body, 400)
	}
	f.now = f.now.Add(frontendErrorWindow)
	for _, entries := range []string{
		"null", "[]", item + "," + item, strings.Replace(item, `"seq":1`, `"seq":2`, 1) + "," + item,
		`{"seq":1,"t":1,"kind":"error"}`, `{"kind":"error","message":"a"}`,
		`{"seq":1,"seq":2,"t":1,"kind":"error","message":"a"}`,
		`{"seq":1,"t":1,"kind":"error","message":"a","breadcrumbs":[]}`,
		`{"seq":1,"t":1,"kind":"error","message":"a","stack":"raw"}`,
		`{"seq":1,"t":1,"kind":"error","message":"a","data":{}}`,
		`{"seq":1,"t":1,"kind":"error","message":{"text":"raw"}}`,
		strings.Replace(item, "console.error", "unknown", 1),
		strings.Replace(item, `"seq":1`, `"seq":0`, 1),
		strings.Replace(item, `"seq":1`, `"seq":9007199254740992`, 1),
		strings.Replace(item, `"t":1`, `"t":0`, 1),
		strings.Replace(item, `"t":1`, `"t":1.5`, 1),
		strings.Replace(item, `"t":1`, `"t":8640000000000001`, 1),
	} {
		f.post(t, `{"kind":"error","message":"a","breadcrumbs":[`+entries+`]}`, 400)
	}
	if _, err := os.Stat(f.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected payloads touched the log: %v", err)
	}
}

func TestFrontendErrorWireBounds(t *testing.T) {
	f := newFrontendErrorFixture(t)
	for _, field := range []struct {
		name  string
		limit int
	}{
		{"message", 2048}, {"source", 512}, {"session", 128}, {"tab", 128}, {"stack", 4096},
	} {
		for _, extra := range []string{"", "x"} {
			value := strings.Repeat("é", field.limit/2) + extra
			want := 204
			if extra != "" {
				want = 400
			}
			root := map[string]any{"kind": "error", "message": "load", field.name: value}
			body, err := json.Marshal(root)
			if err != nil {
				t.Fatal(err)
			}
			f.post(t, string(body), want)
			if field.name != "stack" {
				root["seq"], root["t"] = 1, 1
				item, err := json.Marshal(root)
				if err != nil {
					t.Fatal(err)
				}
				f.post(t, `{"kind":"boot","message":"load","breadcrumbs":[`+string(item)+`]}`, want)
			}
		}
	}
	var items []string
	for i := 1; i <= 33; i++ {
		items = append(items, fmt.Sprintf(`{"seq":%d,"t":1,"kind":"lifecycle","message":""}`, i))
	}
	for n, want := range map[int]int{32: 204, 33: 400} {
		f.post(t, `{"kind":"error","message":"load","breadcrumbs":[`+strings.Join(items[:n], ",")+`]}`, want)
	}
}

func TestFrontendErrorDirectRedactionAndJSONL(t *testing.T) {
	f := newFrontendErrorFixture(t)
	// Submit raw strings directly. No browser or preload filter runs here.
	messages := []string{
		"https://privateUser:privateValue@example.test/a", "/asset?q=privateValue#privateFragment", "/asset#privateValue",
		"Bearer privateValue", "Basic ajph; trailing", "Cookie: a=privateValue; b=privateValue", "Set-Cookie: a=privateValue",
		`{"nested":{"session_key":"privateValue"}}`, "api-key=privateValue", "state=privateValue", "otp=privateValue",
		"verifier=privateValue", "device_code=privateValue", "code_challenge=privateValue",
		"ws_dashboard_localhost=privateValue", "ws_dashboard_screenshot_render=privateValue",
		"eyJprivateValue.abcdefgh.privateValue", "0123456789abcdef0123456789abcdef",
		`<input type="password" value="privateValue">`, "<script>privateValue</script>", "<style>privateValue</style>",
	}
	var crumbs []map[string]any
	for i, message := range messages {
		crumbs = append(crumbs, map[string]any{"seq": i + 1, "t": 42, "kind": "console.error", "message": message})
	}
	crumbs = append(crumbs, map[string]any{"seq": len(crumbs) + 1, "t": 43, "kind": "console.warn", "message": "safe",
		"source": "/asset?x=privateValue", "session": "token=privateValue", "tab": "key=privateValue"})
	report := map[string]any{
		"kind": "error", "message": "secret=privateValue", "source": "https://privateUser:privateValue@example.test",
		"session": "ticket=privateValue", "tab": "sig=privateValue", "stack": "at run\n/app.js?q=privateValue#privateFragment",
		"breadcrumbs": crumbs,
	}
	body, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	f.post(t, string(body), 204)
	kinds := []string{"error", "unhandledrejection", "csp", "webgl", "canvas", "boot", "intervention", "unclean-exit", "resource-error"}
	for _, kind := range kinds {
		f.post(t, fmt.Sprintf(`{"kind":%q,"message":"safe\nline","session":"demo","tab":"terminal","source":"bundle.js","stack":"trace"}`, kind), 204)
	}
	raw := frontendErrorBytes(t, f.path)
	for _, secret := range []string{"privateUser", "privateValue", "privateFragment", "ajph", "0123456789abcdef"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Errorf("frontend log contains %q", secret)
		}
	}
	lines := bytes.Split(raw, []byte("\n"))
	if len(lines) != len(kinds)+2 || len(lines[len(lines)-1]) != 0 {
		t.Fatalf("invalid JSONL framing: %d parts", len(lines))
	}
	for i, line := range lines[:len(lines)-1] {
		var row struct {
			Timestamp                                  int64
			Kind, Message, Source, Session, Tab, Stack string
			Breadcrumbs                                []struct {
				Seq, T        int64
				Kind, Message string
			}
		}
		if err := json.Unmarshal(line, &row); err != nil {
			t.Fatal(err)
		}
		if row.Timestamp != f.now.UnixMilli() {
			t.Errorf("server timestamp = %d", row.Timestamp)
		}
		if i == 0 {
			if row.Kind != "error" || row.Message == "" || len(row.Breadcrumbs) != len(crumbs) {
				t.Fatalf("missing report fields: %+v", row)
			}
			last := row.Breadcrumbs[len(crumbs)-1]
			if last.Message != "safe" || last.Seq != int64(len(crumbs)) || last.T != 43 || last.Kind != "console.warn" {
				t.Errorf("bad breadcrumb: %+v", last)
			}
		} else if row.Kind != kinds[i-1] || row.Message != "safe\nline" || row.Source != "bundle.js" || row.Session != "demo" || row.Tab != "terminal" || row.Stack != "trace" {
			t.Errorf("lost safe report fields: %+v", row)
		}
	}
}

func TestFrontendErrorWarmAppendAndClose(t *testing.T) {
	f := newFrontendErrorFixture(t)
	f.post(t, validFrontendError, 204)
	first := frontendErrorBytes(t, f.path)
	handle := f.d.frontendErrors.file
	if handle == nil {
		t.Fatal("no open append handle")
	}
	before := wsstate.FileIOCounters()
	f.post(t, validFrontendError, 204)
	after := wsstate.FileIOCounters()
	var writes int64
	for site, count := range after {
		if !strings.HasPrefix(site, "file_io_site:wsdashboard/frontend_error") || count == before[site] {
			continue
		}
		if !strings.HasSuffix(site, ":write") {
			t.Errorf("unexpected warm file operation: %s", site)
		}
		writes += count - before[site]
	}
	if writes != 1 || f.d.frontendErrors.file != handle {
		t.Fatalf("warm operations=%d, expected one write on same handle", writes)
	}
	f.d.frontendErrors.close()
	if _, err := handle.Write(nil); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("handle still open: %v", err)
	}
	f.post(t, validFrontendError, 503)
	if got := frontendErrorBytes(t, f.path); !bytes.Equal(got, bytes.Repeat(first, 2)) {
		t.Fatal("warm append or late request changed prior records")
	}
}

func TestFrontendErrorRotateBeforeCrossingCap(t *testing.T) {
	f := newFrontendErrorFixture(t)
	if frontendErrorLogCap != 8<<20 {
		t.Fatal("expected an 8 MiB cap")
	}
	// Measure the real encoded line, including server timestamp and newline.
	sample := newFrontendErrorFixture(t)
	sample.post(t, validFrontendError, 204)
	line := frontendErrorBytes(t, sample.path)
	prefix := bytes.Repeat([]byte(" "), frontendErrorLogCap-len(line))
	copy(prefix, `{"old":true}`)
	prefix[len(prefix)-1] = '\n'
	if err := os.WriteFile(f.path, prefix, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.path+".1", []byte("older\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.post(t, validFrontendError, 204)
	if got := string(frontendErrorBytes(t, f.path+".1")); got != "older\n" {
		t.Fatal("rotated before reaching cap")
	}
	f.post(t, validFrontendError, 204)
	old := frontendErrorBytes(t, f.path+".1")
	if len(old) != frontendErrorLogCap || !bytes.Equal(old[:len(prefix)], prefix) || !bytes.Equal(old[len(prefix):], line) {
		t.Fatal("rotated segment did not preserve the prior bytes and exact-fit line")
	}
	if got := frontendErrorBytes(t, f.path); !bytes.Equal(got, line) {
		t.Fatal("new segment must contain just the over-limit line")
	}
}

func TestFrontendErrorSaveFailure(t *testing.T) {
	f := newFrontendErrorFixture(t)
	if err := os.Mkdir(f.path, 0o700); err != nil {
		t.Fatal(err)
	}
	f.post(t, validFrontendError, 500)
}
