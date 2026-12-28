package wscodeindex

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// TestStoreCppRevisionMigration indexes C and C++ files over the store a
// v0.57.0 process left behind: each file is extracted once under its current
// revision (+r4 for C, +r5 for C++), its
// +r2 rows stay as they were for that process, and neither version's writes
// disturb the other's.
func TestStoreCppRevisionMigration(t *testing.T) {
	// A ran on to line 15 before +r4.
	const broken = `void A(int a) {
  a = b c;
  for (int i = 0; i < n; i++ {
    x();
  }
}
` + cppOverrunTail
	for _, tc := range []struct {
		truncationCase
		revision string
	}{
		{revision: "+r4", truncationCase: truncationCase{
			lang: "c", oldVersion: parserVersionPrefix + "c+r2",
			path: "src/a.c", src: broken,
			healthy: "src/b.c", healthySrc: "int plain(int v) { return v; }\n",
		}},
		{revision: "+r5", truncationCase: truncationCase{
			lang: "cpp", oldVersion: parserVersionPrefix + "cpp+r2",
			path: "src/a.cpp", src: broken,
			healthy: "src/b.cpp", healthySrc: "class Foo {\n  DECLARE_X();\n};\n",
		}},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			current := parserVersion(tc.lang)
			if want := parserVersionPrefix + tc.lang + tc.revision; current != want {
				t.Fatalf("parser version %q, want %q", current, want)
			}
			useFakeClock(t)
			h := newManagerHarness(t, managerConfig{}, tc.lang)
			repo := newGitRepo(t, map[string]string{tc.path: tc.src, tc.healthy: tc.healthySrc})
			seedStoreV057(t, h.shared, repo, tc.truncationCase)
			old, err := sql.Open("sqlite", storeDSN(filepath.Join(h.shared, storeFileName)))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = old.Close() })

			search := func(step string, h *managerHarness, parsed int) {
				t.Helper()
				parses := &parseCounter{}
				res, err := h.m.Search(parses.context(), h.opts(repo), Query{Pattern: `^(A|DECLARE_X|` + staleOnly + `)$`, Limit: 10})
				if err != nil {
					t.Fatalf("%s: %v", step, err)
				}
				if n := parses.take(); n != parsed {
					t.Fatalf("%s: %d blobs extracted, want %d", step, n, parsed)
				}
				if len(res.Rows) != 1 || res.Rows[0].Path != tc.path || res.Rows[0].Name != "A" || res.Rows[0].Start != 1 || res.Rows[0].End != 6 {
					t.Fatalf("%s: rows %+v, want only A on lines 1-6 of %s", step, res.Rows, tc.path)
				}
				if res.Status != "" || res.ParseFailures != 0 {
					t.Fatalf("%s: status %q, %d failed, notes %q", step, res.Status, res.ParseFailures, res.Notes)
				}
			}
			search("cold", h, 2)
			search("warm", h, 0)

			// The old process writes on and maps both files back to its own rows.
			if _, err := old.Exec(insertBlobV057, "later", tc.oldVersion, tc.lang, 0, 0, 0); err != nil {
				t.Fatal(err)
			}
			id := seedWorktree(t, old, repo.root)
			oids := map[string]string{}
			for path, src := range map[string]string{tc.path: tc.src, tc.healthy: tc.healthySrc} {
				oids[path] = gitBlobOID("sha1", []byte(src))
				res, err := old.Exec(mapFileSQL, id, path, oids[path], tc.oldVersion, 0)
				if err != nil {
					t.Fatal(err)
				}
				if n, _ := res.RowsAffected(); n != 1 {
					t.Fatalf("mapping %s back changed %d rows", path, n)
				}
			}
			// The current rows are still there, so only the mapping is redone.
			again := newManagerHarness(t, managerConfig{}, tc.lang)
			again.shared = h.shared
			search("after the old process", again, 0)

			for _, oid := range oids {
				if n := countRows(t, old, `SELECT count(*) FROM symbols WHERE blob_oid = ? AND parser_version = ? AND name = ?`,
					oid, tc.oldVersion, staleOnly); n != 1 || !blobExists(t, old, oid, tc.oldVersion) || !blobExists(t, old, oid, current) {
					t.Fatalf("blob %s: %d symbols left under %s", oid, n, tc.oldVersion)
				}
				if n := countRows(t, old, `SELECT count(*) FROM blobs AS b WHERE blob_oid = ?1 AND parser_version = ?2
AND tier1 + tier2 = (SELECT count(*) FROM symbols WHERE blob_oid = ?1 AND parser_version = ?2)`, oid, current); n != 1 {
					t.Fatalf("blob %s: tier counts differ from its symbols", oid)
				}
			}
			if n := countRows(t, old, `SELECT count(*) FROM worktree_files WHERE parser_version <> ?`, current); n != 0 {
				t.Fatalf("%d files stay mapped to old rows", n)
			}
			var integrity, schema string
			if err := old.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
				t.Fatalf("integrity check: %q, %v", integrity, err)
			}
			if err := old.QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&schema); err != nil || schema != "1" {
				t.Fatalf("schema version %q, %v", schema, err)
			}
			ftsIntegrity(t, old)
		})
	}
}
