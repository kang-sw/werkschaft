package werk

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
)

const toolImageData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jK1cAAAAASUVORK5CYII="

func TestMCPToolImages(t *testing.T) {
	for _, imageResult := range []bool{false, true} {
		t.Run(fmt.Sprint(imageResult), func(t *testing.T) {
			blocks := []map[string]string{{"type": "text", "text": "one\r\n"}, {"text": ""}, {"type": "text", "text": "two\t☃"}}
			var want []ToolImage
			if imageResult {
				for _, mime := range []string{"image/png", "image/jpeg", "image/gif", "image/webp"} {
					blocks = append(blocks, map[string]string{"type": "image", "mimeType": mime, "data": toolImageData})
					want = append(want, ToolImage{MIMEType: mime, Data: toolImageData})
				}
				blocks = append(blocks,
					map[string]string{"type": "audio", "mimeType": "image/png", "data": toolImageData},
					map[string]string{"type": "image", "mimeType": "image/svg+xml", "data": toolImageData},
					map[string]string{"type": "image", "mimeType": "image/png", "data": ""},
					map[string]string{"type": "resource", "text": "ignored"})
			}
			raw, err := json.Marshal(map[string]any{"content": blocks, "isError": true})
			must(t, err)
			s := &rpcServer{t: t, onCall: func(w http.ResponseWriter, _ json.RawMessage) {
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":%s}`, raw)
			}}
			srv := httptest.NewServer(http.HandlerFunc(s.handler))
			defer srv.Close()
			m := &MCP{URL: srv.URL, Token: "fixture"}
			got, err := m.Call(context.Background(), "fs.read", json.RawMessage(`{}`))
			must(t, err)
			if got.Text != "one\r\n\n\ntwo\t☃" || !got.IsError || !reflect.DeepEqual(got.Images, want) {
				t.Fatalf("text/error/image parsing changed: %+v", got)
			}
		})
	}
}

func TestToolImageLimitsAndTextGolden(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider wscred.ProviderID
		dialect  string
		model    string
		size     int
		want     string
	}{
		{"openai-at-cap", wscred.ProviderOpenAI, "", "gpt-5", maxToolImageBytes, ""},
		{"openai-over-cap", wscred.ProviderOpenAI, "", "gpt-5", maxToolImageBytes + 1, "10 MiB"},
		{"openrouter", wscred.ProviderOpenRouter, "", "openai/gpt-5", 123, ""},
		{"anthropic-at-provider-cap", wscred.ProviderOpenRouter, "", "anthropic/claude", 3_750_000, ""},
		{"anthropic-over-provider-cap", wscred.ProviderOpenRouter, "", "anthropic/claude", 3_750_001, "5000000 encoded bytes"},
		{"ollama", "local/desk", "ollama", "vision-model", 123, "does not accept"},
		{"vllm", "local/desk", "vllm", "vision-model", 123, "does not accept"},
		{"unknown", "", "", "m", 123, "does not accept"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &Agent{cfg: Config{Provider: tc.provider, Dialect: tc.dialect}, model: tc.model}
			img := ToolImage{MIMEType: "image/png", Data: base64.StdEncoding.EncodeToString(make([]byte, tc.size))}
			if img.bytes() != tc.size {
				t.Fatalf("decoded byte count=%d, want %d", img.bytes(), tc.size)
			}
			if got := a.toolImageRefusal(img); (tc.want == "" && got != "") || !strings.Contains(got, tc.want) {
				t.Fatalf("refusal=%q, want %q", got, tc.want)
			}
		})
	}
	// The client's routing fields take precedence over Config, just as they do
	// for reasoning/web search, including an explicitly local dialect.
	a := &Agent{cfg: Config{Provider: wscred.ProviderOpenAI, Endpoint: &Client{Provider: "local/desk", Dialect: "ollama"}}}
	if a.toolImageRefusal(ToolImage{MIMEType: "image/png", Data: toolImageData}) == "" {
		t.Fatal("client route was ignored")
	}

	dir := t.TempDir()
	a, err := New(Config{Dir: dir, Authority: AuthorityFull, Endpoint: &scripted{}, Out: io.Discard})
	must(t, err)
	defer a.Close()
	text := "line1\r\n\n\"quoted\"\t☃"
	if got := a.appendToolResult("golden", text, nil); got != text {
		t.Fatalf("text changed: %q", got)
	}
	want := `{"call_id":"golden","output":"line1\r\n\n\"quoted\"\t☃","type":"function_call_output"}`
	if got := string(a.transcript[0]); got != want {
		t.Fatalf("text-only wire bytes changed: %s", got)
	}
	must(t, a.log.Flush())
	if len(a.toolImages) != 0 {
		t.Fatal("text-only output allocated image history")
	}
}

func TestToolImagesCompactionNeverRetainsPayload(t *testing.T) {
	raw := json.RawMessage(`[{"type":"input_text","text":"metadata"},{"type":"input_image","image_url":"data:image/png;base64,` + toolImageData + `"}]`)
	_, binary := compactOutput(raw)
	if !binary {
		t.Fatal("compaction did not classify Responses image parts as binary")
	}
	var archive compactArchive
	archive.observe(json.RawMessage(`{"type":"function_call_output","call_id":"image","output":` + string(raw) + `}`))
	transcript := archive.transcript("journal").Stream(100)
	if strings.Contains(transcript, toolImageData) || !strings.Contains(transcript, `"omitted":"binary"`) {
		t.Fatalf("unsafe compaction transcript: %s", transcript)
	}
	var evidence bytes.Buffer
	if err := json.NewEncoder(&evidence).Encode(archive.tools.Set()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(evidence.String(), toolImageData) {
		t.Fatal("evidence collector retained base64")
	}
}
