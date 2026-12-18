package wsrationale

import (
	"context"
	"strings"
	"testing"
)

func TestBraceGlobs(t *testing.T) {
	pattern := "assets/{rail,stream,stream-navigation,stream-view}.js"
	for _, name := range []string{"rail", "stream", "stream-navigation", "stream-view"} {
		if err := validateGlob(pattern); err != nil {
			t.Fatal(err)
		}
		if !matchPath(pattern, "assets/"+name+".js") {
			t.Fatal(name)
		}
	}
	if matchPath(pattern, "assets/other.js") {
		t.Fatal("non-member matched")
	}
	for _, tc := range [][2]string{
		{"dir/{a,b}/{c,d}.go", "dir/b/c.go"},
		{"{src,lib}/**/{a,b}?.[gj]*", "src/nested/b1.go"},
		{"{src,lib}/**/*.go", "lib/main.go"},
		{"{a,{b,c}}.go", "c.go"},
	} {
		if err := validateGlob(tc[0]); err != nil {
			t.Fatal(err)
		}
		if !matchPath(tc[0], tc[1]) {
			t.Fatal(tc)
		}
	}
	for _, pattern := range []string{"{a,b", "a}", "{a}", "{a,}", strings.Repeat("{a,b}", 7), strings.Repeat("{", 17) + "a,b" + strings.Repeat("}", 17)} {
		if err := validateGlob(pattern); err == nil || !strings.Contains(err.Error(), "brace") {
			t.Fatalf("expected brace error: %q: %v", pattern, err)
		}
	}
}

func TestAssembleBraceGlobs(t *testing.T) {
	records := []Record{
		{Kind: "commit", Hash: "rail", Date: "2026-01-02", Text: "rail", Paths: []string{"assets/rail.js"}},
		{Kind: "commit", Hash: "stream", Date: "2026-01-01", Text: "stream", Paths: []string{"assets/stream.js"}},
		{Kind: "commit", Hash: "other", Date: "2025-12-31", Text: "other", Paths: []string{"assets/other.js"}},
	}
	result, err := assemble(context.Background(), records, Options{Paths: []string{"assets/{rail,stream}.js"}}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Threads) != 1 {
		t.Fatalf("got %d threads, want 1", len(result.Threads))
	}
	if len(result.Threads[0].Records) != 2 {
		t.Fatalf("got %d records, want 2", len(result.Threads[0].Records))
	}
	for _, record := range result.Threads[0].Records {
		if record.Hash == "other" {
			t.Fatalf("unexpected record: %+v", record)
		}
	}
}
