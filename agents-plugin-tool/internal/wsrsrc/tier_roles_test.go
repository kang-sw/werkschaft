package wsrsrc

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeTierRoleFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		writeFile(t, root, rel, content)
	}
	m, err := GenerateManifest(root)
	if err != nil {
		t.Fatalf("GenerateManifest: %v", err)
	}
	if err := WriteManifest(root, m); err != nil {
		t.Fatalf("WriteManifest: %v", err)
	}
	return root
}

func TestTierRolesReadsBasePlaybookFrontmatter(t *testing.T) {
	root := writeTierRoleFixture(t, map[string]string{
		"worker/worker.md":        "---\ndescription: Implement the ticket.\nkind: render\ntier: medium\ntier-role: ticket-worker\ntier-parent: implement:*\n---\nbody\n",
		"worker/worker.claude.md": "---\nkind: render\ntier: medium\ntier-role: other\ntier-parent: review:*\n---\nvariant\n",
		"plain/plain.md":          "---\nkind: render\ntier: small\n---\nbody\n",
		"explore/explore.md":      "---\nkind: render\ntier: small\ntier-role: playbook-explore\ntier-parent: explore:*\n---\nbody\n",
		"flat.md":                 "---\ntier-role: flat\ntier-parent: explore:*\n---\n",
	})
	roles, err := TierRoles(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 2 {
		t.Fatalf("roles = %+v, want the two base declarations", roles)
	}
	if !reflect.DeepEqual(roles[0], PlaybookTierRole{Playbook: "explore", Role: "playbook-explore", Parent: "explore:*", Size: "small", Modes: []string{"wsflow"}}) ||
		!reflect.DeepEqual(roles[1], PlaybookTierRole{Description: "Implement the ticket.", Playbook: "worker", Role: "ticket-worker", Parent: "implement:*", Size: "medium", Modes: []string{"wsflow"}}) {
		t.Fatalf("roles = %+v", roles)
	}
	pb, err := Load(root, "worker", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if pb.Meta.Description != "Implement the ticket." || pb.Meta.TierRole != "ticket-worker" || pb.Meta.TierParent != "implement:*" {
		t.Fatalf("meta = %+v", pb.Meta)
	}
	if _, leaked := pb.Meta.Extra["description"]; leaked {
		t.Fatalf("description leaked into Extra: %v", pb.Meta.Extra)
	}
	if _, leaked := pb.Meta.Extra["tier-role"]; leaked {
		t.Fatalf("tier-role leaked into Extra: %v", pb.Meta.Extra)
	}
}

// tier-hidden: true parses into PlaybookMeta.TierHidden and rides onto the
// role declaration; absent or any other value is false, and the key never
// leaks into Extra.
func TestTierRolesCarriesTierHidden(t *testing.T) {
	root := writeTierRoleFixture(t, map[string]string{
		"legacy/legacy.md":   "---\nkind: render\ntier: medium\ntier-role: legacy\ntier-parent: implement:*\ntier-hidden: true\n---\nbody\n",
		"current/current.md": "---\nkind: render\ntier: medium\ntier-role: current\ntier-parent: implement:*\n---\nbody\n",
		"falsy/falsy.md":     "---\nkind: render\ntier: small\ntier-role: falsy\ntier-hidden: false\n---\nbody\n",
	})
	roles, err := TierRoles(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	hidden := map[string]bool{}
	for _, role := range roles {
		hidden[role.Role] = role.Hidden
	}
	if !reflect.DeepEqual(hidden, map[string]bool{"current": false, "falsy": false, "legacy": true}) {
		t.Fatalf("hidden = %v", hidden)
	}
	pb, err := Load(root, "legacy", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !pb.Meta.TierHidden || pb.Meta.TierRole != "legacy" || pb.Meta.Tier != "medium" {
		t.Fatalf("meta = %+v", pb.Meta)
	}
	if _, leaked := pb.Meta.Extra["tier-hidden"]; leaked {
		t.Fatalf("tier-hidden leaked into Extra: %v", pb.Meta.Extra)
	}
	if metaFromFrontmatter(nil).TierHidden {
		t.Fatal("absent frontmatter must not hide")
	}
}

func TestTierRolesRejectsDuplicates(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"declared by both": {
			"a/a.md": "---\ntier: small\ntier-role: same\ntier-parent: explore:*\n---\n",
			"b/b.md": "---\ntier: small\ntier-role: same\ntier-parent: explore:*\n---\n",
		},
	} {
		root := writeTierRoleFixture(t, files)
		if _, err := TierRoles(os.DirFS(root)); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("TierRoles = %v, want %q", err, name)
		}
	}
}

// The shipped resource tree must always scan cleanly: the daemon builds
// its routing graph from its packaged copy.
func TestShippedPackagesTierRolesScan(t *testing.T) {
	for _, dir := range []string{"agents-plugin-wsflow"} {
		root := filepath.Join("..", "..", "..", dir, "rsrc")
		if _, err := TierRoles(os.DirFS(root)); err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
	}
}

// shippedTierRoleInventory is the owner's assignment (1515, 1534, 2060) by
// primary work: role -> parent and the playbook's unchanged size. A playbook
// that declares tier: must be listed here, and the retained tree must carry it.
var shippedTierRoleInventory = map[string][2]string{
	"whiteboard-executor":          {"@lead.medium", "medium"},
	"whiteboard-explore":           {"explore:*", "small"},
	"wsflow-guide":                 {"explore:*", "small"},
	"playbook-web-research":        {"", "small"},
	"playbook-explore":             {"explore:*", "small"},
	"reference-discovery":          {"explore:*", "small"},
	"ticket-selector":              {"triage:*", "small"},
	"review-router":                {"triage:*", "small"},
	"ticket-batch-selector":        {"triage:*", "medium"},
	"ticket-classifier":            {"triage:*", "medium"},
	"implementer":                  {"implement:*", "medium"},
	"delegate-implementer":         {"implement:*", "medium"},
	"ticket-worker":                {"implement:*", "medium"},
	"ticket-worker-elevated":       {"orchestrate:*", "large"},
	"ticket-handler":               {"orchestrate:*", "large"},
	"ship-handler":                 {"orchestrate:*", "large"},
	"review-handler":               {"orchestrate:*", "large"},
	"reviewer":                     {"review:*", "large"},
	"code-review-integration":      {"review:*", "large"},
	"code-review-correctness":      {"review:*", "large"},
	"code-review-performance":      {"review:*", "large"},
	"code-review-lite":             {"review:*", "medium"},
	"code-review-test":             {"review:*", "medium"},
	"ticket-fact-populator":        {"review:*", "medium"},
	"ticket-reviewer-completeness": {"review:*", "medium"},
	"ticket-reviewer-design":       {"critique:*", "large"},
	"code-review-fit":              {"critique:*", "medium"},
	"fresh-reader-audit":           {"critique:*", "large"},
	"fresh-read-doc-auditor":       {"critique:*", "large"},
	"mockup-writer":                {"design:*", "medium"},
	"prose-writer":                 {"design:*", "medium"},
	"ops-runner":                   {"ops:*", "small"},
	"file-editor":                  {"implement:*", "small"},
	// Supervisor stages fall through to Caller with their own default sizes.
	"worker-supervisor-triage": {"", "small"},
	"worker-supervisor-alert":  {"", "medium"},
	"compaction-summary":       {"", "small"},
}

// Every tier-declaring playbook carries its role and default parent, with
// the size it declared before the migration, in the shipped tree.
func TestShippedPlaybooksDeclareTierRoles(t *testing.T) {
	for _, dir := range []string{"agents-plugin-wsflow"} {
		root := os.DirFS(filepath.Join("..", "..", "..", dir, "rsrc"))
		roles, err := TierRoles(root)
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		got := map[string][2]string{}
		var hidden []string
		for _, r := range roles {
			got[r.Role] = [2]string{r.Parent, r.Size}
			if r.Hidden {
				hidden = append(hidden, r.Role)
			}
			if strings.TrimSpace(r.Description) == "" {
				t.Errorf("%s: %s has no description", dir, r.Playbook)
			}
			if r.Role != r.Playbook && r.Role != "playbook-"+r.Playbook {
				t.Errorf("%s: playbook %s declares role %q", dir, r.Playbook, r.Role)
			}
		}
		// Only the deprecated implementer redirect is hidden from discovery;
		// it keeps its role, parent and size for resolution and render routing.
		if !reflect.DeepEqual(hidden, []string{"implementer"}) {
			t.Errorf("%s: hidden roles = %v, want [implementer]", dir, hidden)
		}
		if len(got) != len(shippedTierRoleInventory) {
			t.Errorf("%s: roles = %v, want %v", dir, got, shippedTierRoleInventory)
			continue
		}
		for role, want := range shippedTierRoleInventory {
			if got[role] != want {
				t.Errorf("%s: role %s = %v, want %v", dir, role, got[role], want)
			}
		}
		// No playbook may declare a size without a role.
		manifest, err := ReadManifestFS(root)
		if err != nil {
			t.Fatal(err)
		}
		for rel := range manifest.Files {
			base := strings.TrimSuffix(filepath.Base(rel), ".md")
			if filepath.Dir(rel) != base || !strings.HasSuffix(rel, ".md") {
				continue
			}
			data, err := os.ReadFile(filepath.Join("..", "..", "..", dir, "rsrc", rel))
			if err != nil {
				t.Fatal(err)
			}
			fm, _ := parseFrontmatter(string(data))
			meta := metaFromFrontmatter(fm)
			if meta.Tier != "" && meta.TierRole == "" {
				t.Errorf("%s: %s declares tier %q without tier-role", dir, rel, meta.Tier)
			}
		}
	}
}

// A child never exceeds its parent's tier, so a handler spawned below the
// reviewers it spawns can never start them. The handlers must declare at least
// the tier of every reviewer they render.
func TestShippedHandlersDeclareAtLeastTheirReviewersTier(t *testing.T) {
	rank := map[string]int{"small": 1, "medium": 2, "large": 3, "xlarge": 4}
	handlers := map[string][]string{
		"ticket-handler": {"ticket-reviewer-design", "ticket-reviewer-completeness", "explore", "review-router"},
		"review-handler": {"code-review-integration", "code-review-lite", "reviewer", "code-review-performance", "code-review-correctness", "code-review-fit", "code-review-test", "review-router"},
	}
	for _, dir := range []string{"agents-plugin-wsflow"} {
		root := filepath.Join("..", "..", "..", dir, "rsrc")
		tier := func(name string) int {
			pb, err := Load(root, name, "", "", nil)
			if err != nil {
				t.Fatalf("%s: load %s: %v", dir, name, err)
			}
			r, ok := rank[pb.Meta.Tier]
			if !ok {
				t.Fatalf("%s: %s declares tier %q", dir, name, pb.Meta.Tier)
			}
			return r
		}
		for handler, spawned := range handlers {
			floor := tier(handler)
			for _, name := range spawned {
				if got := tier(name); got > floor {
					t.Errorf("%s: %s declares a lower tier than %s, which it spawns", dir, handler, name)
				}
			}
		}
	}
}

func TestTierRolesAllowsCallerDefault(t *testing.T) {
	root := writeTierRoleFixture(t, map[string]string{
		"triage/triage.md": "---\nkind: internal\ntier: small\ntier-role: triage\n---\n",
		"alert/alert.md":   "---\nkind: internal\ntier: medium\ntier-role: alert\ntier-parent:   \n---\n",
	})
	roles, err := TierRoles(os.DirFS(root))
	if err != nil {
		t.Fatal(err)
	}
	if len(roles) != 2 {
		t.Fatalf("roles = %+v", roles)
	}
	for _, role := range roles {
		if role.Parent != "" {
			t.Errorf("Caller role = %+v", role)
		}
	}
	if roles[0].Size != "medium" || roles[1].Size != "small" {
		t.Fatalf("sizes = %+v", roles)
	}
}

// Optional descriptions preserve legacy resources and reject non-text values.
func TestPlaybookDescriptionMetadata(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  string
	}{
		{"  Summary.  ", "Summary."}, {nil, ""}, {true, ""},
	} {
		meta := metaFromFrontmatter(map[string]any{"description": tc.value})
		if meta.Description != tc.want {
			t.Errorf("description = %q, want %q", meta.Description, tc.want)
		}
		if _, ok := meta.Extra["description"]; ok {
			t.Error("description leaked into Extra")
		}
	}
	if metaFromFrontmatter(nil).Description != "" {
		t.Error("legacy metadata has description")
	}
}
