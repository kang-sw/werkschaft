package wsdashboard

import (
	"bytes"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func companionTestManifest(id, modelFile, extra string) []byte {
	return []byte(fmt.Sprintf(`{"schema":"ws-companion-vrm/v1","id":%q,"name":%q,"model":%q,"extension":{"future":true}%s}`, id, id, modelFile, extra))
}

func companionTestPack(t *testing.T, home, id string, manifest []byte) string {
	t.Helper()
	dir := filepath.Join(home, "companions", id)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "model.vrm"), syntheticVRM1GLB(), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func companionTestLegacy2DManifest(id, file, extra string) []byte {
	return []byte(fmt.Sprintf(`{"schema":"ws-companion/v1","id":%q,"name":%q,"canvas":[512,512],"poses":{"stand":{"layers":[{"file":%q}]}},"extension":{"future":true}%s}`, id, id, file, extra))
}

func companionTestLegacy2DPack(t *testing.T, home, id string, manifest []byte) string {
	t.Helper()
	dir := filepath.Join(home, "companions", id)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stand.webp"), []byte("raster"), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func companionTestError(s *companionSnapshot, id string) bool {
	for _, e := range s.errors {
		if e.ID == id && e.Path != "" && e.Message != "" {
			return true
		}
	}
	return false
}

func TestCompanionPackStoreEmptyAndLegacy2DDegradation(t *testing.T) {
	t.Run("empty companions directory yields clean empty catalog", func(t *testing.T) {
		home := t.TempDir()
		s := new(CompanionPackStore).snapshot(wsconfig.Options{ConfigHome: home})
		if len(s.packs) != 0 || len(s.errors) != 0 {
			t.Fatalf("empty store = packs:%+v errors:%+v, want empty", s.packs, s.errors)
		}
		cat := s.catalog("claude", "opus")
		if len(cat.Packs) != 0 || len(cat.Errors) != 0 || cat.ResolvedAuto.PackID != "" || cat.ResolvedAuto.MatchedBy != "" {
			t.Fatalf("empty catalog = %+v, want empty packs/errors/resolvedAuto", cat)
		}
	})

	t.Run("legacy 2D directory on disk is silently skipped and never deleted", func(t *testing.T) {
		home := t.TempDir()
		raw2D := companionTestLegacy2DManifest("old-pet", "stand.webp", "")
		dir := companionTestLegacy2DPack(t, home, "old-pet", raw2D)
		s := new(CompanionPackStore).snapshot(wsconfig.Options{ConfigHome: home})
		if len(s.packs) != 0 || len(s.errors) != 0 {
			t.Fatalf("legacy 2D only store = packs:%+v errors:%+v, want clean empty", s.packs, s.errors)
		}
		// Files on disk must remain completely untouched.
		gotManifest, err := os.ReadFile(filepath.Join(dir, "pack.json"))
		if err != nil || string(gotManifest) != string(raw2D) {
			t.Fatalf("legacy pack.json altered or deleted: err=%v", err)
		}
		gotRaster, err := os.ReadFile(filepath.Join(dir, "stand.webp"))
		if err != nil || string(gotRaster) != "raster" {
			t.Fatalf("legacy stand.webp altered or deleted: err=%v", err)
		}
	})
}

func TestCompanionPackStoreCatalogAndResolution(t *testing.T) {
	home := t.TempDir()
	raw := companionTestManifest("alpha", "model.vrm", `,"autoMatch":{"harnesses":["fixture-harness"],"models":["needle"]}`)
	companionTestPack(t, home, "alpha", raw)
	companionTestPack(t, home, "beta", companionTestManifest("beta", "model.vrm",
		`,"autoMatch":{"harnesses":["other-harness"],"models":["NEEDLE","boost"]}`))
	for _, id := range []string{"default", "auto", "Bad"} {
		companionTestPack(t, home, id, companionTestManifest(id, "model.vrm", ""))
	}
	companionTestPack(t, home, "unsafe", companionTestManifest("unsafe", "../evil.vrm", ""))
	companionTestPack(t, home, "svg", companionTestManifest("svg", "evil.svg", ""))
	s := new(CompanionPackStore).snapshot(wsconfig.Options{ConfigHome: home})
	if s.byID["default"] != nil {
		t.Fatal("retired embedded default pack must not exist")
	}
	if p := s.byID["alpha"]; p == nil || string(p.manifest) != string(raw) {
		t.Fatal("minimal raw manifest not preserved")
	}
	for _, id := range []string{"default", "auto", "Bad", "unsafe", "svg"} {
		if !companionTestError(s, id) {
			t.Errorf("missing error for %s: %+v", id, s.errors)
		}
	}
	for _, tc := range []struct{ h, m, id, by string }{
		{"", "", "alpha", "fallback"},
		{"fixture-harness-variant", "unrelated", "alpha", "fallback"},
		{"FIXTURE-HARNESS", "", "alpha", "harness"},
		{"", "family-Needle-1", "alpha", "model"},
		{"fixture-harness", "family-boost-1", "beta", "model"},
		{"OTHER-HARNESS", "family-needle-1", "beta", "model"},
	} {
		got := s.catalog(tc.h, tc.m).ResolvedAuto
		if got.PackID != tc.id || got.MatchedBy != tc.by {
			t.Errorf("%+v: %+v", tc, got)
		}
		if resolved := s.resolvePackID("auto", tc.h, tc.m); resolved != tc.id {
			t.Errorf("resolvePackID(auto, %q, %q) = %q, want %q", tc.h, tc.m, resolved, tc.id)
		}
	}

	// Unannotated uploaded VRM pack (empty autoMatch) resolves as fallback for
	// both empty and non-empty session hints.
	t.Run("unannotated VRM fallback and empty store", func(t *testing.T) {
		unannotatedHome := t.TempDir()
		companionTestPack(t, unannotatedHome, "uploaded-vrm", companionTestManifest("uploaded-vrm", "model.vrm", ""))
		us := new(CompanionPackStore).snapshot(wsconfig.Options{ConfigHome: unannotatedHome})
		for _, tc := range [][2]string{{"", ""}, {"claude", "opus"}} {
			got := us.catalog(tc[0], tc[1]).ResolvedAuto
			if got.PackID != "uploaded-vrm" || got.MatchedBy != "fallback" {
				t.Fatalf("unannotated catalog(%q, %q) = %+v, want uploaded-vrm/fallback", tc[0], tc[1], got)
			}
		}
		empty := new(CompanionPackStore).snapshot(wsconfig.Options{ConfigHome: t.TempDir()})
		if got := empty.catalog("claude", "opus").ResolvedAuto; got.PackID != "" || got.MatchedBy != "" {
			t.Fatalf("empty catalog resolvedAuto = %+v, want empty", got)
		}
		if got := empty.resolvePackID("auto", "claude", "opus"); got != "" {
			t.Fatalf("empty resolvePackID(auto) = %q, want empty", got)
		}
	})
}

func TestCompanionPackConfigHome(t *testing.T) {
	env, explicit := t.TempDir(), t.TempDir()
	companionTestPack(t, env, "env", companionTestManifest("env", "model.vrm", ""))
	companionTestPack(t, explicit, "explicit", companionTestManifest("explicit", "model.vrm", ""))
	t.Setenv("WS_CONFIG_HOME", env)
	for _, tc := range []struct{ home, want, absent string }{{explicit, "explicit", "env"}, {"", "env", "explicit"}} {
		s := new(CompanionPackStore).snapshot(wsconfig.Options{ConfigHome: tc.home})
		if s.byID[tc.want] == nil || s.byID[tc.absent] != nil {
			t.Fatalf("home %q: %+v", tc.home, s.packs)
		}
	}
}

func TestCompanionPackSymlinks(t *testing.T) {
	home := t.TempDir()
	external := t.TempDir()
	companionTestPack(t, external, "outside", companionTestManifest("outside", "model.vrm", ""))
	os.MkdirAll(filepath.Join(home, "companions"), 0755)
	if err := os.Symlink(filepath.Join(external, "companions", "outside"), filepath.Join(home, "companions", "linked")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	dir := companionTestPack(t, home, "assetlink", companionTestManifest("assetlink", "model.vrm", ""))
	os.Remove(filepath.Join(dir, "model.vrm"))
	if err := os.Symlink(filepath.Join(external, "companions", "outside", "model.vrm"), filepath.Join(dir, "model.vrm")); err != nil {
		t.Fatal(err)
	}
	s := new(CompanionPackStore).snapshot(wsconfig.Options{ConfigHome: home})
	for _, id := range []string{"linked", "assetlink"} {
		if s.byID[id] != nil || !companionTestError(s, id) {
			t.Errorf("symlink %s: %+v", id, s.errors)
		}
	}
	rootHome := t.TempDir()
	if err := os.Symlink(filepath.Join(external, "companions"), filepath.Join(rootHome, "companions")); err != nil {
		t.Fatal(err)
	}
	s = new(CompanionPackStore).snapshot(wsconfig.Options{ConfigHome: rootHome})
	if s.byID["outside"] != nil || len(s.errors) == 0 {
		t.Fatalf("root symlink accepted: %+v", s)
	}
}

func TestCompanionPackPinnedDirectories(t *testing.T) {
	for _, tc := range []struct {
		name, beforeOpen string
		moveRoot         bool
	}{
		{"root replaced before pack open", "one", true},
		{"pack replaced before manifest open", "pack.json", false},
		{"pack replaced before asset open", "model.vrm", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			raw := companionTestManifest("one", "model.vrm", "")
			original := companionTestPack(t, home, "one", raw)
			replacement := companionTestPack(t, t.TempDir(), "one",
				companionTestManifest("one", "model.vrm", `,"replacement":true`))
			if err := os.WriteFile(filepath.Join(replacement, "model.vrm"), syntheticVRM0GLB(), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.moveRoot {
				original, replacement = filepath.Dir(original), filepath.Dir(replacement)
			}

			// The lookup hook runs after the parent opened and before its
			// child opens. The same lexical path now reaches different bytes.
			swapped := false
			store := &CompanionPackStore{open: func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
				if name == tc.beforeOpen {
					if parent == nil || swapped {
						t.Fatalf("unexpected lookup of %q", name)
					}
					if err := os.Rename(original, original+"-held"); err != nil {
						t.Fatalf("rename open directory: %v", err)
					}
					if err := os.Rename(replacement, original); err != nil {
						t.Fatalf("replace open directory path: %v", err)
					}
					swapped = true
				}
				return openCompanionPackEntry(parent, name, directory)
			}}
			snapshot := store.snapshot(wsconfig.Options{ConfigHome: home})
			pack := snapshot.byID["one"]
			if !swapped || pack == nil || string(pack.manifest) != string(raw) || !pack.fileEquals("model.vrm", syntheticVRM1GLB()) {
				t.Fatalf("open directory did not keep its original pack: swapped=%t, pack=%v, errors=%v", swapped, pack, snapshot.errors)
			}
		})
	}
}

func TestCompanionPackLimits(t *testing.T) {
	t.Run("files and count", func(t *testing.T) {
		home := t.TempDir()
		dir := companionTestPack(t, home, "a-bigmanifest", companionTestManifest("a-bigmanifest", "model.vrm", ""))
		os.WriteFile(filepath.Join(dir, "pack.json"), make([]byte, companionManifestCap+1), 0600)
		dir = companionTestPack(t, home, "b-bigthumb", companionTestManifest("b-bigthumb", "model.vrm", `,"thumbnail":"thumb.png"`))
		os.WriteFile(filepath.Join(dir, "thumb.png"), make([]byte, companionAssetCap+1), 0600)
		for i := 0; i < 32; i++ {
			id := fmt.Sprintf("p%02d", i)
			companionTestPack(t, home, id, companionTestManifest(id, "model.vrm", ""))
		}
		s := new(CompanionPackStore).snapshot(wsconfig.Options{ConfigHome: home})
		for _, id := range []string{"a-bigmanifest", "b-bigthumb", "p30", "p31"} {
			if !companionTestError(s, id) {
				t.Errorf("missing limit error %s", id)
			}
		}
		if s.byID["p29"] == nil {
			t.Fatal("earlier packs missing")
		}
	})
	t.Run("skipped legacy 2D dirs do not consume 32-pack cap", func(t *testing.T) {
		home := t.TempDir()
		for i := 0; i < 6; i++ {
			id := fmt.Sprintf("a-legacy-%02d", i)
			companionTestLegacy2DPack(t, home, id, companionTestLegacy2DManifest(id, "stand.webp", ""))
		}
		for i := 0; i < companionMaxPacks; i++ {
			id := fmt.Sprintf("vrm-%02d", i)
			companionTestPack(t, home, id, companionTestManifest(id, "model.vrm", ""))
		}
		s := new(CompanionPackStore).snapshot(wsconfig.Options{ConfigHome: home})
		if len(s.errors) != 0 {
			t.Fatalf("unexpected errors when legacy 2D dirs precede 32 VRM packs: %+v", s.errors)
		}
		if len(s.packs) != companionMaxPacks {
			t.Fatalf("loaded %d VRM packs, want %d", len(s.packs), companionMaxPacks)
		}
	})
	t.Run("128 MiB catalog budget", func(t *testing.T) {
		home := t.TempDir()
		bigVrmBin := make([]byte, 30<<20)
		bigVrm := buildSyntheticGLB(`{"asset":{"version":"2.0"},"extensions":{"VRMC_vrm":{"specVersion":"1.0"}}}`, bigVrmBin)
		for n := 0; n < 5; n++ {
			id := fmt.Sprintf("p%d", n)
			companionTestVRMPack(t, home, id, companionTestVRMManifest(id, "model.vrm", ""), bigVrm, nil)
		}
		s := new(CompanionPackStore).snapshot(wsconfig.Options{ConfigHome: home})
		for n := 0; n < 4; n++ {
			id := fmt.Sprintf("p%d", n)
			if s.byID[id] == nil {
				t.Fatalf("earlier pack %s rejected: %+v", id, s.errors)
			}
		}
		if s.byID["p4"] != nil || !companionTestError(s, "p4") {
			t.Fatalf("cache budget: %+v", s.errors)
		}
	})
	t.Run("pack and cache", func(t *testing.T) {
		raw := companionTestManifest("large", "model.vrm", "")
		model := syntheticVRM1GLB()
		read := func(name string, limit int) ([]byte, error) {
			var b []byte
			if name == "pack.json" {
				b = raw
			} else {
				b = model
			}
			if len(b) > limit {
				return nil, errCompanionFileLimit
			}
			return b, nil
		}
		if _, _, err := loadCompanionPack("large", "local", len(raw)+len(model)-1, read); err == nil || !strings.Contains(err.Error(), "cache") {
			t.Fatalf("cache limit: %v", err)
		}
	})
}

type companionCountingFile struct {
	companionPackFile
	stats, dirs *int
}

func (f *companionCountingFile) Stat() (fs.FileInfo, error) {
	*f.stats++
	return f.companionPackFile.Stat()
}
func (f *companionCountingFile) ReadDir(n int) ([]fs.DirEntry, error) {
	*f.dirs++
	return f.companionPackFile.ReadDir(n)
}
func TestCompanionPackIOCounts(t *testing.T) {
	home := t.TempDir()
	companionTestPack(t, home, "one", companionTestManifest("one", "model.vrm", ""))
	d := authFixture(t)
	d.config = &ConfigBackend{Options: wsconfig.Options{ConfigHome: home}}
	advance := useSecretClock(d)
	cookie := authCookie(t, d)
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(filepath.Join(d.dir, localhostSecretFile), old, old); err != nil {
		t.Fatal(err)
	}
	advance() // Revalidate the backdated secret once, before warm requests.
	opens, stats, dirs := 0, 0, 0
	d.companionPacks.open = func(p companionPackFile, n string, d bool) (companionPackFile, error) {
		opens++
		f, err := openCompanionPackEntry(p, n, d)
		if err != nil {
			return nil, err
		}
		return &companionCountingFile{f, &stats, &dirs}, nil
	}
	if d.companionPacks.active.Load() != nil || opens != 0 {
		t.Fatal("pack store loaded before a request")
	}
	beforeStats, beforeReads := companionAuthIOCounts()
	if w := companionTestRequest(d, cookie, http.MethodGet, companionPacksRoute, ""); w.Code != http.StatusOK {
		t.Fatalf("cold catalog: %d %s", w.Code, w.Body)
	}
	// The sidecar and v2 namespace probes miss on this hand-made pack.
	if opens != 6 || stats != 4 || dirs != 1 {
		t.Fatalf("cold opens=%d stats=%d readdir=%d", opens, stats, dirs)
	}
	afterStats, afterReads := companionAuthIOCounts()
	if afterStats-beforeStats != 1 || afterReads-beforeReads != 1 {
		t.Fatalf("cold auth stats=%d reads=%d", afterStats-beforeStats, afterReads-beforeReads)
	}
	opens, stats, dirs = 0, 0, 0
	for _, tc := range []struct {
		method, suffix string
	}{
		{http.MethodGet, ""},
		{http.MethodGet, "/one/pack.json"},
		{http.MethodHead, "/one/assets/model.vrm"},
	} {
		w := companionTestRequest(d, cookie, tc.method, companionPacksRoute+tc.suffix, "")
		if w.Code != http.StatusOK {
			t.Fatalf("warm %s %s: %d %s", tc.method, tc.suffix, w.Code, w.Body)
		}
		if tc.method == http.MethodHead && w.Body.Len() != 0 {
			t.Fatalf("warm HEAD %s returned %d bytes", tc.suffix, w.Body.Len())
		}
	}
	if opens != 0 || stats != 0 || dirs != 0 {
		t.Fatalf("warm metadata/HEAD opens=%d stats=%d readdir=%d", opens, stats, dirs)
	}
	opens, stats, dirs = 0, 0, 0
	w := companionTestRequest(d, cookie, http.MethodGet, companionPacksRoute+"/one/assets/model.vrm", "")
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), syntheticVRM1GLB()) {
		t.Fatalf("first model GET: %d %s", w.Code, w.Body)
	}
	if opens != 3 || stats != 3 || dirs != 0 {
		t.Fatalf("first model GET opens=%d stats=%d readdir=%d", opens, stats, dirs)
	}
	opens, stats, dirs = 0, 0, 0
	w = companionTestRequest(d, cookie, http.MethodGet, companionPacksRoute+"/one/assets/model.vrm", "")
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), syntheticVRM1GLB()) {
		t.Fatalf("repeat model GET: %d %s", w.Code, w.Body)
	}
	if opens != 0 || stats != 0 || dirs != 0 {
		t.Fatalf("repeat model GET opens=%d stats=%d readdir=%d", opens, stats, dirs)
	}
	warmStats, warmReads := companionAuthIOCounts()
	if warmStats-afterStats != 0 || warmReads-afterReads != 0 {
		t.Fatalf("warm auth stats=%d reads=%d", warmStats-afterStats, warmReads-afterReads)
	}
	t.Log("pack store cold: 6 opens (missing sidecar and clips-v2), 4 stats, 1 ReadDir. Warm catalog, manifest and asset HEAD: zero; first model GET: 3 opens, 3 stats, zero ReadDir; repeat model GET: zero.")
	t.Log("auth credential revalidation: 1 stat and 1 file read. Warm: zero stats and zero file reads per 2 s window.")
}

func companionAuthIOCounts() (stats, reads int64) {
	for site, n := range wsstate.FileIOCounters() {
		if !strings.HasPrefix(site, "file_io_site:wsstate/read_cache.go:") {
			continue
		}
		switch {
		case strings.HasSuffix(site, ":stat"):
			stats += n
		case strings.HasSuffix(site, ":read_file"):
			reads += n
		}
	}
	return stats, reads
}
