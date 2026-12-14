package mcp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestResolveSessionSelection(t *testing.T) {
	root, s := hostedLoginEnv(t)
	t.Setenv(envHostedSession, "")
	canonical := canonicalRootForTest(t, root)
	lead, err := s.sessions.mint(canonical, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.sessions.mint(canonical, roleDelegate, lead)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.sessions.mutateRecord(child, partKey, func(rec *sessionRecord) error {
		rec.Harness, rec.HarnessSession, rec.HarnessCwd = "pi", "/historical/session.jsonl", root
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The requested root is not authority: lookup projects the key's root.
	got, err := s.resolveSession(sessionAccess{mode: sessionAccessLookup, key: " " + child + " ", root: t.TempDir(), parent: "display-parent"})
	if err != nil || !got.found || got.key != child || got.scope != roleDelegate || got.parent != lead || got.root != canonical || got.hosted {
		t.Fatalf("CLI context = %+v, %v", got, err)
	}

	// Both key-record and Runner-record children are hosted descendants.
	orphan, err := s.sessions.mint(canonical, roleDelegate, lead)
	if err != nil {
		t.Fatal(err)
	}
	hostedSessionEnv(t, lead)
	s = NewServer(root, "test")
	s.recordReader = newTestRecordReader()
	recordSpawned(t, s, canonical, child, wsmailbox.ReplyID(lead), wsagent.ParentLead)
	before := sessionKeyFileCount(t, s)
	for _, tt := range []struct {
		name        string
		in          sessionAccess
		key, parent string
		scope       toolRole
		hosted      bool
	}{
		{"hosted bootstrap", sessionAccess{mode: sessionAccessBootstrap, root: canonical, scope: roleLead}, lead, "", roleLead, true},
		{"hosted relogin", sessionAccess{mode: sessionAccessRelogin, key: lead, root: canonical, scope: roleLead}, lead, "", roleLead, true},
		{"explicit child", sessionAccess{mode: sessionAccessManual, key: child}, child, lead, roleDelegate, false},
		{"key-record child", sessionAccess{mode: sessionAccessManual, key: orphan}, orphan, lead, roleDelegate, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.resolveSession(tt.in)
			if err != nil || !got.found || got.key != tt.key || got.parent != tt.parent || got.scope != tt.scope || got.root != canonical || got.hosted != tt.hosted {
				t.Fatalf("context = %+v, %v", got, err)
			}
		})
	}
	for _, tt := range []struct {
		name string
		in   sessionAccess
		want string
	}{
		{"sentinel", sessionAccess{mode: sessionAccessManual, key: freshBootstrapKey, root: canonical}, "workflow_manual:"},
		{"relogin mismatch", sessionAccess{mode: sessionAccessRelogin, key: child, root: canonical, scope: roleLeaf, parent: lead}, "session bootstrap:"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.resolveSession(tt.in)
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) || !strings.Contains(err.Error(), envHostedSessionKey) || !strings.Contains(err.Error(), lead) {
				t.Fatalf("refusal = %v", err)
			}
		})
	}
	if after := sessionKeyFileCount(t, s); after != before {
		t.Fatalf("adoption/refusal minted keys: %d -> %d", before, after)
	}
	for _, mode := range []sessionAccessMode{sessionAccessBootstrap, sessionAccessMint} {
		got, err := s.resolveSession(sessionAccess{mode: mode, root: canonical, scope: roleLead, parent: lead})
		if err != nil || !got.found || got.key == lead || got.key == child || got.parent != lead || got.scope != roleLead || got.hosted {
			t.Fatalf("%s child = %+v, %v", mode, got, err)
		}
	}
}

func TestResolveSessionMintPreservesParent(t *testing.T) {
	root, s := hostedLoginEnv(t)
	t.Setenv(envHostedSession, "")
	parent := " padded-parent "
	got, err := s.resolveSession(sessionAccess{mode: sessionAccessMint, root: canonicalRootForTest(t, root), scope: roleDelegate, parent: parent})
	if err != nil || !got.found || got.parent != parent {
		t.Fatalf("mint context = %+v, %v; want exact parent %q", got, err, parent)
	}
	rec, err := s.sessions.readStateWithError(got.key, partKey)
	if err != nil || rec.Parent != parent {
		t.Fatalf("mint record = %+v, %v; want exact parent %q", rec, err, parent)
	}
}

func TestResolveSessionHistoricalRecordsStayReadable(t *testing.T) {
	root, s := hostedLoginEnv(t)
	t.Setenv(envHostedSession, "")
	canonical := canonicalRootForTest(t, root)
	dirs, err := s.sessions.dirs()
	if err != nil {
		t.Fatal(err)
	}
	type historicalFixture struct {
		name   string
		path   string
		legacy bool
		raw    []byte
	}
	fixtures := make([]historicalFixture, 0, 2)
	for _, legacy := range []bool{false, true} {
		name, path, version := "split-history", dirs.partPath("split-history", partKey), 2
		if legacy {
			name, version = "legacy-history", 1
			path = dirs.legacyPath(name)
		}
		raw, err := json.Marshal(map[string]any{
			"schema_version":  version,
			"root":            canonical,
			"scope":           "lead",
			"parent":          "historical-parent",
			"harness":         "claude",
			"harness_session": "old-native-session",
			"harness_cwd":     root,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		fixtures = append(fixtures, historicalFixture{name: name, path: path, legacy: legacy, raw: raw})
	}
	for _, fx := range fixtures {
		got, err := s.resolveSession(sessionAccess{mode: sessionAccessLookup, key: fx.name})
		if err != nil || !got.found || got.key != fx.name || got.scope != roleLead || got.parent != "historical-parent" || got.root != canonical {
			t.Fatalf("%s = %+v, %v", fx.name, got, err)
		}
		after, err := os.ReadFile(fx.path)
		if err != nil || !bytes.Equal(fx.raw, after) {
			t.Fatalf("lookup rewrote historical record: %s, %v", after, err)
		}
		rec, err := s.sessions.readStateWithError(fx.name, partKey)
		if err != nil || rec.Harness != "claude" || rec.HarnessSession != "old-native-session" || rec.HarnessCwd != root {
			t.Fatalf("historical harness metadata = %+v, %v", rec, err)
		}
		row := sessionTestRow(t, s.sessions, fx.name)
		var persisted sessionKeyRecord
		if err := json.Unmarshal(row.identity, &persisted); err != nil {
			t.Fatalf("unmarshal SQL identity for %s: %v", fx.name, err)
		}
		if row.root != canonical || row.scope != string(roleLead) || row.parent != "historical-parent" ||
			persisted.Harness != "claude" || persisted.HarnessSession != "old-native-session" || persisted.HarnessCwd != root {
			t.Fatalf("SQL persisted row for %s = (%+v, %+v)", fx.name, row, persisted)
		}
		if fx.legacy {
			if _, err := os.Stat(dirs.keyDir(fx.name)); !os.IsNotExist(err) {
				t.Fatalf("read migrated legacy record: %v", err)
			}
		} else if _, err := os.Stat(dirs.legacyPath(fx.name)); !os.IsNotExist(err) {
			t.Fatalf("split read wrote legacy record: %v", err)
		}
	}
}
