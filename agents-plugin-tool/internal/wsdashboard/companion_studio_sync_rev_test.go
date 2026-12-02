package wsdashboard

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func companionStudioEditManifest(t *testing.T, f companionClipFixture, old, replacement string) {
	t.Helper()
	path := filepath.Join(f.dir, companionManifestName)
	data := f.file(t, companionManifestName)
	if !bytes.Contains(data, []byte(old)) {
		t.Fatalf("pack.json lacks %q", old)
	}
	if err := os.WriteFile(path, bytes.Replace(data, []byte(old), []byte(replacement), 1), 0600); err != nil {
		t.Fatal(err)
	}
}

func companionStudioSeq(f companionClipFixture) int64 {
	seq, _, _ := f.d.companionStudioHub(companionClipTestPack).since(0)
	return seq
}

// requirePackEvent proves the browser's next If-Match is fresh: exactly one
// keyless pack.json event carries the current revision, and a save with it
// is accepted rather than refused with 412.
func requireCompanionStudioPackEvent(t *testing.T, f companionClipFixture, seq int64, oldRev string) {
	t.Helper()
	rev := f.rev(t)
	if rev == oldRev {
		t.Fatal("revision unchanged")
	}
	events := companionStudioRecords(t, f.d, seq)
	if len(events) != 1 || events[0].Key != "" || events[0].Path != companionManifestName || events[0].ETag != rev || events[0].Error != "" || events[0].Source != "agent" {
		t.Fatalf("pack events %+v (rev %s)", events, rev)
	}
	body := companionTestPutBody(companionTestClipV2("hello", `["expr","happy",0.9]`), companionTestClipV2Entry("hello"))
	if w := f.author("PUT", companionTestClipV2Path("hello"), events[0].ETag, body); w.Code != 200 {
		t.Fatalf("save with event ETag: %d %s", w.Code, w.Body)
	}
}

func TestCompanionStudioSyncManifestOnlyEditPublishesETag(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	companionTestClipV2Put(t, f, "hello", companionTestClipV2("hello", `["expr","happy",0.3]`))
	session := companionStudioBind(t, f)
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	oldRev, seq := f.rev(t), companionStudioSeq(f)
	companionStudioEditManifest(t, f, `"expose": true`, `"expose": false`)
	edited := f.file(t, companionManifestName)
	ops := map[string]int{}
	f.d.companionPacks.trace = func(op string) { ops[op]++ }
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	if ops["write"] != 0 || !bytes.Equal(f.pack(t, companionClipTestPack).manifest, edited) {
		t.Fatalf("agent pack.json not adopted verbatim: ops %v", ops)
	}
	if entry := f.pack(t, companionClipTestPack).catalog.v2.actions[0]; entry.Expose {
		t.Fatalf("catalog edit unseen: %+v", entry)
	}
	f.d.companionPacks.trace = nil
	requireCompanionStudioPackEvent(t, f, seq, oldRev)
}

func TestCompanionStudioSyncDraftDeletionPublishesETag(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	companionTestClipV2Put(t, f, "hello", companionTestClipV2("hello", `["expr","happy",0.3]`))
	session := companionStudioBind(t, f)
	// A sentinel draft is never auto-cataloged, so it stays an uncatalogued file.
	companionStudioWriteClip(t, f, "laptop_work", companionTestClipV2("laptop_work", `["expr","happy",0.3]`))
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil {
		t.Fatal("sentinel draft accepted")
	}
	oldRev, seq := f.rev(t), companionStudioSeq(f)
	if err := os.Remove(filepath.Join(f.dir, companionClipsV2DirName, "laptop_work"+companionClipV2Ext)); err != nil {
		t.Fatal(err)
	}
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	requireCompanionStudioPackEvent(t, f, seq, oldRev)
}

func TestCompanionStudioSyncReformattedManifestStaysWritable(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	companionTestClipV2Put(t, f, "hello", companionTestClipV2("hello", `["expr","happy",0.3]`))
	session := companionStudioBind(t, f)
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	oldRev, seq := f.rev(t), companionStudioSeq(f)
	var compact bytes.Buffer
	if err := json.Compact(&compact, f.file(t, companionManifestName)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, companionManifestName), compact.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.pack(t, companionClipTestPack).manifest, compact.Bytes()) {
		t.Fatal("snapshot kept the previous pack.json spelling")
	}
	// Saves, catalog edits and forks drift-check these exact bytes.
	requireCompanionStudioPackEvent(t, f, seq, oldRev)
}

func TestCompanionStudioSyncRechecksManifestBeforeWrite(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioBind(t, f)
	raw := companionTestClipV2("new_motion", `["expr","happy",0.3]`)
	companionStudioWriteClip(t, f, "new_motion", raw)
	rev := f.rev(t)
	agent := false
	f.d.companionPacks.trace = func(op string) {
		// The concurrent agent write lands after the scan read pack.json.
		if op == "readdir" && !agent {
			agent = true
			companionStudioEditManifest(t, f, `"animations"`, `"agent_note": "kept", "animations"`)
		}
	}
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil || !strings.Contains(err.Error(), "changed during") {
		t.Fatalf("concurrent pack.json write not detected: %v", err)
	}
	f.d.companionPacks.trace = nil
	if !strings.Contains(string(f.file(t, companionManifestName)), `"agent_note": "kept"`) || f.rev(t) != rev {
		t.Fatal("agent pack.json write overwritten or snapshot replaced")
	}
	// The agent write's own hook rescans and catalogs on top of its edit.
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	manifest := string(f.file(t, companionManifestName))
	if !strings.Contains(manifest, `"agent_note"`) || len(f.pack(t, companionClipTestPack).catalog.v2.actions) != 1 {
		t.Fatalf("rescan lost the agent edit or the draft: %s", manifest)
	}
}

func TestCompanionStudioSyncRacyMtimeRereads(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	session := companionStudioBind(t, f)
	path := filepath.Join(f.dir, companionClipsV2DirName, "fresh"+companionClipV2Ext)
	write := func(value string, mtime time.Time) {
		t.Helper()
		companionStudioWriteClip(t, f, "fresh", companionTestClipV2("fresh", `["expr","happy",`+value+`]`))
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	// An mtime not safely older than the read may hide a same-size rewrite.
	racy := time.Now().Add(time.Hour)
	write("0.4", racy)
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	seq := companionStudioSeq(f)
	write("0.5", racy)
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	events := companionStudioRecords(t, f.d, seq)
	if len(events) != 1 || events[0].Key != "fresh" || !strings.Contains(string(events[0].Clip), "0.5") {
		t.Fatalf("same-size same-mtime rewrite missed: %+v", events)
	}
	// A settled mtime keeps the no-reread fast path.
	write("0.6", time.Now().Add(-time.Hour))
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	ops := map[string]int{}
	f.d.companionPacks.trace = func(op string) { ops[op]++ }
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	if ops["read"] != 1 {
		t.Fatalf("settled clip reread: %v", ops)
	}
}
