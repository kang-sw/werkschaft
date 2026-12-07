package wsdashboard

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func companionStudioWriteClip(t *testing.T, f companionClipFixture, key, raw string) {
	t.Helper()
	dir := filepath.Join(f.dir, companionClipsV2DirName)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, key+companionClipV2Ext), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
}

func companionStudioRecords(t *testing.T, d *Daemon, after int64) []companionStudioEvent {
	t.Helper()
	_, records, _ := d.companionStudioHub("studio").since(after)
	var events []companionStudioEvent
	for _, record := range records {
		var event companionStudioEvent
		if err := json.Unmarshal(record.data, &event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	return events
}

func TestCompanionStudioSyncValidationRevisionAndRepair(t *testing.T) {
	f := newCompanionClipFixture(t, `,"future":{"keep":[1, 2]}`)
	valid := companionTestClipV2("hello", `["blend","std:hand/open"]`)
	companionTestClipV2Put(t, f, "hello", valid)
	companionTestClipV2Put(t, f, "unchanged", companionTestClipV2("unchanged", `["expr","happy",0.3]`))
	session := companionStudioBind(t, f)
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	ops := map[string]int{}
	f.d.companionPacks.trace = func(op string) { ops[op]++ }
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	t.Logf("unchanged two-file hook fsops: %v", ops)
	if ops["write"] != 0 || ops["readdir"] != 1 {
		t.Fatalf("unchanged operations %v", ops)
	}
	for _, key := range []string{"hello", "new_draft"} {
		t.Run(key, func(t *testing.T) {
			oldRev := f.rev(t)
			seq, _, _ := f.d.companionStudioHub("studio").since(0)
			companionStudioWriteClip(t, f, key, `{"schema":"ws-companion-clip/v2","key":"`+key+`","steps":[["bone","head"]]}`)
			clear(ops)
			if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil {
				t.Fatal("invalid file accepted")
			}
			t.Logf("rejected %s hook fsops: %v", key, ops)
			rev := f.rev(t)
			if rev == oldRev {
				t.Fatal("rejected bytes not in revision")
			}
			events := companionStudioRecords(t, f.d, seq)
			if len(events) != 1 || events[0].Error == "" || events[0].ETag != rev || events[0].Path != companionClipV2File(key) {
				t.Fatalf("error events %+v", events)
			}
			if !strings.Contains(f.d.CompanionStudioContext(session.ReplyID), "invalid") {
				t.Fatal("missing ambient validation")
			}
			if w := companionTestRequest(f.d, f.cookie, "GET", companionTestClipV2Path("unchanged.clip2.json"), ""); w.Code != 200 {
				t.Fatalf("unchanged clip disabled: %d", w.Code)
			}
			repair := companionTestClipV2(key, `["expr","happy",0.4]`)
			body := companionTestPutBody(repair, companionTestClipV2Entry(key))
			if w := f.author("PUT", companionTestClipV2Path(key), oldRev, body); w.Code != 412 {
				t.Fatalf("stale repair %d %s", w.Code, w.Body)
			}
			// Revision coverage does not authorize bytes written after the hook.
			companionStudioWriteClip(t, f, key, `{"different":"invalid"}`)
			if w := f.author("PUT", companionTestClipV2Path(key), rev, body); w.Code != 409 {
				t.Fatalf("drift repair %d %s", w.Code, w.Body)
			}
			if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil {
				t.Fatal("drift invalid file accepted")
			}
			clear(ops)
			if w := f.author("PUT", companionTestClipV2Path(key), f.rev(t), body); w.Code != 200 {
				t.Fatalf("repair PUT %d %s", w.Code, w.Body)
			}
			t.Logf("repair %s PUT fsops: %v", key, ops)
			if w := companionTestRequest(f.d, f.cookie, "GET", companionTestClipV2Path(key+companionClipV2Ext), ""); w.Code != 200 || w.Body.String() != repair {
				t.Fatalf("repair GET %d %s", w.Code, w.Body)
			}
		})
	}
	if !strings.Contains(string(f.file(t, "pack.json")), `"future": {"keep":[1, 2]}`) {
		t.Fatal("raw future member lost")
	}
}

func TestCompanionStudioSyncAutoCatalogAndRejections(t *testing.T) {
	for _, test := range []struct{ name, extra, key, reason string }{
		{"new", "", "new_motion", ""},
		{"sentinel", "", "laptop_work", "sentinel"},
		{"v1_catalog", `,"actions":[{"key":"new_motion","kind":"clip","file":"clips/new_motion.clip.json"}]`, "new_motion", "legacy"},
		{"v1_file", "", "new_motion", "legacy"},
		{"cap", `,"clips_v2":{"actions":[` + companionStudioCapEntries() + `]}`, "new_motion", "64-entry"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newCompanionClipFixture(t, test.extra)
			session := companionStudioBind(t, f)
			if test.name == "v1_file" {
				if err := os.MkdirAll(filepath.Join(f.dir, "clips"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(f.dir, "clips/new_motion.clip.json"), []byte("invalid v1"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			raw := `{"schema":"ws-companion-clip/v2","key":"` + test.key + `","steps":[["at",0.25],["expr","happy",0.5,{"dur":0.75}]]}`
			companionStudioWriteClip(t, f, test.key, raw)
			before := f.rev(t)
			err := f.d.NotifyCompanionStudioFiles(session.ReplyID)
			events := companionStudioRecords(t, f.d, 0)
			if len(events) != 1 {
				t.Fatalf("events %+v", events)
			}
			if test.reason != "" {
				if err == nil || !strings.Contains(events[0].Error, test.reason) || before == f.rev(t) {
					t.Fatalf("rejection %v %+v", err, events)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if events[0].Source != "agent" || events[0].Error != "" || string(events[0].Clip) != raw {
				t.Fatalf("update %+v", events)
			}
			pack := f.pack(t, "studio")
			if len(pack.catalog.v2.actions) != 1 {
				t.Fatalf("catalog %+v", pack.catalog.v2.actions)
			}
			entry := pack.catalog.v2.actions[0]
			if entry.Expose || entry.Duration == nil || *entry.Duration != 1 || entry.effectiveLoop() {
				t.Fatalf("auto entry %+v", entry)
			}
			if w := f.author("PUT", companionTestClipV2Path(test.key), f.rev(t), companionTestPutBody(raw, companionTestClipV2Entry(test.key))); w.Code != 200 {
				t.Fatalf("auto-catalog PUT %d %s", w.Code, w.Body)
			}
		})
	}
}

func companionStudioCapEntries() string {
	var entries []string
	for i := range companionActionsMax {
		entries = append(entries, fmt.Sprintf(`{"key":"entry_%d","expose":false}`, i))
	}
	return strings.Join(entries, ",")
}

func TestCompanionStudioSSEAgentPutAndMemory(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioBind(t, f)
	ops := 0
	f.d.companionPacks.trace = func(string) { ops++ }
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = "127.0.0.1:43210"
		r.AddCookie(f.cookie)
		f.d.Handler().ServeHTTP(w, r)
	}))
	defer server.Close()
	req, _ := http.NewRequestWithContext(ctx, "GET", server.URL+companionStudioRoute+"/events?pack_id=studio", nil)
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("SSE %d", resp.StatusCode)
	}
	reader := bufio.NewReader(resp.Body)
	if line, err := reader.ReadString('\n'); err != nil || line != ": connected\n" {
		t.Fatalf("connect %q %v", line, err)
	}
	if ops != 0 {
		t.Fatalf("SSE open fsops %d", ops)
	}
	t.Logf("SSE open: %d fsops", ops)
	companionStudioWriteClip(t, f, "fresh", companionTestClipV2("fresh", `["expr","happy",0.4]`))
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	readEvent := func(want, source string) {
		t.Helper()
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if line == "event: "+want+"\n" {
				data, err := reader.ReadString('\n')
				if err != nil || !strings.Contains(data, source) {
					t.Fatalf("SSE data %q %v", data, err)
				}
				break
			}
		}
	}
	readEvent("clip-v2-updated", `"source":"agent"`)
	companionStudioWriteClip(t, f, "fresh", `{invalid`)
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil {
		t.Fatal("invalid accepted")
	}
	readEvent("clip-v2-error", `"etag":"`+f.rev(t)+`"`)
	companionTestClipV2Put(t, f, "fresh", companionTestClipV2("fresh", `["expr","happy",0.7]`))
	readEvent("clip-v2-updated", `"source":"put"`)
	// A pack.json-only agent edit still reaches the stream with the new ETag.
	companionStudioEditManifest(t, f, "Companion movement", "Agent catalog edit")
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	readEvent("clip-v2-updated", `"path":"pack.json","etag":"`+f.rev(t)+`"`)
	before := ops
	f.d.companionStudioSaved("studio", "fresh", "put")
	_ = f.d.CompanionStudioContext(session.ReplyID)
	if ops != before {
		t.Fatal("memory event/context performed IO")
	}
	t.Logf("event publish + model context: %d fsops", ops-before)
	cancel()
}

func TestCompanionStudioSyncEvictsRenamedAndDeletedLocalClips(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioBind(t, f)

	// Case 1: invalid uncatalogued draft repaired by file rename drops old key & stale error.
	companionStudioWriteClip(t, f, "bad_draft", `{"schema":"ws-companion-clip/v2","key":"wrong_key","steps":[["expr","happy",0.4]]}`)
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil {
		t.Fatal("mismatched key draft accepted")
	}
	if err := os.Rename(
		filepath.Join(f.dir, companionClipV2File("bad_draft")),
		filepath.Join(f.dir, companionClipV2File("wrong_key")),
	); err != nil {
		t.Fatal(err)
	}
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatalf("sync after repair rename: %v", err)
	}
	inspect, err := f.d.CompanionStudioInspect(session.ReplyID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(inspect.LocalClips, []string{"wrong_key"}) || len(inspect.FileErrors) != 0 {
		t.Fatalf("inspect retained stale clip or error after rename: %+v", inspect)
	}
	if ctxText := f.d.CompanionStudioContext(session.ReplyID); strings.Contains(ctxText, "bad_draft") || !strings.Contains(ctxText, "local_clips_v2: wrong_key") || !strings.Contains(ctxText, "last_validation_error: (none)") {
		t.Fatalf("context retained stale state after rename: %s", ctxText)
	}
	if _, err := f.d.CompanionStudioPreview(context.Background(), session.ReplyID, CompanionStudioPreviewCommand{Action: "select", ClipKey: "bad_draft"}); err == nil {
		t.Fatal("preview select accepted evicted source key")
	}
	if _, err := f.d.CompanionStudioPreview(context.Background(), session.ReplyID, CompanionStudioPreviewCommand{Action: "select", ClipKey: "wrong_key"}); err != nil {
		t.Fatalf("preview select rejected renamed target key: %v", err)
	}

	// Case 2: deleted declared clip is evicted from local_clips_v2 immediately, and removing its
	// pack.json catalog entry clears its missing-file validation error without stale leftovers.
	if err := os.Remove(filepath.Join(f.dir, companionClipV2File("wrong_key"))); err != nil {
		t.Fatal(err)
	}
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil {
		t.Fatal("missing declared clip succeeded without manifest update")
	}
	inspect, err = f.d.CompanionStudioInspect(session.ReplyID)
	if err != nil {
		t.Fatal(err)
	}
	if len(inspect.LocalClips) != 0 || len(inspect.FileErrors) != 1 || !strings.Contains(inspect.FileErrors[0], "clips-v2/wrong_key.clip2.json") {
		t.Fatalf("expected wrong_key evicted from LocalClips with missing-file error: %+v", inspect)
	}
	if ctxText := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(ctxText, "local_clips_v2: (none locally owned") {
		t.Fatalf("local_clips_v2 retained deleted declared clip: %s", ctxText)
	}
	if _, err := f.d.CompanionStudioPreview(context.Background(), session.ReplyID, CompanionStudioPreviewCommand{Action: "select", ClipKey: "wrong_key"}); err == nil {
		t.Fatal("preview select accepted deleted declared clip")
	}
	// Recreating the evicted key via author PUT is unblocked cleanly.
	recreated := companionTestClipV2("wrong_key", `["expr","happy",0.6]`)
	if w := f.author("PUT", companionTestClipV2Path("wrong_key"), f.rev(t), companionTestPutBody(recreated, companionTestClipV2Entry("wrong_key"))); w.Code != http.StatusOK {
		t.Fatalf("PUT recreate evicted declared clip: %d %s", w.Code, w.Body)
	}
	if err := os.Remove(filepath.Join(f.dir, companionClipV2File("wrong_key"))); err != nil {
		t.Fatal(err)
	}
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil {
		t.Fatal("expected missing error after delete before manifest update")
	}
	// Now drop the missing declaration from pack.json: stale missing-file error must clear.
	cleanManifest := companionTestVRMManifest(companionClipTestPack, "model.vrm", `,"animations":{"wave":"wave.vrma"}`)
	if err := os.WriteFile(filepath.Join(f.dir, companionManifestName), cleanManifest, 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatalf("sync after removing dropped declaration: %v", err)
	}
	inspect, err = f.d.CompanionStudioInspect(session.ReplyID)
	if err != nil {
		t.Fatal(err)
	}
	if len(inspect.LocalClips) != 0 || len(inspect.FileErrors) != 0 {
		t.Fatalf("expected clean snapshot after removing dropped declaration: %+v", inspect)
	}

	// Case 3: connected preview reload sees refreshed revision and clips immediately after rename+sync.
	companionStudioWriteClip(t, f, "alpha", companionTestClipV2("alpha", `["expr","happy",0.2]`))
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	oldRev := f.rev(t)
	if err := os.Rename(
		filepath.Join(f.dir, companionClipV2File("alpha")),
		filepath.Join(f.dir, companionClipV2File("beta")),
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, companionClipV2File("beta")), []byte(companionTestClipV2("beta", `["expr","happy",0.5]`)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, companionManifestName), cleanManifest, 0600); err != nil {
		t.Fatal(err)
	}
	seq := companionStudioSeq(f)
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatalf("sync after rename + manifest cleanup: %v", err)
	}
	inspect, err = f.d.CompanionStudioInspect(session.ReplyID)
	if err != nil {
		t.Fatal(err)
	}
	if inspect.PackRev == oldRev || !slices.Equal(inspect.LocalClips, []string{"beta"}) || len(inspect.FileErrors) != 0 {
		t.Fatalf("unexpected inspect after rename + manifest cleanup: %+v", inspect)
	}
	hub := f.d.companionStudioHub(companionClipTestPack)
	hub.mu.Lock()
	hub.clients++
	hub.mu.Unlock()
	t.Cleanup(func() { hub.mu.Lock(); hub.clients--; hub.mu.Unlock() })
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	var reloadRes CompanionStudioPreviewResult
	var reloadErr error
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "reload goroutine joined", done)
	})
	go func() {
		defer close(done)
		reloadRes, reloadErr = f.d.CompanionStudioPreview(ctx, session.ReplyID, CompanionStudioPreviewCommand{Action: "reload"})
	}()
	var cmdID string
	wstestutil.Wait(t, "reload command published after rename", func() (bool, string) {
		_, recs, _ := hub.since(seq)
		for _, rec := range recs {
			if rec.name == "studio-preview" {
				var env struct{ ID, Action string }
				_ = json.Unmarshal(rec.data, &env)
				if env.Action == "reload" && env.ID != "" {
					cmdID = env.ID
					return true, string(rec.data)
				}
			}
		}
		return false, "waiting for studio-preview reload"
	})
	if w := f.author("POST", companionStudioRoute+"/context", "", []byte(`{"pack_id":"studio","clip_key":"beta","source_kind":"pack","preview_ack":"`+cmdID+`"}`)); w.Code != http.StatusNoContent {
		t.Fatalf("reload ack context %d %s", w.Code, w.Body)
	}
	wstestutil.WaitSignal(t, "reload ack returned", done)
	if reloadErr != nil || !reloadRes.Acked || reloadRes.Selection == nil || reloadRes.Selection.ClipKey != "beta" {
		t.Fatalf("reload result %+v err=%v", reloadRes, reloadErr)
	}
}
