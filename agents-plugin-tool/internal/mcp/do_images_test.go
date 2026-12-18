package mcp

import (
	"encoding/base64"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func doImageFixture(n int) contentBlock {
	return contentBlock{Type: "image", MIMEType: "image/png", Data: base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", n)))}
}

func doImageResult(blocks ...contentBlock) response {
	return response{Result: map[string]any{"content": blocks}}
}

func TestDoImageTextPreserved(t *testing.T) {
	t.Parallel()

	for _, content := range []any{
		[]map[string]string{{"type": "text", "text": "first"}, {"type": "text", "text": "second"}},
		[]contentBlock{{Type: "text", Text: "first"}, doImageFixture(3), {Type: "text", Text: "second"}},
		[]any{map[string]any{"type": "text", "text": "first"}, map[string]any{"type": "image", "data": "eA==", "mimeType": "image/png"}, map[string]any{"type": "text", "text": "second"}},
	} {
		resp := response{Result: map[string]any{"content": content}}
		if got := doResponseText(resp); got != "first\nsecond" {
			t.Fatalf("text changed: %q", got)
		}
	}
}

func TestDoImageForwardingAndError(t *testing.T) {
	t.Parallel()

	for _, failed := range []bool{false, true} {
		images := &doImages{}
		first, second := doImageFixture(1), doImageFixture(2)
		images.collect(doImageResult(contentBlock{Type: "text", Text: "inner return string"}, first))
		images.collect(doImageResult(second))
		outer := toolTextResponse(json.RawMessage("1"), "script value and trace", nil)
		if failed {
			outer = toolErrorTextResponse(json.RawMessage("1"), "script failed after capture")
		}
		before := doResponseText(outer)
		got := images.appendTo(outer)
		if doResponseText(got) != before || responseIsError(got) != failed {
			t.Fatal("outer result changed")
		}
		blocks := doContentBlocks(got.Result.(map[string]any)["content"])
		if len(blocks) != 3 || blocks[1] != first || blocks[2] != second {
			t.Fatal("image order lost")
		}
		raw, err := json.Marshal(got.Result)
		if err != nil || !strings.Contains(string(raw), "\"mimeType\":\"image/png\"") {
			t.Fatal("wire image missing", err)
		}
	}
	// A separate execution must not inherit images.
	clean := (&doImages{}).appendTo(toolTextResponse(nil, "clean", nil))
	if len(doContentBlocks(clean.Result.(map[string]any)["content"])) != 1 {
		t.Fatal("images leaked")
	}
}

func TestDoImageLimits(t *testing.T) {
	t.Parallel()

	t.Run("count across calls", func(t *testing.T) {
		images := &doImages{}
		for i := 0; i < 6; i++ {
			images.collect(doImageResult(doImageFixture(i + 1)))
		}
		if len(images.blocks) != 4 || images.bytes != 10 {
			t.Fatal(len(images.blocks), images.bytes)
		}
	})
	t.Run("decoded total exact boundary", func(t *testing.T) {
		images := &doImages{}
		images.collect(doImageResult(doImageFixture(7 << 20)))
		images.collect(doImageResult(doImageFixture(6 << 20))) // Too large; later eligible images still fit.
		images.collect(doImageResult(doImageFixture(5 << 20)))
		images.collect(doImageResult(doImageFixture(1)))
		if len(images.blocks) != 2 || images.bytes != 12<<20 {
			t.Fatal(len(images.blocks), images.bytes)
		}
	})
	t.Run("single oversized", func(t *testing.T) {
		images := &doImages{}
		images.collect(doImageResult(doImageFixture((12 << 20) + 1)))
		if len(images.blocks) != 0 || images.bytes != 0 {
			t.Fatal("oversized image forwarded")
		}
	})
	t.Run("invalid content does not consume budget", func(t *testing.T) {
		images := &doImages{}
		images.collect(doImageResult(
			contentBlock{Type: "image", MIMEType: "image/png", Data: "not base64!"},
			contentBlock{Type: "image", MIMEType: "text/plain", Data: "eA=="},
			contentBlock{Type: "image", MIMEType: "image/png"},
			contentBlock{Type: "text", Text: "eA=="},
			doImageFixture(1),
		))
		if len(images.blocks) != 1 || images.bytes != 1 {
			t.Fatal(len(images.blocks), images.bytes)
		}
	})
}

// Exercise the production dispatcher and JS runtime, including capture's
// metadata contract and the outer error response after a completed capture.
func TestDoImageStudioCaptureIntegration(t *testing.T) {
	for _, harness := range []string{wsagent.BackendClaude, wsagent.BackendAgy} {
		t.Run(harness, func(t *testing.T) {
			s, key, host := newRigStudioCodeModeFixture(t, harness)
			inbox, err := s.sessionInboxDir(key)
			if err != nil {
				t.Fatal(err)
			}
			dir := wsinbox.AttachmentsDir(inbox)
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "capture.png")
			data := studioTestPNG(t)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			host.captureResult = wsdashboard.CompanionStudioCaptureResult{Captured: true, AttachmentPath: path, Width: 2, Height: 2}
			call := "ws.studio.capture()"
			if harness == wsagent.BackendAgy {
				call = "ws.studio_capture()"
			}
			resp := runDo(t, s, key, "const capture = "+call+"; return [typeof capture, capture.attachment_path];")
			value := doValue(t, resp).([]any)
			if len(value) != 2 || value[0] != "object" || value[1] != path {
				t.Fatalf("inner return changed: %#v", value)
			}
			blocks := studioBlocks(t, resp)
			if len(blocks) != 2 || blocks[1].Data != base64.StdEncoding.EncodeToString(data) || blocks[1].MIMEType != "image/png" {
				t.Fatalf("outer image missing: %#v", blocks)
			}
			if strings.Contains(doResponseText(resp), blocks[1].Data) {
				t.Fatal("image leaked into trace")
			}
			failed := runDo(t, s, key, call+"; throw new Error('after capture');")
			if !responseIsError(failed) || len(studioBlocks(t, failed)) != 2 {
				t.Fatal("completed image lost on script error", doResponseText(failed))
			}
			clean := runDo(t, s, key, "return 'clean';")
			if len(studioBlocks(t, clean)) != 1 {
				t.Fatal("image leaked across executions")
			}
			// Seed unread mail and a surface refresh before an image-producing do.
			sent := s.handleMailboxSend(nil, map[string]any{"session_key": key, "to": "id:" + wsmailbox.ReplyID(key), "content": "capture mail"})
			if responseIsError(sent) {
				t.Fatal(doResponseText(sent))
			}
			s.setLastSurfaceHash(key, "old-surface")
			entry, found := s.lookupSession(key)
			s.applyCodeModeSurfacePiggyback(doImageResult(doImageFixture(1)), "do", key, entry, found, false)
			s.lastSurfaceMu.Lock()
			pending := s.lastSurfaceHash[key]
			s.lastSurfaceMu.Unlock()
			if pending != "old-surface" {
				t.Fatal("response without text consumed surface notice")
			}
			decorated := runDo(t, s, key, call+"; return 'done';")
			text := doResponseText(decorated)
			if responseIsError(decorated) || strings.Count(text, "unread 1") != 1 || strings.Count(text, "tool surface old-surface ->") != 1 || len(studioBlocks(t, decorated)) != 2 {
				t.Fatal("image do lost notices", text)
			}
			repeated := runDo(t, s, key, call+"; return 'done';")
			if strings.Contains(doResponseText(repeated), "tool surface ") {
				t.Fatal("surface notice repeated")
			}

		})
	}
}

func TestAppendToolTextPreservesContentShape(t *testing.T) {
	t.Parallel()

	for _, content := range []any{
		[]map[string]string{{"type": "text", "text": "original"}},
		[]contentBlock{doImageFixture(1), {Type: "text", Text: "original"}},
	} {
		result := map[string]any{"content": content}
		if !appendToolText(result, " notice") {
			t.Fatal("text not found")
		}
		switch content.(type) {
		case []map[string]string:
			if _, ok := result["content"].([]map[string]string); !ok {
				t.Fatal("legacy shape changed")
			}
		case []contentBlock:
			if blocks, ok := result["content"].([]contentBlock); !ok || blocks[0] != doImageFixture(1) {
				t.Fatal("typed shape or image changed")
			}
		}
		if doResponseText(response{Result: result}) != "original notice" {
			t.Fatal("notice missing")
		}
	}
}

func TestDoImageCompanionPhoneDecorator(t *testing.T) {
	t.Parallel()
	s, key := newParallelDoTestServer(t)
	host := &testCompanionHost{}
	s.companion = host
	if _, _, err := host.store.EnqueueUserMessage("phone ping"); err != nil {
		t.Fatal(err)
	}
	image := doImageFixture(1)
	resp := (&doImages{blocks: []contentBlock{image}}).appendTo(runDo(t, s, key, "return 'done';"))
	got := s.applyCompanionPhonePiggyback(resp, "do", sessionEntry{companionRole: CompanionRoleBody}, true, false)
	if strings.Count(doResponseText(got), "[phone buzz: 1 unread]") != 1 || studioBlocks(t, got)[1] != image {
		t.Fatal("phone notice or image missing")
	}
}
