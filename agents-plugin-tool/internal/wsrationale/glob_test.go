package wsrationale

import (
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
