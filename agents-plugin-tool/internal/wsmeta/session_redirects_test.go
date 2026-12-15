package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"
)

func TestSessionRedirectsRoundTripUpsertAndDelete(t *testing.T) {
	s, dir := importedStore(t)
	ctx := context.Background()

	got, err := s.SessionRedirects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("empty table returned %+v", got)
	}

	// Empty reason defaults to SessionRedirectMove; results are ordered by source_reply_id.
	if err := s.PutSessionRedirect(ctx, SessionRedirect{
		SourceReplyID: "srcb",
		TargetReplyID: "dstb",
		RetiredAt:     1700000002000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSessionRedirect(ctx, SessionRedirect{
		SourceReplyID: "srca",
		TargetReplyID: "dsta",
		RetiredAt:     1700000001000,
		Reason:        SessionRedirectMove,
	}); err != nil {
		t.Fatal(err)
	}
	want := []SessionRedirect{
		{SourceReplyID: "srca", TargetReplyID: "dsta", RetiredAt: 1700000001000, Reason: SessionRedirectMove},
		{SourceReplyID: "srcb", TargetReplyID: "dstb", RetiredAt: 1700000002000, Reason: SessionRedirectMove},
	}
	got, err = s.SessionRedirects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SessionRedirects = %+v, want %+v", got, want)
	}

	// Upsert updates target, retired_at, and reason for the same source.
	if err := s.PutSessionRedirect(ctx, SessionRedirect{
		SourceReplyID: "srca",
		TargetReplyID: "dstc",
		RetiredAt:     1700000003000,
		Reason:        "custom",
	}); err != nil {
		t.Fatal(err)
	}
	want[0] = SessionRedirect{SourceReplyID: "srca", TargetReplyID: "dstc", RetiredAt: 1700000003000, Reason: "custom"}
	got, err = s.SessionRedirects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("after upsert: SessionRedirects = %+v, want %+v", got, want)
	}

	// Survives close + reopen.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, testOpts())
	got, err = s.SessionRedirects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("after reopen: SessionRedirects = %+v, want %+v", got, want)
	}

	// Rollback delete removes only the named source and is idempotent on missing rows.
	if err := s.DeleteSessionRedirect(ctx, "srca"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSessionRedirect(ctx, "srca"); err != nil {
		t.Fatalf("idempotent delete failed: %v", err)
	}
	got, err = s.SessionRedirects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want[1:]) {
		t.Fatalf("after delete: SessionRedirects = %+v, want %+v", got, want[1:])
	}
}

func TestSessionRedirectsValidationAndImportFence(t *testing.T) {
	ctx := context.Background()

	// Unimported store refuses Put, SessionRedirects, and Delete with ErrNotImported.
	unimported := openTest(t, t.TempDir(), testOpts())
	if err := unimported.PutSessionRedirect(ctx, SessionRedirect{
		SourceReplyID: "src1", TargetReplyID: "dst1", RetiredAt: 1,
	}); !errors.Is(err, ErrNotImported) {
		t.Fatalf("PutSessionRedirect before import = %v, want ErrNotImported", err)
	}
	if _, err := unimported.SessionRedirects(ctx); !errors.Is(err, ErrNotImported) {
		t.Fatalf("SessionRedirects before import = %v, want ErrNotImported", err)
	}
	if err := unimported.DeleteSessionRedirect(ctx, "src1"); !errors.Is(err, ErrNotImported) {
		t.Fatalf("DeleteSessionRedirect before import = %v, want ErrNotImported", err)
	}

	s, _ := importedStore(t)
	badCases := []struct {
		name string
		row  SessionRedirect
	}{
		{"empty source", SessionRedirect{SourceReplyID: "", TargetReplyID: "dst1", RetiredAt: 1}},
		{"empty target", SessionRedirect{SourceReplyID: "src1", TargetReplyID: "", RetiredAt: 1}},
		{"bad source chars", SessionRedirect{SourceReplyID: "Bad-ID", TargetReplyID: "dst1", RetiredAt: 1}},
		{"bad target chars", SessionRedirect{SourceReplyID: "src1", TargetReplyID: "../dst1", RetiredAt: 1}},
		{"source equals target", SessionRedirect{SourceReplyID: "same1", TargetReplyID: "same1", RetiredAt: 1}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := s.PutSessionRedirect(ctx, tc.row); err == nil {
				t.Fatalf("PutSessionRedirect(%+v) = nil, want error", tc.row)
			}
		})
	}
	if err := s.DeleteSessionRedirect(ctx, "Bad-ID"); err == nil {
		t.Fatal("DeleteSessionRedirect(invalid) = nil, want error")
	}
	if err := s.DeleteSessionRedirect(ctx, ""); err == nil {
		t.Fatal("DeleteSessionRedirect(empty) = nil, want error")
	}
}

func TestSessionRedirectsSurviveDeleteSessionReimportAndSchemaVersionOne(t *testing.T) {
	s, dir := importedStore(t)
	ctx := context.Background()

	// Seed agent records and session metadata for both source and target.
	for _, id := range []string{"srcsess", "dstsess"} {
		rec := []byte(`{"schema_version":1,"reply_id":"` + id + `","ws_session_key":"k-` + id + `","root":"/repo"}`)
		if err := s.PutRecord(ctx, id, "gen1", rec); err != nil {
			t.Fatal(err)
		}
		if err := s.SetLabel(ctx, id, "label-"+id); err != nil {
			t.Fatal(err)
		}
	}
	want := SessionRedirect{
		SourceReplyID: "srcsess",
		TargetReplyID: "dstsess",
		RetiredAt:     1700000010000,
		Reason:        SessionRedirectMove,
	}
	if err := s.PutSessionRedirect(ctx, want); err != nil {
		t.Fatal(err)
	}

	// DeleteSession on source and on target must leave session_redirects untouched.
	if err := s.DeleteSession(ctx, "srcsess"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(ctx, "dstsess"); err != nil {
		t.Fatal(err)
	}
	got, err := s.SessionRedirects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []SessionRedirect{want}) {
		t.Fatalf("after DeleteSession(src, dst): SessionRedirects = %+v, want [%+v]", got, want)
	}

	// Never in keyedTables, and survives a re-import clear of keyedTables.
	for _, table := range keyedTables {
		if table == "session_redirects" {
			t.Fatal("session_redirects must never be in keyedTables")
		}
	}
	if err := s.write(ctx, durable, func(tx *sql.Tx) error {
		for _, table := range keyedTables {
			if _, err := tx.Exec("DELETE FROM " + table); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err = s.SessionRedirects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []SessionRedirect{want}) {
		t.Fatalf("after keyedTables clear: SessionRedirects = %+v, want [%+v]", got, want)
	}

	// SchemaVersion constant and stored meta schema_version stay 1.
	if SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1", SchemaVersion)
	}
	var storedVersion string
	if err := s.read(ctx, func(q querier) error {
		return q.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&storedVersion)
	}); err != nil {
		t.Fatal(err)
	}
	if storedVersion != "1" {
		t.Fatalf("meta schema_version = %q, want \"1\"", storedVersion)
	}

	// Survives close + reopen after reimport clear.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir, testOpts())
	got, err = s.SessionRedirects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []SessionRedirect{want}) {
		t.Fatalf("after reopen: SessionRedirects = %+v, want [%+v]", got, want)
	}
}
