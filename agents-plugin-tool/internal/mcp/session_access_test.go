package mcp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Keyed access is not a fresh adoption: both entry modes keep the caller's
// exact key, scope and lineage even when the server's root or hosted key differs.
func TestSessionAccessIdentityParity(t *testing.T) {
	root, seed := hostedLoginEnv(t)
	t.Setenv(envHostedSession, "")
	canonical := canonicalRootForTest(t, root)
	lead, err := seed.sessions.mint(canonical, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	child, err := seed.sessions.mint(canonical, roleLead, lead)
	if err != nil {
		t.Fatal(err)
	}
	delegate, err := seed.sessions.mint(canonical, roleDelegate, lead)
	if err != nil {
		t.Fatal(err)
	}
	for _, hosted := range []bool{false, true} {
		name := "cli-plugin"
		if hosted {
			name = "hosted"
		}
		t.Run(name, func(t *testing.T) {
			if hosted {
				hostedSessionEnv(t, lead)
			}
			s := NewServer(t.TempDir(), "test")
			d, err := s.sessions.dirs()
			if err != nil {
				t.Fatal(err)
			}
			before := sessionKeyFileCount(t, s)
			for _, tt := range []struct {
				key, parent string
				scope       toolRole
				top         bool
			}{
				{lead, "", roleLead, true},
				{child, lead, roleLead, false},
				{delegate, lead, roleDelegate, false},
			} {
				entry, found := s.lookupSession(tt.key)
				if !found || entry.root != canonical || entry.scope != tt.scope || entry.parent != tt.parent || entry.isTopLevelLead() != tt.top {
					t.Fatalf("%s identity = %+v, %v", tt.key, entry, found)
				}
				row := sessionTestRow(t, s.sessions, tt.key)
				if row.root != canonical || row.scope != string(tt.scope) || row.parent != tt.parent {
					t.Fatalf("%s SQL row = %+v", tt.key, row)
				}
				gotRoot, err := s.resolveToolRoot(map[string]any{"session_key": tt.key, "root": s.root}, nil)
				if err != nil || gotRoot != canonical || s.sessionConfigOptions(tt.key).RepoRoot != canonical {
					t.Fatalf("key root = %q, %v", gotRoot, err)
				}
			}
			for _, key := range []string{"", freshBootstrapKey, "unknown-session", " " + lead + " ", "../" + lead} {
				if entry, found := s.lookupSession(key); found || entry != (sessionEntry{}) {
					t.Fatalf("key %q unexpectedly resolved/adopted: %+v", key, entry)
				}
				if _, err := s.resolveToolRoot(map[string]any{"session_key": key}, nil); err == nil {
					t.Fatalf("root access accepted %q", key)
				}
			}
			if _, err := s.requireLeadSessionKey("fixture", map[string]any{"session_key": " " + child + " "}); err != nil {
				t.Fatalf("lead-only consumer lost its existing trim/child behavior: %v", err)
			}
			if err := s.requireRootLeadForFollowups(map[string]any{"session_key": child}); err == nil || !strings.Contains(err.Error(), "child or non-lead") {
				t.Fatalf("child lead gained root authority: %v", err)
			}
			if after := sessionKeyFileCount(t, s); after != before {
				t.Fatalf("keyed access minted records: %d -> %d", before, after)
			}
			for _, dir := range []string{d.sessions, d.legacy} {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatalf("expected no legacy dir %q (stat err=%v)", dir, err)
				}
			}
		})
	}
}

func TestSessionAccessHistoricalIdentityDoesNotMigrate(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "split"
		if legacy {
			name = "legacy"
		}
		t.Run(name, func(t *testing.T) {
			root, s := hostedLoginEnv(t)
			t.Setenv(envHostedSession, "")
			d, err := s.sessions.dirs()
			if err != nil {
				t.Fatal(err)
			}
			key := "split-access"
			var path string
			old := time.Now().Add(-2 * touchGuardWindow).Truncate(time.Second)
			if legacy {
				key = "legacy-access"
				path = writeLegacyRecordForTest(t, s.sessions, key, fullLegacyRecord(root, "old-parent"))
			} else {
				path = d.partPath(key, partKey)
				raw, err := json.Marshal(sessionKeyRecord{
					SchemaVersion: sessionRecordSchemaVersion,
					Root:          root,
					Scope:         string(roleLead),
					Parent:        "old-parent",
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
			entry, found := s.lookupSession(key)
			if !found || entry.root != root || entry.parent != "old-parent" || entry.scope != roleLead {
				t.Fatalf("historical identity = %+v, %v", entry, found)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("identity lookup changed stored bytes: %v", err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !info.ModTime().Equal(old) {
				t.Fatalf("identity lookup modified legacy file mtime: got %v, want %v", info.ModTime(), old)
			}
			row := sessionTestRow(t, s.sessions, key)
			if row.root != root || row.parent != "old-parent" || row.scope != string(roleLead) {
				t.Fatalf("SQL row = %+v", row)
			}
			if touched := sessionTestTouched(t, s.sessions, key); !touched.After(old) {
				t.Fatalf("identity lookup lost its SQL activity touch: got %v, want after %v", touched, old)
			}
			if legacy {
				if !row.agenda.Valid || !row.todos.Valid || !row.whiteboard.Valid {
					t.Fatalf("legacy read-through dropped parts: agenda=%v todos=%v wb=%v", row.agenda.Valid, row.todos.Valid, row.whiteboard.Valid)
				}
				if _, err := os.Stat(d.keyDir(key)); !os.IsNotExist(err) {
					t.Fatalf("historical read migrated session metadata: %v", err)
				}
			} else if _, err := os.Stat(d.legacyPath(key)); !os.IsNotExist(err) {
				t.Fatalf("split read wrote legacy file: %v", err)
			}
		})
	}
}
