package wscodeindex

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// These tests extract real files past a real bound with the pinned grammars,
// starting from the store a v0.57.0 process left behind.

// truncationCase is one worktree of a file that passes an extraction bound
// and a healthy sibling that mentions the dropped definition.
type truncationCase struct {
	lang       string
	oldVersion string // lang's parser version in v0.57.0
	path, src  string
	healthy    string
	healthySrc string
	kept       string // a definition within the bound
	dropped    string // a definition past it, on the line droppedLine
}

func (tc truncationCase) droppedLine(t *testing.T) int {
	t.Helper()
	at := regexp.MustCompile(`\b` + tc.dropped + `\b`).FindStringIndex(tc.src)
	if at == nil {
		t.Fatalf("the fixture does not define %s", tc.dropped)
	}
	return 1 + strings.Count(tc.src[:at[0]], "\n")
}

// staleOnly is a definition only the v0.57.0 rows hold.
const staleOnly = "StaleOnlyV057"

// seedStoreV057 creates shared's store as v0.57.0 leaves it after indexing
// repo: no truncated column, the truncation folded into has_error, and a
// complete mapping of both files under that version's parser revision.
func seedStoreV057(t *testing.T, shared string, repo *gitRepo, tc truncationCase) {
	t.Helper()
	if err := os.MkdirAll(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", storeDSN(filepath.Join(shared, storeFileName)))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(storeBlobsV057)
	exec(storeSchema) // the tables that did not change; blobs exists
	exec(`INSERT INTO meta(key, value) VALUES ('schema_version', '1')`)
	id := seedWorktree(t, db, repo.root)
	for _, f := range []struct {
		path, src string
		hasError  int
	}{{tc.path, tc.src, 1}, {tc.healthy, tc.healthySrc, 0}} {
		oid := repo.git("rev-parse", "HEAD:"+f.path)
		if want := gitBlobOID("sha1", []byte(f.src)); oid != want {
			t.Fatalf("%s is blob %s, want %s", f.path, oid, want)
		}
		exec(insertBlobV057, oid, tc.oldVersion, tc.lang, f.hasError, 1, 0)
		exec(`INSERT INTO symbols(blob_oid, parser_version, kind, tier, name, qname, sig, start_line, end_line)
VALUES (?, ?, 'type', 1, ?, ?, '', 1, 1)`, oid, tc.oldVersion, staleOnly, staleOnly)
		exec(mapFileSQL, id, f.path, oid, tc.oldVersion, 0)
	}
	exec(`UPDATE worktrees SET head_oid = ? WHERE id = ?`, headMarker(repo.git("rev-parse", "HEAD")), id)
	if n := countRows(t, db, `SELECT count(*) FROM worktree_files`); n != 2 {
		t.Fatalf("the old store maps %d files, want 2", n)
	}
	if n := countRows(t, db, `SELECT count(*) FROM pragma_table_info('blobs') WHERE name = 'truncated'`); n != 0 {
		t.Fatal("the old store already has the truncated column")
	}
}

// checkTruncation indexes tc over a v0.57.0 store through a Manager and
// returns the number of symbols stored for the truncated file. The stale
// blobs are extracted again, the truncation is stored apart from has_error,
// and a warm search still finds the dropped definition in Tier 3.
func checkTruncation(t *testing.T, tc truncationCase) int {
	t.Helper()
	if len(tc.src) >= maxExtractSourceBytes {
		t.Fatalf("the fixture has %d bytes and would not be extracted", len(tc.src))
	}
	current := parserVersion(tc.lang)
	if current == tc.oldVersion {
		t.Fatalf("%s keeps the v0.57.0 parser version %q", tc.lang, current)
	}
	useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, tc.lang)
	repo := newGitRepo(t, map[string]string{tc.path: tc.src, tc.healthy: tc.healthySrc})
	seedStoreV057(t, h.shared, repo, tc)

	opts, parses := h.opts(repo), &parseCounter{}
	q := Query{Pattern: `^(` + tc.kept + `|` + tc.dropped + `|` + staleOnly + `)$`, Limit: 10}
	var res Result
	for _, step := range []struct {
		name   string
		parsed int
	}{{"cold", 2}, {"warm", 0}} {
		var err error
		if res, err = h.m.Search(parses.context(), opts, q); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if n := parses.take(); n != step.parsed {
			t.Fatalf("%s: %d blobs extracted, want %d", step.name, n, step.parsed)
		}
		if len(res.Rows) != 1 || res.Rows[0].Path != tc.path || res.Rows[0].Name != tc.kept {
			t.Fatalf("%s: rows %q, want only %s", step.name, rowNames(res), tc.kept)
		}
		if res.Status != "" || res.ParseFailures != 0 || res.RecoverableErrors != 0 {
			t.Fatalf("%s: status %q, %d failed, %d recoverable, notes %q", step.name,
				res.Status, res.ParseFailures, res.RecoverableErrors, res.Notes)
		}
		if res.ServedAll() || res.TruncationNote() == "" {
			t.Fatalf("%s: the result claims to be complete", step.name)
		}
		assertFailedSet(t, step.name+" truncated files", res.truncated, tc.path)
	}

	db := h.clone(h.shared).db
	oid := gitBlobOID("sha1", []byte(tc.src))
	outcome := func(oid, version string) (hasError, truncated, tier1, tier2 int) {
		t.Helper()
		if err := db.QueryRow(`SELECT has_error, truncated, tier1, tier2 FROM blobs WHERE blob_oid = ? AND parser_version = ?`,
			oid, version).Scan(&hasError, &truncated, &tier1, &tier2); err != nil {
			t.Fatalf("blob %s under %s: %v", oid, version, err)
		}
		return hasError, truncated, tier1, tier2
	}
	hasError, truncated, tier1, tier2 := outcome(oid, current)
	if hasError != 0 || truncated != 1 {
		t.Fatalf("truncated file: has_error %d, truncated %d, want 0 and 1", hasError, truncated)
	}
	if n := countRows(t, db, `SELECT count(*) FROM symbols WHERE blob_oid = ? AND parser_version = ?`, oid, current); n != tier1+tier2 {
		t.Fatalf("%d symbols stored, tiers count %d + %d", n, tier1, tier2)
	}
	if hasError, truncated, _, _ := outcome(gitBlobOID("sha1", []byte(tc.healthySrc)), current); hasError != 0 || truncated != 0 {
		t.Fatalf("healthy file: has_error %d, truncated %d", hasError, truncated)
	}
	if hasError, truncated, _, _ := outcome(oid, tc.oldVersion); hasError != 1 || truncated != 0 {
		t.Fatalf("v0.57.0 row: has_error %d, truncated %d, want it unchanged", hasError, truncated)
	}
	if n := countRows(t, db, `SELECT count(*) FROM worktree_files WHERE parser_version = ?`, current); n != 2 {
		t.Fatalf("%d files mapped under %s, want 2", n, current)
	}

	// The healthy file holds the name too, but the index answered for it.
	opener := &countingOpener{}
	text := textOpts(repo)
	text.OpenDirty = opener.open
	rows, n := searchTextT(t, text, res.TextQuery(Query{Pattern: `\b` + tc.dropped + `\b`, Limit: 10}, true), true)
	assertStrings(t, "files the text tier read", opener.take(repo.root), tc.path)
	if n != 1 || len(rows) != 1 || rows[0].Path != tc.path || rows[0].Start != tc.droppedLine(t) || rows[0].Tier != tierText {
		t.Fatalf("text tier: count %d, rows %+v, want %s:%d", n, rows, tc.path, tc.droppedLine(t))
	}
	return tier1 + tier2
}

// A generated header defines more macros than one file may store.
func TestTruncatedMacroHeaderReindexed(t *testing.T) {
	const macros = 20_500
	var sb strings.Builder
	sb.WriteString("#ifndef GENERATED_REGS_H\n#define GENERATED_REGS_H\n\n")
	for i := range macros {
		fmt.Fprintf(&sb, "#define REG_%05d 0x%04xu\n", i, i)
	}
	sb.WriteString("\n#endif\n")
	last := fmt.Sprintf("REG_%05d", macros-1)
	total := checkTruncation(t, truncationCase{
		lang: "cpp", oldVersion: parserVersionPrefix + "cpp+r2",
		path: "gen/regs.h", src: sb.String(),
		healthy: "src/use.h", healthySrc: "// Reads " + last + ".\nint read_reg(void);\n",
		kept: "REG_00000", dropped: last,
	})
	if total != 20_000 {
		t.Fatalf("%d symbols stored, want exactly 20000", total)
	}
}

// Classes nest deeper than extraction descends, far below the symbol bound.
// v0.57.0 had no revision suffix for Python.
func TestTruncatedNestingReindexed(t *testing.T) {
	const levels = 200
	if levels <= maxExtractDepth {
		t.Fatalf("%d levels do not pass the depth bound %d", levels, maxExtractDepth)
	}
	last := fmt.Sprintf("C%d", levels-1)
	total := checkTruncation(t, truncationCase{
		lang: "python", oldVersion: parserVersionPrefix + "python",
		path: "gen/deep.py", src: nestedPythonClasses(levels),
		healthy: "src/use.py", healthySrc: "# Uses " + last + ".\nclass Plain:\n    pass\n",
		kept: "C0", dropped: last,
	})
	if total == 0 || total >= levels {
		t.Fatalf("%d symbols stored, want some of the %d classes", total, levels)
	}
}
