package wsdashboard

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCurlBodyEncodings(t *testing.T) {
	session, root := curlFixture(t)
	curlPut(t, filepath.Join(root, "photo.txt"), "hello")
	for _, encoding := range []string{"base64", "data_url"} {
		for _, token := range []string{"@IMAGE", "<IMAGE>", "quote\"slash\\token"} {
			t.Run(encoding+"/"+token, func(t *testing.T) {
				p := curlPrepare(t, session, CurlRequest{
					Body:  map[string]any{"image": token, "again": token},
					Files: []CurlFile{{Path: "photo.txt", As: encoding, Placeholder: token}},
				})
				if _, ok := p.body.(*bytes.Reader); !ok {
					t.Fatal("body must be replayable")
				}
				raw, err := io.ReadAll(p.body)
				if err != nil {
					t.Fatal(err)
				}
				var object map[string]string
				if err := json.Unmarshal(raw, &object); err != nil {
					t.Fatal(err)
				}
				want := base64.StdEncoding.EncodeToString([]byte("hello"))
				if encoding == "data_url" {
					want = "data:text/plain; charset=utf-8;base64," + want
				}
				if object["image"] != want || object["again"] != want || p.size != int64(len(raw)) || p.contentType != "application/json" {
					t.Fatalf("payload = %q (%s, %d)", raw, p.contentType, p.size)
				}
			})
		}
	}
	p := curlPrepare(t, session, CurlRequest{Body: "prefix @IMAGE suffix", Files: []CurlFile{{Path: "photo.txt", As: "base64", Placeholder: "@IMAGE"}}})
	raw, err := io.ReadAll(p.body)
	if err != nil || string(raw) != "prefix aGVsbG8= suffix" {
		t.Fatalf("raw body = %q, %v", raw, err)
	}
	p = curlPrepare(t, session, CurlRequest{})
	if p.body != nil || p.size != 0 {
		t.Fatal("fileless empty request has a body")
	}
}

func TestCurlBodyMultipart(t *testing.T) {
	session, root := curlFixture(t)
	curlPut(t, filepath.Join(root, "input.bin"), "\x00\x01\xff")
	p := curlPrepare(t, session, CurlRequest{
		Body:  map[string]any{"model": "media-model", "options": map[string]any{"enabled": true}},
		Files: []CurlFile{{Path: "input.bin", As: "multipart", Field: "clip", MIME: "audio/wav"}},
	})
	_, params, err := mime.ParseMediaType(p.contentType)
	if err != nil {
		t.Fatal(err)
	}
	form := multipart.NewReader(p.body, params["boundary"])
	seen := map[string]string{}
	for {
		part, err := form.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			t.Fatal(err)
		}
		seen[part.FormName()] = string(data)
		if part.FormName() == "clip" && (part.FileName() != "input.bin" || part.Header.Get("Content-Type") != "audio/wav") {
			t.Fatalf("file headers = %v", part.Header)
		}
		part.Close()
	}
	if seen["model"] != "media-model" || seen["options"] != "{\"enabled\":true}" || seen["clip"] != "\x00\x01\xff" {
		t.Fatalf("multipart fields = %v", seen)
	}
}

func TestCurlBodyRefusals(t *testing.T) {
	session, root := curlFixture(t)
	curlPut(t, filepath.Join(root, "input"), "x")
	for name, req := range map[string]CurlRequest{
		"missing-placeholder": {Body: "absent", Files: []CurlFile{{Path: "input", As: "base64", Placeholder: "@file"}}},
		"empty-placeholder":   {Body: "@file", Files: []CurlFile{{Path: "input", As: "base64"}}},
		"duplicate":           {Body: "@file", Files: []CurlFile{{Path: "input", As: "base64", Placeholder: "@file"}, {Path: "input", As: "base64", Placeholder: "@file"}}},
		"overlap":             {Body: "AB", Files: []CurlFile{{Path: "input", As: "base64", Placeholder: "AB"}, {Path: "input", As: "base64", Placeholder: "B"}}},
		"corrupt-json":        {Body: map[string]any{"flag": true}, Files: []CurlFile{{Path: "input", As: "base64", Placeholder: "true"}}},
		"field-required":      {Files: []CurlFile{{Path: "input", As: "multipart"}}},
		"field-injection":     {Files: []CurlFile{{Path: "input", As: "multipart", Field: "bad\r\nInjected: yes"}}},
		"mime-injection":      {Files: []CurlFile{{Path: "input", As: "multipart", Field: "f", MIME: "text/plain\r\nInjected: yes"}}},
		"mime-invalid":        {Files: []CurlFile{{Path: "input", As: "multipart", Field: "f", MIME: "bad"}}},
		"raw-multipart":       {Body: "raw", Files: []CurlFile{{Path: "input", As: "multipart", Field: "f"}}},
		"array-multipart":     {Body: []any{"value"}, Files: []CurlFile{{Path: "input", As: "multipart", Field: "f"}}},
		"mixed":               {Body: map[string]any{"image": "@file"}, Files: []CurlFile{{Path: "input", As: "multipart", Field: "f"}, {Path: "input", As: "base64", Placeholder: "@file"}}},
		"encoding":            {Files: []CurlFile{{Path: "input", As: "unknown"}}},
		"scalar-body":         {Body: true},
		"invalid-utf8":        {Body: "\xff"},
		"invalid-json-string": {Body: map[string]any{"text": "\xff"}},
		"extract-no-output":   {ExtractBase64Path: "data[0]"},
		"extract-invalid":     {OutputPath: "out", ExtractBase64Path: "data[-1]"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := prepareCurlPayload(context.Background(), session, req); err == nil {
				t.Fatal("invalid request admitted")
			}
		})
	}
}

func TestCurlBoundPayloadExpansion(t *testing.T) {
	var out curlBoundedBuffer
	out.limit = 10
	err := curlReplaceTokens(&out, []byte("@x @x"), []string{"@x", "123456"})
	if err == nil || int64(out.Len()) > out.limit {
		t.Fatalf("repeated expansion cap = %d, %v", out.Len(), err)
	}
	out.Reset()
	out.limit = curlPayloadCap
	if err := curlReplaceTokens(&out, []byte("a"), []string{strings.Repeat("a", 65537), "x"}); err == nil {
		t.Fatal("oversized token pattern accepted")
	}
}

func TestCurlBoundPayloadRawCap(t *testing.T) {
	session, root := curlFixture(t)
	file, err := os.Create(filepath.Join(root, "large"))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(curlFileCap + 1); err != nil {
		file.Close()
		t.Fatal(err)
	}
	file.Close()
	if _, err := prepareCurlPayload(context.Background(), session, CurlRequest{Body: "@file", Files: []CurlFile{{Path: "large", As: "base64", Placeholder: "@file"}}}); err == nil {
		t.Fatal("raw cap overflow admitted")
	}
}

func TestCurlBoundPayloadSingleMaximumFile(t *testing.T) {
	session, root := curlFixture(t)
	file, err := os.Create(filepath.Join(root, "large"))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(curlFileCap); err != nil {
		file.Close()
		t.Fatal(err)
	}
	file.Close()
	p := curlPrepare(t, session, CurlRequest{Body: map[string]any{"image": "@file", "model": "media-model"}, Files: []CurlFile{{Path: "large", As: "base64", Placeholder: "@file"}}})
	if p.size < int64(base64.StdEncoding.EncodedLen(curlFileCap)) || p.size > curlPayloadCap {
		t.Fatalf("maximum file encoded size = %d", p.size)
	}
}
