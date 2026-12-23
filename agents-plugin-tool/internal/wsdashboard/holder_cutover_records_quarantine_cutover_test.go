package wsdashboard

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsquarantine"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

// Permanent cutover-quarantine fixtures (261223): synthetic complete-import
// stores and session trees only — no process probing anywhere here.

func cqDashBatch(dir string) *wsquarantine.Batch {
	return wsquarantine.NewBatch(dir, "holder-records-cutover-test", func() time.Time {
		return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	})
}

func cqDashRawPayloads(t *testing.T, batch *wsquarantine.Batch, table string) map[string][]byte {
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
			t.Fatal(err)
		}
		decoded, err := base64.StdEncoding.DecodeString(row.Payload)
		if err != nil {
			t.Fatal(err)
		}
		out[row.Key] = decoded
	}
	return out
}

func cqDashCount(t *testing.T, dir, query string) int {
	t.Helper()
	db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(dir, wsmeta.DBName)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRowContext(context.Background(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func cqDashRequireAudited(t *testing.T, batch *wsquarantine.Batch) {
	t.Helper()
	if dir := batch.Dir(); !strings.Contains(filepath.Base(dir), "20261223T000000") {
		t.Fatalf("batch dir = %q, want timestamped prefix", dir)
	}
	raw, err := os.ReadFile(filepath.Join(batch.Dir(), wsquarantine.AuditFileName))
	if err != nil {
		t.Fatalf("read audit: %v", err)
	}
	if lines := strings.Count(strings.TrimSpace(string(raw)), "\n") + 1; len(batch.Entries()) == 0 || lines != len(batch.Entries()) {
		t.Fatalf("audit lines = %d entries = %d, want equal nonempty", lines, len(batch.Entries()))
	}
}

// Malformed and future-schema records in a complete-import store trap the
// strict plan first, then quarantine preserves their raw bytes byte-exact,
// retires only those rows, and leaves a clean restage + restart no-op.
func TestCutoverQuarantineRecordsMalformedFutureCleanRestage(t *testing.T) {
	ctx := context.Background()
	ended := "2026-12-01T00:00:01Z"
	malformed := "{broken-record"
	future := holderCutoverRecordJSON(t, "beta", map[string]any{"schema_version": 999})
	healthy := holderCutoverRecordJSON(t, "gamma", map[string]any{"holder_id": "h-gamma", "closed_at": ended})
	regEnded := func(id string) string {
		return holderCutoverRegJSON(t, id, map[string]any{"ended_at": ended})
	}
	dir := seedHolderCutoverPlanCompleteRows(t, []holderCutoverPlanCompleteRow{
		{id: "alpha", record: malformed, reg: regEnded("alpha")},
		{id: "beta", record: future, reg: regEnded("beta")},
		{id: "gamma", record: healthy, reg: regEnded("gamma")},
	})
	for _, id := range []string{"alpha", "beta", "gamma"} {
		holderCutoverWriteSession(t, dir, id, "", regEnded(id))
	}
	if _, err := planHolderCutoverRecords(ctx, dir, true); err == nil {
		t.Fatal("strict plan over malformed/future records succeeded, want trap precondition")
	}

	batch := cqDashBatch(dir)
	if err := quarantineCutoverRecords(ctx, dir, batch); err != nil {
		t.Fatal(err)
	}
	cqDashRequireAudited(t, batch)
	payloads := cqDashRawPayloads(t, batch, "agent_records")
	if string(payloads["alpha"]) != malformed || string(payloads["beta"]) != future {
		t.Fatalf("preserved payloads alpha=%q beta=%q, want byte-exact originals", payloads["alpha"], payloads["beta"])
	}
	if n := cqDashCount(t, dir, `SELECT count(*) FROM agent_records WHERE reply_id = 'gamma'`); n != 1 {
		t.Fatalf("healthy gamma rows = %d, want retained", n)
	}
	if n := cqDashCount(t, dir, `SELECT count(*) FROM agent_records WHERE reply_id IN ('alpha','beta')`); n != 0 {
		t.Fatalf("bad rows remaining = %d, want retired", n)
	}

	plan, err := planHolderCutoverRecords(ctx, dir, true)
	if err != nil {
		t.Fatalf("clean restage plan: %v", err)
	}
	if len(plan.agentIDs) != 0 || len(plan.repairs) != 0 {
		t.Fatalf("plan after quarantine = %+v, want settled empty", plan)
	}
	again := cqDashBatch(dir)
	if err := quarantineCutoverRecords(ctx, dir, again); err != nil {
		t.Fatal(err)
	}
	if len(again.Entries()) != 0 || again.Dir() != "" {
		t.Fatalf("restart rerun entries=%v dir=%q, want no-op", again.Entries(), again.Dir())
	}
}

// Point-path symlink safety, final component: a symlinked registration
// moves as a link into quarantine and its target is never followed.
func TestCutoverQuarantineRecordsRegistrationFinalSymlink(t *testing.T) {
	ctx := context.Background()
	record := holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"})
	dir := seedHolderCutoverPlanCompleteRows(t, []holderCutoverPlanCompleteRow{
		{id: "alpha", record: record, reg: holderCutoverRegJSON(t, "alpha", nil)},
	})
	target := filepath.Join(dir, "reg-target.txt")
	sentinel := []byte("registration-link-target-sentinel")
	if err := os.WriteFile(target, sentinel, 0o600); err != nil {
		t.Fatal(err)
	}
	sessionDir := filepath.Join(dir, sessionsDirName, "alpha")
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(sessionDir, registrationFileName)
	holderCutoverSymlink(t, target, link)

	batch := cqDashBatch(dir)
	if err := quarantineCutoverRecords(ctx, dir, batch); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("registration symlink err = %v, want moved as link", err)
	}
	if raw, err := os.ReadFile(target); err != nil || string(raw) != string(sentinel) {
		t.Fatalf("link target = %q err=%v, want untouched sentinel", raw, err)
	}
	found := false
	for _, e := range batch.Entries() {
		if e.Kind == wsquarantine.KindSymlink {
			found = true
		}
	}
	if !found {
		t.Fatalf("entries = %+v, want symlink entry", batch.Entries())
	}
	if _, err := planHolderCutoverRecords(ctx, dir, true); err != nil {
		t.Fatalf("plan after link quarantine: %v", err)
	}
}

// Point-path symlink safety, ancestor component: a symlinked session
// directory fails closed — nothing under the target is moved or severed.
func TestCutoverQuarantineRecordsSessionAncestorSymlinkRefuses(t *testing.T) {
	ctx := context.Background()
	record := holderCutoverRecordJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"})
	dir := seedHolderCutoverPlanCompleteRows(t, []holderCutoverPlanCompleteRow{
		{id: "alpha", record: record, reg: holderCutoverRegJSON(t, "alpha", nil)},
	})
	targetDir := filepath.Join(dir, "elsewhere")
	sentinel := []byte("{target-registration-sentinel")
	holderCutoverWriteFile(t, filepath.Join(targetDir, registrationFileName), string(sentinel))
	if err := os.MkdirAll(filepath.Join(dir, sessionsDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	holderCutoverSymlink(t, targetDir, filepath.Join(dir, sessionsDirName, "alpha"))

	batch := cqDashBatch(dir)
	err := quarantineCutoverRecords(ctx, dir, batch)
	if err == nil {
		t.Fatal("ancestor-symlink registration quarantine succeeded, want fail-closed")
	}
	if raw, rerr := os.ReadFile(filepath.Join(targetDir, registrationFileName)); rerr != nil || string(raw) != string(sentinel) {
		t.Fatalf("target registration = %q err=%v, want untouched", raw, rerr)
	}
	if n := cqDashCount(t, dir, `SELECT count(*) FROM agent_records WHERE reply_id = 'alpha'`); n != 1 {
		t.Fatalf("healthy record rows = %d, want retained on refusal", n)
	}
}

// Cancellation and argument errors move/retire nothing.
func TestCutoverQuarantineRecordsCancelledAndArguments(t *testing.T) {
	dir := seedHolderCutoverPlanCompleteRows(t, []holderCutoverPlanCompleteRow{
		{id: "alpha", record: "{broken", reg: holderCutoverRegJSON(t, "alpha", nil)},
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	batch := cqDashBatch(dir)
	if err := quarantineCutoverRecords(ctx, dir, batch); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled records quarantine err = %v, want context.Canceled", err)
	}
	if len(batch.Entries()) != 0 || batch.Dir() != "" {
		t.Fatalf("canceled run entries=%v dir=%q, want no-op", batch.Entries(), batch.Dir())
	}
	if n := cqDashCount(t, dir, `SELECT count(*) FROM agent_records WHERE reply_id = 'alpha'`); n != 1 {
		t.Fatalf("bad row after cancel = %d, want untouched", n)
	}
	if err := quarantineCutoverRecords(context.Background(), "", cqDashBatch(dir)); err == nil {
		t.Fatal("empty dir accepted")
	}
	if err := quarantineCutoverRecords(context.Background(), dir, nil); err == nil {
		t.Fatal("nil batch accepted")
	}
}
