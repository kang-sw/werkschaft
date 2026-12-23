package wsmeta

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsquarantine"
)

// Permanent cutover-quarantine fixtures (261223): synthetic stores and
// legacy trees only — no process probing anywhere in this file.

func cqRawPayloads(t *testing.T, batch *wsquarantine.Batch, table string) map[string][]byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(batch.Dir(), "rows", table+".jsonl"))
	if err != nil {
		t.Fatalf("read preserved rows %s: %v", table, err)
	}
	out := map[string][]byte{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var row struct {
			Key     string `json:"key"`
			Payload string `json:"payload_b64"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("decode preserved row line: %v", err)
		}
		decoded, err := base64.StdEncoding.DecodeString(row.Payload)
		if err != nil {
			t.Fatal(err)
		}
		out[row.Key] = decoded
	}
	return out
}

func cqAudit(t *testing.T, batch *wsquarantine.Batch) []wsquarantine.Entry {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(batch.Dir(), wsquarantine.AuditFileName))
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	var out []wsquarantine.Entry
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var e wsquarantine.Entry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("decode audit line: %v", err)
		}
		out = append(out, e)
	}
	return out
}

func cqRequireTimestampedAuditedBatch(t *testing.T, batch *wsquarantine.Batch) []wsquarantine.Entry {
	t.Helper()
	if dir := batch.Dir(); !strings.Contains(filepath.Base(dir), "20261223T000000") {
		t.Fatalf("batch dir = %q, want timestamped 2026-12-23 prefix from fixed clock", dir)
	}
	audit := cqAudit(t, batch)
	if len(audit) != len(batch.Entries()) || len(audit) == 0 {
		t.Fatalf("audit entries = %d, batch entries = %d, want equal nonempty", len(audit), len(batch.Entries()))
	}
	for _, e := range audit {
		if e.Time == "" || !e.Verified {
			t.Fatalf("audit entry not timestamped/verified: %+v", e)
		}
	}
	return audit
}

func cqInsertCommon(t *testing.T, s *Store, id, raw string) {
	t.Helper()
	holderPreflightExec(t, s, `INSERT INTO agent_records(reply_id, session_gen, snapshot_json, next_delta) VALUES(?, 'gen1', ?, 1)`, id, raw)
}

// Malformed and future-schema rows in a complete-import SQLite store retire
// with byte-exact raw artifacts preserved before deletion; a healthy row
// survives, and a second (restart) run is a no-op.
func TestCutoverQuarantineCompleteSQLiteMalformedFutureByteExact(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	ctx := context.Background()
	malformed := []byte("{not-json\x00tail")
	cqInsertCommon(t, s, "alpha", string(malformed))
	future := holderPreflightLegacyJSON(t, "beta", map[string]any{"schema_version": 999, "backend": "codex"})
	holderPreflightExec(t, s, `INSERT INTO durable_agent_records(reply_id, backend, record_json) VALUES('beta', 'codex', ?)`, future)
	healthy := holderPreflightLegacyJSON(t, "gamma", map[string]any{"holder_id": "h-gamma"})
	if err := s.PutRecord(ctx, "gamma", "gen1", []byte(healthy)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	batch := holderQuarantineBatch(dir)
	if err := QuarantineHolderCutoverRecords(ctx, dir, batch); err != nil {
		t.Fatal(err)
	}
	cqRequireTimestampedAuditedBatch(t, batch)
	if got := cqRawPayloads(t, batch, holderQuarantineTableCommon)["alpha"]; string(got) != string(malformed) {
		t.Fatalf("preserved common payload = %q, want byte-exact %q", got, malformed)
	}
	if got := cqRawPayloads(t, batch, holderQuarantineTableDurable)["beta"]; string(got) != future {
		t.Fatalf("preserved durable payload = %q, want byte-exact %q", got, future)
	}
	reasons := map[string]string{}
	for _, e := range cqAudit(t, batch) {
		reasons[e.Table] = e.Meta["reason"]
	}
	if reasons[holderQuarantineTableCommon] != "malformed" || reasons[holderQuarantineTableDurable] != "future_schema" {
		t.Fatalf("audit reasons = %v, want malformed/future_schema", reasons)
	}

	s = openTest(t, dir, testOpts())
	if n := holderQuarantineQueryCount(t, s, `SELECT count(*) FROM agent_records WHERE reply_id IN ('alpha','beta')`); n != 0 {
		t.Fatalf("bad rows remaining = %d, want 0", n)
	}
	if got := holderQuarantineQueryOne(t, s, `SELECT snapshot_json FROM agent_records WHERE reply_id = 'gamma'`); got != healthy {
		t.Fatalf("healthy row = %q, want retained %q", got, healthy)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Restart idempotence: clean restage census succeeds and a fresh
	// quarantine run finds nothing to do (lazy batch creates no dir).
	_ = holderCandidateCollect(t, dir)
	again := holderQuarantineBatch(dir)
	if err := QuarantineHolderCutoverRecords(ctx, dir, again); err != nil {
		t.Fatal(err)
	}
	if len(again.Entries()) != 0 || again.Dir() != "" {
		t.Fatalf("rerun entries=%v dir=%q, want no-op", again.Entries(), again.Dir())
	}
}

// Incomplete import (import_state != complete) traverses legacy session
// files: malformed and future-schema agent.json plus a malformed
// registration move intact byte-exact; a healthy legacy record stays.
func TestCutoverQuarantineIncompleteImportLegacyFilesByteExact(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	holderPreflightExec(t, s, `UPDATE meta SET value = 'staging' WHERE key = 'import_state'`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	rawBad := []byte("{broken-legacy\xff")
	holderPreflightWriteLegacy(t, dir, "alpha", string(rawBad))
	future := holderPreflightLegacyJSON(t, "beta", map[string]any{"schema_version": 999})
	holderPreflightWriteLegacy(t, dir, "beta", future)
	healthy := holderPreflightLegacyJSON(t, "gamma", map[string]any{"holder_id": "h-gamma"})
	holderPreflightWriteLegacy(t, dir, "gamma", healthy)
	badReg := "{broken-registration"
	holderCandidateWriteReg(t, dir, "gamma", badReg)

	batch := holderQuarantineBatch(dir)
	if err := QuarantineHolderCutoverRecords(context.Background(), dir, batch); err != nil {
		t.Fatal(err)
	}
	cqRequireTimestampedAuditedBatch(t, batch)
	preserved := map[string]bool{}
	for _, e := range batch.Entries() {
		if e.Kind != wsquarantine.KindFile {
			continue
		}
		got, err := os.ReadFile(filepath.Join(batch.Dir(), filepath.FromSlash(e.Dest)))
		if err != nil {
			t.Fatal(err)
		}
		preserved[string(got)] = true
	}
	for _, want := range []string{string(rawBad), future, badReg} {
		if !preserved[want] {
			t.Fatalf("preserved file bytes %v missing %q", preserved, want)
		}
	}
	for _, gone := range []string{"alpha", "beta"} {
		if _, err := os.Stat(filepath.Join(dir, sessionsDirName, gone, "agent.json")); !os.IsNotExist(err) {
			t.Fatalf("legacy %s agent.json err = %v, want moved", gone, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, sessionsDirName, "gamma", "registration.json")); !os.IsNotExist(err) {
		t.Fatalf("bad registration err = %v, want moved", err)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, sessionsDirName, "gamma", "agent.json")); err != nil || string(raw) != healthy {
		t.Fatalf("healthy legacy = %q err=%v, want retained", raw, err)
	}
}

// Complete import must not fall back to a disk scan: legacy files that the
// imported store already superseded are left exactly as they are.
func TestCutoverQuarantineCompleteImportSkipsLegacyDisk(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	healthy := holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"})
	if err := s.PutRecord(context.Background(), "alpha", "gen1", []byte(healthy)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	stale := "{stale-on-disk-after-import"
	holderPreflightWriteLegacy(t, dir, "alpha", stale)
	holderPreflightWriteLegacy(t, dir, "orphan", "{orphan-on-disk")
	snapshotBefore := holderPreflightSnapshot(t, dir)

	batch := holderQuarantineBatch(dir)
	if err := QuarantineHolderCutoverRecords(context.Background(), dir, batch); err != nil {
		t.Fatal(err)
	}
	if len(batch.Entries()) != 0 || batch.Dir() != "" {
		t.Fatalf("complete-import quarantine moved %v (dir %q), want no disk scan/no-op", batch.Entries(), batch.Dir())
	}
	if after := holderPreflightSnapshot(t, dir); len(after) != len(snapshotBefore) {
		t.Fatalf("tree changed under complete import: before %v after %v", snapshotBefore, after)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, sessionsDirName, "alpha", "agent.json")); string(raw) != stale {
		t.Fatalf("superseded disk file = %q, want untouched %q", raw, stale)
	}
}

// A row replaced after collection must survive retirement: the artifacts
// are still preserved byte-exact first, then the transaction refuses.
func TestCutoverQuarantineStaleReplacementPreservedButNotRetired(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	ctx := context.Background()
	bad := holderPreflightLegacyJSON(t, "alpha", map[string]any{"closed_at": "not-a-timestamp"})
	if err := s.PutRecord(ctx, "alpha", "gen1", []byte(bad)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := collectHolderQuarantineEntries(ctx, dir, holderQuarantineStrictTimestamps)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %+v, want one", entries)
	}
	healthy := holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-healthy", "closed_at": "2026-12-01T00:00:01Z"})
	s = openTest(t, dir, testOpts())
	holderPreflightExec(t, s, `UPDATE agent_records SET snapshot_json = ? WHERE reply_id = 'alpha'`, healthy)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	batch := holderQuarantineBatch(dir)
	err = retireHolderQuarantineEntries(ctx, dir, batch, entries)
	if err == nil || !strings.Contains(err.Error(), "preserved rows changed") {
		t.Fatalf("retire err = %v, want preserved-rows-changed refusal", err)
	}
	if got := cqRawPayloads(t, batch, holderQuarantineTableCommon)["alpha"]; string(got) != bad {
		t.Fatalf("pre-retirement artifact = %q, want byte-exact collected %q", got, bad)
	}
	s = openTest(t, dir, testOpts())
	defer func() { _ = s.Close() }()
	if got := holderQuarantineQueryOne(t, s, `SELECT snapshot_json FROM agent_records WHERE reply_id = 'alpha'`); got != healthy {
		t.Fatalf("replaced row = %q, want healthy replacement kept %q", got, healthy)
	}
}

// Cancellation before collection retires and moves nothing.
func TestCutoverQuarantineCancelledContextLeavesEvidence(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	bad := "{broken"
	cqInsertCommon(t, s, "alpha", bad)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	holderPreflightWriteLegacy(t, dir, "beta", "{broken-legacy")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	batch := holderQuarantineBatch(dir)
	if err := QuarantineHolderCutoverRecords(ctx, dir, batch); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled quarantine err = %v, want context.Canceled", err)
	}
	if len(batch.Entries()) != 0 || batch.Dir() != "" {
		t.Fatalf("canceled run left batch entries %v dir %q", batch.Entries(), batch.Dir())
	}
	s = openTest(t, dir, testOpts())
	defer func() { _ = s.Close() }()
	if got := holderQuarantineQueryOne(t, s, `SELECT snapshot_json FROM agent_records WHERE reply_id = 'alpha'`); got != bad {
		t.Fatalf("bad row after cancel = %q, want untouched %q", got, bad)
	}
	if _, err := os.Stat(filepath.Join(dir, sessionsDirName, "beta", "agent.json")); err != nil {
		t.Fatalf("legacy file after cancel touched: %v", err)
	}
}

// A symlinked session directory retires as a link on the incomplete-import
// legacy path; the link target is never followed or modified.
func TestCutoverQuarantineSessionSymlinkMovedAsLink(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	holderPreflightExec(t, s, `UPDATE meta SET value = 'staging' WHERE key = 'import_state'`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "elsewhere")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	sentinel := []byte("sentinel-target-bytes")
	if err := os.WriteFile(filepath.Join(target, "agent.json"), sentinel, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, sessionsDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, sessionsDirName, "link1")
	holderPreflightRequireSymlink(t, target, link)

	batch := holderQuarantineBatch(dir)
	if err := QuarantineHolderCutoverRecords(context.Background(), dir, batch); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("session symlink err = %v, want moved as link", err)
	}
	if raw, err := os.ReadFile(filepath.Join(target, "agent.json")); err != nil || string(raw) != string(sentinel) {
		t.Fatalf("link target = %q err=%v, want untouched sentinel", raw, err)
	}
	found := false
	for _, e := range batch.Entries() {
		if e.Kind == wsquarantine.KindSymlink {
			found = true
			info, err := os.Lstat(filepath.Join(batch.Dir(), filepath.FromSlash(e.Dest)))
			if err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("quarantined symlink dest err=%v info=%v, want link preserved", err, info)
			}
		}
	}
	if !found {
		t.Fatalf("batch entries = %+v, want a symlink entry", batch.Entries())
	}
}

// Missing dashboard directory and nil batch are argument errors, and a
// missing store with no legacy tree is a clean no-op.
func TestCutoverQuarantineArgumentsAndMissingStore(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	if err := QuarantineHolderCutoverRecords(ctx, "", holderQuarantineBatch(dir)); err == nil {
		t.Fatal("empty dir accepted")
	}
	if err := QuarantineHolderCutoverRecords(ctx, dir, nil); err == nil {
		t.Fatal("nil batch accepted")
	}
	batch := holderQuarantineBatch(dir)
	if err := QuarantineHolderCutoverRecords(ctx, dir, batch); err != nil {
		t.Fatalf("empty dir quarantine: %v", err)
	}
	if len(batch.Entries()) != 0 || batch.Dir() != "" {
		t.Fatalf("empty dir created batch %v %q", batch.Entries(), batch.Dir())
	}
}
