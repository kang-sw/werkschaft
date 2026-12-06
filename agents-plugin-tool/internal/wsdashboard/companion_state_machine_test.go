package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

const companionSMTestScript = "export function onEvent(event, ctx) { return null; }\nexport function tick(dtMs, ctx) { return null; }\n"

func companionSMManifestExtra(name string) string {
	return `,"stateMachine":"` + name + `"`
}

func TestCompanionStateMachineManifestField(t *testing.T) {
	cases := []struct {
		raw string
		ok  bool
	}{
		{`"state-machine.js"`, true}, {`"brain_v2.js"`, true},
		{`"dir/a.js"`, false}, {`"dir\\a.js"`, false}, {`"../a.js"`, false}, {`"a..b.js"`, false},
		{`".hidden.js"`, false}, {`"a.mjs"`, false}, {`"a.js.txt"`, false}, {`"con.js"`, false},
		{`""`, true}, {`5`, false}, {`null`, false}, {`"` + strings.Repeat("a", 129) + `.js"`, false},
	}
	for _, tc := range cases {
		m, files, err := validateCompanionManifest(companionTestVRMManifest("one", "model.vrm", `,"stateMachine":`+tc.raw), "one")
		if (err == nil) != tc.ok {
			t.Errorf("stateMachine %s: err %v, want ok=%t", tc.raw, err, tc.ok)
			continue
		}
		if tc.ok {
			var want string
			_ = json.Unmarshal([]byte(tc.raw), &want)
			if m.StateMachine != want {
				t.Errorf("stateMachine %s parsed as %q", tc.raw, m.StateMachine)
			}
			// The script is never a validator file, so a missing one cannot
			// fail the pack.
			for _, name := range files {
				if strings.HasSuffix(name, ".js") {
					t.Errorf("stateMachine %s listed as a validator file: %v", tc.raw, files)
				}
			}
		} else if !strings.Contains(err.Error(), "stateMachine") {
			t.Errorf("stateMachine %s refused for another rule: %v", tc.raw, err)
		}
	}
}

func TestCompanionStateMachineLoadDiagnostics(t *testing.T) {
	home := t.TempDir()
	exact := bytes.Repeat([]byte("/"), companionStateMachineCap)
	packs := map[string][]byte{
		"exact":    exact,
		"big":      append(bytes.Clone(exact), '/'),
		"nul-byte": []byte("export const a = 1;\x00"),
		"badutf":   []byte("export const a = '\xff';"),
		"missing":  nil,
	}
	for id, script := range packs {
		var extra map[string][]byte
		if script != nil {
			extra = map[string][]byte{companionStateMachineFile: script}
		}
		companionTestVRMPack(t, home, id, companionTestVRMManifest(id, "model.vrm", companionSMManifestExtra(companionStateMachineFile)), syntheticVRM1GLB(), extra)
	}
	companionTestVRMPack(t, home, "plain", companionTestVRMManifest("plain", "model.vrm", ""), syntheticVRM1GLB(), nil)
	if runtime.GOOS != "windows" {
		dir := companionTestVRMPack(t, home, "link", companionTestVRMManifest("link", "model.vrm", companionSMManifestExtra(companionStateMachineFile)), syntheticVRM1GLB(), nil)
		target := filepath.Join(t.TempDir(), "outside.js")
		if err := os.WriteFile(target, []byte(companionSMTestScript), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, companionStateMachineFile)); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := (&CompanionPackStore{}).reload(wsconfig.Options{ConfigHome: home})
	if len(snapshot.errors) != 0 {
		t.Fatalf("a script diagnostic refused a pack: %+v", snapshot.errors)
	}
	wantErr := map[string]string{"big": "limit", "nul-byte": "NUL", "badutf": "UTF-8", "link": "plain files"}
	for id, want := range wantErr {
		pack := snapshot.byID[id]
		if id == "link" && runtime.GOOS == "windows" {
			continue
		}
		if pack == nil {
			t.Fatalf("%s not loaded", id)
		}
		sm := pack.info.StateMachine
		if sm == nil || sm.Missing || !strings.Contains(sm.Error, want) || sm.Bytes != 0 {
			t.Errorf("%s diagnostic %+v, want error containing %q", id, sm, want)
		}
		if _, served := pack.assets[companionStateMachineFile]; served {
			t.Errorf("%s: a rejected script is served", id)
		}
	}
	if sm := snapshot.byID["exact"].info.StateMachine; sm == nil || !sm.usable() || sm.Bytes != companionStateMachineCap ||
		!bytes.Equal(snapshot.byID["exact"].assets[companionStateMachineFile], exact) {
		t.Fatalf("64 KiB script: %+v", sm)
	}
	missing := snapshot.byID["missing"]
	if sm := missing.info.StateMachine; sm == nil || !sm.Missing || sm.Error != "" {
		t.Fatalf("missing script (older-binary fork) diagnostic: %+v", sm)
	}
	raw, _ := json.Marshal(missing.info)
	if !strings.Contains(string(raw), `"stateMachine":{"path":"state-machine.js","bytes":0,"missing":true}`) {
		t.Fatalf("missing script info JSON: %s", raw)
	}
	plain := snapshot.byID["plain"]
	if raw, _ := json.Marshal(plain.info); plain.info.StateMachine == nil || !plain.info.StateMachine.Inherited || !plain.info.StateMachine.usable() {
		t.Fatalf("script-less pack info: %s", raw)
	}
}

func TestCompanionStateMachineRevision(t *testing.T) {
	home := t.TempDir()
	opts := wsconfig.Options{ConfigHome: home}
	plainManifest := companionTestVRMManifest("plain", "model.vrm", "")
	companionTestVRMPack(t, home, "plain", plainManifest, syntheticVRM1GLB(), nil)
	dir := companionTestVRMPack(t, home, "script", companionTestVRMManifest("script", "model.vrm", companionSMManifestExtra(companionStateMachineFile)),
		syntheticVRM1GLB(), map[string][]byte{companionStateMachineFile: []byte(companionSMTestScript)})
	store := &CompanionPackStore{}
	snapshot := store.reload(opts)

	// Every VRM revision covers the base as well as local bytes.
	h := sha256.New()
	hashCompanionPart(h, plainManifest)
	hashCompanionPart(h, []byte(companionBase().baseDigest))
	hashCompanionPart(h, []byte("model.vrm"))
	hashCompanionPart(h, syntheticVRM1GLB())
	if want := hex.EncodeToString(h.Sum(nil)[:16]); snapshot.byID["plain"].info.Rev != want {
		t.Fatalf("script-less revision changed: %s want %s", snapshot.byID["plain"].info.Rev, want)
	}
	first := snapshot.byID["script"].info.Rev
	if err := os.WriteFile(filepath.Join(dir, companionStateMachineFile), []byte(companionSMTestScript+"// edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := store.reload(opts).byID["script"].info.Rev
	if second == first {
		t.Fatal("script edit did not change the revision")
	}
	if err := os.WriteFile(filepath.Join(dir, companionStateMachineFile), []byte(companionSMTestScript), 0o600); err != nil {
		t.Fatal(err)
	}
	if again := store.reload(opts).byID["script"].info.Rev; again != first {
		t.Fatalf("revision is not a pure function of the bytes: %s vs %s", again, first)
	}
}

func companionSMBundle(manifestExtra string, files ...companionZipEntry) []companionZipEntry {
	entries := []companionZipEntry{
		{name: "marketplace.json", data: companionTestMarket(companionTestEntry("alpha", "packs/alpha"))},
		{name: "packs/alpha/pack.json", data: companionTestManifest("alpha", "model.vrm", manifestExtra)},
		{name: "packs/alpha/model.vrm", data: syntheticVRM1GLB()},
	}
	return append(entries, files...)
}

func companionSMInstall(t *testing.T, store *CompanionPackStore, home string, entries []companionZipEntry, kind string) (companionInstallResult, string) {
	t.Helper()
	archive, err := openCompanionArchive(companionTestZip(t, entries...), newCompanionInflate())
	if err != nil {
		t.Fatal(err)
	}
	market, err := archive.marketplace()
	if err != nil {
		t.Fatal(err)
	}
	origin := companionInstallOrigin{Source: "https://example.invalid/packs.zip", Kind: kind, ArchiveSHA256: strings.Repeat("ab", 32)}
	result, err := store.install(wsconfig.Options{ConfigHome: home}, companionInstallPlan{archive: archive, market: market, origin: origin}, nil, false)
	if err != nil {
		return result, err.Error()
	}
	if item := companionListed(result, "alpha"); item == nil || item.Error != nil {
		if item != nil {
			return result, item.Error.Message
		}
		return result, "alpha not listed"
	}
	return result, ""
}

func TestCompanionStateMachineArchiveBoundary(t *testing.T) {
	script := companionZipEntry{name: "packs/alpha/state-machine.js", data: []byte(companionSMTestScript)}
	ref := companionSMManifestExtra(companionStateMachineFile)
	cases := []struct {
		name    string
		entries []companionZipEntry
		want    string
	}{
		{"unreferenced script", companionSMBundle("", script), "not referenced"},
		{"second js beside the referenced one", companionSMBundle(ref, script, companionZipEntry{name: "packs/alpha/extra.js", data: []byte("1")}), "not referenced"},
		{"referenced script missing", companionSMBundle(ref), "file is missing"},
		{"script over 64 KiB", companionSMBundle(ref, companionZipEntry{name: script.name, data: bytes.Repeat([]byte("/"), companionStateMachineCap+1), store: true}), "limit"},
		{"script with NUL", companionSMBundle(ref, companionZipEntry{name: script.name, data: []byte("a\x00")}), "NUL"},
		{"script not UTF-8", companionSMBundle(ref, companionZipEntry{name: script.name, data: []byte("a\xff")}), "UTF-8"},
		{"nested script", companionSMBundle(`,"stateMachine":"lib.js"`, companionZipEntry{name: "packs/alpha/lib/lib.js", data: []byte("1")}), "nested directories"},
		{"non-flat script name", companionSMBundle("", companionZipEntry{name: "packs/alpha/my script.js", data: []byte("1")}), "only pack.json"},
		{"path in stateMachine", companionSMBundle(`,"stateMachine":"lib/a.js"`), "stateMachine must be"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			_, msg := companionSMInstall(t, &CompanionPackStore{}, home, tc.entries, "zip")
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("rejected for %q, want %q", msg, tc.want)
			}
			if _, err := os.Stat(filepath.Join(home, "companions", "alpha")); !os.IsNotExist(err) {
				t.Fatalf("a rejected archive installed the pack: %v", err)
			}
		})
	}
	t.Run("referenced script admitted", func(t *testing.T) {
		home := t.TempDir()
		store := &CompanionPackStore{}
		if _, msg := companionSMInstall(t, store, home, companionSMBundle(ref, script), "zip"); msg != "" {
			t.Fatal(msg)
		}
		got, err := os.ReadFile(filepath.Join(home, "companions", "alpha", companionStateMachineFile))
		if err != nil || string(got) != companionSMTestScript {
			t.Fatalf("installed script %q %v", got, err)
		}
		pack := store.snapshot(wsconfig.Options{ConfigHome: home}).byID["alpha"]
		if sm := pack.info.StateMachine; sm == nil || !sm.usable() || sm.Bytes != len(companionSMTestScript) {
			t.Fatalf("installed pack info %+v", sm)
		}
	})
}

func TestCompanionStateMachineInstallGuardScopedToLocal(t *testing.T) {
	script := func(body string) companionZipEntry {
		return companionZipEntry{name: "packs/alpha/state-machine.js", data: []byte(body)}
	}
	ref := companionSMManifestExtra(companionStateMachineFile)
	diskScript := func(t *testing.T, home string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(home, "companions", "alpha", companionStateMachineFile))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	t.Run("upstream update ships a script", func(t *testing.T) {
		home := t.TempDir()
		store := &CompanionPackStore{}
		if _, msg := companionSMInstall(t, store, home, companionSMBundle(ref, script("// v1\n")), "zip"); msg != "" {
			t.Fatal(msg)
		}
		if _, msg := companionSMInstall(t, store, home, companionSMBundle(ref, script("// v2\n")), "git"); msg != "" {
			t.Fatalf("upstream update with state-machine.js refused: %s", msg)
		}
		if got := diskScript(t, home); got != "// v2\n" {
			t.Fatalf("upstream script not updated: %q", got)
		}
	})

	t.Run("local pack declaring a script", func(t *testing.T) {
		home := t.TempDir()
		store := &CompanionPackStore{}
		if _, msg := companionSMInstall(t, store, home, companionSMBundle(ref, script("// mine\n")), "local"); msg != "" {
			t.Fatal(msg)
		}
		if _, msg := companionSMInstall(t, store, home, companionSMBundle(ref, script("// theirs\n")), "zip"); !strings.Contains(msg, "Studio-authored") {
			t.Fatalf("local script pack replaced: %q", msg)
		}
		if got := diskScript(t, home); got != "// mine\n" {
			t.Fatalf("local script overwritten: %q", got)
		}
	})

	t.Run("swapIn sees a script written after the scan", func(t *testing.T) {
		home := t.TempDir()
		store := &CompanionPackStore{}
		if _, msg := companionSMInstall(t, store, home, companionSMBundle(""), "local"); msg != "" {
			t.Fatal(msg)
		}
		// The snapshot does not know this file; only swapIn's disk check does.
		companionTestWriteFile(t, filepath.Join(home, "companions", "alpha"), companionStateMachineFile, []byte("// draft\n"))
		if _, msg := companionSMInstall(t, store, home, companionSMBundle(""), "local"); !strings.Contains(msg, "Studio-authored") {
			t.Fatalf("local disk script replaced: %q", msg)
		}
		if got := diskScript(t, home); got != "// draft\n" {
			t.Fatalf("local disk script lost: %q", got)
		}
	})
}

func TestCompanionStateMachineForkCopiesScriptAndProps(t *testing.T) {
	cases := []struct {
		name, extra, wantProps string
		script                 bool
	}{
		{"script adds props", companionSMManifestExtra(companionStateMachineFile), `"props": []`, true},
		{"existing props kept", companionSMManifestExtra(companionStateMachineFile) + `,"props":["keep"]`, `"props": ["keep"]`, true},
		{"script-less fork unchanged", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCompanionClipFixture(t, tc.extra)
			if tc.script {
				companionTestWriteFile(t, f.dir, companionStateMachineFile, []byte(companionSMTestScript))
			}
			_ = f.rev(t)
			w := f.author("POST", companionPacksRoute+"/studio/fork-local", "", nil)
			if w.Code != 200 {
				t.Fatalf("fork %d %s", w.Code, w.Body)
			}
			fork := companionRouteDecode[companionForkResult](t, w)
			manifest, err := os.ReadFile(filepath.Join(fork.Dir, companionManifestName))
			if err != nil {
				t.Fatal(err)
			}
			got, scriptErr := os.ReadFile(filepath.Join(fork.Dir, companionStateMachineFile))
			if !tc.script {
				if strings.Contains(string(manifest), `"props"`) || scriptErr == nil || fork.Pack.StateMachine == nil || !fork.Pack.StateMachine.Inherited {
					t.Fatalf("script-less fork gained script state:\n%s", manifest)
				}
				return
			}
			if scriptErr != nil || string(got) != companionSMTestScript {
				t.Fatalf("fork script %q %v", got, scriptErr)
			}
			if strings.Count(string(manifest), `"props"`) != 1 || !strings.Contains(string(manifest), tc.wantProps) ||
				!strings.Contains(string(manifest), `"stateMachine": "state-machine.js"`) {
				t.Fatalf("fork manifest:\n%s", manifest)
			}
			if sm := fork.Pack.StateMachine; sm == nil || !sm.usable() || sm.Bytes != len(companionSMTestScript) {
				t.Fatalf("fork pack info %+v", sm)
			}
		})
	}
}
