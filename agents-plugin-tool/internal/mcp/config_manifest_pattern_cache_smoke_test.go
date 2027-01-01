package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestManifestPatternCacheSmokeReuseAndEviction(t *testing.T) {
	cache := newManifestPatternCache(1, 0)
	compiles := 0
	cache.compiler = func(pattern string) (*regexp.Regexp, error) {
		compiles++
		return regexp.Compile(pattern)
	}
	first, err := cache.compile(`^(?:[a-z]+)$`)
	if err != nil {
		t.Fatal(err)
	}
	again, err := cache.compile(`^(?:[a-z]+)$`)
	if err != nil || again != first || compiles != 1 {
		t.Fatalf("cache hit = %p, %v; first = %p, compiles = %d", again, err, first, compiles)
	}
	if _, err := cache.compile(`^(?:[0-9]+)$`); err != nil {
		t.Fatal(err)
	}
	if !first.MatchString("abc") || first.MatchString("1abc") {
		t.Fatal("evicted regexp lost anchored matching behavior")
	}
	if _, err := cache.compile(`^(?:[a-z]+)$`); err != nil {
		t.Fatal(err)
	}
	if compiles != 3 || len(cache.items) != 1 || cache.total > cache.maxBytes || len(cache.pending) != 0 || cache.pendingBytes != 0 {
		t.Fatalf("compiles=%d entries=%d bytes=%d pending=%d/%d", compiles, len(cache.items), cache.total, len(cache.pending), cache.pendingBytes)
	}
}

func TestManifestPatternCacheSmokeUncached(t *testing.T) {
	for _, pattern := range []string{`^(?:()$`, `^(?:[a-z]+)$`, "^(?:" + strings.Repeat("a", manifestPatternMaxLength) + ")$"} {
		t.Run(pattern[:min(len(pattern), 20)], func(t *testing.T) {
			cache := newManifestPatternCache(1, 1) // no valid entry fits
			compiles := 0
			cache.compiler = func(pattern string) (*regexp.Regexp, error) {
				compiles++
				return regexp.Compile(pattern)
			}
			want, wantErr := regexp.Compile(pattern)
			for i := 0; i < 2; i++ {
				got, err := cache.compile(pattern)
				if wantErr != nil {
					if err == nil || err.Error() != wantErr.Error() {
						t.Fatalf("compile error = %v, want %v", err, wantErr)
					}
				} else if err != nil || got.String() != want.String() {
					t.Fatalf("compile = %v, %v; want %v", got, err, want)
				}
			}
			if compiles != 2 || len(cache.items) != 0 || cache.total != 0 || len(cache.pending) != 0 {
				t.Fatalf("compiles=%d entries=%d bytes=%d pending=%d", compiles, len(cache.items), cache.total, len(cache.pending))
			}
		})
	}
}

func TestManifestPatternCacheSmokeShippedCharge(t *testing.T) {
	paths, err := filepath.Glob("../../../agents-plugin-wsflow/*manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var total int64
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var manifest struct {
			Keys []struct{ Pattern string }
		}
		if err := json.Unmarshal(data, &manifest); err != nil {
			t.Fatal(err)
		}
		for _, key := range manifest.Keys {
			if key.Pattern == "" || seen[key.Pattern] {
				continue
			}
			seen[key.Pattern] = true
			charge, admitted := manifestPatternCharge("^(?:" + key.Pattern + ")$")
			if !admitted {
				t.Fatalf("shipped pattern is not admitted: %s: %q", path, key.Pattern)
			}
			total += charge
		}
	}
	if len(seen) == 0 || len(seen) > manifestPatternMaxEntries || total > manifestPatternMaxBytes {
		t.Fatalf("shipped working set: entries=%d bytes=%d", len(seen), total)
	}
	t.Logf("shipped working set: %d unique patterns, %d estimated bytes / %d", len(seen), total, manifestPatternMaxBytes)
}
