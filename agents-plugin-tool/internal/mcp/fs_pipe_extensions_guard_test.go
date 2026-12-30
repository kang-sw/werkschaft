package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
)

func fsPipeExtensionsUnverifiedHandle(*os.File) (string, bool) { return "", false }

func TestFSPipeExtensionsGetline(t *testing.T) {
	f := newFSPipeIntegrationFixture(t)
	_, state := fsReadConfinementCache(t, f)
	secret := filepath.Join(state, "guarded-private-file")
	fsCacheGuardWrite(t, secret, "private-content-sentinel")
	for _, inner := range []bool{false, true} {
		// The denied-getline value is printed by AWK itself before the shared
		// budget latches failure. A tight repeat reports one bounded count.
		script := fmt.Sprintf(`printf '' | awk -v target=%q 'BEGIN {for(i=0;i<37;i++){r=(getline x < target); if(r==-1)n++} print r; print n}'; true`, filepath.ToSlash(secret))
		resp := fsPipeIntegrationCall(t, f, inner, map[string]any{"script": script})
		got := fsPipeIntegrationValue(t, resp, inner)
		if got.ExitCode == 0 || got.Stdout != "-1\n37\n" || got.Stderr == "" || len(got.Stdout)+len(got.Stderr) > 64<<10 {
			t.Fatalf("getline return/count inner=%v: %+v", inner, got)
		}
		counts := regexp.MustCompile(`\b[0-9]+\b`).FindAllString(got.Stderr, -1)
		if len(counts) != 1 {
			t.Fatalf("denials not deduplicated: %q", got.Stderr)
		}
		if count, err := strconv.Atoi(counts[0]); err != nil || count != 37 {
			t.Fatalf("denial occurrence count: %v %v", counts, err)
		}
		_, diagnostic := fsReadConfinementBlocks(t, resp)
		for _, text := range []string{got.Stderr, diagnostic} {
			if strings.Contains(text, secret) || strings.Contains(text, filepath.ToSlash(secret)) || strings.Contains(text, "guarded-private-file") || strings.Contains(text, "private-content-sentinel") {
				t.Fatalf("protected path/content disclosed: %q", text)
			}
		}
		assertFSReadConfinementIssue(t, resp, "enforce", f.root, "", "protection_denied")
	}
}

func fsPipeExtensionsReadScript(command, path string) string {
	path = strconv.Quote(filepath.ToSlash(path))
	switch command {
	case "awk":
		return "printf '' | awk '{print}' " + path + "; true"
	case "jq":
		return "printf '' | jq -r .value " + path + " | sed -n p; true"
	default:
		return "printf '' | sed -n p " + path + " | cat; true"
	}
}

func TestFSPipeExtensionsRuntimeHandles(t *testing.T) {
	for _, command := range []string{"awk", "jq", "sed"} {
		for _, failure := range []string{"outside_reach", "unverified_handle", "opened-escape", "opened-protected"} {
			t.Run(command+"/"+failure, func(t *testing.T) {
				f := newFSPipeIntegrationFixture(t)
				mustWrite(t, f.root, "data.json", `{"value":"private-content-sentinel"}`)
				_, state := fsReadConfinementCache(t, f)
				secret := filepath.Join(state, "guarded-private-file")
				fsCacheGuardWrite(t, secret, "private-content-sentinel")
				target := filepath.Join(f.root, "data.json")
				reason := failure
				opened := 0
				if failure == "outside_reach" {
					target = filepath.Join(f.external, "sample.txt")
				} else {
					f.s.fsReadHandlePath = func(file *os.File) (string, bool) {
						if file.Name() != target {
							return fsHandlePath(file)
						}
						opened++
						switch failure {
						case "opened-escape":
							return filepath.Join(f.external, "sample.txt"), true
						case "opened-protected":
							return secret, true
						default:
							return "", false
						}
					}
					if failure == "opened-escape" {
						reason = "outside_reach"
					} else if failure == "opened-protected" {
						reason = "protection_denied"
					}
				}
				for _, inner := range []bool{false, true} {
					before := opened
					resp := fsPipeIntegrationCall(t, f, inner, map[string]any{"script": fsPipeExtensionsReadScript(command, target)})
					got := fsPipeIntegrationValue(t, resp, inner)
					if got.ExitCode == 0 || got.Stdout != "" || strings.Contains(got.Stderr, "private-content-sentinel") {
						t.Fatalf("mid-stage denial inner=%v: %+v", inner, got)
					}
					if failure != "outside_reach" && opened != before+1 {
						t.Fatalf("opened-handle seam not reached exactly once: %d -> %d", before, opened)
					}
					path := target
					if command == "awk" {
						path = ""
					}
					assertFSReadConfinementIssue(t, resp, "enforce", f.root, path, reason)
				}
			})
		}
	}
}

func TestFSPipeExtensionsForcedReach(t *testing.T) {
	for _, role := range []string{"read-only", "workdir-write", "full", "lead"} {
		for _, mode := range []string{"off", "warn", "enforce"} {
			t.Run(role+"/"+mode, func(t *testing.T) {
				f := newFSPipeIntegrationFixture(t)
				f.setMode(t, f.key, mode)
				switch role {
				case "workdir-write":
					f.setAuthority(wsfs.AuthorityWorkdirWrite)
				case "full":
					f.setAuthority(wsfs.AuthorityFull)
				case "lead":
					rec, _ := f.reader.RecordByReplyID(f.s.conversation)
					rec.Lead, rec.Parent = true, nil
					f.reader.Set(rec)
				}
				_, state := fsReadConfinementCache(t, f)
				secret := filepath.Join(state, "guarded-private-file")
				fsCacheGuardWrite(t, secret, `{"value":"secret"}`)
				outside := filepath.Join(f.external, "data.json")
				mustWrite(t, f.external, "data.json", `{"value":"external"}`+"\n")
				for _, command := range []string{"awk", "jq", "sed"} {
					for _, inner := range []bool{false, true} {
						for _, target := range []string{outside, secret} {
							resp := fsPipeIntegrationCall(t, f, inner, map[string]any{
								"script": fsPipeExtensionsReadScript(command, target), "session_key": f.siblingKey,
							})
							got := fsPipeIntegrationValue(t, resp, inner)
							allowed := target == outside && (role == "full" || role == "lead")
							if allowed {
								want := "external\n"
								if command != "jq" {
									want = `{"value":"external"}` + "\n"
								}
								if got.ExitCode != 0 || got.Stdout != want || got.Stderr != "" {
									t.Fatalf("exemption inner=%v command=%s: %+v", inner, command, got)
								}
								if _, diagnostic := fsReadConfinementBlocks(t, resp); diagnostic != "" {
									t.Fatalf("exempt read diagnosed: %s", diagnostic)
								}
							} else {
								if got.ExitCode == 0 || got.Stdout != "" {
									t.Fatalf("mandatory confinement/protection: %+v", got)
								}
								reason, path := "outside_reach", target
								if target == secret {
									reason = "protection_denied"
								}
								if command == "awk" {
									path = ""
								}
								assertFSReadConfinementIssue(t, resp, "enforce", f.root, path, reason)
							}
						}
					}
				}
			})
		}
	}
}
