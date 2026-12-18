package wsconfig

import (
	"path/filepath"
	"testing"
)

func TestCodexMultiplexerGlobalDefaultAndPreservation(t *testing.T) {
	if DefaultScope(ItemCodexAppServerMultiplexer) != ScopeGlobal {
		t.Fatal("expected global default scope")
	}
	opts := Options{ConfigHome: filepath.Join(t.TempDir(), "config"), CacheHome: t.TempDir()}
	r := NewResolver(opts, map[string]string{ItemCodexAppServerMultiplexer: "false"}, nil, nil)
	got, err := r.Get("", ItemCodexAppServerMultiplexer)
	if err != nil || got.Value != "false" {
		t.Fatalf("default = %+v, %v", got, err)
	}
	if err := r.Set(ItemCodexAppServerMultiplexer, "true", SetOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Set("workflow.lang", "en", SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	fresh := NewResolver(opts, nil, nil, nil)
	got, err = fresh.Get("", ItemCodexAppServerMultiplexer)
	if err != nil || got.Value != "true" {
		t.Fatalf("persisted override = %+v, %v", got, err)
	}
}
