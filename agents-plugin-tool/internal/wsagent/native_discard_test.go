package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestNativeDiscardMarker(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		discard, close string
		want           bool
	}{
		{"", "", false}, {"2026-12-01T00:00:00Z", "", true},
		{"2026-12-01T00:00:00Z", "2026-12-02T00:00:00Z", false},
		{"2026-12-02T00:00:00Z", "2026-12-02T00:00:00Z", true}, {"bad", "bad", true},
	} {
		rec := Record{NativeDiscardedAt: tc.discard, ClosedAt: tc.close}
		if rec.nativeDiscardedForClose() != tc.want {
			t.Fatalf("%+v", tc)
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(`"native_discarded_at"`)) != (tc.discard != "") {
			t.Fatal(string(raw))
		}
		var got Record
		if err := json.Unmarshal(raw, &got); err != nil || got.NativeDiscardedAt != tc.discard {
			t.Fatalf("%+v %v", got, err)
		}
	}
}

func TestNativeDiscardStamp(t *testing.T) {
	t.Parallel()
	for _, sqlite := range []bool{false, true} {
		for _, cold := range []bool{false, true} {
			t.Run(fmt.Sprintf("sqlite=%v/cold=%v", sqlite, cold), func(t *testing.T) {
				h := newLeadHarness(t).start()
				id, holder := h.runLead("one")
				h.holders.out(holder, turnLines("native-old", "u1", "done")...)
				h.idle(id)
				if _, err := h.runner.CloseConversation(id); err != nil {
					t.Fatal(err)
				}
				r := h.runner
				var read func() []byte
				var writes func() string
				if sqlite {
					store, snap := openCutoverTestMeta(t, h.dir)
					// SetMeta binds only before Start; use a separate runner for the closed fixture.
					r = NewRunner(h.opts)
					r.SetMeta(store, snap)
					writes = func() string {
						row, _, err := store.Record(context.Background(), id)
						if err != nil {
							t.Fatal(err)
						}
						return fmt.Sprint(row.Deltas)
					}
					r.Start(nil)
					defer r.Close()
					read = func() []byte {
						row, ok, err := store.Record(context.Background(), id)
						if err != nil || !ok {
							t.Fatalf("%v %v", ok, err)
						}
						return row.JSON
					}
				} else {
					writes = func() string {
						info, err := os.Stat(recordPath(wsdashboard.SessionDir(h.dir, id)))
						if err != nil {
							t.Fatal(err)
						}
						return info.ModTime().String()
					}
					read = func() []byte {
						b, err := os.ReadFile(recordPath(wsdashboard.SessionDir(h.dir, id)))
						if err != nil {
							t.Fatal(err)
						}
						return b
					}
				}
				rec, ok := r.loadClosedRecord(id)
				if !ok {
					t.Fatal("missing")
				}
				raw, _ := json.Marshal(rec)
				var members map[string]json.RawMessage
				json.Unmarshal(raw, &members)
				members["future_discard"] = json.RawMessage(`{"precise":9007199254740993}`)
				raw, _ = json.Marshal(members)
				json.Unmarshal(raw, &rec)
				if err := r.persistAgentRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
					t.Fatal(err)
				}
				r.mu.Lock()
				r.closed[id] = rec
				if cold {
					delete(r.closed, id)
				}
				r.mu.Unlock()
				regPath := filepath.Join(wsdashboard.SessionDir(h.dir, id), "registration.json")
				before, err := os.ReadFile(regPath)
				if err != nil {
					t.Fatal(err)
				}
				info, _ := os.Stat(regPath)
				at := time.Now().Add(time.Hour)
				stamped, err := r.stampClosedNativeDiscarded(id, at)
				if !stamped || err != nil {
					t.Fatalf("%v %v", stamped, err)
				}
				first := read()
				firstWrites := writes()
				if !bytes.Contains(first, []byte("native_discarded_at")) || !bytes.Contains(first, []byte("future_discard")) {
					t.Fatal(string(first))
				}
				r.mu.Lock()
				s := r.closedIndex[id]
				r.mu.Unlock()
				if s.nativeDiscardedAt != at.UTC().Format(time.RFC3339) {
					t.Fatal(s)
				}
				stamped, err = r.stampClosedNativeDiscarded(id, at.Add(time.Hour))
				if stamped || err != nil {
					t.Fatalf("repeat %v %v", stamped, err)
				}
				if firstWrites != writes() {
					t.Fatal("repeat caused extra write")
				}
				if !bytes.Equal(first, read()) {
					t.Fatal("repeat wrote record")
				}
				after, _ := os.ReadFile(regPath)
				infoAfter, _ := os.Stat(regPath)
				if !bytes.Equal(before, after) || !info.ModTime().Equal(infoAfter.ModTime()) {
					t.Fatal("registration changed")
				}
			})
		}
	}
}

func TestReopenNativeDiscard(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"resident", "cold", "restart", "stale", "normal"} {
		t.Run(mode, func(t *testing.T) {
			h := newLeadHarness(t).start()
			id, holder := h.runLead("one")
			h.holders.out(holder, turnLines("native-old", "u1", "ring evidence")...)
			h.idle(id)
			if _, err := h.runner.CloseConversation(id); err != nil {
				t.Fatal(err)
			}
			rec, _ := h.runner.loadClosedRecord(id)
			rec.SessionFile = "old.jsonl"
			if mode != "normal" {
				rec.NativeDiscardedAt = time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
			}
			if mode == "stale" {
				rec.NativeDiscardedAt = "2000-01-01T00:00:00Z"
			}
			if err := h.runner.persistAgentRecord(wsdashboard.SessionDir(h.dir, id), rec); err != nil {
				t.Fatal(err)
			}
			h.runner.mu.Lock()
			h.runner.storeClosedLocked(rec, closedState(rec))
			if mode == "cold" {
				delete(h.runner.closed, id)
			}
			h.runner.mu.Unlock()
			if err := wslive.AppendRing(filepath.Join(wsdashboard.SessionDir(h.dir, id), "ring"), []wslive.RingEntry{{Kind: wslive.RingUser, Text: "retained checkpoint evidence"}}); err != nil {
				t.Fatal(err)
			}
			if _, err := h.runner.Reopen(id); err != nil {
				t.Fatal(err)
			}
			discarded := mode != "stale" && mode != "normal"
			check := func() {
				c := h.runner.conv(id)
				c.do(func() {
					got := c.record()
					if discarded {
						if got.SessionID != "" || got.SessionFile != "" || got.NativeDiscardedAt == "" {
							t.Errorf("%+v", got)
						}
						if !strings.Contains(c.compactNote, "retained checkpoint evidence") {
							t.Error("checkpoint missing")
						}
					} else {
						if got.SessionID != "native-old" || got.NativeDiscardedAt != "" {
							t.Errorf("%+v", got)
						}
						if strings.Contains(c.compactNote, "compaction-checkpoint") {
							t.Error("unexpected recovery")
						}
					}
				})
			}
			check()
			if mode == "restart" {
				h.restart()
				check()
			}
			h.send(id, "two")
			eventually(t, "reopened process", func() bool { return h.record(id).HolderID != "" })
			resume, _ := flagValue(h.holders.spawned(h.holder(id)).Argv, "--resume")
			if discarded && resume != "" {
				t.Fatalf("unexpected resume %q", resume)
			}
			if !discarded && resume != "native-old" {
				t.Fatalf("resume %q", resume)
			}
			if discarded {
				eventually(t, "checkpoint delivered", func() bool {
					return strings.Contains(strings.Join(h.userInputs(h.holder(id)), " "), "retained checkpoint evidence")
				})
			}
			h.holders.out(h.holder(id), turnLines("native-new", "u2", "done")...)
			h.idle(id)
			if h.record(id).NativeDiscardedAt != "" {
				t.Fatal("marker retained after session event")
			}
		})
	}
}
