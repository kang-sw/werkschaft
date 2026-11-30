package wscred

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
)

// A stale .staged generation left behind after the registry already recovered
// must fail one write, not wedge every later write on EEXIST.
func TestAccountSlotRegistryWriteFailureRearmsRecovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, AccountSlotsFileName)
	reg := NewAccountSlotRegistry(path)
	t.Cleanup(reg.Close)

	if _, err := reg.AddSlot(AccountSlot{ID: "a", Harness: "codex", ConfigDir: filepath.Join(dir, "a")}); err != nil {
		t.Fatalf("first add: %v", err)
	}
	_, _, staged := GenerationPaths(path)
	if err := os.WriteFile(staged, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AddSlot(AccountSlot{ID: "b", Harness: "codex", ConfigDir: filepath.Join(dir, "b")}); err == nil {
		t.Fatal("write succeeded despite a stale staged generation")
	}
	if _, err := reg.AddSlot(AccountSlot{ID: "c", Harness: "codex", ConfigDir: filepath.Join(dir, "c")}); err != nil {
		t.Fatalf("write after a failed write stayed wedged: %v", err)
	}
	if _, err := os.Lstat(staged); !os.IsNotExist(err) {
		t.Fatalf("stale staged generation survived recovery: %v", err)
	}
	ids := map[string]bool{}
	for _, v := range reg.Slots("codex") {
		ids[v.ID] = true
	}
	if !ids["a"] || ids["b"] || !ids["c"] {
		t.Fatalf("slots after recovery = %v", ids)
	}
}

// A post-publish scrub failure leaves the new generation committed, so the
// change callback must still fire and a later mutation must succeed.
func TestAccountSlotRegistryPublishedWithScrubErrorStillNotifies(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("removing an open retiring generation is not portable on Windows")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, AccountSlotsFileName)
	reg := NewAccountSlotRegistry(path)
	t.Cleanup(reg.Close)
	var changes atomic.Int32
	reg.SetOnChange(func() { changes.Add(1) })

	if _, err := reg.AddSlot(AccountSlot{ID: "a", Harness: "codex", ConfigDir: filepath.Join(dir, "a")}); err != nil {
		t.Fatalf("first add: %v", err)
	}
	if changes.Load() != 1 {
		t.Fatalf("changes after first add = %d", changes.Load())
	}
	_, retiring, _ := GenerationPaths(path)
	revision := reg.Revision()
	reg.writeStep = func(step credentialWriteStep) {
		if step == credentialTruncated {
			// Make the final unlink of the retiring generation fail.
			if err := os.Remove(retiring); err != nil {
				t.Errorf("remove retiring: %v", err)
			}
		}
	}
	if _, err := reg.AddSlot(AccountSlot{ID: "b", Harness: "codex", ConfigDir: filepath.Join(dir, "b")}); err == nil {
		t.Fatal("expected the post-publish scrub error")
	}
	reg.writeStep = nil
	if changes.Load() != 2 {
		t.Fatalf("onChange not invoked for a published change: %d", changes.Load())
	}
	if reg.Revision() == revision {
		t.Fatal("revision did not advance for a published change")
	}
	found := false
	for _, v := range reg.Slots("codex") {
		found = found || v.ID == "b"
	}
	if !found {
		t.Fatal("published slot is missing from memory")
	}
	if err := reg.SetActive("codex", "b"); err != nil {
		t.Fatalf("mutation after a post-publish error: %v", err)
	}
	if changes.Load() != 3 {
		t.Fatalf("changes after follow-up = %d", changes.Load())
	}

	// SetActiveWithRevision and RemoveSlotWithRevision must also surface
	// published=true and the committed revision on a post-publish scrub error.
	reg.writeStep = func(step credentialWriteStep) {
		if step == credentialTruncated {
			_ = os.Remove(retiring)
		}
	}
	rev, published, err := reg.SetActiveWithRevision("codex", "a")
	reg.writeStep = nil
	if err == nil || !published || rev != 2 {
		t.Fatalf("SetActiveWithRevision on scrub error = (rev=%d, published=%v, err=%v), want (2, true, non-nil)", rev, published, err)
	}
	if id, gotRev := reg.ActiveSlotState("codex"); id != "a" || gotRev != 2 {
		t.Fatalf("ActiveSlotState after published scrub error = (%q, %d), want (a, 2)", id, gotRev)
	}

	reg.writeStep = func(step credentialWriteStep) {
		if step == credentialTruncated {
			_ = os.Remove(retiring)
		}
	}
	remRev, remPub, remErr := reg.RemoveSlotWithRevision("codex", "a")
	reg.writeStep = nil
	if remErr == nil || !remPub || remRev != 3 {
		t.Fatalf("RemoveSlotWithRevision on scrub error = (rev=%d, published=%v, err=%v), want (3, true, non-nil)", remRev, remPub, remErr)
	}
	if id, gotRev := reg.ActiveSlotState("codex"); id != DefaultAccountSlotID || gotRev != 3 {
		t.Fatalf("ActiveSlotState after published RemoveSlot scrub error = (%q, %d), want (default, 3)", id, gotRev)
	}
}

func TestMergeEntryClearsStaleOpenAIAccountID(t *testing.T) {
	old := json.RawMessage(`{"client_id":"c","account_id":"stale","future_field":1}`)
	merged, err := mergeEntry(old, openAIAccount{ClientID: "c", AccountID: ""})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(merged, &fields); err != nil {
		t.Fatal(err)
	}
	if got := string(fields["account_id"]); got != `""` {
		t.Fatalf("account_id = %s, want \"\" (stale value must be cleared)", got)
	}
	if string(fields["future_field"]) != "1" {
		t.Fatalf("unknown field not preserved: %s", merged)
	}
}

// Write a legacy edit while retaining the revision and provenance fields.
func legacySlotEdit(t *testing.T, path, id string, remove bool) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := decodeAccountSlotsDocument(raw)
	if err != nil {
		t.Fatal(err)
	}
	if remove {
		delete(doc.active, "codex")
		doc.slots = nil
	} else {
		doc.active["codex"] = id
	}
	raw, err = doc.encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestAccountSlotLoadPersistsSuccessiveLegacyRepairs(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, AccountSlotsFileName)
	reg := NewAccountSlotRegistry(path)
	t.Cleanup(reg.Close)
	if _, err := reg.AddSlot(AccountSlot{ID: "b", Harness: "codex", ConfigDir: filepath.Join(dir, "b")}); err != nil {
		t.Fatal(err)
	}
	if rev, pub, err := reg.SetActiveWithRevision("codex", "default"); err != nil || !pub || rev != 1 {
		t.Fatalf("initial = %d, %v, %v", rev, pub, err)
	}
	for i, id := range []string{"b", "default"} {
		legacySlotEdit(t, path, id, i == 1)
		next := NewAccountSlotRegistry(path)
		t.Cleanup(next.Close)
		writes := 0
		next.writeStep = func(step credentialWriteStep) {
			if step == credentialPublished {
				writes++
			}
		}
		if err := next.Load(); err != nil {
			t.Fatal(err)
		}
		want := uint64(i + 2)
		if gotID, rev := next.ActiveSlotState("codex"); gotID != id || rev != want {
			t.Fatalf("state = %s@%d, want %s@%d", gotID, rev, id, want)
		}
		if writes != 1 {
			t.Fatalf("repair writes = %d", writes)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		disk, err := decodeAccountSlotsDocument(raw)
		if err != nil {
			t.Fatal(err)
		}
		if disk.activeRevisions["codex"] != want || disk.activeRevSlots["codex"] != id {
			t.Fatalf("repair not durable: %+v", disk)
		}
		if err := next.Load(); err != nil {
			t.Fatal(err)
		}
		if writes != 1 {
			t.Fatalf("steady Load rewrote repair: %d", writes)
		}
		reg = next
	}
	if rev, pub, err := reg.SetActiveWithRevision("codex", "default"); err != nil || !pub || rev != 4 {
		t.Fatalf("switch = %d, %v, %v", rev, pub, err)
	}
	// A fresh matching-stamp startup also writes nothing.
	matching := NewAccountSlotRegistry(path)
	t.Cleanup(matching.Close)
	matching.writeStep = func(step credentialWriteStep) { t.Errorf("matching Load wrote at step %d", step) }
	if err := matching.Load(); err != nil {
		t.Fatal(err)
	}
	if err := matching.Load(); err != nil {
		t.Fatal(err)
	}
}

func TestAccountSlotLoadRepairPublicationErrors(t *testing.T) {
	for _, published := range []bool{false, true} {
		name := "unpublished"
		if published {
			name = "published_scrub_error"
		}
		t.Run(name, func(t *testing.T) {
			if published && runtime.GOOS == "windows" {
				t.Skip("removing open retiring generation is not portable on Windows")
			}
			dir := t.TempDir()
			path := filepath.Join(dir, AccountSlotsFileName)
			seed := NewAccountSlotRegistry(path)
			t.Cleanup(seed.Close)
			if _, err := seed.AddSlot(AccountSlot{ID: "b", Harness: "codex", ConfigDir: filepath.Join(dir, "b")}); err != nil {
				t.Fatal(err)
			}
			if err := seed.SetActive("codex", "default"); err != nil {
				t.Fatal(err)
			}
			legacySlotEdit(t, path, "b", false)
			reg := NewAccountSlotRegistry(path)
			t.Cleanup(reg.Close)
			_, retiring, staged := GenerationPaths(path)
			reg.writeStep = func(step credentialWriteStep) {
				target := ""
				if !published && step == credentialStaged {
					target = staged
				}
				if published && step == credentialTruncated {
					target = retiring
				}
				if target != "" {
					if err := os.Remove(target); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := reg.Load(); err == nil {
				t.Fatal("expected repair error")
			}
			ops := reg.ioOps.Load()
			for i := 0; i < 10; i++ {
				id, rev := reg.ActiveSlotState("codex")
				if published {
					if id != "b" || rev != 2 {
						t.Fatalf("published state = %s@%d", id, rev)
					}
				} else if id != "default" || rev != 0 {
					t.Fatalf("unpublished repair exposed: %s@%d", id, rev)
				}
			}
			if reg.ioOps.Load() != ops {
				t.Fatal("ActiveSlotState performed disk I/O")
			}
			reg.writeStep = nil
			// Explicit recovery must retry an unpublished repair, but never bump a
			// generation that was already published despite a scrub error.
			reg.mu.Lock()
			err := reg.loadLocked(true)
			reg.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if id, rev := reg.ActiveSlotState("codex"); id != "b" || rev != 2 {
				t.Fatalf("recovered = %s@%d", id, rev)
			}
		})
	}
}

func TestAccountSlotLoadDoesNotRepairFutureSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), AccountSlotsFileName)
	raw := []byte(`{"schema_version":2,"active":{},"active_revisions":{"codex":1},"active_rev_slots":{"codex":"b"},"slots":[]}`)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	reg := NewAccountSlotRegistry(path)
	t.Cleanup(reg.Close)
	reg.writeStep = func(step credentialWriteStep) { t.Errorf("future schema wrote at step %d", step) }
	if err := reg.Load(); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetActive("codex", "default"); err == nil {
		t.Fatal("future schema allowed mutation")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(raw) {
		t.Fatal("future schema changed on disk")
	}
	if id, rev := reg.ActiveSlotState("codex"); id != "default" || rev != 1 {
		t.Fatalf("future schema synthesized revision: %s@%d", id, rev)
	}
}
