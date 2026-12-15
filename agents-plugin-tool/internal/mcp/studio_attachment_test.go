package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

func studioTestPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func studioBlocks(t *testing.T, resp response) []contentBlock {
	t.Helper()
	raw, err := json.Marshal(resp.Result)
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ Content []contentBlock }
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	return result.Content
}
func TestStudioAttachmentImageValidation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	pngData := studioTestPNG(t)
	good := filepath.Join(root, "good.png")
	if err := os.WriteFile(good, pngData, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"good.png", good} {
		resolved, err := confinedStudioAttachment(root, path)
		if err != nil {
			t.Fatal(err)
		}
		block, size, err := readStudioImage(resolved)
		if err != nil || block.Type != "image" || block.MIMEType != "image/png" || size != len(pngData) {
			t.Fatalf("%+v %d %v", block, size, err)
		}
	}
	outside := filepath.Join(t.TempDir(), "outside.png")
	if err := os.WriteFile(outside, pngData, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../good.png", outside, root, "nested/good.png", ""} {
		if _, err := confinedStudioAttachment(root, path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape.png")); err == nil {
		if _, err := confinedStudioAttachment(root, "escape.png"); err == nil {
			t.Fatal("accepted escaping symlink")
		}
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{{"text.png", []byte("text")}, {"wrong.jpg", pngData}, {"unsupported.bmp", pngData}, {"large.png", make([]byte, studioImageMaxBytes+1)}} {
		path := filepath.Join(root, tc.name)
		if err := os.WriteFile(path, tc.data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := readStudioImage(path); err == nil {
			t.Errorf("accepted %s", tc.name)
		}
	}
	if _, _, err := readStudioImage(root); err == nil {
		t.Fatal("accepted directory")
	}
}
func TestStudioCaptureAndViewInlineImage(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	key := mintCompanionTestKey(t, NewServer(root, "test"), root, CompanionRoleRigStudio)
	host := &fakeStudioHost{}
	s := hostedStudioServer(t, root, key, wsagent.BackendClaude, host)
	inbox, err := s.sessionInboxDir(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := wsinbox.AttachmentsDir(inbox)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(path, studioTestPNG(t), 0600); err != nil {
		t.Fatal(err)
	}
	host.captureResult = wsdashboard.CompanionStudioCaptureResult{Captured: true, AttachmentPath: path, Width: 2, Height: 2}
	for _, name := range []string{studioCaptureTool, studioViewAttachmentTool} {
		resp := s.callStudio(context.Background(), json.RawMessage("1"), name, map[string]any{"path": "shot.png"})
		blocks := studioBlocks(t, resp)
		if responseIsError(resp) || len(blocks) != 2 || blocks[0].Type != "text" || blocks[1].Type != "image" {
			t.Fatalf("%s: %+v", name, resp)
		}
		if name == studioCaptureTool {
			expected := toolJSONResponse(json.RawMessage("1"), host.captureResult, nil)
			if blocks[0].Text != doResponseText(expected) {
				t.Fatal("capture metadata changed")
			}
		}
	}
	for _, path := range []string{filepath.Join(dir, "missing.png"), filepath.Join(dir, "large.png")} {
		if filepath.Base(path) == "large.png" {
			if err := os.WriteFile(path, make([]byte, studioImageMaxBytes+1), 0600); err != nil {
				t.Fatal(err)
			}
		}
		host.captureResult.AttachmentPath = path
		resp := s.callStudio(context.Background(), json.RawMessage("1"), studioCaptureTool, nil)
		if responseIsError(resp) || len(studioBlocks(t, resp)) != 1 {
			t.Fatalf("fallback: %+v", resp)
		}
	}
}

func TestStudioAttachmentAllowedMIMEs(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, data, mime string }{
		{"photo.jpeg", "\xff\xd8\xff\xe0jpeg", "image/jpeg"},
		{"animation.gif", "GIF89a000000000000", "image/gif"},
		{"picture.webp", "RIFF0000WEBPVP8 00000000", "image/webp"},
	} {
		path := filepath.Join(t.TempDir(), tc.name)
		if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		block, _, err := readStudioImage(path)
		if err != nil || block.MIMEType != tc.mime {
			t.Fatalf("%s: %+v %v", tc.name, block, err)
		}
	}
}

func readStudioImage(path string) (contentBlock, int, error) {
	image, size, _, err := readConfinedStudioImage(filepath.Dir(path), filepath.Base(path), nil)
	return image, size, err
}

func TestStudioAttachmentSymlinkSwaps(t *testing.T) {
	t.Parallel()

	for _, ancestor := range []bool{false, true} {
		name := "target"
		if ancestor {
			name = "ancestor"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			outside := t.TempDir()
			for _, dir := range []string{filepath.Join(root, "nested"), outside} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "shot.png"), studioTestPNG(t), 0600); err != nil {
					t.Fatal(err)
				}
			}
			target := filepath.Join(root, "nested", "shot.png")
			image, size, _, err := readConfinedStudioImage(root, target, func() {
				source, destination := target, filepath.Join(outside, "shot.png")
				if ancestor {
					source, destination = filepath.Dir(target), outside
				}
				if err := os.Rename(source, source+".saved"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(destination, source); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			})
			if err == nil || image.Data != "" || size != 0 {
				t.Fatalf("swap exposed image: %d bytes, %v", size, err)
			}
		})
	}
}
