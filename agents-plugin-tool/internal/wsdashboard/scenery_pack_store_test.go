package wsdashboard

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func sceneryTestFiles(t *testing.T, id, marker string) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	for _, name := range []string{sceneryPackManifestName, "main.glsl"} {
		raw, err := os.ReadFile(filepath.Join("testdata", "shader-pack", "valid", "minimal", name))
		if err != nil {
			t.Fatal(err)
		}
		if name == sceneryPackManifestName {
			raw = []byte(strings.ReplaceAll(string(raw), `"sample"`, fmt.Sprintf("%q", id)))
		}
		if name == "main.glsl" {
			raw = append(raw, []byte("\n// "+marker)...)
		}
		files[name] = &fstest.MapFile{Data: raw, Mode: 0600}
	}
	return files
}

func sceneryTestOfficial(t *testing.T, id, marker string) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{".keep": &fstest.MapFile{Data: []byte{}}}
	for name, file := range sceneryTestFiles(t, id, marker) {
		files[id+"/"+name] = file
	}
	return files
}

func sceneryTestWrite(t *testing.T, dir string, files fstest.MapFS) {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, file := range files {
		if err := os.WriteFile(filepath.Join(dir, name), file.Data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func sceneryTestHasError(snapshot *scenerySnapshot, layer, code string) bool {
	for _, err := range snapshot.catalog.Errors {
		if err.Layer == layer && err.Code == code {
			return true
		}
	}
	return false
}

func TestSceneryPackOfficialEmbed(t *testing.T) {
	if _, err := sceneryOfficialFS.ReadFile("assets/scenery-packs/official/.keep"); err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{ConfigHome: t.TempDir()}
	embedded := new(SceneryPackStore).snapshot(opts)
	if len(embedded.catalog.Errors) != 0 || embedded.catalog.Packs == nil {
		t.Fatalf("embedded catalog: %+v", embedded.catalog)
	}
	// Official directory names are bundle organization; only Installed
	// directory names must equal the manifest id.
	fixture := sceneryTestOfficial(t, "sample", "official")
	aliased := fstest.MapFS{}
	for name, file := range fixture {
		aliased[strings.Replace(name, "sample/", "bundle-folder/", 1)] = file
	}
	s := newSceneryPackStore(aliased, nil)
	cat := s.snapshot(opts).catalog
	if len(cat.Packs) != 1 || cat.Packs[0].Layer != "official" || len(cat.Errors) != 0 {
		t.Fatalf("official: %+v", cat)
	}
	entry := cat.Packs[0]
	if !reflect.DeepEqual(entry.Files, []string{"main.glsl", "shader-pack.json"}) || len(entry.Rev) != 16 {
		t.Fatalf("entry: %+v", entry)
	}
	raw, _ := json.Marshal(cat)
	if strings.Contains(string(raw), ":null") {
		t.Fatalf("null catalog array: %s", raw)
	}
}

func TestSceneryPackLayersAndFallback(t *testing.T) {
	home := t.TempDir()
	opts := wsconfig.Options{ConfigHome: home}
	sceneryTestWrite(t, filepath.Join(home, "scenery-packs", "sample"), sceneryTestFiles(t, "sample", "installed"))
	first, second := t.TempDir(), t.TempDir()
	sceneryTestWrite(t, first, sceneryTestFiles(t, "sample", "first dev"))
	sceneryTestWrite(t, second, sceneryTestFiles(t, "sample", "second dev"))
	folders := []string{first, second}
	store := newSceneryPackStore(sceneryTestOfficial(t, "sample", "official"), func() []string { return append([]string(nil), folders...) })
	initial := store.snapshot(opts)
	winner := initial.byID["sample"]
	if winner == nil || winner.entry.Layer != "dev" || !strings.Contains(string(winner.files["main.glsl"]), "first dev") ||
		!reflect.DeepEqual(winner.entry.Shadows, []string{"installed", "official"}) || !sceneryTestHasError(initial, "dev", "duplicate_id") {
		t.Fatalf("layers: %+v errors=%+v", initial.catalog.Packs, initial.catalog.Errors)
	}
	// An incremental invalid edit retains last-good bytes and exposes the error.
	if err := os.WriteFile(filepath.Join(first, sceneryPackManifestName), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	broken := store.rebuildDev(opts, first)
	if broken.byID["sample"].entry.Rev != winner.entry.Rev || !sceneryTestHasError(broken, "dev", "json") {
		t.Fatalf("last valid revision lost: %+v", broken.catalog)
	}
	// Explicit reload retains the same last-good Dev bytes as incremental edits.
	folders = []string{first}
	fallback := store.reload(opts)
	if fallback.byID["sample"].entry.Layer != "dev" || fallback.byID["sample"].entry.Rev != winner.entry.Rev || !reflect.DeepEqual(fallback.byID["sample"].entry.Shadows, []string{"installed", "official"}) ||
		!sceneryTestHasError(fallback, "dev", "json") {
		t.Fatalf("fallback: %+v", fallback.catalog)
	}
	fresh := newSceneryPackStore(sceneryTestOfficial(t, "sample", "official"), func() []string { return []string{first} })
	if cold := fresh.snapshot(opts); cold.byID["sample"].entry.Layer != "installed" {
		t.Fatalf("cold invalid Dev did not fall through: %+v", cold.catalog)
	}
	// Invalid Installed never suppresses a valid Official pack.
	if err := os.WriteFile(filepath.Join(home, "scenery-packs", "sample", sceneryPackManifestName), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	folders = nil
	official := store.reload(opts)
	if official.byID["sample"].entry.Layer != "official" || !sceneryTestHasError(official, "installed", "json") {
		t.Fatalf("official fallback: %+v", official.catalog)
	}
	// Existing snapshots retain their original shadows and bytes after swaps.
	if !reflect.DeepEqual(winner.entry.Shadows, []string{"installed", "official"}) || initial.catalog.DevFolders != 2 {
		t.Fatal("mutated old snapshot")
	}
}

func TestSceneryPackInstalledIDAndCount(t *testing.T) {
	home := t.TempDir()
	opts := wsconfig.Options{ConfigHome: home}
	sceneryTestWrite(t, filepath.Join(home, "scenery-packs", "mismatch"), sceneryTestFiles(t, "other", ""))
	for i := 0; i < 32; i++ {
		id := fmt.Sprintf("p%02d", i)
		sceneryTestWrite(t, filepath.Join(home, "scenery-packs", id), sceneryTestFiles(t, id, ""))
	}
	snap := newSceneryPackStore(fstest.MapFS{}, nil).snapshot(opts)
	if !sceneryTestHasError(snap, "installed", "id") || !sceneryTestHasError(snap, "installed", "pack_count") || len(snap.catalog.Packs) != 31 {
		t.Fatalf("installed bounds: %+v", snap.catalog)
	}
}

func TestSceneryPackIncrementalRebuildAndNotifications(t *testing.T) {
	home := t.TempDir()
	opts := wsconfig.Options{ConfigHome: home}
	installed := filepath.Join(home, "scenery-packs", "sample")
	sceneryTestWrite(t, installed, sceneryTestFiles(t, "sample", "installed"))
	first, second := t.TempDir(), t.TempDir()
	sceneryTestWrite(t, first, sceneryTestFiles(t, "sample", "dev"))
	sceneryTestWrite(t, second, sceneryTestFiles(t, "other", "other"))
	store := newSceneryPackStore(sceneryTestOfficial(t, "sample", "official"), func() []string { return []string{first, second} })
	notifications := 0
	store.onCatalogChange = func(old, current *scenerySnapshot) {
		if store.active.Load() != current {
			t.Fatal("notification before publication")
		}
		notifications++
	}
	before := store.snapshot(opts)
	if notifications != 1 {
		t.Fatal("missing first catalog notification")
	}
	// Rebuilding unchanged content performs no catalog notification.
	store.rebuildDev(opts, first)
	if notifications != 1 {
		t.Fatal("unchanged rebuild notified")
	}
	var opened []string
	store.open = func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
		if parent == nil {
			opened = append(opened, name)
		}
		return openCompanionPackEntry(parent, name, directory)
	}
	if err := os.WriteFile(filepath.Join(first, "main.glsl"), []byte("// changed"), 0600); err != nil {
		t.Fatal(err)
	}
	after := store.rebuildDev(opts, first)
	if !reflect.DeepEqual(opened, []string{first}) || before.byID["other"] == nil || after.dev[1].pack != before.dev[1].pack {
		t.Fatalf("unrelated layer rescanned: %v", opened)
	}
	if notifications != 2 || after.catalog.Rev == before.catalog.Rev || after.byID["sample"].entry.Rev == before.byID["sample"].entry.Rev {
		t.Fatal("revision change missing")
	}
	if got := store.rebuildDev(opts, t.TempDir()); got != after {
		t.Fatal("unregistered folder rebuilt")
	}
}

type sceneryTestFile struct {
	fs.File
	name    string
	entries []fs.DirEntry
}

func (f *sceneryTestFile) Name() string { return f.name }
func (f *sceneryTestFile) Fd() uintptr  { return 0 }
func (f *sceneryTestFile) ReadDir(n int) ([]fs.DirEntry, error) {
	if f.entries != nil {
		return f.entries, nil
	}
	return f.File.(fs.ReadDirFile).ReadDir(n)
}

type sceneryTestEntry struct {
	name string
	mode fs.FileMode
}

func (e sceneryTestEntry) Name() string               { return e.name }
func (e sceneryTestEntry) IsDir() bool                { return e.mode.IsDir() }
func (e sceneryTestEntry) Type() fs.FileMode          { return e.mode.Type() }
func (e sceneryTestEntry) Info() (fs.FileInfo, error) { return nil, fs.ErrInvalid }

func sceneryTestOpen(files fstest.MapFS, entries []fs.DirEntry, opened *[]string) companionPackOpen {
	return func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
		key := "."
		if parent != nil {
			key = path.Join(parent.Name(), name)
		}
		if opened != nil {
			*opened = append(*opened, key)
		}
		f, err := files.Open(key)
		if err != nil {
			return nil, err
		}
		result := &sceneryTestFile{File: f, name: key}
		if key == "sample" {
			result.entries = entries
		}
		return result, nil
	}
}

func TestSceneryPackInjectedUnsafeEntries(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		mode       fs.FileMode
	}{
		{"link.glsl", "symlink", fs.ModeSymlink},
		{"pipe.glsl", "irregular", fs.ModeNamedPipe},
		{"odd.glsl", "irregular", fs.ModeIrregular},
		{"nested", "irregular", fs.ModeDir},
		{"..", "file_name", 0},
		{"../escape.glsl", "file_name", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := sceneryTestOfficial(t, "sample", "")
			var opened []string
			store := newSceneryPackStore(fstest.MapFS{}, nil)
			store.open = sceneryTestOpen(files, []fs.DirEntry{sceneryTestEntry{tc.name, tc.mode}}, &opened)
			snap := store.snapshot(wsconfig.Options{ConfigHome: t.TempDir()})
			if !sceneryTestHasError(snap, "installed", tc.code) || len(snap.catalog.Packs) != 0 {
				t.Fatalf("unsafe accepted: %+v", snap.catalog)
			}
			if !reflect.DeepEqual(opened, []string{".", "sample"}) {
				t.Fatalf("unsafe child opened: %v", opened)
			}
		})
	}
}

func TestSceneryPackInjectedByteAndFileLimits(t *testing.T) {
	for _, kind := range []string{"file_size", "file_count", "pack_size"} {
		t.Run(kind, func(t *testing.T) {
			files := sceneryTestOfficial(t, "sample", "")
			switch kind {
			case "file_size":
				files["sample/main.glsl"] = &fstest.MapFile{Data: make([]byte, sceneryPackGlslCap+1)}
			case "file_count":
				for i := 0; i < 63; i++ {
					files[fmt.Sprintf("sample/x%02d.glsl", i)] = &fstest.MapFile{Data: []byte{}}
				}
			case "pack_size":
				for i := 0; i < 5; i++ {
					files[fmt.Sprintf("sample/x%d.png", i)] = &fstest.MapFile{Data: make([]byte, sceneryPackImageCap)}
				}
			}
			store := newSceneryPackStore(fstest.MapFS{}, nil)
			store.open = sceneryTestOpen(files, nil, nil)
			snap := store.snapshot(wsconfig.Options{ConfigHome: t.TempDir()})
			if !sceneryTestHasError(snap, "installed", kind) || len(snap.catalog.Packs) != 0 {
				t.Fatalf("limit: %+v", snap.catalog)
			}
		})
	}
}

func TestSceneryPackConcurrentFirstUse(t *testing.T) {
	home := t.TempDir()
	sceneryTestWrite(t, filepath.Join(home, "scenery-packs", "sample"), sceneryTestFiles(t, "sample", ""))
	store := new(SceneryPackStore)
	count := 0
	store.trace = func(op string) {
		if op == "open" {
			count++
		}
	}
	opts := wsconfig.Options{ConfigHome: home}
	var wg sync.WaitGroup
	snapshots := make([]*scenerySnapshot, 16)
	for i := range snapshots {
		wg.Add(1)
		go func(i int) { defer wg.Done(); snapshots[i] = store.snapshot(opts) }(i)
	}
	wg.Wait()
	for _, snap := range snapshots {
		if snap != snapshots[0] {
			t.Fatal("first-use scans not serialized")
		}
	}
	if count != 4 {
		t.Fatalf("first-use opens=%d, want root+pack+2 files", count)
	}
	t.Logf("cold scan opens=%d; warm snapshot accesses=16, additional opens=0", count)
}
