//go:build unix

package wsdashboard

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompanionStudioMaterializeUnixPostLinkFailureRetainsNativeWrites(t *testing.T) {
	for _, asset := range []struct {
		name, key, path string
		sm              bool
	}{
		{"action", "coffee_sip", "clips-v2/coffee_sip.clip2.json", false},
		{"sentinel", "phone_browse", "clips-v2/phone_browse.clip2.json", false},
		{"state_machine", "", "state-machine.js", true},
	} {
		for _, mode := range []string{"unchanged", "in_place_edit", "replacement"} {
			t.Run(asset.name+"/"+mode, func(t *testing.T) {
				f := newCompanionClipFixture(t, "")
				session := companionStudioBind(t, f)
				manifest := f.file(t, companionManifestName)
				rev := f.pack(t, companionClipTestPack).info.Rev
				seq, _, _ := f.d.companionStudioHub(companionClipTestPack).since(0)
				target := filepath.Join(f.dir, filepath.FromSlash(asset.path))
				authored := []byte("native write after atomic link")
				hit := false
				f.d.companionPacks.fault = func(op, name string) error {
					if op != "linked" || name != filepath.Base(target) {
						return nil
					}
					hit = true
					if mode == "in_place_edit" {
						if err := os.WriteFile(target, authored, 0o600); err != nil {
							return err
						}
					} else if mode == "replacement" {
						replacement := filepath.Join(filepath.Dir(target), "native-replacement")
						if err := os.WriteFile(replacement, authored, 0o600); err != nil {
							return err
						}
						if err := os.Rename(replacement, target); err != nil {
							return err
						}
					} else {
						var err error
						authored, err = os.ReadFile(target)
						if err != nil {
							return err
						}
					}
					return errors.New("post-link publication failure")
				}
				t.Cleanup(func() { f.d.companionPacks.fault = nil })
				_, err := f.d.CompanionStudioMaterialize(session.ReplyID, asset.key, asset.sm)
				if !hit || err == nil || !strings.Contains(err.Error(), "retained on disk") {
					t.Fatalf("expected retained-file failure hit=%v err=%v", hit, err)
				}
				if got := f.file(t, asset.path); !bytes.Equal(got, authored) {
					t.Fatal("published/native bytes lost")
				}
				if !bytes.Equal(manifest, f.file(t, companionManifestName)) || f.pack(t, companionClipTestPack).info.Rev != rev {
					t.Fatal("failed publication changed manifest/snapshot")
				}
				if events := companionSMRecords(t, f, seq); len(events) != 0 {
					t.Fatalf("failure notified: %+v", events)
				}
				assertCompanionMaterializeNoTemps(t, filepath.Dir(target))
			})
		}
	}
}
