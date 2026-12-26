package wsdashboard

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

// curlAuthValues are runtime-generated managed values of different sizes.
// Failure messages name a leaked value, never print it.
type curlAuthValues struct {
	short, long, spaced, user, pass string
}

func curlAuthHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, (n+1)/2)
	if _, err := crand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)[:n]
}

func newCurlAuthValues(t *testing.T) curlAuthValues {
	t.Helper()
	return curlAuthValues{
		short: "s" + curlAuthHex(t, 11),
		long:  "L" + curlAuthHex(t, 2047),
		// Space, separators and JSON specials: every escape differs from raw.
		spaced: "p" + curlAuthHex(t, 9) + " /+&\"<" + curlAuthHex(t, 9),
		user:   "u" + curlAuthHex(t, 7),
		pass:   "w" + curlAuthHex(t, 15) + " /",
	}
}

func (v curlAuthValues) basic() string {
	return base64.StdEncoding.EncodeToString([]byte(v.user + ":" + v.pass))
}

// active is what a host passes: raw values, the injected header values, and
// the Basic payload and its decoded forms.
func (v curlAuthValues) active() []string {
	return []string{"Bearer " + v.short, v.short, v.long, "Token " + v.spaced, v.spaced, "Basic " + v.basic(), v.basic(), v.user + ":" + v.pass, v.pass}
}

// reflections are the spellings an upstream may echo.
func (v curlAuthValues) reflections() map[string]string {
	jsonInner := func(s string) string {
		raw, _ := json.Marshal(s)
		return string(raw[1 : len(raw)-1])
	}
	return map[string]string{
		"short":              v.short,
		"long":               v.long,
		"spaced":             v.spaced,
		"spaced-query":       url.QueryEscape(v.spaced),
		"spaced-query-%20":   strings.ReplaceAll(url.QueryEscape(v.spaced), "+", "%20"),
		"spaced-path":        url.PathEscape(v.spaced),
		"spaced-json":        jsonInner(v.spaced),
		"spaced-json-slash":  strings.ReplaceAll(jsonInner(v.spaced), "/", `\/`),
		"basic-payload":      v.basic(),
		"basic-decoded":      v.user + ":" + v.pass,
		"basic-password":     v.pass,
		"basic-pass-query":   url.QueryEscape(v.pass),
		"basic-payload-path": url.QueryEscape(v.basic()),
	}
}

// leaks names every value (raw, escaped, or a 24+ byte fragment of the long
// value) found in text.
func (v curlAuthValues) leaks(text string) []string {
	var names []string
	for name, value := range v.reflections() {
		if strings.Contains(text, value) {
			names = append(names, name)
		}
	}
	for _, value := range []string{v.long[:24], v.long[len(v.long)-24:], v.spaced[:10], v.spaced[len(v.spaced)-9:]} {
		if strings.Contains(text, value) {
			names = append(names, "fragment")
		}
	}
	return names
}

func (v curlAuthValues) assertClean(t *testing.T, label string, out CurlResponse, err error) {
	t.Helper()
	encoded, _ := json.Marshal(out)
	text := string(encoded)
	if err != nil {
		text += err.Error()
	}
	if names := v.leaks(text); len(names) != 0 {
		t.Fatalf("%s leaked %v", label, names)
	}
}

func curlChunks(data []byte, size int) io.Reader {
	var readers []io.Reader
	for len(data) > 0 {
		n := size
		if n > len(data) {
			n = len(data)
		}
		readers = append(readers, bytes.NewReader(data[:n]))
		data = data[n:]
	}
	return io.MultiReader(readers...)
}

func TestCurlResponseAuthMultiSecretMetadata(t *testing.T) {
	session, _ := curlFixture(t)
	v := newCurlAuthValues(t)
	var reflected []string
	for _, value := range v.reflections() {
		reflected = append(reflected, value)
	}
	echo, _ := json.Marshal(strings.Join(reflected, " | "))
	body := `{"echo":` + string(echo) + `,"escaped":"\u0073` + v.short[1:] + `","usage":{"total_tokens":3}}`
	for _, redactor := range []string{"receive-only", "host-redactor"} {
		t.Run(redactor, func(t *testing.T) {
			var redact func(string) string
			if redactor == "host-redactor" {
				redact = curlRedactor(CurlRequest{}, "", v.active()...)
			}
			p := curlPrepare(t, session, CurlRequest{})
			out := CurlResponse{
				Status: 200, StatusText: "OK " + v.spaced,
				Headers: map[string]string{
					"X-" + v.short:     "k",
					"X-Echo":           "Basic " + v.basic(),
					"X-Escaped":        url.QueryEscape(v.spaced),
					"Location":         "https://api.example/next?sig=" + url.QueryEscape(v.pass),
					"Content-Location": "https://api.example/items?page=2",
				},
			}
			resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(iotest.OneByteReader(strings.NewReader(body)))}
			err := p.receive(context.Background(), resp, &out, redact, v.active()...)
			resp.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			v.assertClean(t, "inline response", out, nil)
			if out.Headers["Location"] != curlRedactedSentinel {
				t.Fatal("a Location carrying a managed value was not hidden whole")
			}
			if out.Headers["Content-Location"] != "https://api.example/items?page=2" {
				t.Fatalf("ordinary link changed: %q", out.Headers["Content-Location"])
			}
			if out.Usage == nil || *out.Usage.TotalTokens != 3 {
				t.Fatal("ordinary usage dropped")
			}
		})
	}
}

func TestCurlResponseAuthNumericUsage(t *testing.T) {
	session, _ := curlFixture(t)
	numeric := "9" + strings.Map(func(r rune) rune { return '0' + (r % 10) }, curlAuthHex(t, 11))
	p := curlPrepare(t, session, CurlRequest{})
	out := CurlResponse{Headers: map[string]string{}}
	resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"usage":{"total_tokens":` + numeric + `}}`))}
	defer resp.Body.Close()
	if err := p.receive(context.Background(), resp, &out, nil, numeric); err != nil {
		t.Fatal(err)
	}
	if out.Usage != nil || strings.Contains(out.Body, numeric) {
		t.Fatal("a numeric managed value survived in usage or body")
	}
}

func TestCurlResponseAuthInlineTruncationEdges(t *testing.T) {
	session, _ := curlFixture(t)
	v := newCurlAuthValues(t)
	escaped := url.QueryEscape(v.spaced)
	limit := curlInlineCap + newCurlSecretSet(v.active()...).maxLen + 1
	cases := map[string]string{
		// An escaped form straddling the inline cap is masked whole first.
		"straddles-cap": strings.Repeat(".", curlInlineCap-7) + escaped + strings.Repeat(".", limit),
		// Masking the long value shrinks the preview, pulling the read edge
		// (which cuts an escaped form) inside the cap.
		"read-edge": v.long + strings.Repeat(".", limit-len(v.long)-len(escaped)/2) + escaped + strings.Repeat(".", 64),
		// Same with a %20-escaped form and a reflected Basic payload.
		"read-edge-%20": v.long + " " + v.basic() + strings.Repeat(".", limit-len(v.long)-len(v.basic())-1-12) + strings.ReplaceAll(escaped, "+", "%20") + strings.Repeat(".", 64),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			p := curlPrepare(t, session, CurlRequest{})
			out := CurlResponse{Headers: map[string]string{}}
			resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/plain"}}, Body: io.NopCloser(curlChunks([]byte(body), 4093))}
			err := p.receive(context.Background(), resp, &out, nil, v.active()...)
			resp.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if !out.Truncated || len(out.Body) > curlInlineCap {
				t.Fatalf("preview not capped: len=%d truncated=%v", len(out.Body), out.Truncated)
			}
			v.assertClean(t, name, out, nil)
			for _, form := range []string{escaped, strings.ReplaceAll(escaped, "+", "%20")} {
				// No 6+ byte prefix of a cut escaped form may remain at the end.
				for n := 6; n < len(form); n++ {
					if strings.HasSuffix(strings.TrimRight(out.Body, "."), form[:n]) {
						t.Fatalf("partial escaped form of %d bytes exposed at the edge", n)
					}
				}
			}
		})
	}
}

func TestCurlResponseAuthDownloadsAcrossChunks(t *testing.T) {
	session, root := curlFixture(t)
	v := newCurlAuthValues(t)
	reflections := v.reflections()
	for _, name := range []string{"short", "long", "spaced-query-%20", "spaced-json", "basic-payload", "basic-password"} {
		for _, chunk := range []int{1, 3, 7, 4096} {
			if name == "long" && chunk == 1 {
				continue // covered by the 3-byte case without a 6k-iteration loop per form
			}
			path := filepath.Join(root, "out.bin")
			curlPut(t, path, "before")
			data := []byte("head " + reflections[name] + " tail")
			p := curlPrepare(t, session, CurlRequest{OutputPath: path})
			out, err := curlReceiveAll(p, "application/octet-stream", curlChunks(data, chunk), v.active()...)
			if err == nil || err.Error() != "refusing to save a response containing the managed credential" || out.OutputPath != "" {
				t.Fatalf("%s/%d: reflected value saved: %v", name, chunk, err)
			}
			v.assertClean(t, name, out, err)
			if actual, _ := os.ReadFile(path); string(actual) != "before" {
				t.Fatalf("%s/%d: refused download changed the output", name, chunk)
			}
			curlAssertNoStaging(t, root)
		}
	}

	// Near-miss prefixes of every form are saved byte-for-byte.
	var clean bytes.Buffer
	for _, value := range reflections {
		clean.WriteString(value[:len(value)-1] + "!\n")
	}
	for _, chunk := range []int{1, 5, 4096} {
		path := filepath.Join(root, "clean.bin")
		p := curlPrepare(t, session, CurlRequest{OutputPath: path})
		if _, err := curlReceiveAll(p, "application/octet-stream", curlChunks(clean.Bytes(), chunk), v.active()...); err != nil {
			t.Fatalf("clean/%d: %v", chunk, err)
		}
		if actual, _ := os.ReadFile(path); !bytes.Equal(actual, clean.Bytes()) {
			t.Fatalf("clean/%d: saved bytes differ (len %d, want %d)", chunk, len(actual), clean.Len())
		}
	}
}

func TestCurlResponseAuthDecodedMedia(t *testing.T) {
	session, root := curlFixture(t)
	v := newCurlAuthValues(t)
	media := func(decoded []byte, meta string) string {
		return `{"data":[{"b64_json":"` + base64.StdEncoding.EncodeToString(decoded) + `"}],"meta":` + meta + `}`
	}
	meta, _ := json.Marshal(map[string]string{"echo": v.spaced, v.short: url.QueryEscape(v.pass), "long": v.long})
	path := filepath.Join(root, "image.png")

	// A managed value inside the decoded bytes is refused.
	p := curlPrepare(t, session, CurlRequest{OutputPath: path, ExtractBase64Path: "data[0].b64_json"})
	out, err := curlReceiveAll(p, "application/json", curlChunks([]byte(media([]byte("\x89PNG"+v.pass+"\x00"), `{}`)), 5), v.active()...)
	if err == nil || err.Error() != "refusing to save a response containing the managed credential" || out.OutputPath != "" {
		t.Fatalf("decoded value saved: %v", err)
	}
	v.assertClean(t, "decoded refusal", out, err)
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatal("refused media was published")
	}

	// Clean media is saved; managed values in the metadata are masked.
	p = curlPrepare(t, session, CurlRequest{OutputPath: path, ExtractBase64Path: "data[0].b64_json"})
	out, err = curlReceiveAll(p, "application/json", curlChunks([]byte(media([]byte("\x89PNG-clean"), string(meta))), 5), v.active()...)
	if err != nil || out.OutputPath != path {
		t.Fatalf("clean media: %v", err)
	}
	v.assertClean(t, "media metadata", out, nil)
	if actual, _ := os.ReadFile(path); string(actual) != "\x89PNG-clean" {
		t.Fatal("clean media bytes changed")
	}
}

func curlReceiveAll(p *curlPayload, contentType string, reader io.Reader, active ...string) (CurlResponse, error) {
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(reader)}
	defer resp.Body.Close()
	out := CurlResponse{Status: 200, StatusText: "OK", Headers: map[string]string{"Content-Type": contentType}}
	err := p.receive(context.Background(), resp, &out, nil, active...)
	return out, err
}

func TestCurlSecretSetOverlapsAndLinearity(t *testing.T) {
	a := "o" + curlAuthHex(t, 15)
	// b begins with a's last 6 bytes: "…a…b…" overlaps.
	b := a[len(a)-6:] + curlAuthHex(t, 10)
	set := newCurlSecretSet(a, b)
	text := "x " + a + b[6:] + " y " + a + a + " z"
	got := set.mask(text)
	if got != "x [REDACTED] y [REDACTED][REDACTED] z" {
		t.Fatalf("overlapping or adjacent values masked wrongly: %d bytes", len(got))
	}
	// A value overlapping an emitted sentinel merges into it.
	tail := "TED]" + curlAuthHex(t, 8)
	if got := newCurlSecretSet(tail).mask("[REDACTED]" + tail[4:] + "!"); got != "[REDACTED]!" {
		t.Fatalf("sentinel overlap left a remainder: %d bytes", len(got))
	}
	// The curl redactor composes the same masking.
	if got := curlRedactor(CurlRequest{}, "", a, b)(text); strings.Contains(got, a[:8]) || strings.Contains(got, b[len(b)-8:]) {
		t.Fatal("curlRedactor left an overlapping remainder")
	}

	// A long self-overlapping value against a stream that keeps a partial
	// match alive: 1-byte writes stay linear and bytes are kept verbatim.
	long := strings.Repeat("a", 64<<10) + "b"
	var sink bytes.Buffer
	guard := &curlOutputWriter{out: &sink, limit: curlFileCap, scan: newCurlSecretSet(long).scanner()}
	one := []byte{'a'}
	const total = 1 << 20
	for i := 0; i < total; i++ {
		if _, err := guard.Write(one); err != nil {
			t.Fatal(err)
		}
	}
	if sink.Len() >= total || sink.Len() < total-len(long) {
		t.Fatalf("withheld %d bytes, want under %d", total-sink.Len(), len(long))
	}
	if err := guard.finish(); err != nil || sink.Len() != total {
		t.Fatalf("finish: %d bytes, %v", sink.Len(), err)
	}
	if set := newCurlSecretSet(long); set.partialEdge(strings.Repeat("a", 300<<10)) != 300<<10-(64<<10) {
		t.Fatal("partial edge must cover the longest cut prefix")
	}
}
