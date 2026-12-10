package wsdashboard

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func worktreePageFixture(t *testing.T, options ...func(*DaemonOptions)) (*pageFixture, string, string) {
	t.Helper()
	base, root := worktreeRepo(t)
	linked := filepath.Join(base, "work tree #한")
	gitRun(t, root, "worktree", "add", "-q", "-b", "topic/linked", linked)
	for _, path := range []string{root, linked} {
		if err := os.WriteFile(filepath.Join(path, "worktree.txt"), []byte(path), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	options = append(options, withWorkspaces(t), func(o *DaemonOptions) { o.Worktrees = gitWorktreeSource{} })
	f := startPageFixture(t, options...)
	if _, err := f.d.workspaces.add(root, false); err != nil {
		t.Fatal(err)
	}
	return f, root, linked
}

// stripAppearanceFontsBootstrap drops the head's synchronous font bootstrap (an
// inline script that must run before CSS) so markup checks still stop at the
// first page script after the body markup.
func stripAppearanceFontsBootstrap(page string) string {
	start := strings.Index(page, "<script>")
	if start < 0 {
		return page
	}
	end := strings.Index(page[start:], "</script>")
	if end < 0 || !strings.Contains(page[start:start+end], "ws_dashboard_fonts") {
		return page
	}
	return page[:start] + page[start+end+len("</script>"):]
}

func TestWorktreePageGuardsAndTemplate(t *testing.T) {
	// This route reads Git and renders cold assets; the health client's
	// 500 ms deadline is too short under the race detector.
	client := &http.Client{Timeout: 10 * time.Second, Transport: localhostTestHTTPTransport()}
	get := func(t *testing.T, endpoint string) (int, string) {
		t.Helper()
		resp, err := client.Get(endpoint)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(raw)
	}
	f, root, linked := worktreePageFixture(t)
	for i, path := range []string{root, linked} {
		route := worktreePagePath(path)
		code, shell := get(t, f.base+route)
		if code != http.StatusOK || !strings.Contains(shell, `data-shell="1"`) || !strings.Contains(shell, route+"?frame=1") {
			t.Fatalf("worktree shell = %d, expected its own frame", code)
		}
		code, page := get(t, f.base+route+"?frame=1")
		markup := strings.Split(stripAppearanceFontsBootstrap(page), "<script>")[0]
		if code != http.StatusOK {
			t.Fatalf("worktree frame = %d: %s", code, page)
		}
		branch := []string{"main", "topic/linked"}[i]
		if !strings.Contains(markup, `</svg>`+branch+`</b>`) {
			t.Errorf("cold-load header lacks branch %s", branch)
		}
		for _, want := range []string{`data-mode="worktree"`, `data-rid=""`, `data-worktree="` + filepath.ToSlash(path) + `"`, `id="files"`, `id="bcol"`, `data-region="board"`, `worktree-path`, `>worktree</span>`, `>local only</span>`} {
			if !strings.Contains(markup, want) {
				t.Errorf("worktree page missing %s", want)
			}
		}
		if !strings.Contains(markup, `id="chead" class="thead"`) || !strings.Contains(markup, `class="sum fsum"`) {
			t.Error("worktree files header must use the session's shared panel header, not the whiteboard chead")
		}
		for _, absent := range []string{`id="composer"`, `id="convo"`, `id="tabbar"`, `id="r-tree"`, `class="topic"`, `class="sname"`, `class="host `} {
			if strings.Contains(markup, absent) {
				t.Errorf("worktree page leaked %s", absent)
			}
		}
	}
	if code, _ := get(t, f.base+worktreePagePath(f.project)+"?frame=1"); code != http.StatusNotFound {
		t.Errorf("unlisted directory = %d, want 404", code)
	}
	for _, suffix := range []string{"", "?frame=1"} {
		r := httptest.NewRequest(http.MethodGet, worktreePagePath(root)+suffix, nil)
		r.RemoteAddr = "192.0.2.20:1234"
		r.Host = "192.0.2.1:1234"
		w := httptest.NewRecorder()
		f.d.handleWorktreePage(w, r)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "local only") {
			t.Errorf("remote worktree page = %d %s", w.Code, w.Body.String())
		}
	}
	for _, headers := range []map[string]string{{"Origin": "http://evil.example"}, {"Sec-Fetch-Site": "cross-site"}} {
		r := httptest.NewRequest(http.MethodGet, worktreePagePath(root), nil)
		r.RemoteAddr = "127.0.0.1:1234"
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		f.d.handleWorktreePage(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("untrusted local request = %d", w.Code)
		}
	}
	gitRun(t, linked, "checkout", "--detach", "-q")
	if code, page := get(t, f.base+worktreePagePath(linked)+"?frame=1"); code != http.StatusOK || !strings.Contains(strings.Split(stripAppearanceFontsBootstrap(page), "<script>")[0], `</svg>detached HEAD</b>`) {
		t.Errorf("detached header = %d, want detached branch marker", code)
	}
	pooled := filepath.Join(filepath.Dir(root), ".ws-worktrees", filepath.Base(root), "hidden")
	gitRun(t, root, "worktree", "add", "-q", "-b", "pooled", pooled)
	if code, _ := get(t, f.base+worktreePagePath(pooled)+"?frame=1"); code != http.StatusNotFound {
		t.Errorf("rail-excluded pooled worktree = %d, want 404", code)
	}
	// Stored workspaces need no agent session. Live workspace roots use the
	// very same rail inventory after the workspace is forgotten.
	register(t, f.dir, "worktreelive", root, time.Now())
	f.d.Index().Refresh()
	if _, err := f.d.workspaces.forget(root); err != nil {
		t.Fatal(err)
	}
	if code, _ := get(t, f.base+worktreePagePath(root)+"?frame=1"); code != http.StatusOK {
		t.Errorf("live workspace worktree = %d", code)
	}

	// An unstored repository whose only listed session is in a pooled worktree
	// has zero visible sessions (omitted from PendingWorkspaces), yet its
	// non-pooled worktrees still resolve via railOrderedView.
	_, pooledOnlyRoot := worktreeRepo(t)
	pooledOnlyWT := filepath.Join(filepath.Dir(pooledOnlyRoot), ".ws-worktrees", filepath.Base(pooledOnlyRoot), "pool1")
	gitRun(t, pooledOnlyRoot, "worktree", "add", "-q", "-b", "pool1", pooledOnlyWT)
	register(t, f.dir, "pooledonly", pooledOnlyWT, time.Now())
	f.d.Index().Refresh()
	waitFor(t, "pooledonly indexed", func() bool { _, ok := f.d.Index().Session("pooledonly"); return ok })
	view := f.d.railView(f.d.pages())
	hasRoot, hasPooledOnly := false, false
	for _, ws := range view.PendingWorkspaces {
		if samePath(ws.Path, root) {
			hasRoot = true
		}
		if samePath(ws.Path, pooledOnlyRoot) {
			hasPooledOnly = true
		}
	}
	if !hasRoot || hasPooledOnly {
		t.Fatalf("PendingWorkspaces = %+v, want %s present and all-pooled %s omitted", view.PendingWorkspaces, root, pooledOnlyRoot)
	}
	if code, _ := get(t, f.base+worktreePagePath(pooledOnlyRoot)+"?frame=1"); code != http.StatusOK {
		t.Errorf("all-pooled unstored repo root worktree page = %d, want 200", code)
	}
	if code, _ := get(t, f.base+worktreePagePath(pooledOnlyWT)+"?frame=1"); code != http.StatusNotFound {
		t.Errorf("pooled worktree page on unstored repo = %d, want 404", code)
	}
}
