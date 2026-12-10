package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestPlaybookMarkerRenderAndResolution(t *testing.T) {
	root := buildTestRsrcTree(t, map[string]string{"worker-pb/worker-pb.md": workerPlaybookContent, "sublead-pb/sublead-pb.md": subleadPlaybookContent})
	s := newTestServerWithHarness(t, "claude")
	defer s.Close()
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	parent, err := s.sessions.mint("/work/tree-a", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.callerPlaybookStem(parent, wsagent.Record{}, false); got != "" {
		t.Fatal(got)
	}
	d, err := s.sessions.dirs()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"worker-pb", "sublead-pb"} {
		body, _, err := renderPlaybookBody(s, os.DirFS(root), name, nil, wsconfig.Options{}, "/work/tree-a", parent, "", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		key := extractSplicedKey(t, body)
		path := filepath.Join(d.keyDir(key), playbookMarkerName)
		if name == "sublead-pb" {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("sublead ordinary marker: %v", err)
			}
			if got := s.callerPlaybookStem(key, wsagent.Record{}, false); got != name {
				t.Fatal(got)
			}
			continue
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
		if err := s.sessions.mutateRecordParts(key, partAll, partKey, func(rec *sessionRecord) error { rec.Harness = "codex"; return nil }); err != nil {
			t.Fatal(err)
		}
		s.sessions.playbookMarker.Delete(key)
		if got := s.callerPlaybookStem(key, wsagent.Record{}, false); got != name {
			t.Fatal(got)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := s.sessions.writeSubleadMarker(key, "fallback"); err != nil {
			t.Fatal(err)
		}
		if got := s.callerPlaybookStem(key, wsagent.Record{}, false); got != name {
			t.Fatalf("memo/order=%s", got)
		}
		if got := s.callerPlaybookStem(key, wsagent.Record{Playbook: "record"}, true); got != "record" {
			t.Fatal(got)
		}
	}
}

func TestAgentRecordSnapshotProvenance(t *testing.T) {
	rec := recordFromSnapshot(wsdashboard.AgentRecordSnapshot{Provider: "provider", Playbook: "book", Role: "worker"}, "key")
	if rec.Provider != "provider" || rec.Playbook != "book" || rec.Role != "worker" {
		t.Fatalf("record=%+v", rec)
	}
}
