package wsclaudeimport

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"testing"
	"unsafe"
)

func TestToolResultManyBlocksBounded(t *testing.T) {
	parts := make([]map[string]string, 30000)
	var full strings.Builder
	for i := range parts {
		text := "abc中"
		parts[i] = map[string]string{"type": "text", "text": text}
		full.WriteString(text + "\n")
	}
	raw, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "content": parts}}}})
	r, ok := parseRecord(raw)
	if !ok || len(r.Blocks) != 1 {
		t.Fatal("parse failed")
	}
	got := r.Blocks[0].Text
	if len(got) > 2048 || got != shortResult(full.String()) {
		t.Fatalf("bounded result mismatch: %d bytes", len(got))
	}
	p, err := Preprocess(context.Background(), strings.NewReader(string(raw)), PreprocessOptions{})
	if err != nil || p.SourceSHA256 != sha256.Sum256(raw) {
		t.Fatalf("prefix digest: %v", err)
	}
}
func TestHeadCacheOwnsStringsAndAccountsAllFields(t *testing.T) {
	source := strings.Repeat("x", 16000)
	k := headKey{path: source[:100]}
	h := head{source[100:400], source[400:500], source[500:700]}
	l := NewLister(ListerOptions{})
	l.cache.put(k, h)
	e := l.cache.order.Front().Value.(cacheEntry)
	start := uintptr(unsafe.Pointer(unsafe.StringData(source)))
	for _, s := range []string{e.key.path, e.value.prompt, e.value.id, e.value.cwd} {
		ptr := uintptr(unsafe.Pointer(unsafe.StringData(s)))
		if ptr >= start && ptr < start+uintptr(len(source)) {
			t.Fatal("cache aliases source")
		}
	}
	if got, want := l.CacheStats().Bytes, int64(100+300+100+200+160); got != want {
		t.Fatalf("bytes=%d want=%d", got, want)
	}
}
