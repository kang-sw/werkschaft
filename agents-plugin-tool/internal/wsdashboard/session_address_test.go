package wsdashboard

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionAddressContextLiveMetadata(t *testing.T) {
	d := sessionPeersFixture(t)
	d.index.sessions["caller"].raw = d.index.sessions["caller"].session.Registration
	d.index.publishRowsForTest()
	d.labels = map[string]string{"caller": "first"}
	check := func(branch, label string) {
		t.Helper()
		repo, b, l := d.SessionAddressContext("caller", "/repo", "fallback")
		if repo != filepath.Clean("/repo") || b != branch || l != label {
			t.Fatalf("got %q %q %q", repo, b, l)
		}
	}
	check("develop", "first")
	d.labelMu.Lock()
	d.labels["caller"] = "renamed"
	d.labelMu.Unlock()
	check("develop", "renamed")
	d.rail.mu.Lock()
	repo := d.rail.repos[filepath.Clean("/repo")]
	repo.Entries[0].Branch = "topic"
	d.rail.repos[filepath.Clean("/repo")] = repo
	d.rail.mu.Unlock()
	check("topic", "renamed")
	d.rail.mu.Lock()
	repo.Entries[0].Detached = true
	d.rail.mu.Unlock()
	check("", "renamed")
	if err := d.setSessionLabel("caller", ""); err != nil {
		t.Fatal(err)
	}
	check("", "")
}
func TestSessionLabelRejectsQuotes(t *testing.T) {
	for _, raw := range []string{`a"b`, `"`, ` spaced " quote `} {
		if _, err := NewSessionLabel(raw); err == nil || !strings.Contains(err.Error(), "double quotes") {
			t.Fatalf("label %q: %v", raw, err)
		}
	}
	if got, err := NewSessionLabel("a & <b>"); err != nil || got != "a & <b>" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestSessionLabelLegacyQuotedReload(t *testing.T) {
	const label = `Lead "A" & <B>`
	t.Run("file", func(t *testing.T) {
		dir := t.TempDir()
		if err := writeSessionLabel(dir, label); err != nil {
			t.Fatal(err)
		}
		if got := readSessionLabel(dir); got != label {
			t.Fatalf("legacy display label lost: %q", got)
		}
	})
	t.Run("sqlite", func(t *testing.T) {
		store, _ := openTestMetaStore(t, t.TempDir())
		if err := store.SetLabel(context.Background(), "legacy", label); err != nil {
			t.Fatal(err)
		}
		snap, err := store.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		d := &Daemon{meta: store}
		d.loadLabelsFromMeta(snap)
		if got := d.sessionLabel("legacy"); got != label {
			t.Fatalf("legacy display label lost: %q", got)
		}
		_, _, got := d.SessionAddressContext("legacy", "/plain", "")
		if got != label {
			t.Fatalf("legacy serializer input lost: %q", got)
		}
	})
}
