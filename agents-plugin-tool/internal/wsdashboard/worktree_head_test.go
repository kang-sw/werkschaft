package wsdashboard

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestWorktreeHeadParse(t *testing.T) {
	cases := []struct {
		name       string
		raw        string
		wantBranch string
		wantKind   worktreeHeadKind
	}{
		{
			name:       "symbolic branch",
			raw:        "ref: refs/heads/main\n",
			wantBranch: "main",
			wantKind:   worktreeHeadBranch,
		},
		{
			name:       "symbolic nested branch with trailing whitespace",
			raw:        "  ref: refs/heads/feat/nested/topic  \r\n  ",
			wantBranch: "feat/nested/topic",
			wantKind:   worktreeHeadBranch,
		},
		{
			name:       "reftable invalid sentinel",
			raw:        "ref: refs/heads/.invalid\n",
			wantBranch: "",
			wantKind:   worktreeHeadUnknown,
		},
		{
			name:       "empty content",
			raw:        "",
			wantBranch: "",
			wantKind:   worktreeHeadUnknown,
		},
		{
			name:       "whitespace only",
			raw:        "  \r\n\t ",
			wantBranch: "",
			wantKind:   worktreeHeadUnknown,
		},
		{
			name:       "empty branch ref",
			raw:        "ref: refs/heads/   \n",
			wantBranch: "",
			wantKind:   worktreeHeadUnknown,
		},
		{
			name:       "detached sha",
			raw:        "0123456789abcdef0123456789abcdef01234567\n",
			wantBranch: "",
			wantKind:   worktreeHeadNonBranch,
		},
		{
			name:       "remote symbolic ref",
			raw:        "ref: refs/remotes/origin/main\n",
			wantBranch: "",
			wantKind:   worktreeHeadNonBranch,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			branch, kind := parseWorktreeHead([]byte(tc.raw))
			if branch != tc.wantBranch || kind != tc.wantKind {
				t.Fatalf("parseWorktreeHead(%q) = (%q, %v), want (%q, %v)", tc.raw, branch, kind, tc.wantBranch, tc.wantKind)
			}
		})
	}
}

func TestWorktreeHeadPathResolution(t *testing.T) {
	t.Run("empty and missing worktree", func(t *testing.T) {
		if path, ok := worktreeHeadPath(""); ok || path != "" {
			t.Fatalf("empty worktree = (%q, %v), want (\"\", false)", path, ok)
		}
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		if path, ok := worktreeHeadPath(missing); ok || path != "" {
			t.Fatalf("missing worktree = (%q, %v), want (\"\", false)", path, ok)
		}
	})

	t.Run("main worktree git directory", func(t *testing.T) {
		wt := t.TempDir()
		gitDir := filepath.Join(wt, ".git")
		if err := os.MkdirAll(gitDir, 0o755); err != nil {
			t.Fatal(err)
		}
		got, ok := worktreeHeadPath(wt)
		want := filepath.Join(gitDir, "HEAD")
		if !ok || got != want {
			t.Fatalf("worktreeHeadPath = (%q, %v), want (%q, true)", got, ok, want)
		}
	})

	t.Run("linked worktree absolute and relative gitdir", func(t *testing.T) {
		tmp := t.TempDir()
		adminDir := filepath.Join(tmp, "repo", ".git", "worktrees", "wt-1")
		if err := os.MkdirAll(adminDir, 0o755); err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(adminDir, "HEAD")

		absWT := filepath.Join(tmp, "wt-abs")
		if err := os.MkdirAll(absWT, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(absWT, ".git"), []byte("gitdir: "+adminDir+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, ok := worktreeHeadPath(absWT); !ok || got != want {
			t.Fatalf("abs gitdir = (%q, %v), want (%q, true)", got, ok, want)
		}

		relWT := filepath.Join(tmp, "wt-rel")
		if err := os.MkdirAll(relWT, 0o755); err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(relWT, adminDir)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(relWT, ".git"), []byte("gitdir: "+rel+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, ok := worktreeHeadPath(relWT); !ok || got != want {
			t.Fatalf("rel gitdir = (%q, %v), want (%q, true)", got, ok, want)
		}
	})

	t.Run("invalid git pointer file", func(t *testing.T) {
		for _, content := range []string{"not-a-gitdir\n", "gitdir:   \n", ""} {
			wt := t.TempDir()
			if err := os.WriteFile(filepath.Join(wt, ".git"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			if got, ok := worktreeHeadPath(wt); ok || got != "" {
				t.Fatalf("invalid pointer %q = (%q, %v), want (\"\", false)", content, got, ok)
			}
		}
	})
}

func TestWorktreeHeadCacheLRUAndDrop(t *testing.T) {
	t.Run("LRU eviction past limit keeps recently used", func(t *testing.T) {
		var c worktreeHeadCache
		key := func(i int) string { return fmt.Sprintf("/wt-%03d", i) }
		head := func(i int) string { return fmt.Sprintf("/admin-%03d/HEAD", i) }

		for i := range worktreeHeadCacheLimit {
			c.put(key(i), head(i))
		}
		if got := c.size(); got != worktreeHeadCacheLimit {
			t.Fatalf("size = %d, want %d", got, worktreeHeadCacheLimit)
		}

		// Touch wt-000 so wt-001 becomes the least recently used entry.
		if got, ok := c.get(key(0)); !ok || got != head(0) {
			t.Fatalf("get(0) = (%q, %v), want (%q, true)", got, ok, head(0))
		}

		c.put(key(worktreeHeadCacheLimit), head(worktreeHeadCacheLimit))
		if got := c.size(); got != worktreeHeadCacheLimit {
			t.Fatalf("size after eviction = %d, want %d", got, worktreeHeadCacheLimit)
		}
		if got, ok := c.get(key(1)); ok {
			t.Fatalf("oldest entry wt-001 still present: %q", got)
		}
		if got, ok := c.get(key(0)); !ok || got != head(0) {
			t.Fatalf("recently used wt-000 evicted: (%q, %v)", got, ok)
		}
		if got, ok := c.get(key(worktreeHeadCacheLimit)); !ok || got != head(worktreeHeadCacheLimit) {
			t.Fatalf("newly inserted entry missing: (%q, %v)", got, ok)
		}

		// Updating an existing entry promotes it without changing size.
		c.put(key(2), "/updated-002/HEAD")
		if got := c.size(); got != worktreeHeadCacheLimit {
			t.Fatalf("size after update = %d, want %d", got, worktreeHeadCacheLimit)
		}
		c.put(key(worktreeHeadCacheLimit+1), head(worktreeHeadCacheLimit+1))
		if got, ok := c.get(key(2)); !ok || got != "/updated-002/HEAD" {
			t.Fatalf("updated entry wt-002 = (%q, %v), want /updated-002/HEAD", got, ok)
		}
		if got, ok := c.get(key(3)); ok {
			t.Fatalf("entry wt-003 should have been evicted, got %q", got)
		}
	})

	t.Run("drop removes only when headPath matches", func(t *testing.T) {
		var c worktreeHeadCache
		c.put("/wt", "/admin-a/HEAD")

		c.drop("/wt", "/admin-b/HEAD")
		if got, ok := c.get("/wt"); !ok || got != "/admin-a/HEAD" || c.size() != 1 {
			t.Fatalf("mismatched drop altered cache: got=(%q, %v) size=%d", got, ok, c.size())
		}

		c.drop("/wt", "/admin-a/HEAD")
		if got, ok := c.get("/wt"); ok || c.size() != 0 {
			t.Fatalf("matching drop did not remove entry: got=(%q, %v) size=%d", got, ok, c.size())
		}

		// Dropping a missing key is a safe no-op.
		c.drop("/missing", "/admin-a/HEAD")
		if c.size() != 0 {
			t.Fatalf("size = %d, want 0", c.size())
		}
	})

	t.Run("negative results are never cached", func(t *testing.T) {
		var c worktreeHeadCache
		missing := filepath.Join(t.TempDir(), "missing")
		if branch, kind := c.lookup(missing); branch != "" || kind != worktreeHeadUnknown {
			t.Fatalf("missing lookup = (%q, %v), want (\"\", unknown)", branch, kind)
		}
		if c.size() != 0 {
			t.Fatalf("missing worktree cached: size=%d", c.size())
		}

		noHEAD := t.TempDir()
		if err := os.MkdirAll(filepath.Join(noHEAD, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if branch, kind := c.lookup(noHEAD); branch != "" || kind != worktreeHeadUnknown {
			t.Fatalf("no-HEAD lookup = (%q, %v), want (\"\", unknown)", branch, kind)
		}
		if c.size() != 0 {
			t.Fatalf("no-HEAD worktree cached: size=%d", c.size())
		}

		valid := t.TempDir()
		if err := os.MkdirAll(filepath.Join(valid, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(valid, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if branch, kind := c.lookup(valid); branch != "main" || kind != worktreeHeadBranch {
			t.Fatalf("valid lookup = (%q, %v), want (\"main\", branch)", branch, kind)
		}
		if c.size() != 1 {
			t.Fatalf("size after valid lookup = %d, want 1", c.size())
		}
		if branch, kind := c.lookup(""); branch != "" || kind != worktreeHeadUnknown {
			t.Fatalf("empty lookup = (%q, %v), want (\"\", unknown)", branch, kind)
		}
		if branch, kind := c.lookup(missing); branch != "" || kind != worktreeHeadUnknown {
			t.Fatalf("second missing lookup = (%q, %v), want (\"\", unknown)", branch, kind)
		}
		if c.size() != 1 {
			t.Fatalf("size changed on negative lookups = %d, want 1", c.size())
		}
	})
}

func TestWorkspaceDropBranch(t *testing.T) {
	t.Run("main worktree git directory", func(t *testing.T) {
		wt := t.TempDir()
		if err := os.MkdirAll(filepath.Join(wt, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wt, ".git", "HEAD"), []byte("ref: refs/heads/feat/main-wt\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := workspaceDropBranch(wt); got != "feat/main-wt" {
			t.Fatalf("workspaceDropBranch = %q, want feat/main-wt", got)
		}
	})

	t.Run("linked worktree pointer", func(t *testing.T) {
		tmp := t.TempDir()
		adminDir := filepath.Join(tmp, "repo", ".git", "worktrees", "wt-1")
		wt := filepath.Join(tmp, "wt-1")
		for _, dir := range []string{adminDir, wt} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+adminDir+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(adminDir, "HEAD"), []byte("ref: refs/heads/feat/linked-wt\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := workspaceDropBranch(wt); got != "feat/linked-wt" {
			t.Fatalf("workspaceDropBranch = %q, want feat/linked-wt", got)
		}
	})

	t.Run("detached HEAD returns empty", func(t *testing.T) {
		wt := t.TempDir()
		if err := os.MkdirAll(filepath.Join(wt, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wt, ".git", "HEAD"), []byte("0123456789abcdef0123456789abcdef01234567\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := workspaceDropBranch(wt); got != "" {
			t.Fatalf("workspaceDropBranch(detached) = %q, want \"\"", got)
		}
	})

	t.Run("reftable invalid returns empty", func(t *testing.T) {
		wt := t.TempDir()
		if err := os.MkdirAll(filepath.Join(wt, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wt, ".git", "HEAD"), []byte("ref: refs/heads/.invalid\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := workspaceDropBranch(wt); got != "" {
			t.Fatalf("workspaceDropBranch(.invalid) = %q, want \"\"", got)
		}
	})

	t.Run("missing worktree returns empty", func(t *testing.T) {
		if got := workspaceDropBranch(filepath.Join(t.TempDir(), "missing")); got != "" {
			t.Fatalf("workspaceDropBranch(missing) = %q, want \"\"", got)
		}
	})
}
