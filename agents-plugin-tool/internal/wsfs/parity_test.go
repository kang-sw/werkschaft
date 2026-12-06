package wsfs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitMetadataMutationGuard(t *testing.T) {
	for _, authority := range []Authority{AuthorityWorkdirWrite, AuthorityFull} {
		for _, name := range []string{".git/config", "sub/.git/x", ".git", ".GIT/x", "sub/../.git/config", "alias/config", ".git/alias"} {
			t.Run(string(authority)+"/"+name, func(t *testing.T) {
				root := t.TempDir()
				if err := os.MkdirAll(filepath.Join(root, ".git"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, ".git/config"), []byte("old"), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(root, ".git"), filepath.Join(root, "alias")); err != nil {
					t.Skip(err)
				}
				if err := os.Symlink(filepath.Join(root, "outside"), filepath.Join(root, ".git/alias")); err != nil {
					t.Fatal(err)
				}
				f := &Files{Root: root, Authority: authority}
				for _, tool := range []string{"write", "edit"} {
					_, err := call(t, f, tool, map[string]any{"path": name, "content": "new", "edits": []map[string]any{{"oldText": "old", "newText": "new"}}})
					if err == nil || !strings.Contains(err.Error(), "Git metadata (.git)") {
						t.Fatalf("%s: %v", tool, err)
					}
				}
			})
		}
		t.Run(string(authority)+"/gitfile", func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: somewhere"), 0644); err != nil {
				t.Fatal(err)
			}
			f := &Files{Root: root, Authority: authority}
			for _, tool := range []string{"write", "edit"} {
				_, err := call(t, f, tool, map[string]any{"path": ".git", "content": "new", "edits": []map[string]any{{"oldText": "gitdir", "newText": "bad"}}})
				if err == nil || !strings.Contains(err.Error(), "Git metadata") {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestEditReplaceAllAndHash(t *testing.T) {
	for _, tc := range []struct {
		name, source, old, new, want, fail string
		all, overlap                       bool
	}{
		{"multiple", "a a", "a", "b", "b b", "", true, false},
		{"nonoverlapping", "aaa", "aa", "b", "ba", "", true, false},
		{"zero", "a", "x", "b", "a", "was not found", true, false},
		{"unique default", "a a", "a", "b", "a a", "matches 2 places", false, false},
		{"overlap", "abc abc", "abc", "x", "abc abc", "overlap", true, true},
		{"crlf", "a\r\na\r\n", "a\n", "b\n", "b\r\nb\r\n", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "file")
			if err := os.WriteFile(path, []byte(tc.source), 0644); err != nil {
				t.Fatal(err)
			}
			f := &Files{Root: root, Authority: AuthorityWorkdirWrite}
			edits := []map[string]any{{"oldText": tc.old, "newText": tc.new, "replace_all": tc.all}}
			if tc.overlap {
				edits = append(edits, map[string]any{"oldText": "bc abc", "newText": "z"})
			}
			text, err := call(t, f, "edit", map[string]any{"path": "file", "edits": edits, "format": "json", "expected_sha256": strings.ToUpper(contentHash([]byte(tc.source)))})
			if tc.fail != "" {
				if err == nil || !strings.Contains(err.Error(), tc.fail) {
					t.Fatalf("%s %v", text, err)
				}
			} else {
				var got struct {
					Path         string
					Changed      bool
					Replacements int
					SHA256       string
					Diff         string
				}
				if err != nil || json.Unmarshal([]byte(text), &got) != nil || got.Path != "file" || !got.Changed || got.SHA256 != contentHash([]byte(tc.want)) || got.Diff == "" {
					t.Fatalf("%s %v", text, err)
				}
				if tc.name == "multiple" && got.Replacements != 2 {
					t.Fatal(text)
				}
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != tc.want {
				t.Fatalf("%q %v", data, err)
			}
		})
	}
}

func TestMutationHashConflictsAndJSON(t *testing.T) {
	root := t.TempDir()
	f := &Files{Root: root, Authority: AuthorityFull}
	for _, tool := range []string{"edit", "write"} {
		for _, expected := range []string{"bad", ""} {
			if err := os.WriteFile(filepath.Join(root, "file"), []byte("old"), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := call(t, f, tool, map[string]any{"path": "file", "content": "new", "expected_sha256": expected, "edits": []map[string]string{{"oldText": "old", "newText": "new"}}})
			if err == nil || !strings.HasPrefix(err.Error(), "conflict:") {
				t.Fatal(err)
			}
			data, _ := os.ReadFile(filepath.Join(root, "file"))
			if string(data) != "old" {
				t.Fatal(string(data))
			}
		}
	}
	_, err := call(t, f, "write", map[string]any{"path": "missing/child", "content": "new", "expected_sha256": contentHash(nil)})
	if err == nil || !strings.HasPrefix(err.Error(), "conflict:") {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "missing")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, name := range []string{"new", "file"} {
		args := map[string]any{"path": name, "content": "new", "format": "json"}
		if name == "file" {
			args["expected_sha256"] = strings.ToUpper(contentHash([]byte("old")))
		}
		text, err := call(t, f, "write", args)
		var got struct {
			Path    string
			Created bool
			Bytes   int
			SHA256  string
		}
		if err != nil || json.Unmarshal([]byte(text), &got) != nil || got.Path != name || got.Created != (name == "new") || got.Bytes != 3 || got.SHA256 != contentHash([]byte("new")) {
			t.Fatalf("%s %v", text, err)
		}
	}
	text, err := call(t, f, "edit", map[string]any{"path": "file", "format": "json", "edits": []map[string]string{{"oldText": "new", "newText": "new"}}})
	var got struct {
		Changed      bool
		Diff         string
		Replacements int
	}
	if err != nil || json.Unmarshal([]byte(text), &got) != nil || got.Changed || got.Diff != "" || got.Replacements != 1 {
		t.Fatalf("%s %v", text, err)
	}
	text, err = call(t, f, "edit", map[string]any{"path": "file", "edits": []map[string]string{{"oldText": "new", "newText": "new"}}})
	if err != nil || text != "edited file (no change)" {
		t.Fatalf("%s %v", text, err)
	}
	text, err = call(t, f, "write", map[string]any{"path": "file", "content": "old"})
	if err != nil || text != "overwrote file (3 bytes)" {
		t.Fatalf("%s %v", text, err)
	}
}
