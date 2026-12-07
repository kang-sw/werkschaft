package wsdashboard

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func companionStudioPostContext(t *testing.T, f companionClipFixture, body string) {
	t.Helper()
	if w := f.author("POST", companionStudioRoute+"/context", "", []byte(body)); w.Code != 204 {
		t.Fatalf("context %d %s", w.Code, w.Body)
	}
}

func TestCompanionStudioStdListAndRead(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	list := f.d.CompanionStudioStdList()
	if len(list) != len(companionClipV2Std()) || list[0].Group != "motion" {
		t.Fatalf("std list %+v", list)
	}
	var found bool
	for _, clip := range list {
		if clip.Ref == "std:hand/phone-grip" {
			found = clip.Key == "phone_grip" && clip.Group == "hand" && clip.Name == "phone-grip" && clip.Bytes > 0
		}
	}
	if !found {
		t.Fatalf("std metadata %+v", list)
	}
	data, err := f.d.CompanionStudioStdRead("std:motion/nod")
	if err != nil || string(data) != string(companionClipV2Std()["std:motion/nod"]) {
		t.Fatalf("std read %v", err)
	}
	for _, ref := range []string{"", "std:motion/missing", "std:../motion/nod", "std:motion/../../etc", "/etc/passwd", "std:motion/nod.clip2.json"} {
		if _, err := f.d.CompanionStudioStdRead(ref); err == nil {
			t.Fatalf("bad ref %q accepted", ref)
		}
	}
}

func TestCompanionStudioToolUnpackBoundPackOnly(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	if _, err := f.d.CompanionStudioUnpack("unbound", "std:motion/nod", "", "", false); err == nil {
		t.Fatal("unbound unpack")
	}
	session := companionStudioBind(t, f)
	result, err := f.d.CompanionStudioUnpack(session.ReplyID, "std:motion/nod", "", "", false)
	if err != nil || result.Key != "nod" || result.Path != "clips-v2/nod.clip2.json" || result.Overwritten || result.PackRev == "" {
		t.Fatalf("unpack %+v %v", result, err)
	}
	if string(f.file(t, companionClipV2File("nod"))) != string(companionClipV2Std()["std:motion/nod"]) {
		t.Fatal("verbatim bytes")
	}
	if _, err := f.d.CompanionStudioUnpack(session.ReplyID, "std:motion/nod", "", "", false); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("collision %v", err)
	}
	if _, err := f.d.CompanionStudioUnpack(session.ReplyID, "std:motion/missing", "", "", false); err == nil || strings.Contains(err.Error(), "already exists") {
		t.Fatalf("non-collision refusal masked: %v", err)
	}
	if result, err = f.d.CompanionStudioUnpack(session.ReplyID, "std:motion/nod", "", "", true); err != nil || !result.Overwritten {
		t.Fatalf("overwrite %+v %v", result, err)
	}
	if result, err = f.d.CompanionStudioUnpack(session.ReplyID, "std:hand/phone-grip", "my_grip", "", false); err != nil || result.Key != "my_grip" {
		t.Fatalf("target key %+v %v", result, err)
	}
	var doc struct{ Key string }
	if err := json.Unmarshal(f.file(t, companionClipV2File("my_grip")), &doc); err != nil || doc.Key != "my_grip" {
		t.Fatalf("renamed key %q %v", doc.Key, err)
	}
	for _, tc := range []struct{ ref, key string }{
		{"std:motion/missing", ""}, {"../pack.json", ""}, {"std:motion/nod", "../escape"}, {"std:motion/nod", "Bad Key"}, {"std:motion/nod", "idle"},
	} {
		if _, err := f.d.CompanionStudioUnpack(session.ReplyID, tc.ref, tc.key, "", true); err == nil {
			t.Fatalf("unpack %+v accepted", tc)
		}
	}
	f.absent(t, "escape.clip2.json")
	events := companionStudioRecords(t, f.d, 0)
	if len(events) == 0 || events[len(events)-1].Source != "unpack" || events[len(events)-1].Key != "my_grip" {
		t.Fatalf("unpack SSE %+v", events)
	}
}

func TestCompanionStudioToolUnpackSentinelSeedsAndPreviews(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioBind(t, f)
	for _, sentinel := range companionSentinelKeys {
		test := struct{ sentinel, ref string }{sentinel, "std:motion/" + sentinel}
		result, err := f.d.CompanionStudioUnpack(session.ReplyID, test.ref, "", test.sentinel, false)
		if err != nil || result.Key != test.sentinel || result.Path != "clips-v2/"+test.sentinel+".clip2.json" {
			t.Fatalf("%s result=%+v err=%v", test.sentinel, result, err)
		}
		pack := f.pack(t, companionClipTestPack)
		if _, ok := pack.catalog.v2.sentinels[test.sentinel]; !ok || companionTestHasAction(pack, test.sentinel) {
			t.Fatalf("%s was not bound as a sentinel", test.sentinel)
		}
		preview, err := f.d.CompanionStudioPreview(context.Background(), session.ReplyID, CompanionStudioPreviewCommand{Action: "select", ClipKey: test.sentinel})
		if err != nil || preview.Connected || preview.Acked {
			t.Fatalf("%s preview=%+v err=%v", test.sentinel, preview, err)
		}
	}
	plain := newCompanionClipFixture(t, "")
	plainSession := companionStudioBind(t, plain)
	if _, err := plain.d.CompanionStudioUnpack(plainSession.ReplyID, "std:motion/laptop_work", "", "", false); err == nil || !strings.Contains(err.Error(), "sentinel keys cannot be unpacked into actions") {
		t.Fatalf("ordinary sentinel unpack error=%v", err)
	}
	if _, err := f.d.CompanionStudioUnpack(session.ReplyID, "std:motion/laptop_work", "other", "laptop_work", false); err == nil || !strings.Contains(err.Error(), "target_key cannot be combined with sentinel") {
		t.Fatalf("conflicting target_key/sentinel error=%v", err)
	}
	if _, err := f.d.CompanionStudioUnpack(session.ReplyID, "std:motion/laptop_work", "", "idle", false); err == nil || !strings.Contains(err.Error(), companionSentinelSeedError) {
		t.Fatalf("invalid sentinel/ref error=%v", err)
	}
}

func TestCompanionStudioToolUnpackSentinelOverwriteOrphan(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioBind(t, f)
	if err := os.MkdirAll(filepath.Join(f.dir, companionClipsV2DirName), 0o755); err != nil {
		t.Fatal(err)
	}
	orphan := []byte(companionTestClipV2("laptop_work", `["expr","happy",0.8]`))
	path := filepath.Join(f.dir, companionClipsV2DirName, "laptop_work"+companionClipV2Ext)
	if err := os.WriteFile(path, orphan, 0o644); err != nil {
		t.Fatal(err)
	}
	f.d.companionPacks.reload(f.opts())
	if _, err := f.d.CompanionStudioUnpack(session.ReplyID, "std:motion/laptop_work", "", "laptop_work", false); err == nil {
		t.Fatal("orphan was accepted without overwrite")
	}
	result, err := f.d.CompanionStudioUnpack(session.ReplyID, "std:motion/laptop_work", "", "laptop_work", true)
	if err != nil || !result.Overwritten || result.Key != "laptop_work" || result.Path != "clips-v2/laptop_work.clip2.json" {
		t.Fatalf("overwrite result=%+v err=%v", result, err)
	}
	if got := string(f.file(t, companionClipV2File("laptop_work"))); got != string(companionClipV2Std()["std:motion/laptop_work"]) {
		t.Fatal("overwrite did not replace orphan bytes")
	}
}

func TestCompanionStudioContextSelectionNoneAndDeselect(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioBind(t, f)
	text := f.d.CompanionStudioContext(session.ReplyID)
	for _, want := range []string{"selection: none", "local_clips_v2: (none locally owned; inspect inherited_clips_v2 before creating assets)", "vrm: (not loaded)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q: %s", want, text)
		}
	}
	companionStudioPostContext(t, f, `{"pack_id":"studio","clip_key":"wave","source_kind":"pack","playing":true,"duration_s":1.5,"playhead_s":0.5,"selected_cue_index":1,
		"validation_errors":["steps[2]: unknown bone"],"vrm":{"name":"Alicia","spec_version":"1.0","bones":["hips","spine","chest"],"expressions":["happy","blink"]}}`)
	text = f.d.CompanionStudioContext(session.ReplyID)
	for _, want := range []string{"selection: pack", "clip_key: wave", "playing: true", "duration_s: 1.5", "revision: 1", "vrm: Alicia (spec 1.0)", "vrm_bones 3: hips, spine, chest", "vrm_expressions 2: happy, blink", "studio.inspect", "preview_validation_errors: steps[2]: unknown bone"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q: %s", want, text)
		}
	}
	// Deselection must not leak the stale clip.
	companionStudioPostContext(t, f, `{"pack_id":"studio","selection_state":"none","clip_key":"wave","source_kind":"pack","vrm":{"name":"Alicia","spec_version":"1.0"}}`)
	text = f.d.CompanionStudioContext(session.ReplyID)
	if !strings.Contains(text, "selection: none") || strings.Contains(text, "clip_key: wave") || !strings.Contains(text, "revision: 2") {
		t.Fatalf("stale deselect: %s", text)
	}
	companionStudioPostContext(t, f, `{"pack_id":"studio"}`)
	if text = f.d.CompanionStudioContext(session.ReplyID); strings.Contains(text, "Alicia") || !strings.Contains(text, "vrm: (not loaded)") {
		t.Fatalf("unload kept VRM: %s", text)
	}
	if _, err := f.d.CompanionStudioUnpack(session.ReplyID, "std:motion/wave", "", "", false); err != nil {
		t.Fatal(err)
	}
	if text = f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(text, "local_clips_v2: wave") {
		t.Fatalf("local clips: %s", text)
	}
	for _, body := range []string{
		`{"pack_id":"studio","selection_state":"bogus"}`,
		`{"pack_id":"studio","vrm":{"bones":["` + strings.Repeat("x", 65) + `"]}}`,
		`{"pack_id":"studio","validation_errors":["1","2","3","4","5","6","7","8","9"]}`,
		`{"pack_id":"studio","duration_s":-1}`,
	} {
		if w := f.author("POST", companionStudioRoute+"/context", "", []byte(body)); w.Code != 400 {
			t.Fatalf("invalid context accepted %s: %d", body, w.Code)
		}
	}
}

func TestCompanionStudioInspectMemoryOnly(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioBind(t, f)
	if _, err := f.d.CompanionStudioUnpack(session.ReplyID, "std:motion/nod", "", "", false); err != nil {
		t.Fatal(err)
	}
	companionStudioPostContext(t, f, `{"pack_id":"studio","clip_key":"nod","source_kind":"pack","playhead_s":0.25,"vrm":{"name":"m","spec_version":"1.0","bones":["hips"],"expressions":["happy"]}}`)
	ops := 0
	f.d.companionPacks.trace = func(string) { ops++ }
	t.Cleanup(func() { f.d.companionPacks.trace = nil })
	out, err := f.d.CompanionStudioInspect(session.ReplyID)
	if err != nil {
		t.Fatal(err)
	}
	if out.PackID != "studio" || out.PackDir != session.Cwd || len(out.LocalClips) != 1 || out.LocalClips[0] != "nod" || len(out.CatalogActions) != 1 ||
		!out.ClipCatalog || out.StateMachineJS || out.BrowserConnected || out.Selection.SelectionState != "pack" || out.Selection.Playhead != 0.25 ||
		out.Selection.Revision != 1 || out.VRM == nil || out.VRM.Bones[0] != "hips" {
		t.Fatalf("inspect %+v", out)
	}
	if ops != 0 {
		t.Fatalf("inspect fsops %d", ops)
	}
	if _, err := f.d.CompanionStudioInspect("unbound"); err == nil {
		t.Fatal("unbound inspect")
	}
}

func TestCompanionStudioPreviewDisconnectedAckAndTimeout(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioBind(t, f)
	ctx := context.Background()
	play := CompanionStudioPreviewCommand{Action: "play"}
	result, err := f.d.CompanionStudioPreview(ctx, session.ReplyID, play)
	if err != nil || result.Connected || result.Acked {
		t.Fatalf("disconnected %+v %v", result, err)
	}
	if len(companionStudioRecords(t, f.d, 0)) != 0 {
		t.Fatal("disconnected preview queued a command")
	}
	seek := -1.0
	for _, cmd := range []CompanionStudioPreviewCommand{
		{Action: "jump"}, {Action: "select"}, {Action: "select", ClipKey: "missing"}, {Action: "select", StdRef: "std:x/../y"},
		{Action: "select", ClipKey: "a", StdRef: "std:motion/nod"}, {Action: "seek"}, {Action: "seek", TimeSec: &seek}, {Action: "play", ClipKey: "nod"},
	} {
		if _, err := f.d.CompanionStudioPreview(ctx, session.ReplyID, cmd); err == nil {
			t.Fatalf("invalid preview %+v accepted", cmd)
		}
	}
	if _, err := f.d.CompanionStudioPreview(ctx, "unbound", play); err == nil {
		t.Fatal("unbound preview")
	}
	hub := f.d.companionStudioHub("studio")
	hub.mu.Lock()
	hub.clients++
	hub.mu.Unlock()
	t.Cleanup(func() { hub.mu.Lock(); hub.clients--; hub.mu.Unlock() })

	done := make(chan struct{})
	var acked CompanionStudioPreviewResult
	go func() {
		defer close(done)
		acked, err = f.d.CompanionStudioPreview(ctx, session.ReplyID, CompanionStudioPreviewCommand{Action: "select", StdRef: "std:motion/nod"})
	}()
	var id string
	wstestutil.Wait(t, "preview command published", func() (bool, string) {
		_, records, _ := hub.since(0)
		for _, rec := range records {
			if rec.name == "studio-preview" {
				var env struct{ ID, Action, StdRef string }
				_ = json.Unmarshal(rec.data, &env)
				id = env.ID
				return env.Action == "select" && id != "", string(rec.data)
			}
		}
		return false, "no preview record"
	})
	// The waiter registers before publication, so the ack cannot be lost.
	companionStudioPostContext(t, f, `{"pack_id":"studio","clip_key":"nod","source_kind":"std","clip_path":"std:motion/nod","preview_ack":"`+id+`"}`)
	wstestutil.WaitSignal(t, "preview ack", done)
	if err != nil || !acked.Connected || !acked.Acked || acked.CommandID != id || acked.Selection == nil || acked.Selection.SelectionState != "std" {
		t.Fatalf("ack %+v %v", acked, err)
	}

	old := companionStudioPreviewWait
	companionStudioPreviewWait = time.Millisecond
	t.Cleanup(func() { companionStudioPreviewWait = old })
	result, err = f.d.CompanionStudioPreview(ctx, session.ReplyID, play)
	if err != nil || !result.Connected || result.Acked || !strings.Contains(result.Note, "did not acknowledge") {
		t.Fatalf("timeout %+v %v", result, err)
	}
}

func TestCompanionStudioInspectInheritedAndPreviewMemoryOnly(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioBind(t, f)
	ops := 0
	f.d.companionPacks.trace = func(string) { ops++ }
	defer func() { f.d.companionPacks.trace = nil }()
	out, err := f.d.CompanionStudioInspect(session.ReplyID)
	if err != nil {
		t.Fatal(err)
	}
	if out.StateMachineJS || out.StateMachineSource != "inherited" || len(out.LocalClips) != 0 || out.ClipCatalog || len(out.CatalogActions) != 0 {
		t.Fatalf("local semantics changed: %+v", out)
	}
	if !slices.IsSorted(out.InheritedClips) || !slices.Contains(out.InheritedClips, "phone_browse") || !slices.Contains(out.InheritedClips, "coffee_sip") {
		t.Fatalf("inherited catalog: %v", out.InheritedClips)
	}
	for _, key := range out.InheritedClips {
		if _, err := f.d.CompanionStudioPreview(context.Background(), session.ReplyID, CompanionStudioPreviewCommand{Action: "select", ClipKey: key}); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
	}
	if ops != 0 {
		t.Fatalf("inspect/preview fsops: %d", ops)
	}
	if text := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(text, "studio.materialize") || !strings.Contains(text, "state_machine_source: inherited") {
		t.Fatal(text)
	}
}

func TestCompanionStudioInheritedVisibilityLocalSuppression(t *testing.T) {
	f := newCompanionClipFixture(t, `, "clips_v2":{"actions":[{"key":"coffee_sip"}],"sentinels":{"phone_browse":{"key":"phone_browse"}}}`)
	session := companionStudioBind(t, f)
	out, err := f.d.CompanionStudioInspect(session.ReplyID)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"phone_browse", "coffee_sip"} {
		if slices.Contains(out.InheritedClips, key) {
			t.Fatalf("local declaration did not suppress %s", key)
		}
		if _, err := f.d.CompanionStudioPreview(context.Background(), session.ReplyID, CompanionStudioPreviewCommand{Action: "select", ClipKey: key}); err == nil {
			t.Fatalf("broken local %s preview accepted", key)
		}
	}
}
