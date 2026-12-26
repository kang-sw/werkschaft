package wsdo

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode"
)

// Every value here is synthetic.
const (
	sanitizeCallerSecret = "synthetic-caller-secret"
	sanitizeBearer       = "syntheticbearertoken0123456789"
	sanitizeJWT          = "eyJhbGciOiJub25lIn0.eyJzdWIiOiJzeW50aGV0aWMifQ.c3ludGhldGlj"
)

// syntheticBase64 returns deterministic mixed-class Base64 of exactly n chars
// (n a multiple of 4, no padding).
func syntheticBase64(seed string, n int) string {
	raw := make([]byte, 0, n/4*3+sha256.Size)
	block := sha256.Sum256([]byte(seed))
	for len(raw) < n/4*3 {
		raw = append(raw, block[:]...)
		block = sha256.Sum256(block[:])
	}
	return base64.StdEncoding.EncodeToString(raw[:n/4*3])
}

func wrapLines(s string, width int) string {
	var b strings.Builder
	for len(s) > width {
		b.WriteString(s[:width])
		b.WriteByte('\n')
		s = s[width:]
	}
	b.WriteString(s)
	return b.String()
}

func syntheticPEM() (text, body string) {
	body = syntheticBase64("pem", 256)
	return "-----BEGIN PRIVATE KEY-----\n" + wrapLines(body, 64) + "\n-----END PRIVATE KEY-----", body
}

func maskCallerSecret(s string) string {
	return strings.ReplaceAll(s, sanitizeCallerSecret, "<masked>")
}

// assertNoPayload fails when any wrapped line of payload survived.
func assertNoPayload(t *testing.T, got, payload string) {
	t.Helper()
	for _, line := range strings.Split(wrapLines(payload, 76), "\n") {
		if len(line) >= 16 && strings.Contains(got, line) {
			t.Fatalf("payload line %q survived in:\n%s", line, got)
		}
	}
}

func assertContains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}

func TestFormatOneLineMatchesFieldsJoin(t *testing.T) {
	atoms := []string{
		"", "a", "word", "界", " ", "  ", "\t", "\n", "\r\n", "\v", "\f", "\x00", "\x01",
		"\u0085", "\u00a0", "\u2028", "\u3000", "\ufffd", "\xff", "\xff\xfe", "\xe7\x95", "\x80",
	}
	check := func(s string) {
		t.Helper()
		want := strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, "\ufffd"), unicode.IsSpace), " ")
		if got := formatOneLine(s); got != want {
			t.Fatalf("formatOneLine(%q) = %q, want %q", s, got, want)
		}
	}
	for _, a := range atoms {
		for _, b := range atoms {
			for _, c := range atoms {
				for _, d := range atoms {
					check(a + b + c + d)
				}
			}
		}
	}
}

func TestFormatOneLineNormalizedDoesNotAllocate(t *testing.T) {
	for _, s := range []string{"", "already one line 界 \ufffd", strings.Repeat("ordinary text ", 1000) + "end"} {
		if n := testing.AllocsPerRun(10, func() { _ = formatOneLine(s) }); n != 0 {
			t.Fatalf("allocs=%v for %d bytes", n, len(s))
		}
	}
}

func TestFormatErrorSanitizesEveryDisplayTextBeforeOneLine(t *testing.T) {
	primary := syntheticBase64("primary", 400)
	cleanup := syntheticBase64("cleanup", 404)
	diagnostic := syntheticBase64("diagnostic", 408)
	summary := syntheticBase64("summary", 412)
	dotless := "eyJ" + syntheticBase64("dotless", 200)
	pem, pemBody := syntheticPEM()
	schema := `{"default":"` + syntheticBase64("schema", 200) + `"}`

	err := &ArgumentError{
		Problem: "primary: " + wrapLines(primary, 76) + "\n\nkey:\n" + pem + "\njwt " + sanitizeJWT + " Authorization: Bearer " + sanitizeBearer + " blob " + dotless,
		Schema:  &InputSchema{Tool: "t", Text: schema},
	}
	got := FormatError(err,
		errors.New("cleanup: "+wrapLines(cleanup, 76)),
		[]Diagnostic{{Line: 2, Message: "diagnostic: " + wrapLines(diagnostic, 76)}},
		[]TraceEntry{{Line: 3, Tool: "t", Summary: "summary: " + wrapLines(summary, 76)}},
		0, Limits{})

	assertContains(t, got,
		"error: primary: [omitted: 400 chars] key:",
		"cleanup error: cleanup: [omitted: 404 chars]",
		"L2 diagnostic: [omitted: 408 chars]",
		"summary: [omitted: 412 chars]",
		"jwt [REDACTED]",
		fmt.Sprintf("blob [omitted: %d chars]", len(dotless)),
		"-----BEGIN PRIVATE KEY-----[REDACTED]-----END PRIVATE KEY-----",
		"Bearer [REDACTED]",
		InputSchemaMarker+"\nt: "+schema,
	)
	for _, payload := range []string{primary, cleanup, diagnostic, summary, dotless, pemBody} {
		assertNoPayload(t, got, payload)
	}
	for _, secret := range []string{sanitizeJWT, sanitizeBearer} {
		if strings.Contains(got, secret) {
			t.Fatalf("%q survived in:\n%s", secret, got)
		}
	}
}

// assertSanitizedRun checks masking, elision and FormatResult parity of a
// failed Run.
func assertSanitizedRun(t *testing.T, r Result, payloads []string, wants ...string) {
	t.Helper()
	if r.Err == nil {
		t.Fatalf("run succeeded: %s", r.Formatted)
	}
	assertContains(t, r.Formatted, wants...)
	if strings.Contains(r.Formatted, sanitizeCallerSecret) {
		t.Fatalf("caller secret survived in:\n%s", r.Formatted)
	}
	for _, payload := range payloads {
		assertNoPayload(t, r.Formatted, payload)
	}
	if got := FormatResult(r, false, Limits{}, nil); got != r.Formatted {
		t.Fatalf("FormatResult differs:\n%s\n---\n%s", got, r.Formatted)
	}
}

func TestRunSanitizesPrimaryAndCleanupErrors(t *testing.T) {
	primary := syntheticBase64("primary", 400)
	cleanup := syntheticBase64("cleanup", 404)
	r := Run(context.Background(), RunOptions{
		Code:     "try { throw new Error(ws.blob('P')); } finally { throw new Error(ws.blob('C')); }",
		Sanitize: maskCallerSecret,
		Blobs: map[string]string{
			"P": "primary " + sanitizeCallerSecret + ": " + wrapLines(primary, 76),
			"C": "cleanup " + sanitizeCallerSecret + ": " + wrapLines(cleanup, 76),
		},
	})
	if r.SecondaryFinallyErr == nil {
		t.Fatalf("no cleanup error: %s", r.Formatted)
	}
	assertSanitizedRun(t, r, []string{primary, cleanup},
		"primary <masked>: [omitted: 400 chars]",
		"cleanup <masked>: [omitted: 404 chars]",
	)
}

func TestRunSanitizesStaticDiagnostics(t *testing.T) {
	payload := syntheticBase64("diagnostic", 408)
	r := Run(context.Background(), RunOptions{
		Code:      "ws.t();",
		ToolPaths: []string{"t"},
		Sanitize:  maskCallerSecret,
		StaticCheck: func(ToolCallSite) []Diagnostic {
			return []Diagnostic{{Message: "refused " + sanitizeCallerSecret + ": " + wrapLines(payload, 76)}}
		},
	})
	assertSanitizedRun(t, r, []string{payload}, "L1 refused <masked>: [omitted: 408 chars]")
}

func TestRunSanitizesTraceSummaries(t *testing.T) {
	invoked := syntheticBase64("invoke", 412)
	key := syntheticBase64("key", 160)
	r := Run(context.Background(), RunOptions{
		Code:        "ws.local.get(ws.blob('K')); try { ws.t(); } catch (e) {} throw new Error('done');",
		ToolPaths:   []string{"t"},
		StateBridge: newMemoryState(),
		Sanitize:    maskCallerSecret,
		Blobs:       map[string]string{"K": sanitizeCallerSecret + " " + key},
		Invoke: func(context.Context, CallRequest) CallResult {
			return CallResult{Err: errors.New("invoke " + sanitizeCallerSecret + ": " + wrapLines(invoked, 76))}
		},
	})
	assertSanitizedRun(t, r, []string{invoked, key},
		`key="<masked> [omitted: 160 chars]"`,
		"invoke <masked>: [omitted: 412 chars]",
	)
}

func TestFormatResultSpillSanitizesTraceButNotSpilledValue(t *testing.T) {
	for _, tc := range []struct {
		name           string
		trace, warning bool
	}{
		{name: "requested trace", trace: true},
		{name: "warning", warning: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := syntheticBase64("value", 20000)
			summary := syntheticBase64("summary", 400)
			r := Run(context.Background(), RunOptions{
				Code:      "ws.t(); return ws.blob('R');",
				ToolPaths: []string{"t"},
				Trace:     tc.trace,
				Sanitize:  maskCallerSecret,
				Blobs:     map[string]string{"R": value},
				Invoke: func(context.Context, CallRequest) CallResult {
					return CallResult{HasWarning: tc.warning, Summary: "warn " + sanitizeCallerSecret + ": " + wrapLines(summary, 76)}
				},
			})
			if r.Err != nil {
				t.Fatal(r.Formatted)
			}
			rec := &recordingSpiller{}
			got := FormatResult(r, tc.trace, Limits{}, rec.spill)
			if rec.calls != 1 || rec.ext != "txt" || string(rec.content) != value {
				t.Fatalf("calls=%d ext=%q len=%d", rec.calls, rec.ext, len(rec.content))
			}
			assertContains(t, got, "written to ", "warn <masked>: [omitted: 400 chars]")
			assertNoPayload(t, got, summary)
			if strings.Contains(got, sanitizeCallerSecret) {
				t.Fatalf("caller secret survived in:\n%s", got)
			}
		})
	}
}

func TestRunSuccessValueUnaltered(t *testing.T) {
	pem, _ := syntheticPEM()
	value := syntheticBase64("value", 400) + "\n" + pem + "\n" + sanitizeJWT + " " + sanitizeCallerSecret
	r := Run(context.Background(), RunOptions{
		Code:     "return ws.blob('R');",
		Blobs:    map[string]string{"R": value},
		Sanitize: maskCallerSecret,
	})
	if r.Err != nil || r.Value != value || r.Formatted != mustJSON(t, value) {
		t.Fatalf("value altered: %v\n%s", r.Err, r.Formatted)
	}
}

func TestRunCatchSeesUnfilteredMessage(t *testing.T) {
	message := "failed " + sanitizeCallerSecret + ": " + wrapLines(syntheticBase64("catch", 400), 76)
	r := Run(context.Background(), RunOptions{
		Code:      "try { ws.t(); } catch (e) { return e.message; }",
		ToolPaths: []string{"t"},
		Sanitize:  maskCallerSecret,
		Invoke: func(context.Context, CallRequest) CallResult {
			return CallResult{Err: errors.New(message)}
		},
	})
	if r.Err != nil || r.Value != message {
		t.Fatalf("catch message altered: %v %#v", r.Err, r.Value)
	}
}

func TestRunSplitBaseRefusalVerbatim(t *testing.T) {
	text := "refused " + sanitizeCallerSecret + " " + sanitizeJWT + "\n" + wrapLines(syntheticBase64("split", 400), 76)
	r := Run(context.Background(), RunOptions{
		Code:      "ws.t();",
		ToolPaths: []string{"t"},
		Sanitize:  maskCallerSecret,
		Invoke: func(context.Context, CallRequest) CallResult {
			return CallResult{Err: errors.New(text), SplitBaseRefusal: text}
		},
	})
	if r.Formatted != text || FormatResult(r, false, Limits{}, nil) != text {
		t.Fatalf("refusal altered:\n%s", r.Formatted)
	}
}

func TestFormatErrorAndTraceSanitizeBeforeTruncation(t *testing.T) {
	// Trace summary exceeds the 512-byte summary cut, and primary error exceeds
	// MaxReturnBytes (49152 bytes). The full omitted length and trailing marker
	// survive only when sanitization runs before truncation.
	tracePayload := syntheticBase64("trace-over-512", 2000)
	errPayload := syntheticBase64("err-over-return-cap", 52000)
	got := FormatError(
		errors.New("boom "+errPayload+" error-tail-marker"),
		nil,
		nil,
		[]TraceEntry{{Line: 1, Tool: "t", OK: true, Summary: tracePayload + " trace-tail-marker"}},
		1,
		Limits{},
	)
	assertContains(t, got,
		"boom [omitted: 52000 chars] error-tail-marker",
		"[omitted: 2000 chars] trace-tail-marker",
	)
	assertNoPayload(t, got, tracePayload)
	assertNoPayload(t, got, errPayload)
}

func BenchmarkFormatError4MiB(b *testing.B) {
	const size = 4 << 20
	const line = `{"id":"item-0001","status":"ok","message":"ordinary log entry with colon and text","count":42}` + "\n"
	for _, bc := range []struct{ name, text string }{
		{"base64_4MiB", "RangeError: sandbox allocation limit exceeded: " + wrapLines(syntheticBase64("bench", size), 76)},
		{"plain_4MiB", "error payload: " + strings.Repeat(line, size/len(line)+1)[:size]},
	} {
		b.Run(bc.name, func(b *testing.B) {
			err := errors.New(bc.text)
			b.SetBytes(int64(len(bc.text)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = FormatError(err, nil, nil, nil, 0, Limits{})
			}
		})
	}
}
