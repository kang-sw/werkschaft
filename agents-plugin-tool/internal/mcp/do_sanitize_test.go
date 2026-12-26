package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Every value here is synthetic.
const (
	doSanBearer  = "syntheticbearertoken0123456789"
	doSanJWT     = "eyJhbGciOiJub25lIn0.eyJzdWIiOiJzeW50aGV0aWMifQ.c3ludGhldGlj"
	doSanPEMBody = "c3ludGhldGljIHByaXZhdGUga2V5IGJvZHk"
	doSanPEM     = "-----BEGIN PRIVATE KEY-----\n" + doSanPEMBody + "\n-----END PRIVATE KEY-----"
)

// doSanBase64 returns n deterministic characters of high-entropy Base64.
func doSanBase64(seed string, n int) string {
	var b strings.Builder
	for i := 0; b.Len() < n; i++ {
		sum := sha256.Sum256(fmt.Appendf(nil, "%s-%d", seed, i))
		b.WriteString(base64.RawStdEncoding.EncodeToString(sum[:]))
	}
	return b.String()[:n]
}

func doSanWrap(s, br string) string {
	var lines []string
	for len(s) > 76 {
		lines, s = append(lines, s[:76]), s[76:]
	}
	return strings.Join(append(lines, s), br)
}

// assertNoPayload fails when any 32-byte window of a payload survives in text.
func assertNoPayload(t *testing.T, text string, payloads ...string) {
	t.Helper()
	for _, p := range payloads {
		for i := 0; i+32 <= len(p); i++ {
			if strings.Contains(text, p[i:i+32]) {
				t.Fatalf("payload bytes at %d survive: %q", i, text)
			}
		}
	}
}

func assertNoSecrets(t *testing.T, text, key string) {
	t.Helper()
	for _, secret := range []string{key, doSanBearer, doSanJWT, doSanPEMBody} {
		if strings.Contains(text, secret) {
			t.Fatalf("secret %q survives: %q", secret, text)
		}
	}
}

func runDoArgs(t *testing.T, s *Server, key string, args map[string]any) response {
	t.Helper()
	args["session_key"] = key
	return s.callTool(context.Background(), doRequest(json.RawMessage("1"), "do", args, nil))
}

func writeDoFixture(t *testing.T, s *Server, name, content string) string {
	t.Helper()
	path := filepath.Join(s.root, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDoSanitizeAllocationLimitKeepsTraceWithoutContinuationChunk(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	s.conversation, s.execCutover = "bound", wsagent.BackendWerk
	s.fileWrites = &FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityWorkdirWrite}
	payload := doSanBase64("continuation", 1784)
	// A chunk cut mid-Base64: no data header, escaped 76-column wrapping.
	chunk := doSanWrap(payload, `\n`)[31:]
	path := writeDoFixture(t, s, "chunk.txt", chunk)
	resp := runDoArgs(t, s, key, map[string]any{
		"code":  `const r = ws.fs.read({path: ws.blob("P"), format: "json"}); return "x".repeat(1 << 23) + r.content;`,
		"blobs": map[string]any{"P": path},
	})
	text := doResponseText(resp)
	if !responseIsError(resp) {
		t.Fatalf("no error: %q", text)
	}
	assertContains(t, "allocation error", text, "RangeError: sandbox allocation limit exceeded", "--- trace (1 calls, ", "fs.read ok", "[omitted: ")
	assertNoPayload(t, text, payload)
}

func TestDoSanitizeThrownChunk(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	real, escaped := doSanBase64("real", 400), doSanBase64("escaped", 404)
	resp := runDoArgs(t, s, key, map[string]any{
		"code":  `ws.doc({tool: "doc"}); throw new Error(ws.blob("P"));`,
		"trace": true,
		"blobs": map[string]any{"P": "real: " + doSanWrap(real, "\n") + "\n\nescaped: " + doSanWrap(escaped, `\n`)},
	})
	text := doResponseText(resp)
	if !responseIsError(resp) {
		t.Fatalf("no error: %q", text)
	}
	assertContains(t, "thrown chunk", text, "real: [omitted: 400 chars]", "escaped: [omitted: 404 chars]", "--- trace (1 calls, ", "doc ok")
	assertNoPayload(t, text, real, escaped)
}

func TestDoSanitizeCleanupError(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	payload := doSanBase64("cleanup", 408)
	resp := runDoArgs(t, s, key, map[string]any{
		"code": `try { throw new Error("primary failure"); } finally { throw new Error(ws.blob("C")); }`,
		"blobs": map[string]any{"C": "cleanup " + key + " Bearer " + doSanBearer + " jwt " + doSanJWT + "\n" + doSanPEM +
			"\nblob " + doSanWrap(payload, "\n")},
	})
	text := doResponseText(resp)
	if !responseIsError(resp) {
		t.Fatalf("no error: %q", text)
	}
	assertContains(t, "cleanup error", text, "primary failure", "cleanup id:", "Bearer [REDACTED]", "jwt [REDACTED]", "[omitted: 408 chars]")
	assertNoSecrets(t, text, key)
	assertNoPayload(t, text, payload)
}

func TestDoSanitizePrimaryErrorPrecedence(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	dotless := "eyJ" + doSanBase64("dotless", 201)
	uri := "eyJ" + doSanBase64("datauri", 45)
	resp := runDoArgs(t, s, key, map[string]any{
		"code": `throw new Error(ws.blob("P"));`,
		"blobs": map[string]any{"P": "own " + key + " Bearer " + doSanBearer + " jwt " + doSanJWT + "\n" + doSanPEM +
			"\ndotless " + dotless + " uri data:application/json;base64," + uri},
	})
	text := doResponseText(resp)
	if !responseIsError(resp) {
		t.Fatalf("no error: %q", text)
	}
	assertContains(t, "primary precedence", text, "own id:", "Bearer [REDACTED]", "jwt [REDACTED]",
		"-----BEGIN PRIVATE KEY-----[REDACTED]-----END PRIVATE KEY-----",
		"dotless [omitted: 204 chars]", "uri data:application/json;base64,[omitted: 48 chars]")
	assertNoSecrets(t, text, key)
	assertNoPayload(t, text, dotless, uri)
}

func TestDoSanitizePreviewMasksAndElidesBeforeCut(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	payload := doSanBase64("preview", 2000)
	uri := doSanBase64("previewuri", 64)
	// The secrets sit after the payload: they are within 512 bytes only when
	// elision runs before the cut.
	got := s.doPreview(payload+" "+key+" Bearer "+doSanBearer+" "+doSanJWT+" "+doSanPEM+" data:image/png;base64,"+uri+" tail", key)
	assertContains(t, "preview", got, "[omitted: 2000 chars]", "id:", "Bearer [REDACTED]", "data:image/png;base64,[omitted: 64 chars] tail")
	assertNoSecrets(t, got, key)
	assertNoPayload(t, got, payload, uri)
}

// Not parallel: it replaces the package's live seams.
func TestDoSanitizeAuditAndLivePreview(t *testing.T) {
	s, key := doTestServer(t)
	s.conversation, s.execCutover = "bound", wsagent.BackendWerk
	s.fileWrites = &FileWriteSession{Root: s.root, Cwd: s.root, Authority: wsfs.AuthorityWorkdirWrite}
	var mu sync.Mutex
	var envelopes []wsaudit.Envelope
	s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
		mu.Lock()
		defer mu.Unlock()
		envelopes = append(envelopes, ev)
		return nil
	})
	var ringed []wslive.RingEntry
	old := setLiveSeams(func(seams *liveSeams) {
		seams.writeSnapshot = func(string, []byte) error { return nil }
		seams.appendRing = func(_ string, entries []wslive.RingEntry) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			ringed = append(ringed, entries...)
			return len(entries), nil
		}
	})
	t.Cleanup(func() { setLiveSeams(func(s *liveSeams) { *s = old }) })
	ls := &liveSession{state: wslive.NewState(key), slot: &fakeHostedSlot{}, quiescing: true}
	ls.admitted, ls.admittedAt = true, time.Now()
	ls.publishAdmissionLocked()
	s.live.sessions = map[string]*liveSession{key: ls}
	s.live.publishSessionsLocked()
	t.Cleanup(func() { s.live.drop(key, ls) })

	in, out := doSanBase64("auditin", 200), doSanBase64("auditout", 204)
	writeDoFixture(t, s, "audit.txt", "Bearer "+doSanBearer+" "+doSanJWT+" "+out+"\n")
	resp := runDoArgs(t, s, key, map[string]any{
		"code": `ws.fs.grep({path: ws.blob("P"), literal: true, pattern: ws.blob("Q")}); ws.fs.grep({path: ws.blob("P"), pattern: "Bearer"}); return 1;`,
		// Keep the pattern within the live preview cap regardless of temp-root length.
		"blobs": map[string]any{"P": "audit.txt", "Q": "Bearer " + doSanBearer + " " + doSanJWT + " " + in},
	})
	if responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	mu.Lock()
	defer mu.Unlock()
	var ins, outs strings.Builder
	for _, ev := range envelopes {
		ins.WriteString(ev.In)
		outs.WriteString(ev.Out)
	}
	live, err := json.Marshal(ringed)
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"audit in": ins.String(), "audit out": outs.String(), "live": string(live)} {
		t.Run(name, func(t *testing.T) {
			assertContains(t, name, text, "[REDACTED]", "[omitted: ")
			assertNoSecrets(t, text, key)
			assertNoPayload(t, text, in, out)
		})
	}
}

func TestDoSanitizeSpillKeepsRawValueAndSanitizesTrace(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		trace bool
		call  string
	}{
		{"requested trace", true, `ws.fs.read({path: ws.blob("P")});`},
		// A top-level warnings field makes the call warning-emitting.
		{"warning", false, `ws.agenda.set({key: "k", value: {warnings: [ws.blob("W")]}}); ws.agenda.list({key: "k"});`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, key, dir := doSpillServer(t, "sanitizespill"+strings.Fields(tc.name)[0])
			summary, value := doSanBase64("summary", 200), doSanBase64("value", 20000)
			secrets := key + " Bearer " + doSanBearer + " " + summary
			path := writeDoFixture(t, s, "spill.txt", secrets+"\n")
			resp := runDoArgs(t, s, key, map[string]any{
				"code":  tc.call + ` return ws.blob("R");`,
				"trace": tc.trace,
				"blobs": map[string]any{"P": path, "W": secrets, "R": value},
			})
			text := doResponseText(resp)
			nudge, footer, ok := strings.Cut(text, "\n\n--- trace (")
			m := doSpillNudge.FindStringSubmatch(nudge)
			if responseIsError(resp) || !ok || m == nil || filepath.Dir(m[3]) != dir {
				t.Fatalf("response = %q", text)
			}
			data, err := os.ReadFile(m[3])
			if err != nil || string(data) != value {
				t.Fatalf("spill mismatch: %d bytes, %v", len(data), err)
			}
			assertContains(t, "spill footer", footer, "id:", "Bearer [REDACTED]", "[omitted: 200 chars]")
			assertNoSecrets(t, text, key)
			assertNoPayload(t, text, summary)
		})
	}
}

func TestDoSanitizeLeavesSuccessReturnAndCatchRaw(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	raw := doSanBase64("raw", 400) + "\n" + doSanPEM + "\n" + doSanJWT + " Bearer " + doSanBearer
	for name, code := range map[string]string{
		"return": `return ws.blob("R");`,
		"catch":  `try { throw new Error(ws.blob("R")); } catch (e) { return e.message; }`,
	} {
		t.Run(name, func(t *testing.T) {
			resp := runDoArgs(t, s, key, map[string]any{"code": code, "blobs": map[string]any{"R": raw}})
			if got := doValue(t, resp); got != raw {
				t.Fatalf("altered: %q", got)
			}
		})
	}
}

func TestDoSanitizeStaticDiagnosticsKeepSessionKeyPhrasingAndScrubSecrets(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	// Schema diagnostics for session_key fields must not be mangled into id:<reply-id>.
	for name, tc := range map[string]struct {
		code string
		want string
	}{
		"relogin_session_key": {`ws.ferrule({relogin_session_key:"x"});`, "adapter-only"},
		"session_key_type":    {`ws.git.status({session_key:42});`, "expected string"},
	} {
		t.Run(name, func(t *testing.T) {
			resp := runDo(t, s, key, tc.code)
			text := doResponseText(resp)
			if !responseIsError(resp) || !strings.Contains(text, tc.want) {
				t.Fatalf("want %q in %q", tc.want, text)
			}
		})
	}
	// Distinct inner session_key passed to an inner call is also scrubbed when echoed in a later error.
	innerKey, err := s.sessions.mint(s.root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	resp := runDoArgs(t, s, key, map[string]any{
		"code":  `ws.doc({tool: "doc", session_key: ws.blob("K")}); throw new Error("leaked " + ws.blob("K"));`,
		"blobs": map[string]any{"K": innerKey},
	})
	text := doResponseText(resp)
	if !responseIsError(resp) || strings.Contains(text, innerKey) || !strings.Contains(text, "leaked id:") {
		t.Fatalf("inner session key was not scrubbed: %q", text)
	}
}

func TestDoSanitizeIgnoresBogusShortInnerSessionKeys(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	// Calling inner tools with bogus one-letter session_key values must not
	// accumulate them into sanitizeKeys (which would let sequential
	// ScrubSessionKeys passes rewrite earlier id:<words> handles exponentially
	// and garble ordinary words like "lead").
	code := `
const bad = ["a","b","c","d","e","f","g","h","i","j","k","l","m","n","o","p","q","r","s","t","u","v","w","x","y","z"];
for (const k of bad) {
  try { ws.git.status({session_key: k}); } catch (e) {}
}
throw new Error("ordinary lead failure abcdefghijklmnopqrstuvwxyz");
`
	resp := runDoArgs(t, s, key, map[string]any{"code": code})
	text := doResponseText(resp)
	if !responseIsError(resp) {
		t.Fatalf("expected error: %q", text)
	}
	assertContains(t, "bounded error", text, "ordinary lead failure abcdefghijklmnopqrstuvwxyz")
	if len(text) > 16<<10 {
		t.Fatalf("unexpected error expansion: %d bytes", len(text))
	}
}
