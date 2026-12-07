package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func companionMaterializeParseJSON(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, raw)
	}
	return out
}

func companionMaterializeReload(t *testing.T, f companionClipFixture) {
	t.Helper()
	snap := f.d.companionPacks.reload(f.opts())
	if snap.byID[companionClipTestPack] == nil {
		t.Fatalf("reload failed for %s: %+v", companionClipTestPack, snap)
	}
}

func companionMaterializeNewStandaloneFixture(t *testing.T, manifestExtras string) companionClipFixture {
	t.Helper()
	f := newCompanionClipFixture(t, "")
	manifest := companionTestVRMManifest(companionClipTestPack, "model.vrm", manifestExtras)
	companionTestWriteFile(t, f.dir, companionManifestName, manifest)
	companionMaterializeReload(t, f)
	return f
}

func TestCompanionStudioMaterializeBoundAndSelectorValidation(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	if _, err := f.d.CompanionStudioMaterialize("unbound-reply", "idle", false); err == nil {
		t.Fatal("expected unbound reply to fail")
	}

	session := companionStudioBind(t, f)
	badCases := []struct {
		name string
		key  string
		sm   bool
	}{
		{"neither", "", false},
		{"whitespace_only", "   \t ", false},
		{"both", "idle", true},
		{"invalid_key_slash", "a/b", false},
		{"invalid_key_upper", "Wave", false},
		{"invalid_key_reserved", "pack", false},
		{"unknown_clip", "does_not_exist", false},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			beforeRev := f.rev(t)
			beforeManifest := f.file(t, companionManifestName)
			seq, _, _ := f.d.companionStudioHub(companionClipTestPack).since(0)
			if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, tc.key, tc.sm); err == nil {
				t.Fatalf("case %s unexpectedly succeeded", tc.name)
			}
			if got := f.rev(t); got != beforeRev {
				t.Fatalf("rev changed on error: %s -> %s", beforeRev, got)
			}
			if !bytes.Equal(beforeManifest, f.file(t, companionManifestName)) {
				t.Fatal("manifest changed on rejected materialize")
			}
			if events := companionSMRecords(t, f, seq); len(events) != 0 {
				t.Fatalf("unexpected events on error: %+v", events)
			}
		})
	}

	t.Run("remote_origin_pack_refused", func(t *testing.T) {
		standalone := companionMaterializeNewStandaloneFixture(t, "")
		standSession := companionStudioBind(t, standalone)
		companionTestWriteFile(t, standalone.dir, companionSidecarName, []byte(`{"source":"https://example.test/official.zip","kind":"zip","version":"1","installedAt":"2026-12-01T00:00:00Z"}`))
		companionMaterializeReload(t, standalone)
		if _, err := standalone.d.CompanionStudioMaterialize(standSession.ReplyID, "idle", false); err == nil {
			t.Fatal("expected remote-origin pack clip materialize to fail")
		}
		if _, err := standalone.d.CompanionStudioMaterialize(standSession.ReplyID, "", true); err == nil {
			t.Fatal("expected remote-origin pack state machine materialize to fail")
		}
	})
}

func TestCompanionStudioMaterializeSentinelAndActionCoW(t *testing.T) {
	f := newCompanionClipFixture(t, `,"future":{"keep":[1,2]},"props":["custom_prop"]`)
	session := companionStudioBind(t, f)
	initialRev := f.rev(t)
	seq, _, _ := f.d.companionStudioHub(companionClipTestPack).since(0)

	// Materialize sentinel clip ("idle").
	idleRes, err := f.d.CompanionStudioMaterialize(session.ReplyID, "  idle  ", false)
	if err != nil {
		t.Fatalf("materialize idle: %v", err)
	}
	if idleRes.Kind != "clip_v2" || idleRes.Key != "idle" || idleRes.Slot != "sentinel" ||
		idleRes.Path != companionClipV2File("idle") || idleRes.AlreadyLocal || idleRes.PackRev == "" || idleRes.PackRev == initialRev {
		t.Fatalf("unexpected idle result: %+v (initialRev=%s)", idleRes, initialRev)
	}
	if got := f.rev(t); got != idleRes.PackRev {
		t.Fatalf("pack rev = %s, want %s", got, idleRes.PackRev)
	}
	if !bytes.Equal(f.file(t, companionClipV2File("idle")), companionBase().clips["idle"]) {
		t.Fatal("materialized idle bytes differ from embedded base")
	}

	// Verify sentinel SSE event with Source == "materialize".
	events := companionSMRecords(t, f, seq)
	if len(events) != 1 || events[0].name != companionStudioClipUpdated ||
		events[0].event.Key != "idle" || events[0].event.Source != "materialize" || events[0].event.ETag != idleRes.PackRev {
		t.Fatalf("unexpected idle events: %+v", events)
	}

	// Materialize action clip ("coffee_sip").
	seq, _, _ = f.d.companionStudioHub(companionClipTestPack).since(0)
	actionRes, err := f.d.CompanionStudioMaterialize(session.ReplyID, "coffee_sip", false)
	if err != nil {
		t.Fatalf("materialize coffee_sip: %v", err)
	}
	if actionRes.Kind != "clip_v2" || actionRes.Key != "coffee_sip" || actionRes.Slot != "action" ||
		actionRes.Path != companionClipV2File("coffee_sip") || actionRes.AlreadyLocal ||
		actionRes.PackRev == "" || actionRes.PackRev == idleRes.PackRev {
		t.Fatalf("unexpected action result: %+v", actionRes)
	}
	if !bytes.Equal(f.file(t, companionClipV2File("coffee_sip")), companionBase().clips["coffee_sip"]) {
		t.Fatal("materialized coffee_sip bytes differ from embedded base")
	}
	actionEvents := companionSMRecords(t, f, seq)
	if len(actionEvents) != 1 || actionEvents[0].name != companionStudioClipUpdated ||
		actionEvents[0].event.Key != "coffee_sip" || actionEvents[0].event.Source != "materialize" || actionEvents[0].event.ETag != actionRes.PackRev {
		t.Fatalf("unexpected coffee_sip events: %+v", actionEvents)
	}

	// Check pack.json preserved custom fields AND full catalog metadata for both entries.
	manifest := companionMaterializeParseJSON(t, f.file(t, companionManifestName))
	if !reflect.DeepEqual(manifest["future"], map[string]any{"keep": []any{float64(1), float64(2)}}) {
		t.Fatalf("lost custom future field: %#v", manifest["future"])
	}
	if !reflect.DeepEqual(manifest["props"], []any{"custom_prop"}) {
		t.Fatalf("lost custom props field: %#v", manifest["props"])
	}
	v2Map := manifest["clips_v2"].(map[string]any)
	sentinelsMap := v2Map["sentinels"].(map[string]any)
	wantIdleEntry := companionMaterializeParseJSON(t, companionBase().catalog.Sentinels["idle"])
	if !reflect.DeepEqual(sentinelsMap["idle"], wantIdleEntry) {
		t.Fatalf("sentinel metadata mismatch: got %#v want %#v", sentinelsMap["idle"], wantIdleEntry)
	}
	actionsSlice := v2Map["actions"].([]any)
	if len(actionsSlice) != 1 {
		t.Fatalf("actions len = %d, want 1", len(actionsSlice))
	}
	_, wantCoffeeRaw, _, ok := companionBaseClipEntry("coffee_sip")
	if !ok {
		t.Fatal("coffee_sip missing from base")
	}
	wantCoffeeEntry := companionMaterializeParseJSON(t, wantCoffeeRaw)
	if !reflect.DeepEqual(actionsSlice[0], wantCoffeeEntry) {
		t.Fatalf("action metadata mismatch: got %#v want %#v", actionsSlice[0], wantCoffeeEntry)
	}

	// Reload cleanly from disk and check inspect sees materialized clips removed from InheritedClips.
	companionMaterializeReload(t, f)
	inspect, err := f.d.CompanionStudioInspect(session.ReplyID)
	if err != nil {
		t.Fatalf("inspect after materialize: %v", err)
	}
	for _, k := range inspect.InheritedClips {
		if k == "idle" || k == "coffee_sip" {
			t.Fatalf("%q still listed in InheritedClips after materialize", k)
		}
	}
	if len(inspect.InheritedClips) != len(companionBase().clips)-2 {
		t.Fatalf("InheritedClips len = %d, want %d", len(inspect.InheritedClips), len(companionBase().clips)-2)
	}
}

func TestCompanionStudioMaterializeStateMachineCoWAndPropsGuard(t *testing.T) {
	t.Run("adds_reserved_props_guard_when_absent", func(t *testing.T) {
		f := newCompanionClipFixture(t, `,"customTag":42`)
		session := companionStudioBind(t, f)
		rev0 := f.rev(t)
		seq, _, _ := f.d.companionStudioHub(companionClipTestPack).since(0)

		res, err := f.d.CompanionStudioMaterialize(session.ReplyID, "", true)
		if err != nil {
			t.Fatalf("materialize state machine: %v", err)
		}
		if res.Kind != "state_machine" || res.Key != "" || res.Slot != "" ||
			res.Path != companionStateMachineFile || res.AlreadyLocal || res.PackRev == "" || res.PackRev == rev0 {
			t.Fatalf("unexpected SM result: %+v", res)
		}
		rawRes, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		resJSON := companionMaterializeParseJSON(t, rawRes)
		if _, hasKey := resJSON["key"]; hasKey {
			t.Fatalf("state_machine result must omit key in JSON: %s", rawRes)
		}
		if _, hasSlot := resJSON["slot"]; hasSlot {
			t.Fatalf("state_machine result must omit slot in JSON: %s", rawRes)
		}
		if !bytes.Equal(f.file(t, companionStateMachineFile), companionBase().script) {
			t.Fatal("materialized state-machine.js differs from embedded base")
		}
		manifest := companionMaterializeParseJSON(t, f.file(t, companionManifestName))
		if manifest["stateMachine"] != companionStateMachineFile {
			t.Fatalf("stateMachine = %#v", manifest["stateMachine"])
		}
		if !reflect.DeepEqual(manifest["props"], []any{}) {
			t.Fatalf("expected reserved props guard [], got %#v", manifest["props"])
		}
		if manifest["customTag"] != float64(42) {
			t.Fatalf("lost customTag: %#v", manifest["customTag"])
		}
		requireCompanionSMEvent(t, f, seq, companionStudioSMUpdated, "materialize")

		inspect, err := f.d.CompanionStudioInspect(session.ReplyID)
		if err != nil {
			t.Fatalf("inspect after SM materialize: %v", err)
		}
		if inspect.StateMachineSource != "local" {
			t.Fatalf("StateMachineSource = %q, want local", inspect.StateMachineSource)
		}
	})

	t.Run("preserves_existing_props", func(t *testing.T) {
		f := newCompanionClipFixture(t, `,"props":["mug"]`)
		session := companionStudioBind(t, f)
		if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "", true); err != nil {
			t.Fatalf("materialize SM: %v", err)
		}
		manifest := companionMaterializeParseJSON(t, f.file(t, companionManifestName))
		if !reflect.DeepEqual(manifest["props"], []any{"mug"}) {
			t.Fatalf("overwrote existing props: %#v", manifest["props"])
		}
	})
}

func TestCompanionStudioMaterializeIdempotentNoOpZeroWrites(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioBind(t, f)

	// 1. Custom local sentinel & custom local action should never be clobbered.
	customIdle := companionTestClipV2("idle", `["expr","happy",0.9]`)
	w := f.author("PUT", companionTestClipV2Path("idle"), f.rev(t), companionTestPutBody(customIdle, companionTestClipV2Entry("idle")))
	if w.Code != 200 {
		t.Fatalf("put custom idle: %d %s", w.Code, w.Body)
	}
	customAct := companionTestClipV2("my_custom_act", `["expr","relaxed",0.6]`)
	w = f.author("PUT", companionTestClipV2Path("my_custom_act"), f.rev(t), companionTestPutBody(customAct, companionTestClipV2Entry("my_custom_act")))
	if w.Code != 200 {
		t.Fatalf("put my_custom_act: %d %s", w.Code, w.Body)
	}
	// Materialize coffee_sip once, then call again for idempotent no-op.
	if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "coffee_sip", false); err != nil {
		t.Fatalf("first materialize coffee_sip: %v", err)
	}
	// Materialize SM once, then check idempotency.
	if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "", true); err != nil {
		t.Fatalf("first materialize SM: %v", err)
	}

	ops := map[string]int{}
	f.d.companionPacks.trace = func(op string) { ops[op]++ }

	for _, tc := range []struct {
		name string
		key  string
		sm   bool
		slot string
		path string
		want []byte
	}{
		{"custom_local_sentinel", "idle", false, "sentinel", companionClipV2File("idle"), []byte(customIdle)},
		{"custom_local_action", "my_custom_act", false, "action", companionClipV2File("my_custom_act"), []byte(customAct)},
		{"materialized_action", "coffee_sip", false, "action", companionClipV2File("coffee_sip"), companionBase().clips["coffee_sip"]},
		{"materialized_state_machine", "", true, "", companionStateMachineFile, companionBase().script},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clear(ops)
			revBefore := f.rev(t)
			seqBefore, _, _ := f.d.companionStudioHub(companionClipTestPack).since(0)
			res, err := f.d.CompanionStudioMaterialize(session.ReplyID, tc.key, tc.sm)
			if err != nil {
				t.Fatalf("no-op materialize failed: %v", err)
			}
			if !res.AlreadyLocal {
				t.Fatalf("expected AlreadyLocal=true, got %+v", res)
			}
			if res.PackRev != revBefore {
				t.Fatalf("PackRev changed on no-op: %s -> %s", revBefore, res.PackRev)
			}
			if res.Slot != tc.slot || res.Path != tc.path {
				t.Fatalf("result mismatch: %+v", res)
			}
			if ops["write"] != 0 || ops["remove"] != 0 {
				t.Fatalf("unexpected disk mutations during no-op: %v", ops)
			}
			if events := companionSMRecords(t, f, seqBefore); len(events) != 0 {
				t.Fatalf("unexpected SSE events during no-op: %+v", events)
			}
			if !bytes.Equal(f.file(t, tc.path), tc.want) {
				t.Fatalf("local bytes were overwritten at %s", tc.path)
			}
		})
	}

	t.Run("custom_named_local_state_machine", func(t *testing.T) {
		standalone := companionMaterializeNewStandaloneFixture(t, `,"stateMachine":"custom-sm.js"`)
		customScript := []byte("// custom sm\nexport function update() { return {}; }\n")
		companionTestWriteFile(t, standalone.dir, "custom-sm.js", customScript)
		companionMaterializeReload(t, standalone)
		standSession := companionStudioBind(t, standalone)
		ops := map[string]int{}
		standalone.d.companionPacks.trace = func(op string) { ops[op]++ }
		revBefore := standalone.rev(t)
		seqBefore, _, _ := standalone.d.companionStudioHub(companionClipTestPack).since(0)

		res, err := standalone.d.CompanionStudioMaterialize(standSession.ReplyID, "", true)
		if err != nil {
			t.Fatalf("materialize custom SM: %v", err)
		}
		if !res.AlreadyLocal || res.Kind != "state_machine" || res.Key != "" || res.Slot != "" || res.Path != "custom-sm.js" || res.PackRev != revBefore {
			t.Fatalf("unexpected result: %+v (revBefore=%s)", res, revBefore)
		}
		if ops["write"] != 0 || ops["remove"] != 0 {
			t.Fatalf("unexpected writes on custom SM no-op: %v", ops)
		}
		if events := companionSMRecords(t, standalone, seqBefore); len(events) != 0 {
			t.Fatalf("unexpected SSE events: %+v", events)
		}
	})
}

func TestCompanionStudioMaterializeRefusesOrphanBrokenAndV1Collisions(t *testing.T) {
	t.Run("pre_scan_orphan_clip", func(t *testing.T) {
		f := newCompanionClipFixture(t, "")
		orphan := []byte(`{"schema":"ws-companion-clip/v2","key":"idle","dur":1.0,"steps":[]}`)
		companionTestWriteFile(t, filepath.Join(f.dir, companionClipsV2DirName), "idle"+companionClipV2Ext, orphan)
		companionMaterializeReload(t, f)
		session := companionStudioBind(t, f)
		rev0 := f.rev(t)
		if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "idle", false); err == nil {
			t.Fatal("expected pre-scan orphan clip to be refused")
		}
		if !bytes.Equal(f.file(t, companionClipV2File("idle")), orphan) {
			t.Fatal("orphan clip file was clobbered")
		}
		if f.rev(t) != rev0 {
			t.Fatal("rev changed on orphan refusal")
		}
	})

	t.Run("post_scan_orphan_clip", func(t *testing.T) {
		f := newCompanionClipFixture(t, "")
		session := companionStudioBind(t, f)
		rev0 := f.rev(t)
		orphan := []byte(`{"schema":"ws-companion-clip/v2","key":"coffee_sip","dur":1.0,"steps":[]}`)
		companionTestWriteFile(t, filepath.Join(f.dir, companionClipsV2DirName), "coffee_sip"+companionClipV2Ext, orphan)
		if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "coffee_sip", false); err == nil {
			t.Fatal("expected post-scan orphan clip to be refused")
		}
		if !bytes.Equal(f.file(t, companionClipV2File("coffee_sip")), orphan) {
			t.Fatal("post-scan orphan clip file was clobbered")
		}
		if f.rev(t) != rev0 {
			t.Fatal("rev changed on post-scan orphan refusal")
		}
	})

	t.Run("pre_scan_and_post_scan_orphan_state_machine", func(t *testing.T) {
		for _, reload := range []bool{true, false} {
			name := "post_scan"
			if reload {
				name = "pre_scan"
			}
			t.Run(name, func(t *testing.T) {
				f := newCompanionClipFixture(t, "")
				orphan := []byte("// orphan user script\nexport function update() { return {}; }\n")
				companionTestWriteFile(t, f.dir, companionStateMachineFile, orphan)
				if reload {
					companionMaterializeReload(t, f)
				}
				session := companionStudioBind(t, f)
				rev0 := f.rev(t)
				if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "", true); err == nil {
					t.Fatal("expected orphan state-machine.js to be refused")
				}
				if !bytes.Equal(f.file(t, companionStateMachineFile), orphan) {
					t.Fatal("orphan state-machine.js was clobbered")
				}
				if f.rev(t) != rev0 {
					t.Fatal("rev changed on orphan SM refusal")
				}
			})
		}
	})

	t.Run("directory_at_state_machine_path", func(t *testing.T) {
		f := newCompanionClipFixture(t, "")
		session := companionStudioBind(t, f)
		if err := os.MkdirAll(filepath.Join(f.dir, companionStateMachineFile), 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "", true); err == nil {
			t.Fatal("expected non-file at state-machine.js to be refused")
		}
	})

	t.Run("pre_scan_broken_local_clip", func(t *testing.T) {
		f := companionMaterializeNewStandaloneFixture(t, `,"clips_v2":{"sentinels":{"idle":{"description":"broken idle","duration_s":1}}}`)
		brokenBytes := []byte(`{not valid json`)
		companionTestWriteFile(t, filepath.Join(f.dir, companionClipsV2DirName), "idle"+companionClipV2Ext, brokenBytes)
		companionMaterializeReload(t, f)
		session := companionStudioBind(t, f)
		if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "idle", false); err == nil {
			t.Fatal("expected broken declared local clip to be refused")
		}
		if !bytes.Equal(f.file(t, companionClipV2File("idle")), brokenBytes) {
			t.Fatal("broken clip bytes were clobbered")
		}
	})

	t.Run("post_scan_corrupted_or_deleted_local_clip", func(t *testing.T) {
		for _, deleteFile := range []bool{false, true} {
			name := "corrupted"
			if deleteFile {
				name = "deleted"
			}
			t.Run(name, func(t *testing.T) {
				f := newCompanionClipFixture(t, "")
				session := companionStudioBind(t, f)
				if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "idle", false); err != nil {
					t.Fatalf("setup materialize: %v", err)
				}
				clipPath := filepath.Join(f.dir, companionClipV2File("idle"))
				if deleteFile {
					if err := os.Remove(clipPath); err != nil {
						t.Fatal(err)
					}
				} else {
					companionTestWriteFile(t, filepath.Dir(clipPath), filepath.Base(clipPath), []byte(`{"broken":true`))
				}
				if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "idle", false); err == nil {
					t.Fatalf("expected post-scan %s local clip to fail instead of returning AlreadyLocal", name)
				}
			})
		}
	})

	t.Run("pre_scan_broken_or_missing_local_state_machine", func(t *testing.T) {
		for _, nulBytes := range []bool{false, true} {
			name := "missing"
			if nulBytes {
				name = "nul_bytes"
			}
			t.Run(name, func(t *testing.T) {
				f := newCompanionClipFixture(t, `,"stateMachine":"state-machine.js"`)
				if nulBytes {
					companionTestWriteFile(t, f.dir, companionStateMachineFile, []byte("export function update(){}\x00"))
				}
				companionMaterializeReload(t, f)
				session := companionStudioBind(t, f)
				if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "", true); err == nil {
					t.Fatalf("expected %s declared local SM to be refused", name)
				}
			})
		}
	})

	t.Run("post_scan_corrupted_or_deleted_local_state_machine", func(t *testing.T) {
		for _, deleteFile := range []bool{false, true} {
			name := "corrupted"
			if deleteFile {
				name = "deleted"
			}
			t.Run(name, func(t *testing.T) {
				f := newCompanionClipFixture(t, "")
				session := companionStudioBind(t, f)
				if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "", true); err != nil {
					t.Fatalf("setup SM materialize: %v", err)
				}
				smPath := filepath.Join(f.dir, companionStateMachineFile)
				if deleteFile {
					if err := os.Remove(smPath); err != nil {
						t.Fatal(err)
					}
				} else {
					companionTestWriteFile(t, f.dir, companionStateMachineFile, []byte("export function update(){return {};}\x00"))
				}
				if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "", true); err == nil {
					t.Fatalf("expected post-scan %s local SM to fail instead of returning AlreadyLocal", name)
				}
			})
		}
	})

	t.Run("legacy_v1_collision", func(t *testing.T) {
		f := newCompanionClipFixture(t, `,"clips":{"sentinels":{"idle":{"description":"legacy idle","duration_s":1}}}`)
		legacyClip := companionTestClipJSON("idle", false, "")
		companionTestWriteFile(t, filepath.Join(f.dir, companionClipsDirName), "idle"+companionClipExt, []byte(legacyClip))
		companionMaterializeReload(t, f)
		session := companionStudioBind(t, f)
		if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "idle", false); err == nil {
			t.Fatal("expected legacy v1 collision to be refused")
		}
		f.absent(t, companionClipV2File("idle"))
	})

	t.Run("action_64_entry_cap_blocks_action_but_allows_sentinel", func(t *testing.T) {
		f := newCompanionClipFixture(t, "")
		var actions []json.RawMessage
		for i := range companionActionsMax {
			key := fmt.Sprintf("custom_%02d", i)
			raw := companionTestClipV2(key, `["expr","happy",0.5]`)
			companionTestWriteFile(t, filepath.Join(f.dir, companionClipsV2DirName), key+companionClipV2Ext, []byte(raw))
			actions = append(actions, json.RawMessage(companionTestClipV2Entry(key)))
		}
		v2Raw, err := json.Marshal(map[string]any{"actions": actions})
		if err != nil {
			t.Fatal(err)
		}
		companionTestWriteFile(t, f.dir, companionManifestName, companionTestVRMManifest(companionClipTestPack, "model.vrm", `,"clips_v2":`+string(v2Raw)))
		companionMaterializeReload(t, f)
		session := companionStudioBind(t, f)
		if _, err := f.d.CompanionStudioMaterialize(session.ReplyID, "coffee_sip", false); err == nil {
			t.Fatal("expected 64-entry action cap to refuse coffee_sip")
		}
		f.absent(t, companionClipV2File("coffee_sip"))
		// Sentinels do not share the actions array cap and still materialize cleanly.
		idleRes, err := f.d.CompanionStudioMaterialize(session.ReplyID, "idle", false)
		if err != nil || idleRes.Kind != "clip_v2" || idleRes.Slot != "sentinel" || idleRes.AlreadyLocal {
			t.Fatalf("sentinel materialize at action cap failed: res=%+v err=%v", idleRes, err)
		}
	})
}

func TestCompanionStudioMaterializeConcurrentSafety(t *testing.T) {
	t.Run("same_clip_concurrent_exactly_one_writes", func(t *testing.T) {
		const workers = 8
		f := newCompanionClipFixture(t, "")
		session := companionStudioBind(t, f)
		seq, _, _ := f.d.companionStudioHub(companionClipTestPack).since(0)

		results := make([]CompanionStudioMaterializeResult, workers)
		errs := make([]error, workers)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range workers {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-start
				results[idx], errs[idx] = f.d.CompanionStudioMaterialize(session.ReplyID, "idle", false)
			}(i)
		}
		close(start)
		wg.Wait()

		wroteCount := 0
		finalRev := f.rev(t)
		for i := range workers {
			if errs[i] != nil {
				t.Fatalf("worker %d failed: %v", i, errs[i])
			}
			if results[i].PackRev != finalRev {
				t.Fatalf("worker %d rev = %s, want %s", i, results[i].PackRev, finalRev)
			}
			if !results[i].AlreadyLocal {
				wroteCount++
			}
		}
		if wroteCount != 1 {
			t.Fatalf("wroteCount = %d, want 1", wroteCount)
		}
		if !bytes.Equal(f.file(t, companionClipV2File("idle")), companionBase().clips["idle"]) {
			t.Fatal("final idle bytes differ from embedded base")
		}
		if events := companionSMRecords(t, f, seq); len(events) != 1 || events[0].name != companionStudioClipUpdated || events[0].event.Key != "idle" {
			t.Fatalf("expected exactly 1 clip SSE event, got %+v", events)
		}
	})

	t.Run("different_assets_concurrent_all_persist", func(t *testing.T) {
		f := newCompanionClipFixture(t, "")
		session := companionStudioBind(t, f)
		type target struct {
			key string
			sm  bool
		}
		targets := []target{
			{key: "idle"},
			{key: "coffee_sip"},
			{key: "laptop_swap"},
			{sm: true},
		}
		results := make([]CompanionStudioMaterializeResult, len(targets))
		errs := make([]error, len(targets))
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, tgt := range targets {
			wg.Add(1)
			go func(idx int, tgt target) {
				defer wg.Done()
				<-start
				results[idx], errs[idx] = f.d.CompanionStudioMaterialize(session.ReplyID, tgt.key, tgt.sm)
			}(i, tgt)
		}
		close(start)
		wg.Wait()

		for i, tgt := range targets {
			if errs[i] != nil {
				t.Fatalf("target %+v failed: %v", tgt, errs[i])
			}
			if results[i].AlreadyLocal {
				t.Fatalf("target %+v expected AlreadyLocal=false, got %+v", tgt, results[i])
			}
		}
		companionMaterializeReload(t, f)
		for _, k := range []string{"idle", "coffee_sip", "laptop_swap"} {
			if !bytes.Equal(f.file(t, companionClipV2File(k)), companionBase().clips[k]) {
				t.Fatalf("%s missing or corrupted after concurrent materialize", k)
			}
		}
		if !bytes.Equal(f.file(t, companionStateMachineFile), companionBase().script) {
			t.Fatal("state-machine.js missing or corrupted after concurrent materialize")
		}
	})

	t.Run("same_state_machine_concurrent_exactly_one_writes", func(t *testing.T) {
		const workers = 8
		f := newCompanionClipFixture(t, "")
		session := companionStudioBind(t, f)
		seq, _, _ := f.d.companionStudioHub(companionClipTestPack).since(0)

		results := make([]CompanionStudioMaterializeResult, workers)
		errs := make([]error, workers)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range workers {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-start
				results[idx], errs[idx] = f.d.CompanionStudioMaterialize(session.ReplyID, "", true)
			}(i)
		}
		close(start)
		wg.Wait()

		wroteCount := 0
		finalRev := f.rev(t)
		for i := range workers {
			if errs[i] != nil {
				t.Fatalf("worker %d failed: %v", i, errs[i])
			}
			if results[i].PackRev != finalRev || results[i].Path != companionStateMachineFile {
				t.Fatalf("worker %d result = %+v (finalRev=%s)", i, results[i], finalRev)
			}
			if !results[i].AlreadyLocal {
				wroteCount++
			}
		}
		if wroteCount != 1 {
			t.Fatalf("wroteCount = %d, want 1", wroteCount)
		}
		requireCompanionSMEvent(t, f, seq, companionStudioSMUpdated, "materialize")
	})

	t.Run("concurrent_materialize_vs_direct_clip_put_never_clobbers", func(t *testing.T) {
		f := newCompanionClipFixture(t, "")
		session := companionStudioBind(t, f)
		rev0 := f.rev(t)
		customClip := companionTestClipV2("idle", `["expr","happy",0.77]`)
		body := companionTestPutBody(customClip, companionTestClipV2Entry("idle"))

		var matRes CompanionStudioMaterializeResult
		var matErr error
		var putCode int
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			matRes, matErr = f.d.CompanionStudioMaterialize(session.ReplyID, "idle", false)
		}()
		go func() {
			defer wg.Done()
			<-start
			w := f.author("PUT", companionTestClipV2Path("idle"), rev0, body)
			putCode = w.Code
		}()
		close(start)
		wg.Wait()

		if matErr != nil {
			t.Fatalf("materialize failed: %v", matErr)
		}
		disk := f.file(t, companionClipV2File("idle"))
		switch putCode {
		case 200:
			if !matRes.AlreadyLocal {
				t.Fatalf("PUT won but materialize claimed AlreadyLocal=false: %+v", matRes)
			}
			if !bytes.Equal(disk, []byte(customClip)) {
				t.Fatal("PUT won but custom clip bytes were clobbered")
			}
		case 412:
			if matRes.AlreadyLocal {
				t.Fatalf("materialize won but reported AlreadyLocal=true: %+v", matRes)
			}
			if !bytes.Equal(disk, companionBase().clips["idle"]) {
				t.Fatal("materialize won but base bytes are not on disk")
			}
		default:
			t.Fatalf("unexpected PUT status %d", putCode)
		}
	})

	t.Run("concurrent_materialize_vs_direct_sm_put_never_clobbers", func(t *testing.T) {
		f := newCompanionClipFixture(t, "")
		session := companionStudioBind(t, f)
		rev0 := f.rev(t)
		customSM := []byte("// authored first\nexport function update() { return { pose: 'ok' }; }\n")

		var matRes CompanionStudioMaterializeResult
		var matErr error
		var putCode int
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			matRes, matErr = f.d.CompanionStudioMaterialize(session.ReplyID, "", true)
		}()
		go func() {
			defer wg.Done()
			<-start
			w := companionSMPut(f, companionClipTestPack, rev0, "application/javascript", customSM)
			putCode = w.Code
		}()
		close(start)
		wg.Wait()

		if matErr != nil {
			t.Fatalf("SM materialize failed: %v", matErr)
		}
		disk := f.file(t, companionStateMachineFile)
		switch putCode {
		case 200:
			if !matRes.AlreadyLocal {
				t.Fatalf("SM PUT won but materialize claimed AlreadyLocal=false: %+v", matRes)
			}
			if !bytes.Equal(disk, customSM) {
				t.Fatal("SM PUT won but custom script was clobbered")
			}
		case 412:
			if matRes.AlreadyLocal {
				t.Fatalf("SM materialize won but reported AlreadyLocal=true: %+v", matRes)
			}
			if !bytes.Equal(disk, companionBase().script) {
				t.Fatal("SM materialize won but base script is not on disk")
			}
		default:
			t.Fatalf("unexpected SM PUT status %d", putCode)
		}
	})
}
