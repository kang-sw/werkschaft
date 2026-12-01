package mcp

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsreview"
)

func TestReviewWatermarkSettings(t *testing.T) {
	defaults := builtinConfigDefaults()
	for _, key := range reviewWatermarkKeys {
		entry, ok := resolveConfigEntryForKey(key.Key)
		if !ok || entry.Declared == nil {
			t.Fatalf("%s missing from config registry", key.Key)
		}
		if defaults[key.Key] != key.Default || wsconfig.DefaultScope(key.Key) != wsconfig.ScopeProject {
			t.Fatalf("%s default or scope mismatch", key.Key)
		}
		if _, err := normalizeTuneScalar(entry, key.Default, true); err != nil {
			t.Fatalf("%s default rejected: %v", key.Key, err)
		}
	}
	for _, mode := range []string{"off", "nudge", "require"} {
		if _, err := reviewWatermarkModeKey.normalize(mode); err != nil {
			t.Fatalf("mode %s: %v", mode, err)
		}
	}
	if _, err := reviewWatermarkModeKey.normalize("auto"); err == nil {
		t.Fatal("unknown mode accepted")
	}
	for _, key := range []declaredConfigKey{reviewWatermarkMergesKey, reviewWatermarkLinesKey} {
		entry, _ := resolveConfigEntryForKey(key.Key)
		for _, invalid := range []string{"0", "-1", "1.5", "abc"} {
			if _, err := normalizeTuneScalar(entry, invalid, true); err == nil {
				t.Fatalf("%s accepted %q", key.Key, invalid)
			}
		}
		if _, err := normalizeTuneScalar(entry, "1", true); err != nil {
			t.Fatalf("%s rejected minimum: %v", key.Key, err)
		}
	}
	if reviewWatermarkMergesKey.DefaultValue != int64(wsreview.DefaultMergesThreshold) ||
		reviewWatermarkLinesKey.DefaultValue != int64(wsreview.DefaultLinesThreshold) {
		t.Fatal("threshold defaults diverged from checkpoint defaults")
	}
	if _, _, err := parseConfigManifestBytes("review.json", []byte(`{"schema_version":1,"namespace":"review.","keys":[]}`), nil, nil); err == nil {
		t.Fatal("adapter claimed the reserved review namespace")
	}
}
