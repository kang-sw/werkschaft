package mcp

import (
	"strings"
	"testing"
)

func TestCodeModeLimitDisclosure(t *testing.T) {
	t.Parallel()

	for _, text := range []string{codeModeBlobGuidance} {
		for _, want := range []string{"32 KiB", "32 main tool calls", "ws.blob"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q: %s", want, text)
			}
		}
	}
	for _, tool := range tools() {
		if tool["name"] != "do" {
			continue
		}
		text, _ := tool["description"].(string)
		for _, want := range []string{"32 KiB", "32 main tool calls", "blobs"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q: %s", want, text)
			}
		}
	}
}
