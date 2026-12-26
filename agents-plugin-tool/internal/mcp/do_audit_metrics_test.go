package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

// Inner-call records carry the pre-preview lengths and the image totals.
func TestDoInnerAuditByteAndImageMetrics(t *testing.T) {
	s, key, host := newRigStudioCodeModeFixture(t, wsagent.BackendClaude)
	inbox, err := s.sessionInboxDir(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := wsinbox.AttachmentsDir(inbox)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "capture.png")
	data := studioTestPNG(t)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	host.captureResult = wsdashboard.CompanionStudioCaptureResult{Captured: true, AttachmentPath: path, Width: 2, Height: 2}
	var mu sync.Mutex
	var evs []wsaudit.Envelope
	s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
		mu.Lock()
		defer mu.Unlock()
		evs = append(evs, ev)
		return nil
	})
	if resp := runDo(t, s, key, `ws.doc({tool:"doc"}); ws.studio.capture();`); responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(evs) != 4 {
		t.Fatalf("events = %+v", evs)
	}
	for _, i := range []int{0, 2} {
		call := evs[i]
		if n, _ := call.Meta[wsaudit.MetaOrigInBytes].(int); n == 0 || !strings.HasPrefix(call.In, "{") {
			t.Fatalf("orig_in_bytes = %+v", call)
		}
		if _, ok := call.Meta[wsaudit.MetaOrigOutBytes]; ok {
			t.Fatalf("call carries output bytes: %+v", call)
		}
	}
	long := evs[1]
	if n, _ := long.Meta[wsaudit.MetaOrigOutBytes].(int); n <= 512 || len(long.Out) > 512 {
		t.Fatalf("orig_out_bytes = %+v", long)
	}
	if _, ok := long.Meta[wsaudit.MetaImageCount]; ok {
		t.Fatalf("text result carries image keys: %+v", long)
	}
	image := evs[3]
	if image.Meta[wsaudit.MetaImageCount] != 1 || image.Meta[wsaudit.MetaImageBytes] != base64.StdEncoding.EncodedLen(len(data)) {
		t.Fatalf("image meta = %+v", image.Meta)
	}
}

func TestDoInnerAuditImageMetaUncapped(t *testing.T) {
	t.Parallel()
	blocks := []contentBlock{{Type: "text", Text: "x"}}
	for range doMaxImages + 2 {
		blocks = append(blocks, doImageFixture(3))
	}
	meta := map[string]any{}
	setDoImageMeta(meta, blocks)
	if meta[wsaudit.MetaImageCount] != doMaxImages+2 || meta[wsaudit.MetaImageBytes] != (doMaxImages+2)*len(doImageFixture(3).Data) {
		t.Fatalf("meta = %+v", meta)
	}
	meta = map[string]any{}
	setDoImageMeta(meta, append(blocks, contentBlock{Type: "image"}))
	if _, ok := meta[wsaudit.MetaImageBytes]; ok || meta[wsaudit.MetaImageCount] != doMaxImages+3 {
		t.Fatalf("meta with a reference-only image = %+v", meta)
	}
	meta = map[string]any{}
	setDoImageMeta(meta, []contentBlock{{Type: "text"}})
	if len(meta) != 0 {
		t.Fatalf("meta without images = %+v", meta)
	}
}

// An input longer than the preview cap records its full length.
func TestDoInnerAuditOrigInBytesExceedsPreview(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	var mu sync.Mutex
	var evs []wsaudit.Envelope
	s.auditSink = wsaudit.SinkFunc(func(_ context.Context, ev wsaudit.Envelope) error {
		mu.Lock()
		defer mu.Unlock()
		evs = append(evs, ev)
		return nil
	})
	query := strings.Repeat("q ", 600)
	runDo(t, s, key, `ws.doc({query:"`+query+`"});`)
	input, err := json.Marshal(doArguments("doc", map[string]any{"query": query}, key))
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(evs) != 2 || len(input) <= 512 {
		t.Fatalf("input %d bytes, events = %+v", len(input), evs)
	}
	call := evs[0]
	if n, _ := call.Meta[wsaudit.MetaOrigInBytes].(int); n != len(input) || n <= len(call.In) || len(call.In) > 512 {
		t.Fatalf("orig_in_bytes = %v, want %d; preview %d bytes", call.Meta[wsaudit.MetaOrigInBytes], len(input), len(call.In))
	}
}

// The fixed auth-request preview stands for no argument body, so it records
// no input length.
func TestDoInnerAuditOmitsInputBytesForFixedPreview(t *testing.T) {
	t.Parallel()
	evs := captureDoAudit(t, `try { ws.http_auth.request_secret({target_url:"https://example.test/",slot:"s",auth_method:"bearer",reason:"r"}); } catch (e) {}`)
	if len(evs) == 0 || evs[0].In != httpAuthRequestPreview {
		t.Fatalf("events = %+v", evs)
	}
	if _, ok := evs[0].Meta[wsaudit.MetaOrigInBytes]; ok {
		t.Fatalf("fixed preview carries orig_in_bytes: %+v", evs[0])
	}
}
