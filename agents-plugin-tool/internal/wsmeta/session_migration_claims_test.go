package wsmeta

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func assertMigrationRows(t *testing.T, s *Store, retry SessionMigrationRetry, pending bool) {
	t.Helper()
	ctx := context.Background()
	want := SessionRedirect{retry.SourceReplyID, retry.TargetReplyID, retry.CreatedAt, SessionRedirectMove}
	if row, found, err := s.SessionRedirect(ctx, retry.SourceReplyID); err != nil || found != pending || pending && row != want {
		t.Fatalf("redirect=%+v found=%v pending=%v err=%v", row, found, pending, err)
	}
	var retries []SessionMigrationRetry
	if pending {
		retries = []SessionMigrationRetry{retry}
	}
	if rows, err := s.SessionMigrationRetries(ctx); err != nil || !reflect.DeepEqual(rows, retries) {
		t.Fatalf("retries=%+v want=%+v err=%v", rows, retries, err)
	}
}

func TestSessionMigrationClaimsAtomicOwnership(t *testing.T) {
	for _, authority := range []string{"common", "private"} {
		t.Run(authority, func(t *testing.T) {
			ctx := context.Background()
			retry := SessionMigrationRetry{"src:dst", "src", "dst", []string{"same", "same", "last"}, 123}
			failure := errors.New("commit rejected")
			fail := false
			opts := testOpts()
			opts.Fault = func(stage string) error {
				if fail && stage == "before-commit" {
					return failure
				}
				return nil
			}
			s, dir := importedStoreWithOptions(t, opts)
			const claims = `["same","same","last"]`
			const future = `{"unknown":[9007199254740993,true]}`
			common := `{"reply_id":"src","holder_id":"h","mail":["old"],"future":` + future + `}`
			if authority == "private" {
				common = `{"reply_id":"src","holder_id":"h","handed_off_at":"yesterday"}`
				raw := `{"reply_id":"src","backend":"fixture","mail":` + claims + `,"future":` + future + `,"label":"current"}`
				if err := s.PutDurableAgentRecord(ctx, DurableAgentRecord{"src", "fixture", json.RawMessage(raw)}); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.PutRecord(ctx, "src", "generation", []byte(common)); err != nil {
				t.Fatal(err)
			}
			if authority == "common" {
				if err := s.PatchRecord(ctx, "src", map[string]json.RawMessage{
					"mail": json.RawMessage(claims), "label": json.RawMessage(`"current"`),
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.SetHolderCursor(ctx, "src", "h", 42); err != nil {
				t.Fatal(err)
			}

			check := func(pending bool, label string) {
				t.Helper()
				assertMigrationRows(t, s, retry, pending)
				rec, found, err := s.Record(ctx, "src")
				if err != nil || !found || rec.SessionGen != "generation" || rec.HolderCursors["h"] != 42 {
					t.Fatalf("common=%+v found=%v err=%v", rec, found, err)
				}
				raw := rec.JSON
				if authority == "private" {
					if got := transferState(t, s, "src"); string(got.snapshot) != common {
						t.Fatalf("changed projection: %s", got.snapshot)
					}
					private, found, err := s.DurableAgentRecord(ctx, "src")
					if err != nil || !found || private.Backend != "fixture" {
						t.Fatalf("private=%+v found=%v err=%v", private, found, err)
					}
					raw = private.JSON
				}
				m, err := object(raw)
				if err != nil || string(m["future"]) != future || string(m["label"]) != label {
					t.Fatalf("source=%s err=%v", raw, err)
				}
				if pending && m["mail"] != nil || !pending && string(m["mail"]) != claims {
					t.Fatalf("source mail=%s pending=%v", m["mail"], pending)
				}
			}

			before := transferState(t, s, "src")
			fail = true
			if err := s.BeginSessionMigrationWithClaims(ctx, retry); !errors.Is(err, failure) {
				t.Fatalf("failed begin: %v", err)
			}
			assertTransferState(t, transferState(t, s, "src"), before)
			check(false, `"current"`)
			fail = false
			if err := s.BeginSessionMigrationWithClaims(ctx, retry); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s = openTest(t, dir, opts)
			check(true, `"current"`)

			// Abort must preserve writes made since begin.
			if authority == "common" {
				if err := s.PatchRecord(ctx, "src", map[string]json.RawMessage{"label": json.RawMessage(`"later"`)}); err != nil {
					t.Fatal(err)
				}
			} else {
				raw := `{"reply_id":"src","backend":"fixture","future":` + future + `,"label":"later"}`
				if err := s.PutDurableAgentRecord(ctx, DurableAgentRecord{"src", "fixture", json.RawMessage(raw)}); err != nil {
					t.Fatal(err)
				}
			}
			before = transferState(t, s, "src")
			fail = true
			if err := s.AbortSessionMigrationWithClaims(ctx, retry); !errors.Is(err, failure) {
				t.Fatalf("failed abort: %v", err)
			}
			assertTransferState(t, transferState(t, s, "src"), before)
			check(true, `"later"`)
			fail = false
			if err := s.AbortSessionMigrationWithClaims(ctx, retry); err != nil {
				t.Fatal(err)
			}
			check(false, `"later"`)
		})
	}
}

func TestSessionMigrationClaimsRejectStaleSource(t *testing.T) {
	ctx := context.Background()
	retry := SessionMigrationRetry{"src:dst", "src", "dst", []string{"a", "a", "b"}, 123}
	for _, tc := range []struct{ name, raw string }{
		{"missing", ""},
		{"absent mail", `{}`},
		{"reordered", `{"mail":["a","b","a"]}`},
		{"missing duplicate", `{"mail":["a","b"]}`},
		{"unexpected alias", `{"mail":["a","a","b"],"Mail":["new"]}`},
		{"wrong source", `{"reply_id":"other","mail":["a","a","b"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := importedStore(t)
			if tc.raw != "" {
				if err := s.PutRecord(ctx, "src", "", []byte(tc.raw)); err != nil {
					t.Fatal(err)
				}
			}
			before := transferState(t, s, "src")
			if err := s.BeginSessionMigrationWithClaims(ctx, retry); err == nil {
				t.Fatal("released stale claims")
			}
			assertMigrationRows(t, s, retry, false)
			assertTransferState(t, transferState(t, s, "src"), before)
		})
	}
}

func TestSessionMigrationClaimsAbortRejectsChanges(t *testing.T) {
	ctx := context.Background()
	for _, change := range []string{"op", "claims", "redirect", "mail", "retired", "closed", "purge", "projection"} {
		t.Run(change, func(t *testing.T) {
			s, _ := importedStore(t)
			retry := SessionMigrationRetry{"src:dst", "src", "dst", []string{"a", "a"}, 123}
			raw := []byte(`{"reply_id":"src","mail":["a","a"]}`)
			if change == "projection" {
				if err := s.PutDurableAgentRecord(ctx, DurableAgentRecord{"src", "fixture", raw}); err != nil {
					t.Fatal(err)
				}
				raw = []byte(`{"reply_id":"src","handed_off_at":"yesterday"}`)
			}
			if err := s.PutRecord(ctx, "src", "", raw); err != nil {
				t.Fatal(err)
			}
			if err := s.BeginSessionMigrationWithClaims(ctx, retry); err != nil {
				t.Fatal(err)
			}
			stale := retry
			var err error
			switch change {
			case "op":
				stale.OpID = "different"
			case "claims":
				stale.ClaimedMail = []string{"a"}
			case "redirect":
				err = s.PutSessionRedirect(ctx, SessionRedirect{"src", "other", 456, SessionRedirectMove})
			case "mail":
				err = s.PatchRecord(ctx, "src", map[string]json.RawMessage{"mail": json.RawMessage(`["new"]`)})
			case "retired":
				err = s.PatchRecord(ctx, "src", map[string]json.RawMessage{"retired_non_recoverable": json.RawMessage(`true`)})
			case "closed":
				err = s.PatchRecord(ctx, "src", map[string]json.RawMessage{"closed_at": json.RawMessage(`"today"`)})
			case "purge":
				err = s.DeleteRecord(ctx, "src")
			case "projection":
				err = s.DeleteDurableAgentRecord(ctx, "src")
			}
			if err != nil {
				t.Fatal(err)
			}
			before := transferState(t, s, "src")
			if err := s.AbortSessionMigrationWithClaims(ctx, stale); err == nil {
				t.Fatal("aborted after authority changed")
			}
			assertTransferState(t, transferState(t, s, "src"), before)
			if rows, err := s.SessionMigrationRetries(ctx); err != nil || !reflect.DeepEqual(rows, []SessionMigrationRetry{retry}) {
				t.Fatalf("pending=%+v err=%v", rows, err)
			}
			want := "dst"
			if change == "redirect" {
				want = "other"
			}
			if row, found, err := s.SessionRedirect(ctx, "src"); err != nil || !found || row.TargetReplyID != want {
				t.Fatalf("redirect=%+v found=%v err=%v", row, found, err)
			}
		})
	}
}
