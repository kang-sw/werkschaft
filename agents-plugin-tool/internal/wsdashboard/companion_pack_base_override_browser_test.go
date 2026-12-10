//go:build browser

package wsdashboard

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"testing"
)

func TestCompanionBaseIntegrity(t *testing.T) {
	base := companionBase()
	if len(base.clips) != 27 || !base.scriptInfo.usable() || !base.scriptInfo.Inherited ||
		base.scriptDigest != companionScriptDigest(base.script) || len(base.baseDigest) != 64 {
		t.Fatalf("base integrity: clips=%d script=%+v", len(base.clips), base.scriptInfo)
	}
	entries := map[string]json.RawMessage{}
	for key, raw := range base.catalog.Sentinels {
		entries[key] = raw
	}
	for _, raw := range base.catalog.Actions {
		var entry struct{ Key string }
		if err := json.Unmarshal(raw, &entry); err != nil {
			t.Fatal(err)
		}
		if entries[entry.Key] != nil {
			t.Fatalf("duplicate %s", entry.Key)
		}
		entries[entry.Key] = raw
	}
	if len(entries) != len(base.clips) {
		t.Fatalf("catalog=%d files=%d", len(entries), len(base.clips))
	}
	for key, data := range base.clips {
		if _, err := validateCompanionClipV2(data, key); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if entries[key] == nil {
			t.Fatalf("uncatalogued %s", key)
		}
		var entry struct {
			Duration float64 `json:"duration_s"`
			Loop     bool
		}
		var clip struct{ Dur float64 }
		if err := json.Unmarshal(entries[key], &entry); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &clip); err != nil {
			t.Fatal(err)
		}
		if entry.Duration != clip.Dur || entry.Loop != companionClipV2Loop(data) {
			t.Errorf("%s metadata duration=%g/%g loop=%v/%v", key, entry.Duration, clip.Dur, entry.Loop, companionClipV2Loop(data))
		}
		if bytes.Contains(data, []byte("\r")) {
			t.Errorf("%s CR line ending", key)
		}
	}
	if err := validateCompanionStateMachineScript(base.script); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(base.script, []byte("avatarsample_m2")) {
		t.Fatal("base assumes a pack ID")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable for script smoke")
	}
	// Import the actual embedded script and execute its v3 entry with a neutral
	// context. No timers, browser environment or external pack files are needed.
	smoke := "const m = await import('data:text/javascript;base64,'+Buffer.from(require('fs').readFileSync(0)).toString('base64')); if(typeof m.update !== 'function') throw Error('missing update'); const r=m.update(16,[],{}); if(!r || typeof r !== 'object') throw Error('invalid result');"
	cmd := exec.Command(node, "--input-type=commonjs", "-e", "(async()=>{"+smoke+"})().catch(e=>{console.error(e);process.exit(1)})")
	cmd.Stdin = bytes.NewReader(base.script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("JS smoke: %v %s", err, out)
	}
}
