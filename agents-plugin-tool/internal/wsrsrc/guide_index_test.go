package wsrsrc

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func TestGuideTopics(t *testing.T) {
	root := fstest.MapFS{}
	files := map[string]string{
		"z.md":          "guide_summary: Last",
		"a.md":          "guide_summary: ' First '",
		"nested/doc.md": "guide_summary: Nested",
		"a.claude.md":   "guide_summary: Variant",
		"empty.md":      "guide_summary: ' '",
		"absent.md":     "title: Plain",
		"list.md":       "guide_summary:\n  - List",
		"map.md":        "guide_summary:\n  key: Map",
	}
	manifest := Manifest{SchemaVersion: SupportedSchemaVersion, Files: map[string]string{}}
	for name, fm := range files {
		root[name] = &fstest.MapFile{Data: []byte("---\n" + fm + "\n---\nbody\n")}
		manifest.Files[name] = "unused"
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	root["manifest.json"] = &fstest.MapFile{Data: data}
	topics, err := GuideTopics(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []GuideTopic{{"a", "First"}, {"z", "Last"}}
	if !reflect.DeepEqual(topics, want) {
		t.Fatalf("topics = %#v", topics)
	}
	vars := GuideVars(topics)
	if len(vars) != 2 || vars[GuideTopicsVar] != "a, z" || vars[GuideIndexVar] != "- `a`: First\n- `z`: Last" {
		t.Fatalf("vars = %#v", vars)
	}
	delete(root, "a.md")
	if _, err := GuideTopics(root); err == nil {
		t.Fatal("missing document must fail")
	}
	// Use the declared schema version rather than pinning the fixture version.
	manifest.Files = map[string]string{}
	root["manifest.json"].Data, _ = json.Marshal(manifest)
	topics, err = GuideTopics(root)
	if err != nil || topics != nil {
		t.Fatalf("empty = %#v, %v", topics, err)
	}
	vars = GuideVars(topics)
	if len(vars) != 2 || vars[GuideTopicsVar] != "" || vars[GuideIndexVar] != "" {
		t.Fatalf("empty vars = %#v", vars)
	}
	root["manifest.json"].Data = []byte("broken")
	if _, err := GuideTopics(root); err == nil {
		t.Fatal("invalid manifest must fail")
	}
}

func TestGuideDocumentLoadWithoutVars(t *testing.T) {
	root := writeTierRoleFixture(t, map[string]string{"guide.md": "---\nguide_summary: Summary\n---\nUse config.list.\n"})
	pb, err := Load(root, "guide", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(pb.Body, "guide_summary") || pb.Body != "Use config.list." {
		t.Fatalf("body = %q", pb.Body)
	}
}
