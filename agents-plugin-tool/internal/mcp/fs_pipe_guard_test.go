package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsfspipe"
)

func TestFSPipeGuardArtifacts(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	cache, state := fsReadConfinementCache(t, f)
	own := filepath.Join(state, "sessions", f.s.mailboxReplyID(f.key), "inbox", "attachments", fsCacheGuardAttachment)
	sibling := filepath.Join(state, "sessions", f.s.mailboxReplyID(f.siblingKey), "inbox", "attachments", fsCacheGuardAttachment)
	scratch := filepath.Join(cache, "scratch", "pipe123", "value.txt")
	protected := filepath.Join(state, "guarded-private-file")
	for _, path := range []string{own, sibling, scratch, protected} {
		fsCacheGuardWrite(t, path, "artifact fixture\n")
	}
	for _, path := range []string{own, scratch} {
		resp := fsPipeAdapterCall(f.s, map[string]any{"script": fmt.Sprintf("cat %q", filepath.ToSlash(path))}, nil)
		if value := fsPipeAdapterValue(t, resp); value.ExitCode != 0 || value.Stdout != "artifact fixture\n" {
			t.Fatalf("sanctioned artifact: %+v", value)
		}
	}
	for _, path := range []string{sibling, protected, filepath.Dir(own)} {
		resp := fsPipeAdapterCall(f.s, map[string]any{"script": fmt.Sprintf("cat %q", filepath.ToSlash(path)), "session_key": f.siblingKey}, nil)
		if value := fsPipeAdapterValue(t, resp); value.ExitCode == 0 || value.Stdout != "" {
			t.Fatalf("exact artifact scope widened: %+v", value)
		}
		assertFSReadConfinementIssue(t, resp, "enforce", f.root, path, "protection_denied")
	}
}

func TestFSPipeGuardExemptProtection(t *testing.T) {
	for _, lead := range []bool{false, true} {
		t.Run(fmt.Sprint(lead), func(t *testing.T) {
			f := newFSPipeAdapterFixture(t)
			if lead {
				rec, _ := f.reader.RecordByReplyID(f.s.conversation)
				rec.Lead, rec.Parent = true, nil
				f.reader.Set(rec)
			} else {
				f.setAuthority(wsfs.AuthorityFull)
			}
			_, state := fsReadConfinementCache(t, f)
			path := filepath.Join(state, "guarded-private-file")
			fsCacheGuardWrite(t, path, "protected fixture\n")
			resp := fsPipeAdapterCall(f.s, map[string]any{"script": fmt.Sprintf("cat %q; true", filepath.ToSlash(path))}, nil)
			if value := fsPipeAdapterValue(t, resp); value.ExitCode == 0 || value.Stdout != "" {
				t.Fatalf("exempt mandatory protection: %+v", value)
			}
			assertFSReadConfinementIssue(t, resp, "enforce", f.root, path, "protection_denied")
		})
	}
}

func TestFSPipeGuardEnumeration(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	_, state := fsReadConfinementCache(t, f)
	secret := filepath.Join(state, "guarded-private-file")
	fsCacheGuardWrite(t, secret, "secret fixture\n")
	for name, target := range map[string]string{"escape": f.external, "protected-link": secret} {
		if err := os.Symlink(target, filepath.Join(f.root, name)); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
	}
	for _, script := range []string{"ls", "find .", "echo *"} {
		resp := fsPipeAdapterCall(f.s, map[string]any{"script": script}, nil)
		value := fsPipeAdapterValue(t, resp)
		if value.ExitCode != 0 || strings.Contains(value.Stdout, "escape") || strings.Contains(value.Stdout, "protected-link") || !strings.Contains(value.Stdout, "sample.txt") {
			t.Fatalf("filtered enumeration %q: %+v", script, value)
		}
		assertFSReadConfinementIssue(t, resp, "enforce", f.root, filepath.Join(f.root, "escape"), "outside_reach")
		_, diagnostic := fsReadConfinementBlocks(t, resp)
		if strings.Contains(diagnostic, "protected-link") || strings.Contains(diagnostic, secret) {
			t.Fatalf("protected enumeration was diagnosed: %s", diagnostic)
		}
	}
}

func TestFSPipeGuardOpenedProtectionWithoutReach(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	_, state := fsReadConfinementCache(t, f)
	path := filepath.Join(state, "guarded-private-file")
	fsCacheGuardWrite(t, path, "protected fixture\n")
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	var d fsReadDiagnostics
	g := &fsPipeGuard{root: f.root, diagnostics: &d, protection: newFSProtection(f.s.newFSCacheGuard(f.key))}
	if _, err := g.CheckOpened(file, info); err == nil {
		t.Fatal("opened protected handle admitted without reach")
	}
	issues, _, _, _ := decodeFSReadDiagnostic(t, d.text(fsResultBudget))
	if len(issues) != 1 || issues[0].Reason != "protection_denied" {
		t.Fatalf("opened mandatory denial: %+v", issues)
	}
}

func TestFSPipeGuardRuntimeCodes(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	codes := []string{
		"heap_limit", "timeout", "cancelled", "input_limit", "open_limit", "output_limit", "special_file",
		"text_input_limit", "text_line_limit", "text_record_limit", "text_retained_limit",
		"grep_pattern_limit", "grep_program_limit", "grep_work_limit", "extension_budget_42",
	}
	var state doCallState
	for _, code := range codes {
		g := &fsPipeGuard{root: f.root, diagnostics: &state.fsReadDiagnostics, protection: newFSProtection(f.s.newFSCacheGuard(f.key))}
		result, err := wsfspipe.Run(context.Background(), wsfspipe.Options{
			Script: "limit; true", Dir: f.root, Guard: g, Report: g.report,
			Extensions: map[string]wsfspipe.ExtensionBuiltin{
				"limit": func(_ context.Context, _ wsfspipe.VFS, _ io.Reader, stdout, _ io.Writer, budget wsfspipe.Budget, _, _ []string) (int, error) {
					fmt.Fprint(stdout, "bounded")
					budget.Fail(code)
					return 0, nil
				},
			},
		})
		if err != nil || result.ExitCode == 0 || result.Stdout != "bounded" {
			t.Fatalf("runtime %s: %+v %v", code, result, err)
		}
	}
	issues, overflow, _, _ := decodeFSReadDiagnostic(t, state.fsReadDiagnostics.text(fsResultBudget))
	if overflow || len(issues) != len(codes) {
		t.Fatalf("runtime diagnostic channel: %+v", issues)
	}
	for i, code := range codes {
		if issues[i].Reason != code {
			t.Fatalf("code %s lost: %+v", code, issues[i])
		}
	}
	// Arbitrary interpreter errors cannot become stable codes or leak data.
	var d fsReadDiagnostics
	d.addPipe(f.root, "", "private error /some/path")
	issues, _, _, _ = decodeFSReadDiagnostic(t, d.text(fsResultBudget))
	if len(issues) != 1 || issues[0].Reason != "runtime_refused" {
		t.Fatalf("invalid engine code: %+v", issues)
	}
}

func TestFSPipeGuardCancellation(t *testing.T) {
	f := newFSPipeAdapterFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var d fsReadDiagnostics
	g := &fsPipeGuard{root: f.root, diagnostics: &d, protection: newFSProtection(f.s.newFSCacheGuard(f.key))}
	result, err := wsfspipe.Run(ctx, wsfspipe.Options{
		Script: "stop; true", Dir: f.root, Guard: g, Report: g.report,
		Extensions: map[string]wsfspipe.ExtensionBuiltin{
			"stop": func(context.Context, wsfspipe.VFS, io.Reader, io.Writer, io.Writer, wsfspipe.Budget, []string, []string) (int, error) {
				cancel()
				return 0, nil
			},
		},
	})
	if err != nil || result.ExitCode == 0 {
		t.Fatalf("parent cancellation: %+v %v", result, err)
	}
	issues, _, _, _ := decodeFSReadDiagnostic(t, d.text(fsResultBudget))
	if len(issues) != 1 || issues[0].Reason != "cancelled" {
		t.Fatalf("visible parent cancellation: %+v", issues)
	}
}

func TestFSPipeGuardDiagnosticOverflow(t *testing.T) {
	var d fsReadDiagnostics
	for i := 0; i < 1000; i++ {
		d.addPipe("/work", fmt.Sprintf("/target/%d", i), "extension_limit")
	}
	resp := d.appendTo(toolJSONResponse(json.RawMessage("1"), wsfspipe.Result{}, nil), fsResultBudget)
	_, diagnostic := fsReadConfinementBlocks(t, resp)
	issues, overflow, _, _ := decodeFSReadDiagnostic(t, diagnostic)
	if !overflow || len(issues) == 0 || len(diagnostic) > fsResultBudget {
		t.Fatalf("bounded runtime diagnostics: count=%d overflow=%v", len(issues), overflow)
	}
}
