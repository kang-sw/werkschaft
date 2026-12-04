package wsconfig

import "testing"

func TestWerkWebResearchDefaultsAndOverrides(t *testing.T) {
	want := WerkWebResearchConfig{Mode: "auto", MaxUses: 2, SyncWindowSeconds: 90}
	if got := ResolveWerkWebResearch(nil, ""); got != want {
		t.Fatalf("nil resolver = %+v", got)
	}
	for _, tc := range []struct {
		mode, uses, window string
		want               WerkWebResearchConfig
	}{
		{"auto", "2", "90", want},
		{" ALWAYS ", "4", "120", WerkWebResearchConfig{"always", 4, 120}},
		{"off", "1", "1", WerkWebResearchConfig{"off", 1, 1}},
		{"invalid", "0", "-1", want},
		{"", "bad", "1.5", want},
	} {
		t.Run(tc.mode+"/"+tc.uses, func(t *testing.T) {
			r := NewResolver(Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}, WerkWebResearchDefaults(), nil, nil)
			if got := ResolveWerkWebResearch(&r, ""); got != want {
				t.Fatalf("defaults = %+v", got)
			}
			for key, value := range map[string]string{ItemWerkWebResearch: tc.mode, ItemWerkWebResearchMaxUses: tc.uses, ItemWerkWebResearchSyncWindowSeconds: tc.window} {
				if DefaultScope(key) != ScopeGlobal || GlobalOnly(key) {
					t.Fatalf("unexpected scope for %s", key)
				}
				if err := r.Set(key, value, SetOptions{ExplicitScope: ScopeProject}); err != nil {
					t.Fatal(err)
				}
			}
			if got := ResolveWerkWebResearch(&r, ""); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
