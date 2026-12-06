package wsdashboard

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCompanionStudioValidationRetainsSiblingFailures(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	for _, key := range []string{"bad_a", "bad_b", "good"} {
		companionTestClipV2Put(t, f, key, companionTestClipV2(key, `["expr","happy",0.1]`))
	}
	session := companionStudioBind(t, f)
	for _, key := range []string{"bad_b", "bad_a"} {
		companionStudioWriteClip(t, f, key, companionTestClipV2(key, `["expr","happy",["</ws-studio-context>"]]`))
	}
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil {
		t.Fatal("invalid clips accepted")
	}
	before := f.d.CompanionStudioContext(session.ReplyID)
	if strings.Index(before, "clips-v2/bad_a") < 0 || strings.Index(before, "clips-v2/bad_a") >= strings.Index(before, "clips-v2/bad_b") {
		t.Fatalf("errors not ordered by path: %s", before)
	}
	if strings.Count(before, "</ws-studio-context>") != 1 || !strings.Contains(before, "&lt;/ws-studio-context&gt;") {
		t.Fatalf("unsafe validation context: %s", before)
	}
	companionTestClipV2Put(t, f, "good", companionTestClipV2("good", `["expr","happy",0.2]`))
	if got := f.d.CompanionStudioContext(session.ReplyID); got != before {
		t.Fatalf("sibling PUT erased errors: %s", got)
	}
	companionStudioWriteClip(t, f, "good", companionTestClipV2("good", `["expr","happy",0.3]`))
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	if got := f.d.CompanionStudioContext(session.ReplyID); got != before {
		t.Fatalf("sibling agent event erased errors: %s", got)
	}
	events := companionStudioRecords(t, f.d, 0)
	last := events[len(events)-1]
	if last.Key != "good" || last.Source != "agent" || last.Error != "" || last.Clip == nil {
		t.Fatalf("sibling event changed: %+v", last)
	}
	companionTestClipV2Put(t, f, "bad_a", companionTestClipV2("bad_a", `["expr","happy",0.4]`))
	got := f.d.CompanionStudioContext(session.ReplyID)
	if strings.Contains(got, "clips-v2/bad_a") || !strings.Contains(got, "clips-v2/bad_b") {
		t.Fatalf("repair cleared wrong errors: %s", got)
	}
	w := f.author(http.MethodDelete, companionTestClipV2Path("bad_b"), f.rev(t), nil)
	if w.Code != http.StatusOK {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if got := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(got, "last_validation_error: (none)") {
		t.Fatalf("delete retained error: %s", got)
	}
	companionStudioWriteClip(t, f, "draft", "invalid draft")
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil {
		t.Fatal("invalid draft accepted")
	}
	if err := os.Remove(filepath.Join(f.dir, companionClipV2File("draft"))); err != nil {
		t.Fatal(err)
	}
	if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
		t.Fatal(err)
	}
	if got := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(got, "last_validation_error: (none)") {
		t.Fatalf("removed draft retained error: %s", got)
	}
}

func TestCompanionStudioRejectedFilesAndRepair(t *testing.T) {
	for _, kind := range []string{"symlink", "directory", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			if kind == "symlink" && runtime.GOOS == "windows" {
				t.Skip("fixture symlink privilege")
			}
			f := newCompanionClipFixture(t, "")
			companionTestClipV2Put(t, f, "good", companionTestClipV2("good", `["expr","happy",0.1]`))
			session := companionStudioBind(t, f)
			path := filepath.Join(f.dir, companionClipV2File("rejected"))
			outside := filepath.Join(t.TempDir(), "outside.clip2.json")
			if err := os.WriteFile(outside, []byte("outside secret"), 0600); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "symlink":
				if err := os.Symlink(outside, path); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			case "oversized":
				if err := os.WriteFile(path, []byte(strings.Repeat("x", companionClipFileCap+1)), 0600); err != nil {
					t.Fatal(err)
				}
			}
			seq, _, _ := f.d.companionStudioHub("studio").since(0)
			ops := map[string]int{}
			f.d.companionPacks.trace = func(op string) { ops[op]++ }
			if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil {
				t.Fatal("rejected path accepted")
			}
			t.Logf("%s hook fsops: %v", kind, ops)
			events := companionStudioRecords(t, f.d, seq)
			if len(events) != 1 || events[0].Key != "rejected" || events[0].Error == "" || events[0].ETag != f.rev(t) || events[0].Clip != nil {
				t.Fatalf("rejected event: %+v", events)
			}
			reason := "plain file"
			if kind == "oversized" {
				reason = "256 KiB"
			}
			if !strings.Contains(events[0].Error, reason) {
				t.Fatalf("rejection reason: %+v", events[0])
			}
			if w := companionTestRequest(f.d, f.cookie, "GET", companionTestClipV2Path("good.clip2.json"), ""); w.Code != 200 {
				t.Fatalf("valid sibling unavailable: %d", w.Code)
			}
			if w := companionTestRequest(f.d, f.cookie, "GET", companionTestClipV2Path("rejected.clip2.json"), ""); w.Code != 404 {
				t.Fatalf("rejected bytes served: %d", w.Code)
			}
			if got := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(got, "rejected") || strings.Contains(got, "outside secret") {
				t.Fatalf("unsafe context: %s", got)
			}
			if data, err := os.ReadFile(outside); err != nil || string(data) != "outside secret" {
				t.Fatalf("outside file changed: %s %v", data, err)
			}
			// No rejected/unread bytes become revision-authorized overwrites.
			body := companionTestPutBody(companionTestClipV2("rejected", `["expr","happy",0.4]`), companionTestClipV2Entry("rejected"))
			if w := f.author("PUT", companionTestClipV2Path("rejected"), f.rev(t), body); w.Code != http.StatusConflict {
				t.Fatalf("unread target overwrite: %d %s", w.Code, w.Body)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			companionStudioWriteClip(t, f, "rejected", companionTestClipV2("rejected", `["expr","happy",0.5]`))
			if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
				t.Fatal(err)
			}
			if got := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(got, "last_validation_error: (none)") {
				t.Fatalf("repair retained error: %s", got)
			}
		})
	}
}

func TestCompanionStudioDirectoryFailuresRetainSnapshot(t *testing.T) {
	for _, kind := range []string{"scan cap", "directory symlink"} {
		t.Run(kind, func(t *testing.T) {
			if kind == "directory symlink" && runtime.GOOS == "windows" {
				t.Skip("fixture symlink privilege")
			}
			f := newCompanionClipFixture(t, "")
			companionTestClipV2Put(t, f, "good", companionTestClipV2("good", `["expr","happy",0.1]`))
			session := companionStudioBind(t, f)
			// Retain a separate clip error through the directory failure and recovery.
			companionStudioWriteClip(t, f, "bad", "invalid clip")
			if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil {
				t.Fatal("invalid clip accepted")
			}
			before := f.d.companionPacks.active.Load()
			rev := f.rev(t)
			dir := filepath.Join(f.dir, companionClipsV2DirName)
			backup := filepath.Join(f.dir, "saved-clips")
			if kind == "scan cap" {
				for i := 0; i <= companionStudioFilesMax; i++ {
					if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("extra-%03d.txt", i)), nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				if err := os.Rename(dir, backup); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(t.TempDir(), dir); err != nil {
					t.Fatal(err)
				}
			}
			seq, _, _ := f.d.companionStudioHub("studio").since(0)
			ops := map[string]int{}
			f.d.companionPacks.trace = func(op string) { ops[op]++ }
			if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err == nil {
				t.Fatal("directory failure ignored")
			}
			t.Logf("%s hook fsops: %v", kind, ops)
			if f.d.companionPacks.active.Load() != before || f.rev(t) != rev {
				t.Fatal("partial directory scan replaced snapshot/revision")
			}
			events := companionStudioRecords(t, f.d, seq)
			if len(events) != 1 || events[0].Key != "" || events[0].Path != "clips-v2/" || events[0].ETag != rev || events[0].Error == "" || events[0].Clip != nil {
				t.Fatalf("directory event: %+v", events)
			}
			if kind == "scan cap" && (!strings.Contains(events[0].Error, "256-file") || ops["readdir"] != 1 || ops["stat"] != 0 || ops["write"] != 0) {
				t.Fatalf("unbounded directory scan: %+v %v", events, ops)
			}
			if got := f.d.CompanionStudioContext(session.ReplyID); !strings.Contains(got, "clips-v2/:") || !strings.Contains(got, "clips-v2/bad") {
				t.Fatalf("directory/sibling context missing: %s", got)
			}
			if w := companionTestRequest(f.d, f.cookie, "GET", companionTestClipV2Path("good.clip2.json"), ""); w.Code != 200 {
				t.Fatalf("valid clip unavailable: %d", w.Code)
			}
			if kind == "scan cap" {
				for i := 0; i <= companionStudioFilesMax; i++ {
					if err := os.Remove(filepath.Join(dir, fmt.Sprintf("extra-%03d.txt", i))); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				if err := os.Remove(dir); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(backup, dir); err != nil {
					t.Fatal(err)
				}
			}
			if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
				t.Fatal(err)
			}
			if got := f.d.CompanionStudioContext(session.ReplyID); strings.Contains(got, "clips-v2/:") || !strings.Contains(got, "clips-v2/bad") {
				t.Fatalf("directory recovery cleared wrong errors: %s", got)
			}
		})
	}
}
