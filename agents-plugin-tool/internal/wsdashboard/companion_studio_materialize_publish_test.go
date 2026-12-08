package wsdashboard

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Native file writers do not acquire the store locks. The rename fault hook
// places authored bytes in the gap between the absence check and publication.
func TestCompanionStudioMaterializeAtomicNoReplace(t *testing.T) {
	for _, asset := range []struct {
		name, key, path string
		sm              bool
	}{
		{"action", "coffee_sip", "clips-v2/coffee_sip.clip2.json", false},
		{"sentinel", "phone_browse", "clips-v2/phone_browse.clip2.json", false},
		{"state_machine", "", "state-machine.js", true},
	} {
		t.Run(asset.name, func(t *testing.T) {
			f := newCompanionClipFixture(t, "")
			session := companionStudioBind(t, f)
			before := f.file(t, companionManifestName)
			rev := f.pack(t, companionClipTestPack).info.Rev
			seq, _, _ := f.d.companionStudioHub(companionClipTestPack).since(0)
			authored := []byte("native author bytes during materialization publication")
			target := filepath.Join(f.dir, filepath.FromSlash(asset.path))
			hit := false
			f.d.companionPacks.fault = func(op, name string) error {
				if op == "rename" && name == filepath.Base(target) {
					hit = true
					return os.WriteFile(target, authored, 0o600)
				}
				return nil
			}
			t.Cleanup(func() { f.d.companionPacks.fault = nil })
			_, err := f.d.CompanionStudioMaterialize(session.ReplyID, asset.key, asset.sm)
			if !hit {
				t.Fatal("pre-publication fault hook did not run")
			}
			if err == nil {
				t.Fatal("materialize clobbered a concurrently created native file")
			}
			if !strings.Contains(err.Error(), "exist") && !strings.Contains(err.Error(), "appeared") && !strings.Contains(err.Error(), "clobber") {
				t.Fatalf("unclear no-clobber refusal: %v", err)
			}
			if got := f.file(t, asset.path); !bytes.Equal(got, authored) {
				t.Fatalf("native author bytes lost: %q", got)
			}
			if !bytes.Equal(before, f.file(t, companionManifestName)) {
				t.Fatal("manifest changed on refusal")
			}
			if got := f.pack(t, companionClipTestPack).info.Rev; got != rev {
				t.Fatalf("snapshot changed: %s -> %s", rev, got)
			}
			if events := companionSMRecords(t, f, seq); len(events) != 0 {
				t.Fatalf("refusal notified: %+v", events)
			}
			assertCompanionMaterializeNoTemps(t, filepath.Dir(target))
		})
	}
}

func TestCompanionStudioMaterializeRollbackPreservesNativeEdits(t *testing.T) {
	for _, asset := range []struct {
		name, key, path string
		sm              bool
	}{
		{"action", "coffee_sip", "clips-v2/coffee_sip.clip2.json", false},
		{"sentinel", "phone_browse", "clips-v2/phone_browse.clip2.json", false},
		{"state_machine", "", "state-machine.js", true},
	} {
		for _, mode := range []string{"unchanged", "in_place_edit", "replacement", "replacement_same_bytes", "replacement_after_open"} {
			t.Run(asset.name+"/"+mode, func(t *testing.T) {
				f := newCompanionClipFixture(t, "")
				session := companionStudioBind(t, f)
				before := f.file(t, companionManifestName)
				rev := f.pack(t, companionClipTestPack).info.Rev
				target := filepath.Join(f.dir, filepath.FromSlash(asset.path))
				authored := []byte("native author bytes during manifest commit")
				hit := false
				replaced := false
				injected := errors.New("manifest publication failed")
				f.d.companionPacks.fault = func(op, name string) error {
					if op != "rename" || name != companionManifestName {
						return nil
					}
					hit = true
					if mode == "in_place_edit" {
						if err := os.WriteFile(target, authored, 0o600); err != nil {
							return err
						}
					} else if mode == "replacement" || mode == "replacement_same_bytes" || mode == "replacement_after_open" {
						if mode == "replacement_same_bytes" {
							var err error
							authored, err = os.ReadFile(target)
							if err != nil {
								return err
							}
						}
						if mode == "replacement_after_open" {
							// Hold the original fd while replacing its pathname.
							// Cleanup based on that fd would validate stale bytes.
							fd, err := openCompanionPackEntry(nil, target, false)
							if err != nil {
								return err
							}
							t.Cleanup(func() { _ = fd.Close() })
						}
						parent, err := openCompanionDirAt(nil, filepath.Dir(target))
						if err != nil {
							return err
						}
						defer parent.Close()
						replacement, err := createCompanionTempAt(parent, "native-replacement", 0o600)
						if err != nil {
							return err
						}
						defer replacement.Close()
						if _, err := replacement.Write(authored); err != nil {
							return err
						}
						// Windows uses RenameFileAt(..., true) through this wrapper.
						if err := renameCompanionAt(parent, replacement, "native-replacement", filepath.Base(target)); err != nil {
							return err
						}
						replaced = true
					}
					return injected
				}
				t.Cleanup(func() { f.d.companionPacks.fault = nil })
				seq, _, _ := f.d.companionStudioHub(companionClipTestPack).since(0)
				_, err := f.d.CompanionStudioMaterialize(session.ReplyID, asset.key, asset.sm)
				if strings.HasPrefix(mode, "replacement") && !replaced {
					t.Fatalf("native replacement injection failed: %v", err)
				}
				if err == nil || !strings.Contains(err.Error(), "retained on disk") {
					t.Fatalf("expected retained-file transaction diagnostic: %v", err)
				}
				if events := companionSMRecords(t, f, seq); len(events) != 0 {
					t.Fatalf("failure notified: %+v", events)
				}
				if !hit {
					t.Fatal("manifest publication fault hook did not run")
				}
				if mode == "unchanged" {
					data, err := os.ReadFile(target)
					if err != nil || len(data) == 0 {
						t.Fatalf("published file not retained: %v", err)
					}
				} else if got := f.file(t, asset.path); !bytes.Equal(got, authored) {
					t.Fatalf("rollback removed native author's bytes: %q", got)
				}
				if !bytes.Equal(before, f.file(t, companionManifestName)) {
					t.Fatal("manifest changed on rollback")
				}
				if got := f.pack(t, companionClipTestPack).info.Rev; got != rev {
					t.Fatalf("snapshot changed: %s -> %s", rev, got)
				}
				assertCompanionMaterializeNoTemps(t, filepath.Dir(target))
			})
		}
	}
}

func assertCompanionMaterializeNoTemps(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Fatalf("temporary file leaked: %s", entry.Name())
		}
	}
}
