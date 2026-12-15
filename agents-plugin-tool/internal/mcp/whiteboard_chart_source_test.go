package mcp

import (
	"context"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const chartSourceTestSpec = `{"mark":"bar","data":{"values":[{"x":"snapshot-marker","y":7}]}}`

func chartSourceWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func chartSourcePanel(body string) string {
	return `<wb:topic name="charts"><wb:panel name="chart" recap="snapshot">` + body + `</wb:panel></wb:topic>`
}

func chartSourceTag(path string) string {
	return fmt.Sprintf(`<ws:view><v:chart src="%s"/></ws:view>`, html.EscapeString(filepath.ToSlash(path)))
}

func chartSourceCall(t *testing.T, s *Server, key, commands string, denied bool) {
	t.Helper()
	before := boardTopicTexts(t, s, key, "charts")
	resp := callToolOnce(t, s, 100, "whiteboard.update", map[string]any{"session_key": key, "commands": commands})
	text := toolText(t, resp)
	if denied {
		if !strings.Contains(text, "<wb:failed") {
			t.Errorf("expected wb:failed: %s", text)
		}
		if after := boardTopicTexts(t, s, key, "charts"); !reflect.DeepEqual(before, after) {
			t.Errorf("refusal changed persisted panel: before=%q after=%q", before, after)
		}
	} else if toolIsError(t, resp) || strings.Contains(text, "<wb:failed") {
		t.Fatalf("chart update failed: %s", text)
	}
}

func chartSourceAssertSnapshot(t *testing.T, s *Server, key, marker string) {
	t.Helper()
	texts := boardTopicTexts(t, s, key, "charts")
	if len(texts) == 0 {
		t.Fatal("no persisted panel")
	}
	body := texts[len(texts)-1]
	if !strings.Contains(body, marker) || strings.Contains(body, "src=") {
		t.Fatalf("persisted chart is not an inline snapshot: %s", body)
	}
}

func TestWhiteboardChartWorkspaceScratchAndChange(t *testing.T) {
	_, root, _, key := worktreeListServer(t)
	s := newTestBoardOwner(t, root, "test")
	t.Cleanup(s.Close)
	seedLeadBoard(t, s, key, chartSourcePanel("initial"))
	scratch := wsfs.ScratchBinding{CacheRoot: wstestutil.CanonicalTempDir(t), RootReplyID: "chartowner", ReplyID: "chartchild"}
	s.fileWrites = &FileWriteSession{Root: root, Authority: wsfs.AuthorityWorkdirWrite, Scratch: scratch}
	workspace := filepath.Join(root, "spec.json")
	own := filepath.Join(scratch.ChildDir(), "spec.json")
	chartSourceWrite(t, workspace, chartSourceTestSpec)
	chartSourceWrite(t, own, chartSourceTestSpec)
	for _, path := range []string{"spec.json", workspace, own} {
		chartSourceCall(t, s, key, chartSourcePanel(chartSourceTag(path)), false)
		chartSourceAssertSnapshot(t, s, key, "snapshot-marker")
	}
	rows := filepath.Join(scratch.ChildDir(), "rows.json")
	chartSourceWrite(t, rows, `[{"x":"changed-marker","y":8}]`)
	chartSourceCall(t, s, key, chartSourcePanel("<ws:view>replace-me</ws:view>"), false)
	change := fmt.Sprintf(`<wb:change><wb:old>replace-me</wb:old><wb:new><v:chart data-src="%s">{"mark":"bar"}</v:chart></wb:new></wb:change>`, html.EscapeString(filepath.ToSlash(rows)))
	chartSourceCall(t, s, key, chartSourcePanel(change), false)
	chartSourceAssertSnapshot(t, s, key, "changed-marker")
	if err := os.Remove(rows); err != nil {
		t.Fatal(err)
	}
	chartSourceAssertSnapshot(t, s, key, "changed-marker")

	foreign := filepath.Join(scratch.CacheRoot, "scratch", "foreign", "spec.json")
	sibling := filepath.Join(scratch.CacheRoot, "scratch", "chartowner-sibling", "spec.json")
	outside := filepath.Join(scratch.CacheRoot, "outside", "spec.json")
	for _, path := range []string{foreign, sibling, outside} {
		chartSourceWrite(t, path, chartSourceTestSpec)
	}
	for _, tc := range []struct{ name, path string }{
		{"foreign", foreign}, {"sibling", sibling},
		{"traversal", filepath.Dir(scratch.ChildDir()) + string(filepath.Separator) + ".." + string(filepath.Separator) + "foreign" + string(filepath.Separator) + "spec.json"},
		{"outside", outside},
	} {
		t.Run(tc.name, func(t *testing.T) { chartSourceCall(t, s, key, chartSourcePanel(chartSourceTag(tc.path)), true) })
	}
	panel := filepath.Join(scratch.ChildDir(), "panel.html")
	chartSourceWrite(t, panel, "<p>scratch panel</p>")
	t.Run("panel-src-still-denied", func(t *testing.T) {
		chartSourceCall(t, s, key, fmt.Sprintf(`<wb:topic name="charts"><wb:panel name="chart" recap="scratch" src="%s"/></wb:topic>`, html.EscapeString(filepath.ToSlash(panel))), true)
	})
	t.Run("relative-workspace-escape-to-own-scratch", func(t *testing.T) {
		rel, err := filepath.Rel(root, own)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			t.Fatalf("fixture must escape workspace: %s", rel)
		}
		chartSourceCall(t, s, key, chartSourcePanel(chartSourceTag(rel)), true)
	})
}

func TestWhiteboardChartLinkedScratchDirectoriesDenied(t *testing.T) {
	for _, component := range []string{"scratch", "session", "child"} {
		t.Run(component, func(t *testing.T) {
			_, root, _, key := worktreeListServer(t)
			s := newTestBoardOwner(t, root, "test")
			t.Cleanup(s.Close)
			seedLeadBoard(t, s, key, chartSourcePanel("unchanged"))
			cache := wstestutil.CanonicalTempDir(t)
			binding := wsfs.ScratchBinding{CacheRoot: cache, RootReplyID: "chartowner", ReplyID: "chartchild"}
			s.fileWrites = &FileWriteSession{Root: root, Authority: wsfs.AuthorityWorkdirWrite, Scratch: binding}
			target := wstestutil.CanonicalTempDir(t)
			link := filepath.Join(cache, "scratch")
			path := filepath.Join(link, "chartowner", "chartchild", "spec.json")
			switch component {
			case "scratch":
				chartSourceWrite(t, filepath.Join(target, "chartowner", "chartchild", "spec.json"), chartSourceTestSpec)
			case "session":
				link = filepath.Join(cache, "scratch", "chartowner")
				chartSourceWrite(t, filepath.Join(target, "chartchild", "spec.json"), chartSourceTestSpec)
			case "child":
				link = binding.ChildDir()
				path = filepath.Join(link, "spec.json")
				chartSourceWrite(t, filepath.Join(target, "spec.json"), chartSourceTestSpec)
			}
			if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("directory symlink unavailable: %v", err)
			}
			chartSourceCall(t, s, key, chartSourcePanel(chartSourceTag(path)), true)
		})
	}
}

func TestWhiteboardChartPooledAuthorizationAndReservation(t *testing.T) {
	_, root, base, key := worktreeListServer(t)
	s := newTestBoardOwner(t, root, "test")
	t.Cleanup(s.Close)
	seedLeadBoard(t, s, key, chartSourcePanel("initial"))
	owned := acquireForTest(t, s, 1, key, base, "impl/test/chart-source")
	path := filepath.Join(owned.Path, "spec.json")
	chartSourceWrite(t, path, chartSourceTestSpec)
	chartSourceCall(t, s, key, chartSourcePanel(chartSourceTag(path)), false)
	chartSourceAssertSnapshot(t, s, key, "snapshot-marker")
	peer := mintSublead(t, s, root, key, "chart-peer")
	// Check source authority independently of the peer's panel edit permissions.
	if _, _, releasePeer, err := s.chartSourceResolver(root, s.panelSourceResolver(peer, root))(path); err == nil {
		releasePeer()
		t.Fatal("peer resolver admitted another session's pooled chart")
	}
	before := boardTopicTexts(t, s, key, "charts")
	resp := callToolOnce(t, s, 2, "whiteboard.update", map[string]any{"session_key": peer, "commands": chartSourcePanel(chartSourceTag(path))})
	if !strings.Contains(toolText(t, resp), "<wb:failed") {
		t.Fatalf("peer admitted: %s", resp)
	}
	if !reflect.DeepEqual(before, boardTopicTexts(t, s, key, "charts")) {
		t.Fatal("peer changed owner panel")
	}

	foreign, _ := worktreeFixture(t)
	foreignPath := filepath.Join(foreign, "spec.json")
	chartSourceWrite(t, foreignPath, chartSourceTestSpec)
	chartSourceCall(t, s, key, chartSourcePanel(chartSourceTag(foreignPath)), true)

	resolve := s.chartSourceResolver(root, s.panelSourceResolver(key, root))
	_, _, release, err := resolve(path)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := wsgit.WorktreeReleaseLock(context.Background(), s.gitRunner(), owned.Path)
	if err != nil {
		release()
		t.Fatal(err)
	}
	locked, err := lock.TryLock()
	if locked {
		_ = lock.Unlock()
	}
	release()
	if err != nil || locked {
		t.Fatalf("chart reservation did not exclude release: locked=%v err=%v", locked, err)
	}
	if err := lock.Lock(); err != nil {
		t.Fatal(err)
	}
	chartSourceCall(t, s, key, chartSourcePanel(chartSourceTag(path)), true)
	if err := lock.Unlock(); err != nil {
		t.Fatal(err)
	}
	result := callToolOnce(t, s, 3, "worktree.release", map[string]any{"session_key": key, "key": owned.WorkerKey})
	if toolIsError(t, result) {
		t.Fatal(result)
	}
	chartSourceAssertSnapshot(t, s, key, "snapshot-marker")
	chartSourceCall(t, s, key, chartSourcePanel(chartSourceTag(path)), true)
}

func TestWhiteboardChartLocalHTMLFragmentWithPooledReference(t *testing.T) {
	_, root, base, key := worktreeListServer(t)
	s := newTestBoardOwner(t, root, "test")
	t.Cleanup(s.Close)
	seedLeadBoard(t, s, key, chartSourcePanel("initial"))
	owned := acquireForTest(t, s, 1, key, base, "impl/test/chart-fragment")
	path := filepath.Join(owned.Path, "spec.json")
	chartSourceWrite(t, path, chartSourceTestSpec)
	chartSourceWrite(t, filepath.Join(root, "fragment.html"), chartSourceTag(path))
	chartSourceCall(t, s, key, `<wb:topic name="charts"><wb:panel name="chart" recap="fragment" src="fragment.html"/></wb:topic>`, false)
	chartSourceAssertSnapshot(t, s, key, "snapshot-marker")
}

func TestWhiteboardChartLocalPanelPooledLineage(t *testing.T) {
	_, root, base, lead := worktreeListServer(t)
	s := newTestBoardOwner(t, root, "test")
	t.Cleanup(s.Close)
	seedLeadBoard(t, s, lead, chartSourcePanel("initial"))
	a := mintSublead(t, s, root, lead, "a")
	b := mintSublead(t, s, root, lead, "b")
	own := acquireForTest(t, s, 1, a, base, "impl/test/chart-lineage-a")
	sibling := acquireForTest(t, s, 2, b, base, "impl/test/chart-lineage-b")
	descendant := acquireForTest(t, s, 3, own.WorkerKey, base, "impl/test/chart-lineage-descendant")
	for _, lease := range []worktreeAcquireResult{sibling, descendant} {
		chartSourceWrite(t, filepath.Join(lease.Path, "spec.json"), chartSourceTestSpec)
	}
	fragment := filepath.Join(root, "fragment.md")
	commands := `<wb:topic name="charts"><wb:panel recap="snapshot" src="fragment.md"/></wb:topic>`
	before := boardTopicTexts(t, s, lead, "charts")
	chartSourceWrite(t, fragment, chartSourceTag(filepath.Join(sibling.Path, "spec.json")))
	denied := callToolOnce(t, s, 10, "whiteboard.update", map[string]any{"session_key": a, "commands": commands})
	if !strings.Contains(toolText(t, denied), "<wb:failed") {
		t.Fatalf("sibling chart admitted: %s", denied)
	}
	if after := boardTopicTexts(t, s, lead, "charts"); !reflect.DeepEqual(before, after) {
		t.Fatalf("denied chart changed lead board: before=%q after=%q", before, after)
	}
	chartSourceWrite(t, fragment, chartSourceTag(filepath.Join(descendant.Path, "spec.json")))
	accepted := callToolOnce(t, s, 11, "whiteboard.update", map[string]any{"session_key": a, "commands": commands})
	if toolIsError(t, accepted) || strings.Contains(toolText(t, accepted), "<wb:failed") {
		t.Fatalf("descendant chart refused: %s", accepted)
	}
	chartSourceAssertSnapshot(t, s, lead, "snapshot-marker")
	t.Run("unrelated siblings add no Git probes", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX git execution spy; lineage cases above remain cross-platform")
		}
		bin := t.TempDir()
		marker := filepath.Join(bin, "called")
		git, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> '%s'\nexec '%s' \"$@\"\n", marker, git)
		if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		s.env = newProcEnv(os.Environ())
		probe := func(id int) []string {
			t.Helper()
			if err := os.WriteFile(marker, nil, 0600); err != nil {
				t.Fatal(err)
			}
			result := callToolOnce(t, s, id, "whiteboard.update", map[string]any{"session_key": a, "commands": commands})
			if toolIsError(t, result) || strings.Contains(toolText(t, result), "<wb:failed") {
				t.Fatalf("descendant refused: %s", result)
			}
			data, err := os.ReadFile(marker)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if !strings.Contains(string(data), "worktree list") || !strings.Contains(string(data), "rev-parse --path-format=absolute --git-common-dir") {
				t.Fatalf("spy missed expected discovery Git: %s", data)
			}
			chartSourceAssertSnapshot(t, s, lead, "snapshot-marker")
			return lines
		}
		before := probe(20)
		acquireForTest(t, s, 21, b, base, "impl/test/chart-lineage-unrelated")
		after := probe(22)
		if len(after) != len(before) {
			t.Fatalf("unrelated sibling added Git probes: before=%d %q after=%d %q", len(before), before, len(after), after)
		}
	})

}

func TestWhiteboardChartStandalonePooledAttributeChange(t *testing.T) {
	_, root, base, _ := worktreeListServer(t)
	s := newTestBoardOwner(t, root, "test")
	t.Cleanup(s.Close)
	// Independent, unmarked leads keep panel permissions out of source authorization.
	lead, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	peer, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	seedLeadBoard(t, s, lead, chartSourcePanel(`<ws:view><v:chart title="Sales">{"mark":"bar"}</v:chart></ws:view>`))
	owned := acquireForTest(t, s, 1, lead, base, "impl/test/chart-attribute-owned")
	sibling := acquireForTest(t, s, 2, peer, base, "impl/test/chart-attribute-sibling")
	ownedRows := filepath.Join(owned.Path, "rows.json")
	siblingRows := filepath.Join(sibling.Path, "rows.json")
	chartSourceWrite(t, ownedRows, `[{"x":"owned-rows","y":9}]`)
	chartSourceWrite(t, siblingRows, `[{"x":"sibling-rows","y":13}]`)
	change := func(path string) string {
		return chartSourcePanel(fmt.Sprintf(`<wb:change><wb:old>title="Sales"</wb:old><wb:new>title="Sales" data-src="%s"</wb:new></wb:change>`, html.EscapeString(filepath.ToSlash(path))))
	}
	before := boardTopicTexts(t, s, lead, "charts")
	chartSourceCall(t, s, lead, change(siblingRows), true)
	if after := boardTopicTexts(t, s, lead, "charts"); !reflect.DeepEqual(before, after) {
		t.Fatalf("sibling refusal changed panel: before=%q after=%q", before, after)
	}
	chartSourceCall(t, s, lead, change(ownedRows), false)
	chartSourceAssertSnapshot(t, s, lead, "owned-rows")
	texts := boardTopicTexts(t, s, lead, "charts")
	body := html.UnescapeString(texts[len(texts)-1])
	if !strings.Contains(body, `title="Sales"`) || !strings.Contains(body, `"values":[{"x":"owned-rows","y":9}]`) {
		t.Fatalf("attribute change lost title or inline rows: %s", body)
	}
}
