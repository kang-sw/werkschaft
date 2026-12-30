package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
)

func TestFSPipeReachLiveIdentityAndGrants(t *testing.T) {
	for _, authority := range []wsfs.Authority{wsfs.AuthorityReadOnly, wsfs.AuthorityWorkdirWrite} {
		for _, mode := range []string{"off", "warn", "enforce"} {
			t.Run(string(authority)+"/"+mode, func(t *testing.T) {
				f := newFSPipeIntegrationFixture(t)
				f.setAuthority(authority)
				if err := (sessionConfigAdapter{s: f.s.sessions}).SetOverride(f.key, wsconfig.ItemFSReadConfinement, mode); err != nil {
					t.Fatal(err)
				}
				// Competing server/record roots and supplied keys cannot supersede
				// the authenticated child's live file binding.
				f.s.root = f.leadRoot
				rec, _ := f.reader.RecordByReplyID(f.s.conversation)
				rec.Root = f.siblingRoot
				f.reader.Set(rec)
				outside := filepath.Join(f.external, "sample.txt")
				for _, key := range []string{"", f.key, f.leadKey, f.siblingKey} {
					for _, inner := range []bool{false, true} {
						args := map[string]any{"script": "cat sample.txt"}
						if key != "" {
							args["session_key"] = key
						}
						resp := fsPipeIntegrationCall(t, f, inner, args)
						if got := fsPipeIntegrationValue(t, resp, inner); got.Stdout != "child needle\n" || got.ExitCode != 0 {
							t.Fatalf("bound relative root: %+v", got)
						}
						if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
							t.Fatalf("local read diagnosed: %s", diagnostic)
						}
						args["script"] = fmt.Sprintf("cat %q; true", filepath.ToSlash(outside))
						resp = fsPipeIntegrationCall(t, f, inner, args)
						if got := fsPipeIntegrationValue(t, resp, inner); got.ExitCode == 0 || got.Stdout != "" {
							t.Fatalf("substituted key widened reach: %+v", got)
						}
						assertFSReadConfinementIssue(t, resp, "enforce", f.root, outside, "outside_reach")
					}
				}
				for _, granted := range []bool{true, false, true, false} {
					f.setGrants()
					if granted {
						f.setGrants(f.external)
					}
					for _, inner := range []bool{false, true} {
						resp := fsPipeIntegrationCall(t, f, inner, map[string]any{"script": fmt.Sprintf("cat %q", filepath.ToSlash(outside))})
						got := fsPipeIntegrationValue(t, resp, inner)
						if (got.ExitCode == 0) != granted || granted && got.Stdout != "external needle\n" || !granted && got.Stdout != "" {
							t.Fatalf("live grant=%v inner=%v: %+v", granted, inner, got)
						}
						if granted {
							if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
								t.Fatalf("granted read diagnosed: %s", diagnostic)
							}
						} else {
							assertFSReadConfinementIssue(t, resp, "enforce", f.root, outside, "outside_reach")
						}
					}
				}
			})
		}
	}
}

func TestFSPipeReachExemptAndProtectedEnumeration(t *testing.T) {
	for _, role := range []string{"child", "full", "lead"} {
		t.Run(role, func(t *testing.T) {
			f := newFSPipeIntegrationFixture(t)
			switch role {
			case "full":
				f.setAuthority(wsfs.AuthorityFull)
			case "lead":
				rec, _ := f.reader.RecordByReplyID(f.s.conversation)
				rec.Lead, rec.Parent = true, nil
				f.reader.Set(rec)
			}
			_, state := fsReadConfinementCache(t, f)
			secret := filepath.Join(state, "guarded-private-file")
			fsCacheGuardWrite(t, secret, "protected-content-sentinel\n")
			for name, target := range map[string]string{"escape": f.external, "protected-link": secret} {
				if err := os.Symlink(target, filepath.Join(f.root, name)); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			}
			for _, inner := range []bool{false, true} {
				for _, script := range []string{"ls", "find .", "echo *"} {
					resp := fsPipeIntegrationCall(t, f, inner, map[string]any{"script": script})
					got := fsPipeIntegrationValue(t, resp, inner)
					if got.ExitCode != 0 || !strings.Contains(got.Stdout, "sample.txt") || strings.Contains(got.Stdout, "protected-link") || strings.Contains(got.Stdout, "escape") != (role != "child") {
						t.Fatalf("enumeration role=%s script=%s inner=%v: %+v", role, script, inner, got)
					}
					_, diagnostic := fsReadConfinementBlocks(t, resp)
					if strings.Contains(diagnostic, "protected-link") || strings.Contains(diagnostic, secret) {
						t.Fatalf("protected enumeration leaked a diagnostic: %s", diagnostic)
					}
					if role == "child" {
						assertFSReadConfinementIssue(t, resp, "enforce", f.root, filepath.Join(f.root, "escape"), "outside_reach")
					} else if diagnostic != "" {
						t.Fatalf("exempt enumeration diagnosed: %s", diagnostic)
					}
				}
				for _, path := range []string{secret, filepath.Join(f.root, "protected-link"), filepath.Join(f.external, "sample.txt")} {
					resp := fsPipeIntegrationCall(t, f, inner, map[string]any{"script": fmt.Sprintf("cat %q; true", filepath.ToSlash(path))})
					got := fsPipeIntegrationValue(t, resp, inner)
					if path == filepath.Join(f.external, "sample.txt") && role != "child" {
						if got.ExitCode != 0 || got.Stdout != "external needle\n" {
							t.Fatalf("exempt outside open: %+v", got)
						}
					} else {
						if got.ExitCode == 0 || got.Stdout != "" {
							t.Fatalf("protected/outside open admitted: %+v", got)
						}
						reason := "protection_denied"
						if path == filepath.Join(f.external, "sample.txt") {
							reason = "outside_reach"
						}
						assertFSReadConfinementIssue(t, resp, "enforce", f.root, path, reason)
					}
				}
			}
		})
	}
}

func TestFSPipeReachArtifactIdentity(t *testing.T) {
	f := newFSPipeIntegrationFixture(t)
	cache, state := fsReadConfinementCache(t, f)
	own := filepath.Join(state, "sessions", f.s.mailboxReplyID(f.key), "inbox", "attachments", fsCacheGuardAttachment)
	sibling := filepath.Join(state, "sessions", f.s.mailboxReplyID(f.siblingKey), "inbox", "attachments", fsCacheGuardAttachment)
	scratch := filepath.Join(cache, "scratch", "pipe123", "value.txt")
	for _, path := range []string{own, sibling, scratch} {
		fsCacheGuardWrite(t, path, "artifact fixture\n")
	}
	for _, inner := range []bool{false, true} {
		for _, path := range []string{own, scratch, sibling, filepath.Dir(own)} {
			resp := fsPipeIntegrationCall(t, f, inner, map[string]any{
				"script":      fmt.Sprintf("cat %q; true", filepath.ToSlash(path)),
				"session_key": f.siblingKey,
			})
			got := fsPipeIntegrationValue(t, resp, inner)
			allowed := path == own || path == scratch
			if (got.ExitCode == 0) != allowed || allowed && got.Stdout != "artifact fixture\n" || !allowed && got.Stdout != "" {
				t.Fatalf("artifact binding inner=%v allowed=%v: %+v", inner, allowed, got)
			}
			if !allowed {
				assertFSReadConfinementIssue(t, resp, "enforce", f.root, path, "protection_denied")
			}
		}
	}
}
