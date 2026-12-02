package mcp

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestCompactionSummarySnapshotCurrentAcrossStores(t *testing.T) {
	s, key := newSandboxStore(t)
	if err := s.setAgenda(key, "work", json.RawMessage(`{"step":"old"}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.mutateRecord(key, partTodos, func(rec *sessionRecord) error {
		rec.Todos = []todoItem{{Key: "next", Title: "Next task", Status: todoPending, Instruction: stringPtr("keep this instruction")}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a := &AgentKeyStore{store: s}
	a.PrimeCompactionSummaryState(key)
	old, err := s.readStateWithError(key, partAgenda|partTodos)
	if err != nil {
		t.Fatal(err)
	}
	other := newSessionStore()
	if err := other.setAgenda(key, "work", json.RawMessage(`{"step":"new"}`)); err != nil {
		t.Fatal(err)
	}
	// A read that started before the write cannot overwrite the new snapshot.
	d, err := s.dirs()
	if err != nil {
		t.Fatal(err)
	}
	s.cacheCompactionSummary(d, key, old, partAgenda|partTodos, 0)
	if _, err := other.readStateWithError(key, partAgenda); err != nil {
		t.Fatal(err)
	}
	got := a.CompactionSummaryState(key)
	if !strings.Contains(got, `"step":"new"`) || !strings.Contains(got, "keep this instruction") {
		t.Fatalf("stale or incomplete snapshot: %s", got)
	}
	if err := other.mutateRecord(key, partTodos, func(rec *sessionRecord) error {
		rec.Todos = nil
		return errors.New("reject")
	}); err == nil {
		t.Fatal("expected rejected mutation")
	}
	if got := a.CompactionSummaryState(key); !strings.Contains(got, "Next task") {
		t.Fatalf("failed mutation changed snapshot: %s", got)
	}
	if err := other.mutateRecord(key, partTodos, func(rec *sessionRecord) error { rec.Todos = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	if got := a.CompactionSummaryState(key); strings.Contains(got, "Next task") || !strings.Contains(got, `"step":"new"`) {
		t.Fatalf("partial mutation lost agenda or retained todos: %s", got)
	}
}

func TestCompactionSummarySnapshotReadsNoFiles(t *testing.T) {
	s, key := newSandboxStore(t)
	if err := s.setAgenda(key, "work", json.RawMessage(`{"next":"continue"}`)); err != nil {
		t.Fatal(err)
	}
	a := &AgentKeyStore{store: s}
	a.PrimeCompactionSummaryState(key)
	before := wsstate.FileIOCounters()
	for i := 0; i < 100; i++ {
		if got := a.CompactionSummaryState(key); !strings.Contains(got, "continue") {
			t.Fatalf("snapshot=%q", got)
		}
		if got := a.CompactionSummaryState("unprimed"); got != "" {
			t.Fatalf("missing snapshot=%q", got)
		}
	}
	after := wsstate.FileIOCounters()
	for site, n := range after {
		if n != before[site] {
			t.Errorf("summary snapshot file operations %s: delta=%d", site, n-before[site])
		}
	}
	t.Log("100 current/missing snapshot reads: zero incremental counted file operations")
}

func TestCompactionSummarySnapshotOwnsCopies(t *testing.T) {
	s, key := newSandboxStore(t)
	a := &AgentKeyStore{store: s}
	a.PrimeCompactionSummaryState(key)
	d, err := s.dirs()
	if err != nil {
		t.Fatal(err)
	}
	rec := sessionRecord{Agenda: map[string]json.RawMessage{"work": json.RawMessage(`"original"`)}, Todos: []todoItem{{Key: "t", Title: "original todo", Instruction: stringPtr("original instruction")}}}
	s.cacheCompactionSummary(d, key, rec, partAgenda|partTodos, partAgenda|partTodos)
	rec.Agenda["work"][1] = 'X'
	rec.Todos[0].Title = "changed todo"
	*rec.Todos[0].Instruction = "changed instruction"
	got := a.CompactionSummaryState(key)
	if strings.Contains(got, "changed") || !strings.Contains(got, "original instruction") || !strings.Contains(got, `"original"`) {
		t.Fatalf("cache retained caller aliases: %s", got)
	}
}
