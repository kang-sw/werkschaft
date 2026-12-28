package wsdashboard

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestCurlBodyRawRanges(t *testing.T) {
	session, root := curlFixture(t)
	const data = "\x00\x01raw\xff\xfe\r\n\x00"
	const size = int64(len(data))
	const largeSize = int64(curlFileCap) + 64<<10
	curlPut(t, filepath.Join(root, "input.bin"), data)
	curlPut(t, filepath.Join(root, "empty.bin"), "")
	curlSparse(t, filepath.Join(root, "large.bin"), largeSize, map[int64]string{curlFileCap - 4: "over-cap", largeSize - 4: "tail"})
	for name, tc := range map[string]struct {
		path           string
		offset, length *int64
		want           string
	}{
		"whole":               {"input.bin", nil, nil, data},
		"whole, explicit":     {"input.bin", curlInt64(0), curlInt64(size), data},
		"zero offset":         {"input.bin", curlInt64(0), nil, data},
		"rest":                {"input.bin", curlInt64(3), nil, data[3:]},
		"head":                {"input.bin", nil, curlInt64(3), data[:3]},
		"middle":              {"input.bin", curlInt64(4), curlInt64(3), data[4:7]},
		"up to the end":       {"input.bin", curlInt64(size - 1), curlInt64(1), data[size-1:]},
		"empty head":          {"input.bin", nil, curlInt64(0), ""},
		"empty middle":        {"input.bin", curlInt64(4), curlInt64(0), ""},
		"at the end":          {"input.bin", curlInt64(size), nil, ""},
		"empty at the end":    {"input.bin", curlInt64(size), curlInt64(0), ""},
		"empty file":          {"empty.bin", nil, nil, ""},
		"large, across cap":   {"large.bin", curlInt64(curlFileCap - 4), curlInt64(8), "over-cap"},
		"large, head":         {"large.bin", nil, curlInt64(4), "\x00\x00\x00\x00"},
		"large, rest":         {"large.bin", curlInt64(largeSize - 4), nil, "tail"},
		"large, empty at end": {"large.bin", curlInt64(largeSize), nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			p := curlPrepare(t, session, CurlRequest{Files: []CurlFile{{Path: tc.path, As: "raw", Offset: tc.offset, Length: tc.length}}})
			// net/http derives the length, replay and empty framing from this type.
			body, ok := p.body.(*bytes.Reader)
			if !ok {
				t.Fatalf("body is %T", p.body)
			}
			raw, err := io.ReadAll(body)
			if err != nil || string(raw) != tc.want || p.size != int64(len(tc.want)) || p.fileBytes != p.size {
				t.Fatalf("payload = %q (size %d, file bytes %d), %v", raw, p.size, p.fileBytes, err)
			}
		})
	}
}

// The cap covers the slice, not the file, and no sum may overflow.
func TestCurlBodyRawRangeCap(t *testing.T) {
	const size = int64(curlFileCap) + 10
	for name, tc := range map[string]struct {
		offset, length *int64
		size           int64
		wantOffset     int64
		wantLength     int64 // negative: refused
	}{
		"rest at the cap":       {curlInt64(10), nil, size, 10, curlFileCap},
		"rest over the cap":     {curlInt64(9), nil, size, 0, -1},
		"whole over the cap":    {nil, nil, size, 0, -1},
		"length at the cap":     {nil, curlInt64(curlFileCap), size, 0, curlFileCap},
		"length over the cap":   {nil, curlInt64(curlFileCap + 1), size, 0, -1},
		"offset past the end":   {curlInt64(size + 1), curlInt64(0), size, 0, -1},
		"length past the end":   {curlInt64(10), curlInt64(curlFileCap + 1), size, 0, -1},
		"sum overflows":         {curlInt64(1), curlInt64(math.MaxInt64), size, 0, -1},
		"both at the maximum":   {curlInt64(math.MaxInt64), curlInt64(math.MaxInt64), size, 0, -1},
		"largest possible file": {curlInt64(math.MaxInt64 - 1), curlInt64(1), math.MaxInt64, math.MaxInt64 - 1, 1},
	} {
		offset, length, err := curlRawRange(CurlFile{Offset: tc.offset, Length: tc.length}, tc.size)
		if tc.wantLength < 0 {
			if err == nil {
				t.Errorf("%s: admitted %d+%d", name, offset, length)
			}
		} else if err != nil || offset != tc.wantOffset || length != tc.wantLength {
			t.Errorf("%s: %d+%d, %v", name, offset, length, err)
		}
	}
}

func TestCurlBodyRawReadsOnlyTheRange(t *testing.T) {
	input := bytes.NewReader([]byte("0123456789"))
	data, err := curlReadRange(context.Background(), input, 2, 3)
	if err != nil || string(data) != "234" || input.Len() != 5 {
		t.Fatalf("read %q, left %d, %v", data, input.Len(), err)
	}
	// A source that ends early is an error, never a shorter body.
	for _, offset := range []int64{8, 10} {
		if data, err := curlReadRange(context.Background(), input, offset, 3); err == nil || data != nil {
			t.Fatalf("short read at %d = %q, %v", offset, data, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := curlReadRange(ctx, input, 0, 3); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read: %v", err)
	}
}

func TestCurlBodyRawMediaType(t *testing.T) {
	session, root := curlFixture(t)
	const png = "\x89PNG\r\n\x1a\n" // sniffed as image/png
	for _, name := range []string{"plain", "blob.unknown-extension", "photo.PNG"} {
		curlPut(t, filepath.Join(root, name), "ab"+png)
	}
	const related = "multipart/related; boundary=caller"
	for name, tc := range map[string]struct {
		path, mime, caller, want string
	}{
		"no extension":             {"plain", "", "", "application/octet-stream"},
		"unknown extension":        {"blob.unknown-extension", "", "", "application/octet-stream"},
		"extension":                {"photo.PNG", "", "", "image/png"},
		"mime over extension":      {"photo.PNG", "video/mp4", "", "video/mp4"},
		"caller over extension":    {"photo.PNG", "", "text/x-caller", "text/x-caller"},
		"caller over mime":         {"plain", "video/mp4", "text/x-caller", "text/x-caller"},
		"multipart mime":           {"plain", related, "", related},
		"caller over multipart":    {"plain", related, "text/x-caller", "text/x-caller"},
		"caller's multipart value": {"plain", "", related, related},
	} {
		// Offset 2 starts the slice at the signature.
		for _, offset := range []int64{0, 2} {
			p := curlPrepare(t, session, CurlRequest{Files: []CurlFile{{Path: tc.path, As: "raw", MIME: tc.mime, Offset: curlInt64(offset)}}})
			header := http.Header{}
			if tc.caller != "" {
				header.Set("Content-Type", tc.caller)
			}
			p.setContentType(header)
			if got := header.Values("Content-Type"); len(got) != 1 || got[0] != tc.want {
				t.Errorf("%s at %d: Content-Type = %q", name, offset, got)
			}
		}
	}
	// A form built here still replaces the caller's type: its boundary is new.
	p := curlPrepare(t, session, CurlRequest{Files: []CurlFile{{Path: "plain", As: "multipart", Field: "f"}}})
	header := http.Header{"Content-Type": {related}}
	p.setContentType(header)
	if got := header.Get("Content-Type"); got != p.contentType || got == related {
		t.Fatalf("form Content-Type = %q", got)
	}
}

// curlDuringRead runs during at the second Err call. The builder checks its
// context on entry, then before each read, when the file has been inspected.
type curlDuringRead struct {
	context.Context
	calls  int
	during func()
}

func (c *curlDuringRead) Err() error {
	if c.calls++; c.calls == 2 {
		c.during()
	}
	return c.Context.Err()
}

func TestCurlBodyRawFileChangesDuringPreparation(t *testing.T) {
	for name, change := range map[string]func(path string) error{
		"unchanged": func(string) error { return nil },
		"grown":     func(path string) error { return os.Truncate(path, 20) },
		"shrunk":    func(path string) error { return os.Truncate(path, 2) },
		"rewritten": func(path string) error {
			if err := os.WriteFile(path, []byte("9876543210"), 0o600); err != nil {
				return err
			}
			// Set the time: a rewrite may land in the same clock tick.
			return os.Chtimes(path, time.Unix(1, 0), time.Unix(1, 0))
		},
		"hard-linked": func(path string) error { return os.Link(path, path+"-alias") },
	} {
		t.Run(name, func(t *testing.T) {
			session, root := curlFixture(t)
			path := filepath.Join(root, "input.bin")
			curlPut(t, path, "0123456789")
			ran := false
			ctx := &curlDuringRead{Context: context.Background(), during: func() {
				ran = true
				if err := change(path); err != nil {
					t.Error(err)
				}
			}}
			p, err := prepareCurlPayload(ctx, session, CurlRequest{Files: []CurlFile{{Path: "input.bin", As: "raw", Offset: curlInt64(1), Length: curlInt64(4)}}})
			if !ran {
				t.Fatal("the change did not run during the read")
			}
			if name == "unchanged" {
				if err != nil || p.size != 4 {
					t.Fatalf("unchanged file: %v", err)
				}
				return
			}
			if err == nil || p != nil || errors.Is(err, errCurlPath) != (name == "hard-linked") {
				t.Fatalf("changed file: %v", err)
			}
			if safe := curlSafePayloadError(err); safe.Error() != err.Error() {
				t.Fatalf("%q reaches the caller as %q", err, safe)
			}
		})
	}
}
