package wsrsrc

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsflowmode"
)

func TestPlaybookMetaEffectiveModesDefaultsAndClones(t *testing.T) {
	if got := (PlaybookMeta{}).EffectiveModes(); !reflect.DeepEqual(got, []string{"wsflow"}) {
		t.Fatalf("untagged EffectiveModes = %v, want [wsflow]", got)
	}
	meta := PlaybookMeta{Modes: []string{"vanilla", "wsflow"}}
	got := meta.EffectiveModes()
	if !reflect.DeepEqual(got, []string{"vanilla", "wsflow"}) {
		t.Fatalf("declared EffectiveModes = %v", got)
	}
	got[0] = "bogus"
	meta.Modes[1] = "bogus"
	if again := meta.EffectiveModes(); !reflect.DeepEqual(again, []string{"vanilla", "bogus"}) {
		t.Fatalf("EffectiveModes shares storage with caller: %v", again)
	}
	if meta.Modes[0] != "vanilla" {
		t.Fatalf("returned slice mutation leaked into Modes: %v", meta.Modes)
	}
}

func TestMetaFromFrontmatterModesBlockListPreservesExtraRaw(t *testing.T) {
	fm, _ := parseFrontmatter("---\nkind: render\nmodes:\n  - vanilla\n  - wsflow\n---\nbody\n")
	meta := metaFromFrontmatter(fm)
	if !reflect.DeepEqual(meta.Modes, []string{"vanilla", "wsflow"}) {
		t.Fatalf("Modes = %v, want block list", meta.Modes)
	}
	if !reflect.DeepEqual(meta.EffectiveModes(), []string{"vanilla", "wsflow"}) {
		t.Fatalf("EffectiveModes = %v", meta.EffectiveModes())
	}
	// Legacy (T0) evidence: the raw block list remains in Extra under its
	// own copy, so old readers that do not know the typed field still see it.
	raw, ok := meta.Extra["modes"].([]string)
	if !ok || !reflect.DeepEqual(raw, []string{"vanilla", "wsflow"}) {
		t.Fatalf("Extra[modes] = %#v, want raw block list", meta.Extra["modes"])
	}
	meta.Modes[0] = "bogus"
	if raw[0] != "vanilla" {
		t.Fatalf("Extra raw shares storage with Modes: %v", raw)
	}
	if err := validateFrontmatterModes(fm); err != nil {
		t.Fatalf("validateFrontmatterModes(valid) = %v", err)
	}
}

var malformedModesFields = []struct {
	name  string
	field string
}{
	{"scalar", "modes: vanilla\n"},
	{"flow sequence", "modes: [vanilla, wsflow]\n"},
	{"flow empty", "modes: []\n"},
	{"sub-map", "modes:\n  vanilla: \"true\"\n"},
	{"empty block", "modes:\nkind: render\n"},
	{"unknown mode", "modes:\n  - bogus\n"},
	{"valid then unknown", "modes:\n  - vanilla\n  - bogus\n"},
	{"blank item", "modes:\n  - \"\"\n"},
}

func modesProbeFixture(t *testing.T, field string) string {
	t.Helper()
	return writeTierRoleFixture(t, map[string]string{
		"probe/probe.md": "---\nkind: render\n" + field + "---\nbody\n",
	})
}

func TestLoadRejectsMalformedModes(t *testing.T) {
	for _, tc := range malformedModesFields {
		t.Run(tc.name, func(t *testing.T) {
			root := modesProbeFixture(t, tc.field)
			if _, err := Load(root, "probe", "", "", nil); err == nil || !strings.Contains(err.Error(), "modes") {
				t.Fatalf("Load = %v, want modes rejection", err)
			}
		})
	}
	root := modesProbeFixture(t, "modes:\n  - vanilla\n  - wsflow\n")
	pb, err := Load(root, "probe", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pb.Meta.Modes, []string{"vanilla", "wsflow"}) {
		t.Fatalf("loaded Modes = %v", pb.Meta.Modes)
	}
}

func TestValidateRejectsMalformedModes(t *testing.T) {
	for _, tc := range malformedModesFields {
		t.Run(tc.name, func(t *testing.T) {
			root := modesProbeFixture(t, tc.field)
			if err := Validate(root); err == nil || !strings.Contains(err.Error(), "modes") {
				t.Fatalf("Validate = %v, want modes rejection", err)
			}
		})
	}
	root := modesProbeFixture(t, "modes:\n  - vanilla\n")
	if err := Validate(root); err != nil {
		t.Fatalf("Validate(valid) = %v", err)
	}
}

func TestTierRolesCarriesEffectiveModes(t *testing.T) {
	root := writeTierRoleFixture(t, map[string]string{
		"shared/shared.md": "---\nkind: render\ntier: small\ntier-role: shared\ntier-parent: implement:*\nmodes:\n  - vanilla\n  - wsflow\n---\nbody\n",
		"legacy/legacy.md": "---\nkind: render\ntier: medium\ntier-role: legacy\n---\nbody\n",
		"plain/plain.md":   "---\nkind: render\nmodes:\n  - vanilla\n---\nno role\n",
	})
	roles, err := TierRoles(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 2 {
		t.Fatalf("roles = %+v, want only tier-role declarations", roles)
	}
	byRole := map[string]PlaybookTierRole{}
	for _, role := range roles {
		byRole[role.Role] = role
	}
	if !reflect.DeepEqual(byRole["shared"].Modes, []string{"vanilla", "wsflow"}) {
		t.Fatalf("shared Modes = %v", byRole["shared"].Modes)
	}
	if !reflect.DeepEqual(byRole["legacy"].Modes, []string{"wsflow"}) {
		t.Fatalf("untagged legacy Modes = %v, want default [wsflow]", byRole["legacy"].Modes)
	}
	// Mutating a returned role must not leak into a fresh scan.
	roles[0].Modes[0] = "bogus"
	again, err := TierRoles(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range again {
		for _, mode := range role.Modes {
			if mode == "bogus" {
				t.Fatalf("TierRoles shares Modes storage across calls: %+v", again)
			}
		}
	}
}

func TestTierRolesRejectsMalformedModes(t *testing.T) {
	for _, tc := range malformedModesFields {
		t.Run("role/"+tc.name, func(t *testing.T) {
			root := writeTierRoleFixture(t, map[string]string{
				"probe/probe.md": "---\nkind: render\ntier: small\ntier-role: probe\n" + tc.field + "---\nbody\n",
			})
			if _, err := TierRoles(os.DirFS(root)); err == nil || !strings.Contains(err.Error(), "modes") {
				t.Fatalf("TierRoles = %v, want modes rejection", err)
			}
		})
	}
	// The TierRoles boundary rejects malformed modes even on a base file
	// that declares no tier-role.
	t.Run("non-role file", func(t *testing.T) {
		root := writeTierRoleFixture(t, map[string]string{
			"plain/plain.md": "---\nkind: render\nmodes: vanilla\n---\nbody\n",
		})
		if _, err := TierRoles(os.DirFS(root)); err == nil || !strings.Contains(err.Error(), "modes") {
			t.Fatalf("TierRoles = %v, want modes rejection", err)
		}
	})
}

// shippedVanillaPlaybooks is the exact shared/internal set carrying a
// vanilla+wsflow block-list tag in the shipped tree: 9 user-facing roles
// (explore, file-editor, mockup-writer, ops-runner, prose-writer,
// web-research, whiteboard-executor, whiteboard-explore, wsflow-guide)
// plus 3 internal kinds (compaction-summary and the two worker-supervisor
// stages). Every other shipped base playbook is untagged and therefore
// wsflow-only by EffectiveModes default; tagging a new playbook vanilla
// must update this pin deliberately.
var shippedVanillaPlaybooks = map[string]string{
	"explore":                  "playbook-explore",
	"file-editor":              "file-editor",
	"mockup-writer":            "mockup-writer",
	"ops-runner":               "ops-runner",
	"prose-writer":             "prose-writer",
	"web-research":             "playbook-web-research",
	"whiteboard-executor":      "whiteboard-executor",
	"whiteboard-explore":       "whiteboard-explore",
	"wsflow-guide":             "wsflow-guide",
	"compaction-summary":       "compaction-summary",
	"worker-supervisor-alert":  "worker-supervisor-alert",
	"worker-supervisor-triage": "worker-supervisor-triage",
}

func TestShippedPlaybookModesInventory(t *testing.T) {
	rootPath := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	root := os.DirFS(rootPath)
	manifest, err := ReadManifestFS(root)
	if err != nil {
		t.Fatal(err)
	}
	rels := make([]string, 0, len(manifest.Files))
	for rel := range manifest.Files {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	seenVanilla := map[string]bool{}
	for _, rel := range rels {
		dir, file := path.Split(rel)
		dir = strings.TrimSuffix(dir, "/")
		if dir == "" || strings.Contains(dir, "/") || file != dir+".md" {
			continue
		}
		data, err := fs.ReadFile(root, rel)
		if err != nil {
			t.Fatal(err)
		}
		fm, _ := parseFrontmatter(string(data))
		if err := validateFrontmatterModes(fm); err != nil {
			t.Errorf("%s: %v", rel, err)
			continue
		}
		meta := metaFromFrontmatter(fm)
		if wantRole, shared := shippedVanillaPlaybooks[dir]; shared {
			seenVanilla[dir] = true
			if !reflect.DeepEqual(meta.Modes, []string{"vanilla", "wsflow"}) {
				t.Errorf("%s Modes = %v, want declared [vanilla wsflow]", rel, meta.Modes)
			}
			_ = wantRole
		} else if len(meta.Modes) != 0 {
			t.Errorf("%s Modes = %v, want untagged (wsflow-only by default)", rel, meta.Modes)
		} else if got := meta.EffectiveModes(); !reflect.DeepEqual(got, []string{"wsflow"}) {
			t.Errorf("%s EffectiveModes = %v, want [wsflow]", rel, got)
		}
	}
	if len(seenVanilla) != len(shippedVanillaPlaybooks) {
		t.Fatalf("vanilla-tagged playbooks seen = %v, want the exact 12", seenVanilla)
	}

	roles, err := TierRoles(root)
	if err != nil {
		t.Fatal(err)
	}
	vanillaRoles := map[string]string{}
	for _, role := range roles {
		if slices.Contains(role.Modes, "vanilla") {
			vanillaRoles[role.Playbook] = role.Role
		}
	}
	if !reflect.DeepEqual(vanillaRoles, shippedVanillaPlaybooks) {
		t.Fatalf("vanilla TierRoles (playbook->role) = %v, want %v", vanillaRoles, shippedVanillaPlaybooks)
	}

	pb, err := Load(rootPath, "file-editor", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	meta := pb.Meta
	if meta.Role != "delegate" || meta.Delegates || meta.Kind != "render" || meta.Tier != "small" ||
		meta.TierRole != "file-editor" || meta.TierParent != "implement:*" ||
		!reflect.DeepEqual(meta.Modes, []string{"vanilla", "wsflow"}) ||
		!slices.Contains(meta.Includes, "delegate-report") {
		t.Fatalf("file-editor meta = %+v, want delegate/delegates=false/small/implement:*/both modes/delegate-report", meta)
	}

	for _, mode := range []string{"vanilla", "wsflow"} {
		if !wsflowmode.IsValid(wsflowmode.ModeID(mode)) {
			t.Errorf("IsValid(%q) = false, want true", mode)
		}
	}
	for _, mode := range []string{"", "bogus", "Vanilla", "ws-flow"} {
		if wsflowmode.IsValid(wsflowmode.ModeID(mode)) {
			t.Errorf("IsValid(%q) = true, want false", mode)
		}
	}
}
