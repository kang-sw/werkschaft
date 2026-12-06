package wscatalog

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsstate"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"
)

func catalogFixture(t *testing.T) (*Resolver, string, string, string) {
	t.Helper()
	base := t.TempDir()
	base, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	home := makeBundleDir(t, base, "home")
	root := makeBundleDir(t, base, "repo")
	config := makeBundleDir(t, base, "config")
	neutral := makeBundleDir(t, base, "daemon-cwd")
	return New(Options{Home: home, ConfigDir: config, NeutralDir: neutral}), root, home, config
}

func catalogEntry(t *testing.T, inv Inventory, kind Kind, id string) Entry {
	t.Helper()
	for _, e := range inv.Entries {
		if e.Kind == kind && e.ID == id {
			return e
		}
	}
	t.Fatalf("missing %s/%s: %+v", kind, id, inv)
	return Entry{}
}

func catalogSnapshot(t *testing.T, r *Resolver, root string) Inventory {
	t.Helper()
	inv, err := r.Snapshot(root)
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

func TestCatalogPrecedenceImportCandidatesAndLegacy(t *testing.T) {
	r, root, home, config := catalogFixture(t)
	for _, parent := range []string{home, root} {
		writeBundleFile(t, parent, ".werkschaft/skills/same/SKILL.md", "body")
		writeBundleFile(t, parent, ".werkschaft/agents/helper.md", "body")
		writeBundleFile(t, parent, ".werkschaft/avatars/avatar/pack.json", "{}")
		writeBundleFile(t, parent, ".werkschaft/shaders/scene/shader-pack.json", "not a shader validator")
		writeBundleFile(t, parent, ".werkschaft/extensions/ext/ws-extension.json", `{"runtime":"exec","command":["host-tool"]}`)
	}
	writeBundleFile(t, root, ".claude/skills/same/SKILL.md", "legacy")
	writeBundleFile(t, root, ".agents/skills/legacy/SKILL.md", "legacy")
	writeBundleFile(t, root, ".ws-workflow/skills/older/SKILL.md", "legacy")
	writeBundleFile(t, config, "companions/old-avatar/pack.json", "{}")
	writeBundleFile(t, config, "extensions/old-ext/ws-extension.json", `{"runtime":"exec","command":["host-tool"]}`)
	writeBundleFile(t, config, "scenery-packs/old-scene/shader-pack.json", "invalid-json-listed-only")
	makeBundleDir(t, config, "scenery-packs/no-marker")
	r.opts.Bundled = []Source{{Provenance: "bundled", FS: fstest.MapFS{
		"skills/same/SKILL.md":      {Data: []byte("bundled")},
		"skills/built/SKILL.md":     {Data: []byte("bundled")},
		"rsrc/reviewer/reviewer.md": {Data: []byte("bundled")},
	}, Dirs: map[Kind]string{Skills: "skills", Agents: "rsrc"}}}
	inv := catalogSnapshot(t, r, root)
	if len(inv.Errors) != 0 {
		t.Fatal(inv.Errors)
	}
	if e := catalogEntry(t, inv, Skills, "same"); e.Provenance != "repo" {
		t.Fatal(e)
	}
	if e := catalogEntry(t, inv, Avatars, "avatar"); e.Provenance != "user" {
		t.Fatal(e)
	}
	if e := catalogEntry(t, inv, Shaders, "old-scene"); e.Provenance != "legacy" {
		t.Fatal(e)
	}
	if e := catalogEntry(t, inv, Extensions, "old-ext"); e.Consented {
		t.Fatal(e)
	}
	if e := catalogEntry(t, inv, Skills, "built"); e.Provenance != "bundled" {
		t.Fatal(e)
	}
	catalogEntry(t, inv, Skills, "legacy")
	catalogEntry(t, inv, Skills, "older")
	catalogEntry(t, inv, Agents, "reviewer")
	if len(inv.ImportCandidates) != 3 {
		t.Fatalf("candidates: %+v", inv.ImportCandidates)
	}
	for _, e := range inv.ImportCandidates {
		if e.Provenance != "repo" || !e.ImportCandidate || e.Consented {
			t.Fatal(e)
		}
	}
	if len(inv.Conflicts) < 4 {
		t.Fatalf("conflicts: %+v", inv.Conflicts)
	}
	global := catalogSnapshot(t, r, "")
	if e := catalogEntry(t, global, Skills, "same"); e.Provenance != "user" {
		t.Fatal(e)
	}
	if len(global.ImportCandidates) != 0 {
		t.Fatal(global)
	}
	for _, e := range global.Entries {
		if e.ID == "no-marker" {
			t.Fatal("unmarked scenery accepted")
		}
	}
}

func TestCatalogCompositeKeepsDeclarativeEntriesUnblocked(t *testing.T) {
	r, root, _, _ := catalogFixture(t)
	writeBundleFile(t, root, ".werkschaft/prompt/helper.md", "body")
	writeBundleFile(t, root, ".werkschaft/definitions/server.json", `{"transport":"http","url":"https://example.test"}`)
	writeBundleFile(t, root, ".werkschaft/ws-package.json", `{"schema":"ws-package/v1","id":"mixed","version":"1","contributions":{"agents":["prompt/helper.md"],"mcp":["definitions/server.json"]}}`)
	inv := catalogSnapshot(t, r, root)
	if len(inv.Errors) != 0 {
		t.Fatal(inv.Errors)
	}
	e := catalogEntry(t, inv, Agents, "helper")
	if e.Tier != Declarative || e.Refusal != "" || e.Bundle != "mixed" {
		t.Fatal(e)
	}
	e = catalogEntry(t, inv, MCP, "server")
	if e.Tier != Executable || e.Consented || e.Hash == "" {
		t.Fatal(e)
	}
	if _, err := r.PrepareLaunch(root, MCP, "server"); err == nil {
		t.Fatal("unconsented launch")
	}
	if err := r.Grant(root, MCP, "server", e.Hash, false); err == nil {
		t.Fatal("implicit grant")
	}
	if err := r.Grant(root, MCP, "server", e.Hash, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PrepareLaunch(root, MCP, "server"); err != nil {
		t.Fatal(err)
	}
}

func TestCatalogSnapshotsRefreshDropAndIsolation(t *testing.T) {
	r, root, home, _ := catalogFixture(t)
	root2 := makeBundleDir(t, filepath.Dir(root), "repo-two")
	file := writeBundleFile(t, root, ".werkschaft/agents/helper.md", "one")
	inv := catalogSnapshot(t, r, root)
	inv.Entries[0].ID = "mutated"
	// Rename both roots away: a warm snapshot must not stat or walk either.
	movedRoot := root + "-moved"
	movedHome := home + "-moved"
	if err := os.Rename(root, movedRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(home, movedHome); err != nil {
		t.Fatal(err)
	}
	cached := catalogSnapshot(t, r, root)
	if catalogEntry(t, cached, Agents, "helper").ID != "helper" {
		t.Fatal(cached)
	}
	if err := os.Rename(movedRoot, root); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(movedHome, home); err != nil {
		t.Fatal(err)
	}
	writeBundleFile(t, root, ".werkschaft/agents/new.md", "new")
	if len(catalogSnapshot(t, r, root).Entries) != 1 {
		t.Fatal("uncached scan")
	}
	if err := r.Refresh(); err != nil {
		t.Fatal(err)
	}
	if len(catalogSnapshot(t, r, root).Entries) != 2 {
		t.Fatal("refresh lost edit")
	}
	if len(catalogSnapshot(t, r, root2).Entries) != 0 {
		t.Fatal("root leak")
	}
	if r.RootCount() != 2 {
		t.Fatal(r.RootCount())
	}
	if err := r.SetLiveRoots([]string{root2}); err != nil {
		t.Fatal(err)
	}
	if r.RootCount() != 1 {
		t.Fatal("snapshot not dropped")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if len(catalogSnapshot(t, r, root).Entries) != 1 {
		t.Fatal("released root kept old snapshot")
	}
	if err := r.SetLiveRoots(nil); err != nil {
		t.Fatal(err)
	}
	if r.RootCount() != 0 {
		t.Fatal(r.RootCount())
	}
}

func TestCatalogSymlinkContainmentAndLaunchRecheck(t *testing.T) {
	r, root, _, _ := catalogFixture(t)
	outside := makeBundleDir(t, filepath.Dir(root), "outside")
	writeBundleFile(t, outside, "bad.md", "escape")
	makeBundleDir(t, root, ".werkschaft/agents")
	mustSymlink(t, filepath.Join(outside, "bad.md"), filepath.Join(root, ".werkschaft/agents/bad.md"))
	inv := catalogSnapshot(t, r, root)
	if len(inv.Entries) != 0 || len(inv.Errors) == 0 {
		t.Fatal(inv)
	}
	p := writeBundleFile(t, root, ".werkschaft/mcp/remote.json", `{"transport":"http","url":"https://example.test"}`)
	if err := r.Refresh(); err != nil {
		t.Fatal(err)
	}
	e := catalogEntry(t, catalogSnapshot(t, r, root), MCP, "remote")
	if err := r.Grant(root, MCP, "remote", e.Hash, true); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	target := writeBundleFile(t, outside, "remote.json", string(raw))
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, target, p)
	status, err := r.Status(root)
	if err != nil {
		t.Fatal(err)
	}
	refused := catalogEntry(t, status, MCP, "remote")
	if refused.Refusal == "" || refused.Consented {
		t.Fatal(refused)
	}
	if _, err := r.PrepareLaunch(root, MCP, "remote"); err == nil || err.Error() != refused.Refusal {
		t.Fatalf("launch error %v, listing %s", err, refused.Refusal)
	}
	if err := r.Grant(root, MCP, "remote", e.Hash, true); err == nil || err.Error() != refused.Refusal {
		t.Fatalf("grant error %v", err)
	}
}

func TestCatalogLinkedWorktreesShareMultipleHashes(t *testing.T) {
	r, root, _, config := catalogFixture(t)
	common := makeBundleDir(t, filepath.Dir(root), "common-git")
	linked := makeBundleDir(t, filepath.Dir(root), "linked")
	for _, p := range []string{root, linked} {
		admin := makeBundleDir(t, common, filepath.Base(p))
		writeBundleFile(t, admin, "commondir", "..\n")
		writeBundleFile(t, p, ".git", "gitdir: "+admin+"\n")
	}
	one := `{"transport":"http","url":"https://one.test","headers":{"a":"b"},"env":{"K":"v"}}`
	two := `{"transport":"http","url":"https://two.test","headers":{"a":"b"},"env":{"K":"v"}}`
	writeBundleFile(t, root, ".werkschaft/mcp/shared.json", one)
	writeBundleFile(t, linked, ".werkschaft/mcp/shared.json", one)
	e := catalogEntry(t, catalogSnapshot(t, r, root), MCP, "shared")
	if err := r.Grant(root, MCP, "shared", e.Hash, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PrepareLaunch(linked, MCP, "shared"); err != nil {
		t.Fatal("linked root lost consent:", err)
	}
	writeBundleFile(t, linked, ".werkschaft/mcp/shared.json", two)
	if _, err := r.PrepareLaunch(linked, MCP, "shared"); err == nil {
		t.Fatal("changed URL launched")
	}
	status, err := r.Status(linked)
	if err != nil {
		t.Fatal(err)
	}
	second := catalogEntry(t, status, MCP, "shared")
	if err := r.Grant(linked, MCP, "shared", second.Hash, true); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{root, linked} {
		if _, err := r.PrepareLaunch(p, MCP, "shared"); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Revoke(root, MCP, "shared", e.Hash, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PrepareLaunch(root, MCP, "shared"); err == nil {
		t.Fatal("revoked hash launched")
	}
	if _, err := r.PrepareLaunch(linked, MCP, "shared"); err != nil {
		t.Fatal("sibling hash was revoked:", err)
	}
	reopened := New(Options{ConfigDir: config, NeutralDir: r.opts.NeutralDir})
	if _, err := reopened.PrepareLaunch(linked, MCP, "shared"); err != nil {
		t.Fatal(err)
	}
	// A separate repository must never inherit that consent.
	other := makeBundleDir(t, filepath.Dir(root), "other")
	writeBundleFile(t, other, ".werkschaft/mcp/shared.json", two)
	if _, err := r.PrepareLaunch(other, MCP, "shared"); err == nil {
		t.Fatal("cross-repository consent")
	}
}

func TestCatalogConcurrentSnapshotsAndRefresh(t *testing.T) {
	r, root, _, _ := catalogFixture(t)
	writeBundleFile(t, root, ".werkschaft/agents/helper.md", "body")
	catalogSnapshot(t, r, root)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if _, err := r.Snapshot(root); err != nil {
					t.Error(err)
				}
				if err := r.Refresh(); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
}

func TestCatalogWholeDeclarationDrift(t *testing.T) {
	for _, field := range []string{"url", "headers", "env", "future"} {
		t.Run(field, func(t *testing.T) {
			r, root, _, _ := catalogFixture(t)
			declaration := map[string]any{"transport": "http", "url": "https://example.test", "headers": map[string]string{"k": "v"}, "env": map[string]string{"K": "v"}}
			raw, _ := json.Marshal(declaration)
			p := writeBundleFile(t, root, ".werkschaft/mcp/remote.json", string(raw))
			e := catalogEntry(t, catalogSnapshot(t, r, root), MCP, "remote")
			if err := r.Grant(root, MCP, "remote", e.Hash, true); err != nil {
				t.Fatal(err)
			}
			if field == "url" {
				declaration[field] = "https://changed.test"
			} else {
				declaration[field] = map[string]string{"k": "changed"}
			}
			raw, _ = json.Marshal(declaration)
			if err := os.WriteFile(p, raw, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := r.PrepareLaunch(root, MCP, "remote"); err == nil {
				t.Fatal("drift allowed")
			}
		})
	}
}

func TestCatalogDynamicLocalSourcesRespectInstalledDirectory(t *testing.T) {
	r, root, _, config := catalogFixture(t)
	local := makeBundleDir(t, filepath.Dir(root), "development-tree")
	writeBundleFile(t, local, "ws-extension.json", `{"id":"shared","runtime":"exec","command":["host-tool"]}`)
	calls := 0
	var sources []Source
	r.opts.LegacySources = func() ([]Source, error) { calls++; return sources, nil }
	catalogSnapshot(t, r, "")
	first := calls
	sources = []Source{{Provenance: "legacy", Paths: map[Kind][]string{Extensions: {local}}}}
	catalogSnapshot(t, r, "")
	if calls != first {
		t.Fatal("callback on warm path")
	}
	if err := r.Refresh(); err != nil {
		t.Fatal(err)
	}
	inv := catalogSnapshot(t, r, "")
	if e := catalogEntry(t, inv, Extensions, "shared"); e.Path != filepath.Join(local, "ws-extension.json") {
		t.Fatal(e)
	}
	writeBundleFile(t, config, "extensions/shared/ws-extension.json", `{"id":"shared","runtime":"exec","command":["installed-tool"]}`)
	if err := r.Refresh(); err != nil {
		t.Fatal(err)
	}
	inv = catalogSnapshot(t, r, "")
	if e := catalogEntry(t, inv, Extensions, "shared"); e.Path == filepath.Join(local, "ws-extension.json") {
		t.Fatal("local shadows installed")
	}
	if len(inv.Conflicts) != 1 {
		t.Fatal(inv.Conflicts)
	}
	sources = nil
	if err := r.Refresh(); err != nil {
		t.Fatal(err)
	}
	if len(catalogSnapshot(t, r, "").Conflicts) != 0 {
		t.Fatal("unregistered path retained")
	}
}

func TestCatalogWarmInventoryFileOperationCount(t *testing.T) {
	r, root, _, _ := catalogFixture(t)
	writeBundleFile(t, root, ".werkschaft/mcp/remote.json", `{"transport":"http","url":"https://example.test"}`)
	before := wsstate.FileIOCounters()["file_io_total"]
	inv := catalogSnapshot(t, r, root)
	cold := wsstate.FileIOCounters()["file_io_total"] - before
	before = wsstate.FileIOCounters()["file_io_total"]
	for i := 0; i < 100; i++ {
		catalogSnapshot(t, r, root)
	}
	warm := wsstate.FileIOCounters()["file_io_total"] - before
	if warm != 0 {
		t.Fatalf("warm inventory touched files: %d", warm)
	}
	e := catalogEntry(t, inv, MCP, "remote")
	if err := r.Grant(root, MCP, "remote", e.Hash, true); err != nil {
		t.Fatal(err)
	}
	before = wsstate.FileIOCounters()["file_io_total"]
	if _, err := r.PrepareLaunch(root, MCP, "remote"); err != nil {
		t.Fatal(err)
	}
	launch := wsstate.FileIOCounters()["file_io_total"] - before
	t.Logf("instrumented file-operation attempts: cold inventory=%d, 100 warm inventories=%d, one fresh launch check=%d (EvalSymlinks counted as one attempt)", cold, warm, launch)
}

func TestCatalogPackBoundaryAndSymlinkRetarget(t *testing.T) {
	r, root, _, _ := catalogFixture(t)
	outside := writeBundleFile(t, root, "outside.json", `{"transport":"http","url":"https://outside.test"}`)
	one := writeBundleFile(t, root, ".werkschaft/declarations/one.json", `{"transport":"http","url":"https://one.test"}`)
	two := writeBundleFile(t, root, ".werkschaft/declarations/two.json", `{"transport":"http","url":"https://two.test"}`)
	dir := makeBundleDir(t, root, ".werkschaft/mcp")
	link := filepath.Join(dir, "server.json")
	mustSymlink(t, one, link)
	e := catalogEntry(t, catalogSnapshot(t, r, root), MCP, "server")
	if err := r.Grant(root, MCP, "server", e.Hash, true); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, two, link)
	if _, err := r.PrepareLaunch(root, MCP, "server"); err == nil {
		t.Fatal("retargeted declaration kept consent")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, outside, link)
	status, err := r.Status(root)
	if err != nil {
		t.Fatal(err)
	}
	if e := catalogEntry(t, status, MCP, "server"); e.Refusal == "" {
		t.Fatal("same-repo bundle escape accepted")
	}
	if err := r.Refresh(); err != nil {
		t.Fatal(err)
	}
	inv := catalogSnapshot(t, r, root)
	if len(inv.Entries) != 0 || len(inv.Errors) == 0 {
		t.Fatal(inv)
	}
}

func TestRepoMCPNeutralDirectorySymlinkRecheck(t *testing.T) {
	r, root, _, _ := catalogFixture(t)
	writeBundleFile(t, root, ".werkschaft/mcp/server.json", `{"transport":"stdio","command":"host-tool"}`)
	e := catalogEntry(t, catalogSnapshot(t, r, root), MCP, "server")
	if err := r.Grant(root, MCP, "server", e.Hash, true); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(r.opts.NeutralDir); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, root, r.opts.NeutralDir)
	if _, err := r.PrepareLaunch(root, MCP, "server"); err == nil {
		t.Fatal("neutral cwd retargeted inside root")
	}
}

func TestCatalogConfiguredRootAliases(t *testing.T) {
	r, root, home, config := catalogFixture(t)
	writeBundleFile(t, home, ".werkschaft/agents/helper.md", "body")
	writeBundleFile(t, home, ".werkschaft/mcp/remote.json", `{"transport":"http","url":"https://example.test"}`)
	writeBundleFile(t, config, "extensions/installed/ws-extension.json", `{"id":"installed","runtime":"exec","command":["tool"]}`)
	writeBundleFile(t, config, "companions/avatar/pack.json", "{}")
	writeBundleFile(t, config, "scenery-packs/scene/shader-pack.json", "{}")
	homeAlias := filepath.Join(filepath.Dir(home), "home-alias")
	configAlias := filepath.Join(filepath.Dir(config), "config-alias")
	mustSymlink(t, home, homeAlias)
	mustSymlink(t, config, configAlias)
	r.opts.Home = homeAlias
	r.opts.ConfigDir = configAlias
	r.receipts = NewReceiptStore(filepath.Join(configAlias, "trust-receipts.json"))
	inv := catalogSnapshot(t, r, root)
	if len(inv.Errors) != 0 {
		t.Fatal(inv.Errors)
	}
	for kind, id := range map[Kind]string{Agents: "helper", Extensions: "installed", Avatars: "avatar", Shaders: "scene"} {
		catalogEntry(t, inv, kind, id)
	}
	e := catalogEntry(t, inv, MCP, "remote")
	if err := r.Grant(root, MCP, "remote", e.Hash, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PrepareLaunch(root, MCP, "remote"); err != nil {
		t.Fatal(err)
	}
	local := makeBundleDir(t, home, "development")
	writeBundleFile(t, local, "ws-extension.json", `{"id":"local","runtime":"exec","command":["tool"]}`)
	r.opts.Legacy = []Source{{Provenance: "legacy", Paths: map[Kind][]string{Extensions: {filepath.Join(homeAlias, "development")}}}}
	if err := r.Refresh(); err != nil {
		t.Fatal(err)
	}
	inv = catalogSnapshot(t, r, root)
	if len(inv.Errors) != 0 {
		t.Fatal(inv.Errors)
	}
	catalogEntry(t, inv, Extensions, "local")
}
