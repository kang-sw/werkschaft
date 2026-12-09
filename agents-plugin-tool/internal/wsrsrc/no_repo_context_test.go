package wsrsrc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPlaybookNoRepoContextDefaultsAndOptIn(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   bool
	}{
		{"", false},
		{"---\nkind: render\n---\n", false},
		{"---\nno-repo-context: false\n---\n", false},
		{"---\nno-repo-context: true\n---\n", true},
	} {
		fm, _ := parseFrontmatter(tc.header + "Body\n")
		meta := metaFromFrontmatter(fm)
		if meta.NoRepoContext != tc.want {
			t.Errorf("%q: NoRepoContext=%v, want %v", tc.header, meta.NoRepoContext, tc.want)
		}
		if _, leaked := meta.Extra["no-repo-context"]; leaked {
			t.Errorf("%q: no-repo-context leaked into Extra: %v", tc.header, meta.Extra)
		}
	}
}

func TestShippedFreshReaderAuditorsDeclareIsolationFrontmatter(t *testing.T) {
	for _, rel := range []string{
		"fresh-reader-audit/fresh-reader-audit.md",
		"fresh-read-doc-auditor/fresh-read-doc-auditor.md",
	} {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		fm, _ := parseFrontmatter(string(data))
		meta := metaFromFrontmatter(fm)
		if meta.Delegates {
			t.Errorf("%s: Delegates=true, want false", rel)
		}
		if meta.Mailbox {
			t.Errorf("%s: Mailbox=true, want false", rel)
		}
		if !meta.NoRepoContext {
			t.Errorf("%s: NoRepoContext=false, want true", rel)
		}
	}
}
