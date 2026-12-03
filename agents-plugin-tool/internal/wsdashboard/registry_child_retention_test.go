package wsdashboard

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Expiry retires a child; registry retention later removes its history.
// Exercise both the legacy disk lookup and the metadata-backed pruning core.
func TestRetiredExpiredChildRetention(t *testing.T) {
	for _, metadata := range []bool{false, true} {
		name := "disk"
		if metadata {
			name = "metadata"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
			retention := 180 * 24 * time.Hour
			cutoff := now.Add(-retention)
			checker := &fakeAgentForgetChecker{fakeAgentMetaHost: &fakeAgentMetaHost{
				dir: dir, records: map[string]AgentRecordSnapshot{},
			}}
			records := map[string]agentRecordEnd{}
			cases := []struct {
				id, backend string
				ended       time.Time
				closed      bool
			}{
				{"expiredchild", "claude", cutoff.Add(-time.Second), true},
				{"boundarychild", "codex", cutoff, true},
				{"recentchild", "claude", cutoff.Add(time.Second), true},
				{"openchild", "codex", cutoff.Add(-time.Hour), false},
				{"retiredpichild", "pi", cutoff.Add(-time.Hour), true},
			}
			for _, c := range cases {
				record := agentRecordEnd{Backend: c.backend}
				record.Parent = &struct {
					Kind    string `json:"kind"`
					ReplyID string `json:"reply_id"`
				}{Kind: "lead", ReplyID: "parentlead"}
				reg := Registration{
					ReplyID: c.id, Harness: c.backend, Agent: true, Hosted: true,
					RegisteredAt: stampFor(cutoff.Add(-24 * time.Hour)),
					HeartbeatAt:  stampFor(c.ended),
				}
				if c.closed {
					record.ClosedAt = stampFor(c.ended)
					reg.EndedAt = stampFor(c.ended)
				}
				if err := WriteRegistration(dir, reg); err != nil {
					t.Fatal(err)
				}
				raw, err := json.Marshal(record)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(SessionDir(dir, c.id), AgentRecordFileName), raw, 0600); err != nil {
					t.Fatal(err)
				}
				records[c.id] = record
				checker.records[c.id] = AgentRecordSnapshot{ReplyID: c.id, Backend: c.backend, ClosedAt: record.ClosedAt}
			}
			archive := filepath.Join(dir, "retired-pi-history", "retiredpichild", "history.jsonl")
			if err := os.MkdirAll(filepath.Dir(archive), 0755); err != nil {
				t.Fatal(err)
			}
			history := []byte(`{"retained":true}`)
			if err := os.WriteFile(archive, history, 0600); err != nil {
				t.Fatal(err)
			}

			prune := func(at time.Time) int {
				if !metadata {
					return PruneRegistrations(dir, at, retention)
				}
				return pruneRegistrationsWith(dir, at, retention,
					func(id string) (agentRecordEnd, bool) { r, ok := records[id]; return r, ok },
					func(id string, hosted bool) bool {
						if !hosted {
							t.Fatalf("child %s was not recognized as hosted", id)
						}
						if _, err := os.Stat(SessionDir(dir, id)); err != nil {
							t.Fatalf("CanForgetClosed must precede removal: %v", err)
						}
						return checker.CanForgetClosed(id)
					},
					func(id string, hosted bool) {
						if !hosted {
							t.Fatalf("removed child %s was not hosted", id)
						}
						if _, err := os.Stat(SessionDir(dir, id)); !errors.Is(err, os.ErrNotExist) {
							t.Fatalf("ForgetClosed must follow removal: %v", err)
						}
						if !checker.ForgetClosed(id) {
							t.Fatalf("ForgetClosed refused %s", id)
						}
					})
			}
			exists := func(id string, want bool) {
				t.Helper()
				_, err := os.Stat(SessionDir(dir, id))
				if want && err != nil {
					t.Fatalf("%s should remain: %v", id, err)
				}
				if !want && !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("%s should be removed: %v", id, err)
				}
			}
			if metadata {
				// A runner veto preserves the directory and record for a later retry.
				if n := prune(now); n != 0 {
					t.Fatalf("veto pruned %d, want 0", n)
				}
				exists("expiredchild", true)
				if _, ok := checker.records["expiredchild"]; !ok {
					t.Fatal("veto evicted child record")
				}
				if len(checker.forgotList) != 0 {
					t.Fatalf("veto called ForgetClosed: %v", checker.forgotList)
				}
				if !reflect.DeepEqual(checker.canForgetList, []string{"expiredchild"}) {
					t.Fatalf("veto eligibility checks = %v", checker.canForgetList)
				}
				checker.canForgetList = nil
			}
			checker.forgetOK.Store(true)
			if n := prune(now); n != 1 {
				t.Fatalf("pruned %d, want only expired child", n)
			}
			exists("expiredchild", false)
			for _, id := range []string{"boundarychild", "recentchild", "openchild", "retiredpichild"} {
				exists(id, true)
			}
			// Retention is strict: exactly at the cutoff survives, one second later expires.
			if n := prune(now.Add(time.Second)); n != 1 {
				t.Fatalf("advanced cutoff pruned %d, want boundary child only", n)
			}
			exists("boundarychild", false)
			for _, id := range []string{"recentchild", "openchild", "retiredpichild"} {
				exists(id, true)
			}
			if n := prune(now.Add(time.Second)); n != 0 {
				t.Fatalf("repeat prune = %d, want 0", n)
			}
			if metadata {
				want := []string{"expiredchild", "boundarychild"}
				if !reflect.DeepEqual(checker.canForgetList, want) || !reflect.DeepEqual(checker.forgotList, want) {
					t.Fatalf("hook calls: CanForgetClosed=%v ForgetClosed=%v, want %v", checker.canForgetList, checker.forgotList, want)
				}
				for _, id := range want {
					if _, ok := checker.records[id]; ok {
						t.Fatalf("pruned record %s survived ForgetClosed", id)
					}
				}
				if _, ok := checker.records["retiredpichild"]; !ok {
					t.Fatal("Pi record was forgotten")
				}
			}
			got, err := os.ReadFile(archive)
			if err != nil || string(got) != string(history) {
				t.Fatalf("Pi archive changed: %q, %v", got, err)
			}
		})
	}
}
