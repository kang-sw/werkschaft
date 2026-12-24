package wsdashboard

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCurlExtractMedia(t *testing.T) {
	session, root := curlFixture(t)
	path := filepath.Join(root, "media.bin")
	binary := []byte{0, 255, 1, 254, 2}
	for _, prefix := range []string{"", "data:image/png;base64,"} {
		for _, dotPath := range []string{"data[0].b64_json", "choices[0].message.images[0].image_url.url"} {
			t.Run(prefix+"/"+dotPath, func(t *testing.T) {
				value := prefix + base64.StdEncoding.EncodeToString(binary)
				var body any
				if dotPath == "data[0].b64_json" {
					body = map[string]any{"data": []any{map[string]any{"b64_json": value}}}
				} else {
					body = map[string]any{"choices": []any{map[string]any{"message": map[string]any{"images": []any{map[string]any{"image_url": map[string]any{"url": value}}}}}}}
				}
				object := body.(map[string]any)
				object["credential"] = "active-secret"
				object["usage"] = map[string]any{"prompt_tokens": 1, "completion_tokens": 2, "total_tokens": 3, "cost": 0.25}
				object["precise"] = json.Number("9007199254740993")
				raw, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				p := curlPrepare(t, session, CurlRequest{OutputPath: path, ExtractBase64Path: dotPath})
				out, err := curlReceive(p, 200, "application/json", strings.NewReader(string(raw)), "active-secret")
				if err != nil {
					t.Fatal(err)
				}
				actual, err := os.ReadFile(path)
				if err != nil || string(actual) != string(binary) || out.Bytes != int64(len(binary)) || out.OutputPath != path {
					t.Fatalf("saved media = %v, envelope %+v, %v", actual, out, err)
				}
				if strings.Contains(out.Body, value) || strings.Contains(out.Body, "active-secret") || !strings.Contains(out.Body, "[saved to output_path]") || !strings.Contains(out.Body, "9007199254740993") || out.Truncated || out.Usage == nil || out.Usage.Cost == nil || *out.Usage.Cost != 0.25 {
					t.Fatalf("metadata = %+v", out)
				}
				curlAssertNoStaging(t, root)
			})
		}
	}
}

func TestCurlExtractRefusals(t *testing.T) {
	for name, raw := range map[string]string{
		"not-json":                "not JSON",
		"invalid-utf8":            "{\"data\":\"\xff\"}",
		"missing":                 "{}",
		"null":                    "{\"data\":null}",
		"not-string":              "{\"data\":4}",
		"invalid-base64":          "{\"data\":\"!!!!\"}",
		"trailing-base64":         "{\"data\":\"aGVsbG8=junk\"}",
		"trailing-partial-base64": "{\"data\":\"aGVsbG8=Z\"}",
		"padding-bits":            "{\"data\":\"Zh==\"}",
		"data-url-no-base64":      "{\"data\":\"data:text/plain,hello\"}",
		"trailing-json":           "{\"data\":\"aGk=\"} {}",
		"decoded-secret":          "{\"data\":\"" + base64.StdEncoding.EncodeToString([]byte("active-secret")) + "\"}",
	} {
		t.Run(name, func(t *testing.T) {
			session, root := curlFixture(t)
			path := filepath.Join(root, "out")
			curlPut(t, path, "before")
			p := curlPrepare(t, session, CurlRequest{OutputPath: path, ExtractBase64Path: "data"})
			out, err := curlReceive(p, 200, "application/json", strings.NewReader(raw), "active-secret")
			if err == nil || out.OutputPath != "" || strings.Contains(err.Error(), "active-secret") {
				t.Fatalf("invalid extraction admitted: %+v, %v", out, err)
			}
			actual, err := os.ReadFile(path)
			if err != nil || string(actual) != "before" {
				t.Fatalf("failed extraction changed output = %q, %v", actual, err)
			}
			curlAssertNoStaging(t, root)
		})
	}
}

func TestCurlExtractPaths(t *testing.T) {
	for _, path := range []string{"data[0].x", "choices[0].message.images[0].image_url.url", "[0].x", "data[10][20]"} {
		if _, err := curlExtractSteps(path); err != nil {
			t.Fatalf("valid path %q: %v", path, err)
		}
	}
	for _, path := range []string{"", "a..b", ".a", "a.", "a[-1]", "a[]", "a[1", "a[999999999999999999999]", "a[0]b", "a.[0]", "a[\"x\"]", "a b", strings.Repeat("a.", 100) + "a"} {
		if _, err := curlExtractSteps(path); err == nil {
			t.Fatalf("invalid path %q admitted", path)
		}
	}
}

func TestCurlExtractMetadataCap(t *testing.T) {
	session, root := curlFixture(t)
	path := filepath.Join(root, "out")
	raw := "{\"data\":\"aGk=\",\"meta\":\"" + strings.Repeat("x", curlInlineCap+1) + "\"}"
	p := curlPrepare(t, session, CurlRequest{OutputPath: path, ExtractBase64Path: "data"})
	out, err := curlReceive(p, 200, "application/json", strings.NewReader(raw), "")
	if err != nil || !out.Truncated || len(out.Body) > curlInlineCap || !strings.Contains(out.Body, "[saved to output_path]") {
		t.Fatalf("metadata cap: %d bytes, truncated %v, %v", len(out.Body), out.Truncated, err)
	}
	actual, err := os.ReadFile(path)
	if err != nil || string(actual) != "hi" {
		t.Fatalf("decoded output = %q, %v", actual, err)
	}
}

func TestCurlMediaStructuralBounds(t *testing.T) {
	for _, raw := range []string{
		strings.Repeat("[", 101) + "0" + strings.Repeat("]", 101),
		"[" + strings.Repeat("0,", 262145) + "0]",
	} {
		if err := curlMediaJSONComplexity([]byte(raw)); err == nil {
			t.Fatal("pathological JSON structure admitted")
		}
	}
	if err := curlMediaJSONComplexity([]byte("{\"data\":\"" + strings.Repeat("a", 1<<20) + "\"}")); err != nil {
		t.Fatalf("ordinary large media string refused: %v", err)
	}
}

func TestCurlMediaAdvertisedCap(t *testing.T) {
	session, root := curlFixture(t)
	p := curlPrepare(t, session, CurlRequest{OutputPath: filepath.Join(root, "out"), ExtractBase64Path: "data"})
	resp := &http.Response{StatusCode: 200, ContentLength: curlJSONCap + 1, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}}
	defer resp.Body.Close()
	out := CurlResponse{}
	if err := p.receive(context.Background(), resp, &out, nil, ""); err == nil || !strings.Contains(err.Error(), "140 MiB") {
		t.Fatalf("advertised media cap = %v", err)
	}
}
