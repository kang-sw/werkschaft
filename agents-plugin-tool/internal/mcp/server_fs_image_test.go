package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func fsImageTestData(t *testing.T) map[string][]byte {
	t.Helper()
	var jpg, gifData bytes.Buffer
	tiny := image.NewRGBA(image.Rect(0, 0, 1, 1))
	if err := jpeg.Encode(&jpg, tiny, nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&gifData, tiny, nil); err != nil {
		t.Fatal(err)
	}
	webp, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{".PNG": studioTestPNG(t), ".jpg": jpg.Bytes(), ".jpeg": jpg.Bytes(), ".gif": gifData.Bytes(), ".webp": webp}
}

func fsImageCall(t *testing.T, fx *fsFixture, args map[string]any) response {
	t.Helper()
	args["session_key"] = fx.key
	return fx.s.callTool(context.Background(), doRequest(json.RawMessage("1"), "fs.read", args, nil))
}

func checkFSImage(t *testing.T, resp response, path, mime string, data []byte, jsonFormat bool) {
	t.Helper()
	if responseIsError(resp) {
		t.Fatal(doResponseText(resp))
	}
	blocks := studioBlocks(t, resp)
	if len(blocks) != 2 || blocks[0].Type != "text" || blocks[1].Type != "image" || blocks[1].MIMEType != mime {
		t.Fatalf("image response shape: %v", blocks)
	}
	decoded, err := base64.StdEncoding.DecodeString(blocks[1].Data)
	if err != nil || !bytes.Equal(decoded, data) {
		t.Fatal("image bytes differ", err)
	}
	want := fsImageMetadata{Path: path, MIMEType: mime, Bytes: len(data), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	if jsonFormat {
		var got fsImageMetadata
		if err := json.Unmarshal([]byte(blocks[0].Text), &got); err != nil || got != want {
			t.Fatalf("metadata: %+v %v", got, err)
		}
	} else {
		wantText := fmt.Sprintf("path: %s\nmime_type: %s\nbytes: %d\nsha256: %s", path, mime, want.Bytes, want.SHA256)
		if blocks[0].Text != wantText {
			t.Fatalf("metadata: %q", blocks[0].Text)
		}
	}
}

func TestFSImageDirectAndDo(t *testing.T) {
	t.Parallel()
	for ext, data := range fsImageTestData(t) {
		for _, jsonFormat := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/json=%v", ext, jsonFormat), func(t *testing.T) {
				fx := newParallelFSFixture(t, wsagent.BackendCodex)
				fx.s.sessionHarness = wsagent.BackendCodex
				path := filepath.Join(fx.root, "tiny"+ext)
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
				// Login canonicalizes the session root (notably /var on macOS).
				resolved, err := filepath.EvalSymlinks(path)
				if err != nil {
					t.Fatal(err)
				}
				path = resolved
				args := map[string]any{"path": filepath.Base(path)}
				format := "text"
				if jsonFormat {
					format = "json"
				}
				args["format"] = format
				mime := localImageMIME(path)
				checkFSImage(t, fsImageCall(t, fx, args), path, mime, data, jsonFormat)
				script := fmt.Sprintf("return ws.fs_read({path:%q,format:%q});", path, format)
				resp := runDo(t, fx.s, fx.key, script)
				value := doValue(t, resp)
				if jsonFormat {
					obj, ok := value.(map[string]any)
					if !ok || len(obj) != 4 || obj["path"] != path || obj["mime_type"] != mime || obj["bytes"] != float64(len(data)) || obj["sha256"] != fmt.Sprintf("%x", sha256.Sum256(data)) {
						t.Fatalf("inner metadata: %#v", value)
					}
				} else if text, ok := value.(string); !ok || !strings.Contains(text, "mime_type: "+mime) {
					t.Fatalf("inner text: %#v", value)
				}
				blocks := studioBlocks(t, resp)
				if len(blocks) != 2 || blocks[1].Data != base64.StdEncoding.EncodeToString(data) || blocks[1].MIMEType != mime {
					t.Fatal("outer image lost")
				}
				if strings.Contains(doResponseText(resp), blocks[1].Data) {
					t.Fatal("base64 leaked into JS value or trace")
				}
				// A trace without an explicit return also carries metadata only.
				traced := runDo(t, fx.s, fx.key, fmt.Sprintf("ws.fs_read({path:%q});", path))
				if responseIsError(traced) || strings.Contains(doResponseText(traced), blocks[1].Data) || len(studioBlocks(t, traced)) != 2 {
					t.Fatal("trace image parity", doResponseText(traced))
				}
			})
		}
	}
}

func TestFSImageCaps(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{wsagent.BackendClaude, wsagent.BackendPi, wsagent.BackendPiRPC, " Claude ", " PI-RPC ", wsagent.BackendCodex, wsagent.BackendAgy, wsagent.BackendWerk, "unknown", ""} {
		t.Run(harness, func(t *testing.T) {
			fx := newParallelFSFixture(t, wsagent.BackendCodex)
			fx.s.sessionHarness = harness
			capBytes := studioImageMaxBytes
			limitText := "10 MiB"
			switch strings.ToLower(strings.TrimSpace(harness)) {
			case wsagent.BackendClaude, wsagent.BackendPi, wsagent.BackendPiRPC:
				capBytes = fsAnthropicImageMaxBytes
				limitText = "Anthropic provider limit"
			}
			path := filepath.Join(fx.root, "large.png")
			data := make([]byte, capBytes+1)
			copy(data, studioTestPNG(t))
			if err := os.WriteFile(path, data[:capBytes], 0600); err != nil {
				t.Fatal(err)
			}
			resp := fsImageCall(t, fx, map[string]any{"path": path, "format": "json"})
			checkFSImage(t, resp, path, "image/png", data[:capBytes], true)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			resp = fsImageCall(t, fx, map[string]any{"path": path})
			if !responseIsError(resp) || !strings.Contains(doResponseText(resp), limitText) || len(studioBlocks(t, resp)) != 1 {
				t.Fatal("oversized image accepted", doResponseText(resp))
			}
			if capBytes == fsAnthropicImageMaxBytes && (!strings.Contains(doResponseText(resp), "3932160 raw bytes") || !strings.Contains(doResponseText(resp), "5 MiB base64")) {
				t.Fatal("provider cap unclear")
			}
		})
	}
}

func TestFSImageFallbackAndPagination(t *testing.T) {
	t.Parallel()
	fx := newParallelFSFixture(t, wsagent.BackendCodex)
	cases := map[string][]byte{
		"binary.dat": []byte("MZ\x00executable"), "fake.png": []byte("text\x00not png"),
		"real.bin": studioTestPNG(t), "mismatch.jpg": studioTestPNG(t),
		"text.png": []byte("plain text\n"), "empty.gif": {},
	}
	for name, data := range cases {
		path := filepath.Join(fx.root, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		for _, format := range []string{"text", "json"} {
			resp := fsImageCall(t, fx, map[string]any{"path": path, "format": format})
			if len(studioBlocks(t, resp)) != 1 {
				t.Fatalf("not an image: %s", name)
			}
			binary := bytes.IndexByte(data, 0) >= 0
			if responseIsError(resp) != binary {
				t.Fatalf("%s fallback: %s", name, doResponseText(resp))
			}
			if binary {
				if !strings.Contains(doResponseText(resp), errFSBinary.Error()) {
					t.Fatal("binary error changed")
				}
				if _, err := fsRead(fsLimits{}, nil, path, 0, 1); !errors.Is(err, errFSBinary) {
					t.Fatal("binary identity lost", err)
				}
			}
		}
	}
	path := filepath.Join(fx.root, "page.png")
	data := studioTestPNG(t)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"text", "json"} {
		// Even negative positions and JSON-only byte controls are ignored for images.
		checkFSImage(t, fsImageCall(t, fx, map[string]any{"path": path, "format": format, "offset": -3, "limit": 1, "byte_offset": -2, "max_bytes": 1}), path, "image/png", data, format == "json")
	}
	dir := filepath.Join(fx.root, "directory.png")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	resp := fsImageCall(t, fx, map[string]any{"path": dir})
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "is a directory; use fs.list") {
		t.Fatal("directory accepted")
	}
	// A non-image extension is rejected lexically, before even a missing-path stat.
	if _, handled := fx.s.readFSImage(nil, filepath.Join(fx.root, "missing.bin"), nil, nil); handled {
		t.Fatal("non-image extension attempted image I/O")
	}
}

func TestFSImageProviderCredentials(t *testing.T) {
	fx := newFSFixture(t, wsagent.BackendCodex)
	protected, err := wscred.DefaultPath(os.Getenv(wsstate.EnvCacheHome))
	if err != nil {
		t.Fatal(err)
	}
	data := studioTestPNG(t)
	if err := os.MkdirAll(filepath.Dir(protected), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(protected, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{"hard.png", "symbolic.png"} {
		path := filepath.Join(fx.root, link)
		var err error
		if link == "hard.png" {
			err = os.Link(protected, path)
		} else {
			err = os.Symlink(protected, path)
		}
		if err != nil {
			t.Fatal(err)
		}
		resp := fsImageCall(t, fx, map[string]any{"path": path})
		if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "provider credential store is protected") || len(studioBlocks(t, resp)) != 1 {
			t.Fatal("credential image escaped protection", doResponseText(resp))
		}
	}
}

func TestLocalImageBoundedReader(t *testing.T) {
	t.Parallel()

	data := studioTestPNG(t)
	reader := bytes.NewReader(append(append([]byte(nil), data...), make([]byte, 1000)...))
	if _, err := readLocalImage(reader, "grow.png", int64(len(data))); !errors.Is(err, errLocalImageSize) {
		t.Fatal("growth not bounded", err)
	}
	consumed, err := reader.Seek(0, io.SeekCurrent)
	if err != nil || consumed != int64(len(data)+1) {
		t.Fatal("read beyond cap + sentinel", consumed, err)
	}
	if _, err := readLocalImage(bytes.NewReader(data), "wrong.jpg", int64(len(data))); !errors.Is(err, errLocalImageType) {
		t.Fatal("extension sanity lost", err)
	}
}
