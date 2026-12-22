package wsrsrc

import (
	"os"
	"reflect"
	"strings"
	"testing"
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
