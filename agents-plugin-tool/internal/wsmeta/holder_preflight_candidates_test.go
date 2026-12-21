package wsmeta

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func holderCandidateRegJSON(t *testing.T, id string, overrides map[string]any) string {
	t.Helper()
	reg := map[string]any{
		"schema_version":   1,
		"reply_id":         id,
		"hosted":           false,
		"agent":            true,
		"host_pid":         0,
		"shared_holder_id": "",
		"host_stopped":     false,
		"host_stopped_at":  "",
		"ended_at":         "",
	}
	for k, v := range overrides {
		if v == nil {
			delete(reg, k)
		} else {
			reg[k] = v
		}
	}
	raw, err := json.Marshal(reg)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func holderCandidateCollect(t *testing.T, dir string) []HolderCutoverCandidate {
	t.Helper()
	var got []HolderCutoverCandidate
	if err := VisitHolderCutoverCandidates(context.Background(), dir, func(cand HolderCutoverCandidate) error {
		got = append(got, cand)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return got
}

func holderCandidateIDs(got []HolderCutoverCandidate) []string {
	ids := make([]string, 0, len(got))
	for _, cand := range got {
		ids = append(ids, cand.ReplyID)
	}
	return ids
}

func holderCandidateWriteReg(t *testing.T, dir, id, raw string) {
	t.Helper()
	p := filepath.Join(dir, sessionsDirName, id, "registration.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

func holderCandidateIndexRow(t *testing.T, s *Store, id, reg string) {
	t.Helper()
	holderPreflightExec(t, s, `INSERT INTO session_index(reply_id, registration_json, ended_at, updated_at) VALUES(?, ?, '', 0)`, id, reg)
}

func TestHolderCandidatesCompleteSQLiteOverlaysDurableAndIndex(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	ctx := context.Background()
	ended := "2026-12-01T00:00:01Z"

	// Settled historical: closed record retaining a holder id, ended index
	// registration. Excluded without any disk registration open.
	if err := s.PutRecord(ctx, "hist1", "gen1", []byte(holderPreflightLegacyJSON(t, "hist1", map[string]any{
		"holder_id": "h-hist1", "closed_at": ended,
	}))); err != nil {
		t.Fatal(err)
	}
	holderCandidateIndexRow(t, s, "hist1", holderCandidateRegJSON(t, "hist1", map[string]any{"ended_at": ended}))

	// Settled gs lead: stopped consistent shared registration in the index.
	if err := s.PutRecord(ctx, "gslead", "gen1", []byte(holderPreflightLegacyJSON(t, "gslead", map[string]any{
		"holder_id": "gs-gslead", "lead": true,
	}))); err != nil {
		t.Fatal(err)
	}
	holderCandidateIndexRow(t, s, "gslead", holderCandidateRegJSON(t, "gslead", map[string]any{
		"hosted": true, "agent": false, "shared_holder_id": "gs-gslead",
		"host_stopped": true, "host_stopped_at": ended, "ended_at": ended,
	}))

	// Overlay candidate: base record is inert, a delta patch opens durable
	// work. The assembled record must surface as a candidate.
	if err := s.PutRecord(ctx, "overlay", "gen1", []byte(holderPreflightLegacyJSON(t, "overlay", map[string]any{
		"holder_id": "",
	}))); err != nil {
		t.Fatal(err)
	}
	if err := s.PatchRecord(ctx, "overlay", map[string]json.RawMessage{
		"turn_open":    json.RawMessage("true"),
		"durable_turn": json.RawMessage(`{"turn":1}`),
	}); err != nil {
		t.Fatal(err)
	}
	holderCandidateIndexRow(t, s, "overlay", holderCandidateRegJSON(t, "overlay", map[string]any{"ended_at": ended}))

	// Durable precedence candidate: the durable record wins over the common
	// projection and carries the open work.
	if err := s.PutRecord(ctx, "durable1", "gen1", []byte(holderPreflightLegacyJSON(t, "durable1", map[string]any{
		"holder_id": "h-common",
	}))); err != nil {
		t.Fatal(err)
	}
	durableRaw := holderPreflightLegacyJSON(t, "durable1", map[string]any{
		"backend": "codex", "holder_id": "h-durable", "turn_open": true,
	})
	if err := s.PutDurableAgentRecord(ctx, DurableAgentRecord{ReplyID: "durable1", Backend: "codex", JSON: json.RawMessage(durableRaw)}); err != nil {
		t.Fatal(err)
	}

	// Index-only associated registration with no agent record: display
	// evidence only on the complete path, never a candidate.
	holderCandidateIndexRow(t, s, "indexonly", holderCandidateRegJSON(t, "indexonly", map[string]any{
		"hosted": true, "agent": false, "host_pid": 4242, "shared_holder_id": "gs-indexonly",
	}))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Frozen legacy files and an orphan disk registration are ignored on
	// the complete path (no census, no rejection).
	holderPreflightWriteLegacy(t, dir, "hist1", "{bad")
	holderCandidateWriteReg(t, dir, "orphan1", holderCandidateRegJSON(t, "orphan1", map[string]any{
		"hosted": true, "agent": false, "host_pid": 999, "shared_holder_id": "gs-orphan1",
	}))

	before := holderPreflightSnapshot(t, dir)
	got := holderCandidateCollect(t, dir)
	if ids := holderCandidateIDs(got); !reflect.DeepEqual(ids, []string{"durable1", "overlay"}) {
		t.Fatalf("candidate ids = %v, want [durable1 overlay]", ids)
	}
	for _, cand := range got {
		if !cand.HasRecord || !cand.RegistrationFromIndex {
			t.Fatalf("candidate %+v missing record/index flags", cand.ReplyID)
		}
	}
	if got[0].HasRegistration {
		t.Fatal("durable1 has no index row, HasRegistration must be false")
	}
	if !strings.Contains(string(got[0].Record), `"h-durable"`) || strings.Contains(string(got[0].Record), "h-common") {
		t.Fatalf("durable precedence record = %s", got[0].Record)
	}
	if !strings.Contains(string(got[1].Record), `"turn_open":true`) {
		t.Fatalf("overlay record = %s", got[1].Record)
	}
	if !got[1].HasRegistration || !strings.Contains(string(got[1].RegistrationJSON), `"ended_at":"2026-12-01T00:00:01Z"`) {
		t.Fatalf("overlay index registration = %s", got[1].RegistrationJSON)
	}
	if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("candidate visit changed tree:\nbefore %v\nafter  %v", before, after)
	}
}

func TestHolderCandidatesCompleteUnseededIndex(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	ctx := context.Background()
	if err := s.PutRecord(ctx, "hist1", "gen1", []byte(holderPreflightLegacyJSON(t, "hist1", map[string]any{
		"holder_id": "h-hist1", "closed_at": "2026-12-01T00:00:01Z",
	}))); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRecord(ctx, "cand1", "gen1", []byte(holderPreflightLegacyJSON(t, "cand1", map[string]any{
		"holder_id": "h-cand1",
	}))); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// No session_index rows at all (unseeded): the closed historical record
	// settles from its durable closed_at, the unclosed retained holder is a
	// candidate with no index evidence, and no disk census happens.
	holderCandidateWriteReg(t, dir, "orphan1", holderCandidateRegJSON(t, "orphan1", map[string]any{
		"hosted": true, "agent": false, "host_pid": 999,
	}))
	got := holderCandidateCollect(t, dir)
	if ids := holderCandidateIDs(got); !reflect.DeepEqual(ids, []string{"cand1"}) {
		t.Fatalf("candidate ids = %v, want [cand1]", ids)
	}
	if got[0].HasRegistration || !got[0].RegistrationFromIndex {
		t.Fatalf("unseeded candidate = %+v, want index-sourced with no registration", got[0])
	}
}

func TestHolderCandidatesAbsentFallbackTraversal(t *testing.T) {
	dir := t.TempDir()
	ended := "2026-12-01T00:00:01Z"
	// Active record + stale registration.
	holderPreflightWriteLegacy(t, dir, "alpha", holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"}))
	holderCandidateWriteReg(t, dir, "alpha", holderCandidateRegJSON(t, "alpha", map[string]any{"host_pid": 9, "ended_at": ended}))
	// Registration-only associated display row: candidate on fallback.
	holderCandidateWriteReg(t, dir, "regonly", holderCandidateRegJSON(t, "regonly", map[string]any{
		"hosted": true, "agent": false, "host_pid": 3,
	}))
	// Registration-only inert ended row: excluded.
	holderCandidateWriteReg(t, dir, "plainreg", holderCandidateRegJSON(t, "plainreg", map[string]any{"ended_at": ended}))
	// Record-only unclosed holder: candidate with no registration.
	holderPreflightWriteLegacy(t, dir, "reconly", holderPreflightLegacyJSON(t, "reconly", map[string]any{"holder_id": "h-reconly"}))
	// Record-only closed holder: settled historical, excluded.
	holderPreflightWriteLegacy(t, dir, "closedrec", holderPreflightLegacyJSON(t, "closedrec", map[string]any{
		"holder_id": "h-closedrec", "closed_at": ended,
	}))
	// Inert sleeping session: excluded.
	holderPreflightWriteLegacy(t, dir, "sleeping", holderPreflightLegacyJSON(t, "sleeping", map[string]any{"holder_id": ""}))
	holderCandidateWriteReg(t, dir, "sleeping", holderCandidateRegJSON(t, "sleeping", nil))

	before := holderPreflightSnapshot(t, dir)
	got := holderCandidateCollect(t, dir)
	if ids := holderCandidateIDs(got); !reflect.DeepEqual(ids, []string{"alpha", "reconly", "regonly"}) {
		t.Fatalf("candidate ids = %v, want [alpha reconly regonly]", ids)
	}
	byID := map[string]HolderCutoverCandidate{}
	for _, cand := range got {
		byID[cand.ReplyID] = cand
	}
	if !byID["alpha"].HasRecord || !byID["alpha"].HasRegistration || byID["alpha"].RegistrationFromIndex {
		t.Fatalf("alpha candidate = %+v", byID["alpha"])
	}
	if byID["regonly"].HasRecord || !byID["regonly"].HasRegistration {
		t.Fatalf("regonly candidate = %+v", byID["regonly"])
	}
	if byID["reconly"].HasRegistration {
		t.Fatalf("reconly candidate = %+v", byID["reconly"])
	}
	if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("fallback candidate visit changed tree:\nbefore %v\nafter  %v", before, after)
	}

	t.Run("registration-symlink", func(t *testing.T) {
		dir := t.TempDir()
		holderPreflightWriteLegacy(t, dir, "alpha", holderPreflightLegacyJSON(t, "alpha", nil))
		target := filepath.Join(t.TempDir(), "reg.json")
		if err := os.WriteFile(target, []byte(holderCandidateRegJSON(t, "alpha", nil)), 0o600); err != nil {
			t.Fatal(err)
		}
		holderPreflightRequireSymlink(t, target, filepath.Join(dir, sessionsDirName, "alpha", "registration.json"))
		err := VisitHolderCutoverCandidates(context.Background(), dir, func(HolderCutoverCandidate) error { return nil })
		holderPreflightRequireError(t, err, "symbolic link")
	})
}

func TestHolderCandidatesIncompleteFallbackMerge(t *testing.T) {
	t.Run("common-and-legacy-agree", func(t *testing.T) {
		dir := t.TempDir()
		s := holderPreflightCleanStore(t, dir)
		ctx := context.Background()
		common := holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h1"})
		if err := s.PutRecord(ctx, "alpha", "gen1", []byte(common)); err != nil {
			t.Fatal(err)
		}
		holderPreflightExec(t, s, `UPDATE meta SET value = 'staging' WHERE key = 'import_state'`)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		holderPreflightWriteLegacy(t, dir, "alpha", common)
		holderCandidateWriteReg(t, dir, "alpha", holderCandidateRegJSON(t, "alpha", map[string]any{"host_pid": 5}))
		holderCandidateWriteReg(t, dir, "regonly", holderCandidateRegJSON(t, "regonly", map[string]any{
			"hosted": true, "agent": false,
		}))
		got := holderCandidateCollect(t, dir)
		if ids := holderCandidateIDs(got); !reflect.DeepEqual(ids, []string{"alpha", "regonly"}) {
			t.Fatalf("candidate ids = %v, want [alpha regonly]", ids)
		}
		if string(got[0].Record) != common {
			t.Fatalf("alpha record = %s, want common projection %s", got[0].Record, common)
		}
		if got[0].RegistrationFromIndex {
			t.Fatal("incomplete-import registration must come from the legacy traversal")
		}
	})
	t.Run("common-and-legacy-conflict", func(t *testing.T) {
		dir := t.TempDir()
		s := holderPreflightCleanStore(t, dir)
		ctx := context.Background()
		if err := s.PutRecord(ctx, "alpha", "gen1", []byte(holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-common"}))); err != nil {
			t.Fatal(err)
		}
		holderPreflightExec(t, s, `UPDATE meta SET value = 'staging' WHERE key = 'import_state'`)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		holderPreflightWriteLegacy(t, dir, "alpha", holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-legacy"}))
		err := VisitHolderCutoverCandidates(ctx, dir, func(HolderCutoverCandidate) error { return nil })
		holderPreflightRequireError(t, err, "ambiguous")
	})
}

func TestHolderCandidatesGuardrails(t *testing.T) {
	if err := VisitHolderCutoverCandidates(context.Background(), "", func(HolderCutoverCandidate) error { return nil }); err == nil {
		t.Fatal("empty dir accepted")
	}
	if err := VisitHolderCutoverCandidates(context.Background(), t.TempDir(), nil); err == nil {
		t.Fatal("nil visitor accepted")
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VisitHolderCutoverCandidates(context.Background(), file, func(HolderCutoverCandidate) error { return nil }); err == nil {
		t.Fatal("non-directory accepted")
	}
	if got := holderCandidateCollect(t, filepath.Join(t.TempDir(), "missing")); len(got) != 0 {
		t.Fatalf("missing dir candidates = %v", got)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := VisitHolderCutoverCandidates(canceled, t.TempDir(), func(HolderCutoverCandidate) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled = %v", err)
	}

	t.Run("future-schema", func(t *testing.T) {
		dir := t.TempDir()
		s := holderPreflightCleanStore(t, dir)
		holderPreflightExec(t, s, `UPDATE meta SET value = '99' WHERE key = 'schema_version'`)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		err := VisitHolderCutoverCandidates(context.Background(), dir, func(HolderCutoverCandidate) error { return nil })
		holderPreflightRequireError(t, err, "future schema_version")
	})
	t.Run("corrupt-database", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, DBName), []byte("not a sqlite database"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := VisitHolderCutoverCandidates(context.Background(), dir, func(HolderCutoverCandidate) error { return nil })
		holderPreflightRequireError(t, err, "unreadable")
	})
}
