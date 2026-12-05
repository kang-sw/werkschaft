package wsdashboard

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestCompanionSentinelRegistryParity(t *testing.T) {
	data, err := embeddedDashboardAsset("dashboard-companion-vrm-variants.js")
	if err != nil {
		t.Fatal(err)
	}
	registry := regexp.MustCompile("(?s)const SENTINEL_REGISTRY = Object.freeze\\(\\[(.*?)\n  \\]\\);").FindSubmatch(data)
	if len(registry) != 2 {
		t.Fatal("missing canonical JS sentinel registry")
	}
	rows := regexp.MustCompile(`(?m)^    \["([a-z_]+)"`).FindAllSubmatch(registry[1], -1)
	var keys []string
	for _, row := range rows {
		keys = append(keys, string(row[1]))
	}
	if len(keys) != 15 || !slices.Equal(keys, companionSentinelKeys) {
		t.Fatalf("JS %v != Go %v", keys, companionSentinelKeys)
	}
	for _, key := range keys {
		if !companionSentinelSeedValid(key, "std:motion/"+key) {
			t.Fatalf("missing seed %s", key)
		}
	}
}

// The parser and raw-object writer are unchanged from the previous build.
// Pin its seven-key list to execute the old reader and writer behavior.
func TestCompanionNewSentinelsOldReaderPreservation(t *testing.T) {
	keys := companionSentinelKeys
	companionSentinelKeys = slices.Clone(keys[:7])
	defer func() { companionSentinelKeys = keys }()
	sentinels := map[string]any{}
	for _, key := range keys[7:] {
		sentinels[key] = map[string]any{"future_metadata": "retained"}
	}
	section, err := json.Marshal(map[string]any{"sentinels": sentinels})
	if err != nil {
		t.Fatal(err)
	}
	manifest := companionObject{companionClipV2Field: section}
	var warnings companionClipWarnings
	old := parseCompanionClipV2Catalog(manifest, &warnings)
	if len(old.sentinels) != 0 {
		t.Fatal("old reader accepted new sentinel")
	}
	for _, key := range keys[7:] {
		if !strings.Contains(strings.Join(warnings.list, "\n"), "sentinels."+key+": not a sentinel key; dropped") {
			t.Fatalf("missing warning %s: %+v", key, warnings)
		}
	}
	f := newCompanionClipFixture(t, `,"clips_v2":`+string(section))
	readSection := func() []byte {
		obj, err := parseCompanionOrderedObject(f.file(t, companionManifestName))
		if err != nil {
			t.Fatal(err)
		}
		return obj.values[companionClipV2Field]
	}
	before := slices.Clone(readSection())
	f.put(t, "legacy", companionTestClipJSON("legacy", false, ""), companionTestEntryJSON("legacy", "clip", "Legacy", true, ""))
	if !bytes.Equal(readSection(), before) {
		t.Fatal("old legacy write lost unknown sentinel metadata")
	}
	companionTestClipV2Put(t, f, "hello", companionTestClipV2("hello", `["bone","head",0,0,0]`))
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(readSection(), &obj); err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(obj["sentinels"], &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range keys[7:] {
		if !bytes.Contains(got[key], []byte("retained")) {
			t.Fatalf("old v2 write lost %s: %s", key, got[key])
		}
		clip := companionTestClipV2(key, `["bone","head",0,0,0]`)
		if err := os.MkdirAll(filepath.Join(f.dir, companionClipsV2DirName), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.dir, companionClipV2File(key)), []byte(clip), 0600); err != nil {
			t.Fatal(err)
		}
	}
	companionSentinelKeys = keys
	reopened := f.d.companionPacks.reload(f.opts()).byID[companionClipTestPack]
	for _, key := range keys[7:] {
		if _, ok := reopened.catalog.v2.sentinels[key]; !ok {
			t.Fatalf("new reopen lost %s: %+v", key, reopened.info.ClipWarnings)
		}
	}
}
