package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsstate"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type sessionGCRuntime map[string]ArchiveRuntimeFacts

func (r sessionGCRuntime) ArchiveFacts([]string) map[string]ArchiveRuntimeFacts { return r }
func (r sessionGCRuntime) ArchiveDetach(string) error                           { return nil }
func (r sessionGCRuntime) AdoptArchived(string) error                           { return nil }

type sessionGCSupport struct{ ids []string }

func (s sessionGCSupport) ServeHTTP(http.ResponseWriter, *http.Request) {}
func (s sessionGCSupport) ArchiveSupportIDs() []string                  { return append([]string(nil), s.ids...) }
func (s sessionGCSupport) ArchiveSupportMembership(ids []string) (map[string]bool, bool) {
	out := make(map[string]bool)
	for _, id := range ids {
		for _, owned := range s.ids {
			if id == owned {
				out[id] = true
			}
		}
	}
	return out, true
}

type sessionGCFixture struct {
	d         *Daemon
	now, old  time.Time
	candidate SessionGCCandidate
	row       wsmeta.CatalogRow
	runtime   sessionGCRuntime
}

func newSessionGCFixture(t *testing.T) *sessionGCFixture {
	t.Helper()
	dir := t.TempDir()
	meta, _ := openTestMetaStore(t, dir)
	idx := NewIndex(IndexOptions{Dir: dir, Source: newFakeSource(), SessionIndex: meta})
	t.Cleanup(idx.Close)
	idx.loaded.Store(true)
	done := make(chan struct{})
	close(done)
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	old := now.Add(-365 * 24 * time.Hour)
	rt := sessionGCRuntime{}
	d := &Daemon{support: sessionGCSupport{}, dir: dir, meta: meta, index: idx, initialRefreshDone: done, archiveRuntime: rt, harnesses: HarnessTraitSet{"claude": {}, "codex": {}}}
	a := newSessionArchive(d)
	a.now = func() time.Time { return now }
	d.archive = a
	a.reconciled.Store(true)
	shadowOK(t, meta.PutArchiveMigration(context.Background(), wsmeta.ArchiveMigration{Complete: true, Classified: true, Phase: "done"}))
	return &sessionGCFixture{d: d, now: now, old: old, runtime: rt,
		candidate: SessionGCCandidate{ReplyID: "gcsession01", Harness: "codex", Missing: true},
		row:       wsmeta.CatalogRow{ReplyID: "gcsession01", Location: wsmeta.ArchiveHot, BucketDate: "20261210", ExpiryClass: "ended_cli", ExpiryBasisAt: old.UnixMilli()}}
}
func (f *sessionGCFixture) putRow(t *testing.T) {
	t.Helper()
	shadowOK(t, f.d.meta.CatalogPutBatch(context.Background(), []wsmeta.CatalogRow{f.row}, nil))
}
func (f *sessionGCFixture) reg() Registration {
	return Registration{ReplyID: f.candidate.ReplyID, Harness: "codex", RegisteredAt: f.old.Format(time.RFC3339), EndedAt: f.old.Format(time.RFC3339)}
}
func (f *sessionGCFixture) check(t *testing.T, regs []Registration, want bool) {
	t.Helper()
	called := false
	f.d.onSessionGC = func(ctx context.Context, now time.Time, retention time.Duration, check SessionGCCheck) error {
		called = true
		if now != f.now || retention != f.d.sessionRetention() {
			t.Fatal("GC clock/retention not forwarded")
		}
		got, err := check(ctx, []SessionGCCandidate{f.candidate})
		if err != nil {
			return err
		}
		if got[f.candidate.ReplyID] != want {
			t.Errorf("permission=%v, want %v", got, want)
		}
		return nil
	}
	shadowOK(t, f.d.runSessionGC(context.Background(), f.now, regs))
	if !called {
		t.Fatal("ready GC callback skipped")
	}
}

func TestSessionGCSourceReadiness(t *testing.T) {
	for _, name := range []string{"nil-daemon", "nil-callback", "zero-clock", "initial-refresh", "nil-index", "unloaded", "uncertain", "nil-meta", "nil-archive", "nil-runtime", "disabled-archive", "incomplete", "unhealthy"} {
		t.Run(name, func(t *testing.T) {
			f := newSessionGCFixture(t)
			d := f.d
			called := false
			d.onSessionGC = func(context.Context, time.Time, time.Duration, SessionGCCheck) error { called = true; return nil }
			switch name {
			case "nil-daemon":
				d = nil
			case "nil-callback":
				d.onSessionGC = nil
			case "zero-clock":
				f.now = time.Time{}
			case "initial-refresh":
				d.initialRefreshDone = make(chan struct{})
			case "nil-index":
				d.index = nil
			case "unloaded":
				d.index.loaded.Store(false)
			case "uncertain":
				d.index.readErrors[f.candidate.ReplyID] = true
			case "nil-meta":
				d.meta = nil
			case "nil-archive":
				d.archive = nil
			case "disabled-archive":
				d.archive.meta = nil
			case "nil-runtime":
				d.archive.rt = nil
			case "incomplete":
				shadowOK(t, d.meta.PutArchiveMigration(context.Background(), wsmeta.ArchiveMigration{}))
			case "unhealthy":
				shadowOK(t, d.meta.Close())
			}
			err := d.runSessionGC(context.Background(), f.now, nil)
			if name == "unhealthy" && err == nil {
				t.Fatal("closed source error lost")
			}
			if name != "unhealthy" && err != nil {
				t.Fatal(err)
			}
			if called {
				t.Fatal("unsafe source entered GC")
			}
		})
	}
}

func TestSessionGCClasses(t *testing.T) {
	for _, class := range []string{"retired_lead", "ended_cli", "closed_subagent", "", "unknown"} {
		for _, cold := range []bool{false, true} {
			t.Run(class+map[bool]string{false: "/hot", true: "/cold"}[cold], func(t *testing.T) {
				f := newSessionGCFixture(t)
				f.row.ExpiryClass = class
				if cold {
					f.row.Location = wsmeta.ArchiveArchived
					f.row.RowJSON, _ = json.Marshal(Session{Registration: f.reg()})
				}
				f.putRow(t)
				f.check(t, nil, class != "" && class != "unknown")
			})
		}
	}
	t.Run("parentless-cli", func(t *testing.T) {
		f := newSessionGCFixture(t)
		f.candidate.Missing = false
		f.candidate.ParentlessLead = true
		f.check(t, nil, true)
	})
	t.Run("unclassified", func(t *testing.T) { f := newSessionGCFixture(t); f.candidate.Missing = false; f.check(t, nil, false) })
	t.Run("closed-child", func(t *testing.T) {
		f := newSessionGCFixture(t)
		shadowOK(t, f.d.meta.PutRecord(context.Background(), f.candidate.ReplyID, "", []byte(`{"backend":"codex","closed_at":"2025-01-01T00:00:00Z","parent":{"reply_id":"parent"}}`)))
		f.check(t, nil, true)
	})
	t.Run("active-worker-without-record", func(t *testing.T) {
		f := newSessionGCFixture(t)
		f.runtime[f.candidate.ReplyID] = ArchiveRuntimeFacts{Known: true}
		f.check(t, nil, false)
	})
	for _, parked := range []bool{false, true} {
		t.Run(map[bool]string{false: "stopped-lead", true: "parked-lead"}[parked], func(t *testing.T) {
			f := newSessionGCFixture(t)
			f.runtime[f.candidate.ReplyID] = ArchiveRuntimeFacts{Known: true, Lead: true, Closed: !parked, Parked: parked}
			f.check(t, nil, false)
		})
	}
}

func TestSessionGCRuntimeProtection(t *testing.T) {
	cases := map[string]ArchiveRuntimeFacts{
		"resident": {Resident: true}, "busy": {Busy: true}, "turn": {TurnOpen: true}, "exec": {ExecLive: 1},
		"cron-held": {CronHeld: true}, "cron-scheduled": {CronScheduled: true}, "cron-uncertain": {CronUnverified: true},
		"mail": {UnreadMail: 1}, "companion": {CompanionRole: "pet"},
		"mini-owner": {MiniOwnerReplyID: "owner"}, "mini": {MiniReplyID: "mini"},
		"active": {Known: true}, "fresh-ended": {EndedAt: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)},
		"fresh-active":  {LastActiveAt: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)},
		"fresh-created": {CreatedAt: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)},
	}
	for name, facts := range cases {
		t.Run(name, func(t *testing.T) {
			f := newSessionGCFixture(t)
			f.putRow(t)
			f.runtime[f.candidate.ReplyID] = facts
			f.check(t, nil, false)
		})
	}
}

func TestSessionGCPersistedProtection(t *testing.T) {
	fields := map[string]any{"host_pid": 1, "holder_id": "holder", "turn_open": true, "mail": []any{map[string]any{}}, "queued": []any{map[string]any{}}, "pending_reports": []any{map[string]any{}}, "reports": []any{map[string]any{}}, "held_turn": map[string]any{}, "quota_continuation": map[string]any{}, "pending_compaction": map[string]any{}, "durable_turn": map[string]any{}, "companion_role": "pet", "mini_owner_reply_id": "owner", "backend": "unknown", "reply_id": "other", "closed_at": "bad", "last_active_at": "2026-12-14T00:00:00Z", "created_at": "2026-12-14T00:00:00Z"}
	for field, value := range fields {
		t.Run(field, func(t *testing.T) {
			f := newSessionGCFixture(t)
			f.putRow(t)
			rec := map[string]any{"backend": "codex", "closed_at": f.old.Format(time.RFC3339)}
			rec[field] = value
			raw, err := json.Marshal(rec)
			shadowOK(t, err)
			shadowOK(t, f.d.meta.PutRecord(context.Background(), f.candidate.ReplyID, "", raw))
			f.check(t, nil, false)
		})
	}
	t.Run("mismatched-registered-backend", func(t *testing.T) {
		f := newSessionGCFixture(t)
		f.putRow(t)
		raw, err := json.Marshal(map[string]any{"backend": "claude", "closed_at": f.old.Format(time.RFC3339)})
		shadowOK(t, err)
		shadowOK(t, f.d.meta.PutRecord(context.Background(), f.candidate.ReplyID, "", raw))
		f.check(t, nil, false)
	})
	t.Run("open-record", func(t *testing.T) {
		f := newSessionGCFixture(t)
		f.putRow(t)
		shadowOK(t, f.d.meta.PutRecord(context.Background(), f.candidate.ReplyID, "", []byte(`{"backend":"codex"}`)))
		f.check(t, nil, false)
	})
	t.Run("durable-only", func(t *testing.T) {
		f := newSessionGCFixture(t)
		f.putRow(t)
		shadowOK(t, f.d.meta.PutDurableAgentRecord(context.Background(), wsmeta.DurableAgentRecord{ReplyID: f.candidate.ReplyID, Backend: "codex", JSON: json.RawMessage(`{}`)}))
		f.check(t, nil, false)
	})
	t.Run("support-only", func(t *testing.T) {
		f := newSessionGCFixture(t)
		f.putRow(t)
		f.d.support = sessionGCSupport{[]string{f.candidate.ReplyID}}
		f.check(t, nil, false)
	})
	t.Run("unknown-support", func(t *testing.T) {
		f := newSessionGCFixture(t)
		f.putRow(t)
		f.d.support = &fakeSupportMetaHost{}
		f.check(t, nil, false)
	})
}

func TestSessionGCCatalogProtection(t *testing.T) {
	for _, name := range []string{"pending-hot", "mail", "ask", "ack", "missing-basis", "fresh-basis", "equal-cutoff", "fresh-promotion", "malformed-row", "empty-cold", "mismatched-row", "unknown-harness", "invalid-id"} {
		t.Run(name, func(t *testing.T) {
			f := newSessionGCFixture(t)
			switch name {
			case "pending-hot":
				f.row.Location = wsmeta.ArchiveLocation("pending-hot")
			case "mail":
				f.row.UnreadMail = 1
			case "ask":
				f.row.OpenAsks = 1
			case "ack":
				f.row.OpenAcks = 1
			case "missing-basis":
				f.row.ExpiryBasisAt = 0
			case "fresh-basis":
				f.row.ExpiryBasisAt = f.now.Add(-time.Hour).UnixMilli()
			case "equal-cutoff":
				f.row.ExpiryBasisAt = f.now.Add(-180 * 24 * time.Hour).UnixMilli()
			case "fresh-promotion":
				f.row.PromotedAt = f.now.UnixMilli()
			case "malformed-row":
				f.row.RowJSON = []byte("{")
			case "empty-cold":
				f.row.Location = wsmeta.ArchiveArchived
			case "mismatched-row":
				f.row.RowJSON = []byte(`{"reply_id":"other"}`)
			case "unknown-harness":
				f.candidate.Harness = "unknown"
			case "invalid-id":
				f.candidate.ReplyID = "../escape"
			}
			f.putRow(t)
			f.check(t, nil, false)
		})
	}
}

func TestSessionGCRegistrationProtection(t *testing.T) {
	for _, source := range []string{"census", "fresh", "index", "cold"} {
		for _, field := range []string{"heartbeat", "ended", "last-call", "host-stopped", "malformed", "harness", "hosted-lead"} {
			t.Run(source+"/"+field, func(t *testing.T) {
				f := newSessionGCFixture(t)
				reg := f.reg()
				fresh := f.now.Format(time.RFC3339)
				switch field {
				case "heartbeat":
					reg.HeartbeatAt = fresh
				case "ended":
					reg.EndedAt = fresh
				case "last-call":
					reg.LastCallAt = fresh
				case "host-stopped":
					reg.HostStoppedAt = fresh
				case "malformed":
					reg.HeartbeatAt = "bad"
				case "harness":
					reg.Harness = "claude"
				case "hosted-lead":
					reg.Hosted = true
				}
				var regs []Registration
				switch source {
				case "census":
					regs = []Registration{reg}
				case "fresh":
					shadowOK(t, WriteRegistration(f.d.dir, reg))
				case "index":
					f.d.index.mu.Lock()
					f.d.index.sessions[reg.ReplyID] = &indexEntry{session: Session{Registration: reg}}
					f.d.index.mu.Unlock()
				case "cold":
					f.row.Location = wsmeta.ArchiveArchived
					f.row.RowJSON, _ = json.Marshal(Session{Registration: reg})
				}
				f.putRow(t)
				f.check(t, regs, false)
			})
		}
	}
	t.Run("unreadable-registration", func(t *testing.T) {
		f := newSessionGCFixture(t)
		f.putRow(t)
		shadowOK(t, os.MkdirAll(SessionDir(f.d.dir, f.candidate.ReplyID), 0700))
		shadowOK(t, os.WriteFile(filepath.Join(SessionDir(f.d.dir, f.candidate.ReplyID), "registration.json"), []byte("{"), 0600))
		f.check(t, nil, false)
	})
}

func TestSessionGCRetentionAndCancellation(t *testing.T) {
	for _, retention := range []time.Duration{0, 30 * 24 * time.Hour} {
		t.Run(retention.String(), func(t *testing.T) {
			f := newSessionGCFixture(t)
			f.d.registryRetention = retention
			want := retention
			if want == 0 {
				want = 180 * 24 * time.Hour
			}
			if f.d.sessionRetention() != want {
				t.Fatalf("retention=%v want %v", f.d.sessionRetention(), want)
			}
			f.row.ExpiryBasisAt = f.now.Add(-60 * 24 * time.Hour).UnixMilli()
			f.putRow(t)
			f.check(t, nil, retention != 0)
		})
	}
	t.Run("cancel-before", func(t *testing.T) {
		f := newSessionGCFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		f.d.onSessionGC = func(context.Context, time.Time, time.Duration, SessionGCCheck) error {
			t.Fatal("cancelled GC invoked")
			return nil
		}
		if !errors.Is(f.d.runSessionGC(ctx, f.now, nil), context.Canceled) {
			t.Fatal("cancellation lost")
		}
	})
	for _, name := range []string{"cancel-in-callback", "uncertain-in-callback"} {
		t.Run(name, func(t *testing.T) {
			f := newSessionGCFixture(t)
			f.d.onSessionGC = func(ctx context.Context, _ time.Time, _ time.Duration, check SessionGCCheck) error {
				if name == "cancel-in-callback" {
					var cancel context.CancelFunc
					ctx, cancel = context.WithCancel(ctx)
					cancel()
				} else {
					f.d.index.readErrors[f.candidate.ReplyID] = true
				}
				got, err := check(ctx, []SessionGCCandidate{f.candidate})
				if len(got) != 0 {
					t.Fatal("changed authority allowed expiry")
				}
				if name == "cancel-in-callback" && !errors.Is(err, context.Canceled) {
					t.Fatal("cancellation lost")
				}
				return nil
			}
			shadowOK(t, f.d.runSessionGC(context.Background(), f.now, nil))
		})
	}
}

func TestSessionGCPendingDeletionMaxClocks(t *testing.T) {
	for _, clock := range []string{"stale", "basis", "LastSeen", "EndedAt"} {
		t.Run(clock, func(t *testing.T) {
			f := newSessionGCFixture(t)
			f.row.ExpiryClass = "retired_lead"
			f.row.Location = wsmeta.ArchiveArchived
			reg := f.reg()
			reg.Hosted = true
			reg.HostStoppedAt = f.old.Format(time.RFC3339)
			fresh := f.now.Add(-24 * time.Hour)
			switch clock {
			case "basis":
				f.row.ExpiryBasisAt = fresh.UnixMilli()
			case "LastSeen":
				reg.HeartbeatAt = fresh.Format(time.RFC3339)
			case "EndedAt":
				reg.EndedAt = fresh.Format(time.RFC3339)
			}
			f.row.RowJSON, _ = json.Marshal(Session{Registration: reg})
			f.putRow(t)
			f.runtime[reg.ReplyID] = ArchiveRuntimeFacts{Known: true, Lead: true, Retired: true, EndedAt: f.old}
			f.check(t, nil, clock == "stale")
		})
	}
}

func TestSessionGCSessionProtection(t *testing.T) {
	for _, field := range []string{"ask", "ack", "policy", "unheld-ack"} {
		t.Run(field, func(t *testing.T) {
			f := newSessionGCFixture(t)
			s := Session{Registration: f.reg()}
			switch field {
			case "ask":
				s.OpenAskIDs = "ask"
			case "ack":
				s.OpenAckIDs = "ack"
			case "policy":
				s.CountPolicy = 1
			case "unheld-ack":
				s.CountUnheldAcks = 1
			}
			f.row.RowJSON, _ = json.Marshal(s)
			f.putRow(t)
			f.check(t, nil, false)
		})
	}
}

func TestSessionGCRegistrationControls(t *testing.T) {
	for _, source := range []string{"census", "fresh", "index", "cold"} {
		for _, guard := range []string{"stale", "owned-live", "session-live", "agent-child", "agent-cli", "hosted-child"} {
			t.Run(source+"/"+guard, func(t *testing.T) {
				f := newSessionGCFixture(t)
				reg := f.reg()
				s := Session{}
				want := guard == "stale" || guard == "agent-child"
				switch guard {
				case "owned-live":
					reg.EndedAt = ""
					f.d.index.opts.OwnedLive = func(string) bool { return true }
				case "session-live":
					s.Live = true
				case "agent-child":
					reg.Agent = true
					f.row.ExpiryClass = "closed_subagent"
				case "agent-cli":
					reg.Agent = true
				case "hosted-child":
					reg.Hosted = true
					f.row.ExpiryClass = "closed_subagent"
				}
				s.Registration = reg
				var regs []Registration
				switch source {
				case "census":
					regs = []Registration{reg}
				case "fresh":
					shadowOK(t, WriteRegistration(f.d.dir, reg))
				case "index":
					f.d.index.mu.Lock()
					f.d.index.sessions[reg.ReplyID] = &indexEntry{session: s}
					f.d.index.mu.Unlock()
				case "cold":
					f.row.RowJSON, _ = json.Marshal(s)
				}
				// Only the serialized session preserves the explicit Live projection;
				// PeekSession recomputes it and registrations carry no such field.
				if guard == "session-live" && source != "cold" {
					want = true
				}
				f.putRow(t)
				f.check(t, regs, want)
			})
		}
	}
}
func TestSessionGCRecordClassification(t *testing.T) {
	for _, catalog := range []bool{false, true} {
		for _, kind := range []string{"closed-child", "handoff", "fresh-handoff", "bad-handoff", "retired-lead", "lead-child", "wrong-type"} {
			t.Run(map[bool]string{false: "absent/", true: "catalog/"}[catalog]+kind, func(t *testing.T) {
				f := newSessionGCFixture(t)
				rec := map[string]any{"backend": "codex", "closed_at": f.old.Format(time.RFC3339)}
				want := true
				switch kind {
				case "handoff", "fresh-handoff", "bad-handoff":
					delete(rec, "closed_at")
					rec["handed_off_at"] = f.old.Format(time.RFC3339)
					if kind == "fresh-handoff" {
						rec["handed_off_at"] = f.now.Format(time.RFC3339)
						want = false
					}
					if kind == "bad-handoff" {
						rec["handed_off_at"] = "bad"
						want = false
					}
				case "retired-lead":
					rec["lead"] = true
					want = !catalog
				case "lead-child":
					rec["lead"] = true
					rec["parent"] = map[string]any{"reply_id": "parent"}
					want = catalog
				case "wrong-type":
					rec["host_pid"] = "bad"
					want = false
				}
				raw, err := json.Marshal(rec)
				shadowOK(t, err)
				shadowOK(t, f.d.meta.PutRecord(context.Background(), f.candidate.ReplyID, "", raw))
				if catalog {
					f.putRow(t)
				}
				f.check(t, nil, want)
			})
		}
	}
}
func TestSessionGCClassificationBoundaries(t *testing.T) {
	t.Run("missing-cli", func(t *testing.T) { f := newSessionGCFixture(t); f.check(t, nil, true) })
	for _, harness := range []string{"", "claude", "pi"} {
		t.Run("candidate-harness/"+harness, func(t *testing.T) {
			f := newSessionGCFixture(t)
			f.candidate.Harness = harness
			f.check(t, nil, harness != "pi")
		})
	}
	for _, source := range []string{"registration", "record"} {
		t.Run("pi/"+source, func(t *testing.T) {
			f := newSessionGCFixture(t)
			f.candidate.Harness = ""
			var regs []Registration
			if source == "registration" {
				reg := f.reg()
				reg.Harness = "pi"
				regs = []Registration{reg}
			} else {
				shadowOK(t, f.d.meta.PutRecord(context.Background(), f.candidate.ReplyID, "", []byte(`{"backend":"pi","closed_at":"2025-01-01T00:00:00Z"}`)))
			}
			f.check(t, regs, false)
		})
	}
	for _, location := range []wsmeta.ArchiveLocation{wsmeta.ArchiveConflict, wsmeta.ArchiveMissing} {
		t.Run(string(location), func(t *testing.T) {
			f := newSessionGCFixture(t)
			f.row.Location = location
			f.putRow(t)
			f.check(t, nil, false)
		})
	}
	t.Run("retired-runtime-lead-is-not-child", func(t *testing.T) {
		f := newSessionGCFixture(t)
		f.row.ExpiryClass = "closed_subagent"
		f.putRow(t)
		f.runtime[f.candidate.ReplyID] = ArchiveRuntimeFacts{Known: true, Lead: true, Retired: true}
		f.check(t, nil, false)
	})
	t.Run("parentless-hosted", func(t *testing.T) {
		f := newSessionGCFixture(t)
		f.candidate.ParentlessLead = true
		reg := f.reg()
		reg.Hosted = true
		f.check(t, []Registration{reg}, false)
	})
}

func TestSessionGCRegisteredHarnesses(t *testing.T) {
	for _, name := range []string{"synthetic", "pi", "unknown", "SYNTHETIC", " synthetic"} {
		t.Run(name, func(t *testing.T) {
			f := newSessionGCFixture(t)
			f.d.harnesses["synthetic"] = HarnessTraits{}
			f.d.harnesses["pi"] = HarnessTraits{}
			f.candidate.Harness = name
			reg := f.reg()
			reg.Harness = name
			f.check(t, []Registration{reg}, name == "synthetic")
		})
	}
}

type sessionGCReadyRuntime struct {
	sessionGCRuntime
	calls int
	err   error
}

func (r *sessionGCReadyRuntime) WaitArchiveReady(ctx context.Context) error {
	r.calls++
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.err
}
func TestSessionGCRuntimeReadiness(t *testing.T) {
	for _, name := range []string{"ready", "unavailable", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			f := newSessionGCFixture(t)
			rt := &sessionGCReadyRuntime{sessionGCRuntime: f.runtime}
			f.d.archive.rt = rt
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if name == "unavailable" {
				rt.err = errors.New("runtime unavailable")
			}
			if name == "cancelled" {
				cancel()
			}
			called := false
			f.d.onSessionGC = func(ctx context.Context, _ time.Time, _ time.Duration, check SessionGCCheck) error {
				called = true
				for i := 0; i < 2; i++ {
					allowed, err := check(ctx, []SessionGCCandidate{f.candidate})
					if err != nil || !allowed[f.candidate.ReplyID] {
						t.Fatalf("check = %v, %v", allowed, err)
					}
				}
				return nil
			}
			err := f.d.runSessionGC(ctx, f.now, nil)
			if name == "ready" {
				if err != nil || !called || rt.calls != 1 {
					t.Fatalf("err=%v callback=%v readiness calls=%d", err, called, rt.calls)
				}
			} else if err == nil || called || (name == "unavailable" && rt.calls != 1) {
				t.Fatalf("err=%v callback=%v readiness calls=%d", err, called, rt.calls)
			}
		})
	}
}

func TestSessionGCStartDaemonForwardsCallback(t *testing.T) {
	cfg := gcTestConfig()
	cfg.Enabled = false
	called := false
	marker := errors.New("forwarded")
	d, err := StartDaemon(DaemonOptions{Dir: filepath.Join(t.TempDir(), dirName), Home: t.TempDir(), Version: "0.56.0", noGitBadge: true, CacheGC: &cfg,
		OnSessionGC: func(context.Context, time.Time, time.Duration, SessionGCCheck) error { called = true; return marker },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if d.onSessionGC == nil {
		t.Fatal("StartDaemon dropped OnSessionGC")
	}
	if err := d.onSessionGC(context.Background(), time.Time{}, 0, nil); !errors.Is(err, marker) || !called {
		t.Fatalf("called=%v err=%v", called, err)
	}
}

func TestSessionGCCachePassDispatch(t *testing.T) {
	for _, name := range []string{"session-only", "both", "initial-refresh", "uncertain-registry", "stopped", "disabled"} {
		t.Run(name, func(t *testing.T) {
			f := newSessionGCFixture(t)
			d := f.d
			d.dir = filepath.Join(t.TempDir(), dirName)
			d.stop = make(chan struct{})
			cfg := gcTestConfig()
			sessionCalls, cacheCalls := 0, 0
			d.onSessionGC = func(ctx context.Context, now time.Time, retention time.Duration, check SessionGCCheck) error {
				sessionCalls++
				if now != gcTestNow || retention != d.sessionRetention() || check == nil {
					t.Fatal("session GC arguments lost")
				}
				allowed, err := check(ctx, []SessionGCCandidate{f.candidate})
				if err != nil || !allowed[f.candidate.ReplyID] {
					t.Fatalf("check=%v err=%v", allowed, err)
				}
				return nil
			}
			if name != "session-only" {
				d.onCacheGC = func(context.Context) { cacheCalls++ }
			}
			switch name {
			case "initial-refresh":
				d.initialRefreshDone = make(chan struct{})
			case "uncertain-registry":
				shadowOK(t, os.MkdirAll(SessionDir(d.dir, "broken"), 0o755))
				shadowOK(t, os.WriteFile(filepath.Join(SessionDir(d.dir, "broken"), registrationFileName), []byte("{bad"), 0o600))
			case "stopped":
				close(d.stop)
			case "disabled":
				cfg.Enabled = false
			}
			d.runCacheGC(cfg)
			wantSession := 0
			if name == "session-only" || name == "both" {
				wantSession = 1
			}
			wantCache := 1
			if name == "session-only" || name == "stopped" || name == "disabled" {
				wantCache = 0
			}
			if sessionCalls != wantSession || cacheCalls != wantCache {
				t.Fatalf("session/cache=%d/%d want %d/%d", sessionCalls, cacheCalls, wantSession, wantCache)
			}
		})
	}
}

func TestSessionGCCacheLoopStopCancelsAndJoins(t *testing.T) {
	f := newSessionGCFixture(t)
	d := f.d
	d.dir = filepath.Join(t.TempDir(), dirName)
	d.stop = make(chan struct{})
	d.gcDone = make(chan struct{})
	entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	d.onSessionGC = func(ctx context.Context, _ time.Time, _ time.Duration, _ SessionGCCheck) error {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-release
		return ctx.Err()
	}
	cfg := gcTestConfig()
	cfg.StartDelay = 0
	t.Cleanup(func() {
		select {
		case <-d.stop:
		default:
			close(d.stop)
		}
		select {
		case <-release:
		default:
			close(release)
		}
		wstestutil.WaitSignal(t, "session GC loop cleanup", d.gcDone)
	})
	go d.cacheGCLoop(cfg)
	wstestutil.WaitSignal(t, "session GC entered", entered)
	close(d.stop)
	wstestutil.WaitSignal(t, "session GC cancelled", cancelled)
	// Cancellation reached the callback, which remains blocked on release.
	select {
	case <-d.gcDone:
		t.Fatal("loop returned before callback completed")
	default:
	}
	close(release)
	wstestutil.WaitSignal(t, "session GC joined", d.gcDone)
}

func TestSessionGCDeferredHydration(t *testing.T) {
	f := newSessionGCFixture(t)
	f.putRow(t)
	id := f.candidate.ReplyID
	entry := &indexEntry{session: Session{Registration: f.reg()}, pendingHydration: true}
	f.d.index.mu.Lock()
	f.d.index.sessions[id] = entry
	f.d.index.mu.Unlock()
	f.check(t, nil, false)
	f.d.index.mu.Lock()
	entry.pendingHydration = false
	entry.session.OpenAskIDs = "open-ask"
	f.d.index.mu.Unlock()
	f.check(t, nil, false)
	f.d.index.mu.Lock()
	entry.session.OpenAskIDs = ""
	f.d.index.mu.Unlock()
	f.check(t, nil, true)
}

func TestSessionGCStartupRecovery(t *testing.T) {
	f := newSessionGCFixture(t)
	a := newSessionArchive(f.d)
	a.rt = f.runtime
	f.d.archive = a
	id := f.candidate.ReplyID
	bucket := "20251215"
	f.row.Location = wsmeta.ArchiveArchived
	f.row.BucketDate = bucket
	f.putRow(t)
	shadowOK(t, os.MkdirAll(ArchivedSessionDir(f.d.dir, bucket, id), 0700))
	shadowOK(t, f.d.meta.PromoteBegin(context.Background(), wsmeta.ArchiveIntent{
		ReplyID: id, GroupID: id, Op: "promote", BucketDate: bucket,
		Src:       filepath.ToSlash(filepath.Join(sessionsDirName, id)),
		Dst:       filepath.ToSlash(filepath.Join(sessionsArchiveDirName, bucket, id)),
		CreatedAt: f.old.UnixMilli(),
	}))
	entered, release := make(chan struct{}), make(chan struct{})
	failure := errors.New("recovery failed")
	a.rename = func(string, string) error {
		close(entered)
		<-release
		return failure
	}
	called := false
	f.d.onSessionGC = func(context.Context, time.Time, time.Duration, SessionGCCheck) error {
		called = true
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	var releaseOnce sync.Once
	releaseRecovery := func() { releaseOnce.Do(func() { close(release) }) }
	started := make(chan struct{})
	var startErr error
	t.Cleanup(func() {
		releaseRecovery()
		cancel()
		wstestutil.WaitSignal(t, "archive startup returned", started)
		// Startup publishes workerDone before closing started, including on
		// unexpected success; join it before the fixture closes its stores.
		if a.workerDone != nil {
			wstestutil.WaitSignal(t, "archive worker stopped", a.workerDone)
		}
	})
	go func() {
		defer close(started)
		startErr = a.start(ctx)
	}()
	wstestutil.WaitSignal(t, "recovery entered rename", entered)
	shadowOK(t, f.d.runSessionGC(context.Background(), f.now, nil))
	releaseRecovery()
	wstestutil.WaitSignal(t, "startup recovery failed", started)
	if !errors.Is(startErr, failure) {
		t.Fatalf("start error = %v", startErr)
	}
	shadowOK(t, f.d.runSessionGC(context.Background(), f.now, nil))
	if called || a.reconciled.Load() {
		t.Fatal("blocked or failed recovery authorized GC")
	}
}

func TestSessionGCStartupSuccess(t *testing.T) {
	f := newSessionGCFixture(t)
	a := newSessionArchive(f.d)
	a.rt = f.runtime
	f.d.archive = a
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		if a.workerDone != nil {
			wstestutil.WaitSignal(t, "archive worker stopped", a.workerDone)
		}
	})
	shadowOK(t, a.start(ctx))
	if !a.reconciled.Load() {
		t.Fatal("successful startup did not publish readiness")
	}
	f.check(t, nil, true)
}

// No candidate selection during cursor backoff may copy the registration census.
func TestSessionGCIdleAllocations(t *testing.T) {
	f := newSessionGCFixture(t)
	for _, zeroPage := range []bool{false, true} {
		f.d.onSessionGC = func(ctx context.Context, _ time.Time, _ time.Duration, check SessionGCCheck) error {
			if zeroPage {
				_, err := check(ctx, nil)
				return err
			}
			return nil
		}
		measure := func(n int) float64 {
			regs := make([]Registration, n)
			for i := range regs {
				regs[i].ReplyID = fmt.Sprintf("gc%08d", i)
			}
			return testing.AllocsPerRun(5, func() { shadowOK(t, f.d.runSessionGC(context.Background(), f.now, regs)) })
		}
		small, large := measure(0), measure(32768)
		t.Logf("zeroPage=%v allocations: empty=%v census32768=%v", zeroPage, small, large)
		if large > small+1 {
			t.Fatalf("idle allocations scale with census: %v -> %v", small, large)
		}
	}
}

type sessionGCUnknownSupport struct{}

func (sessionGCUnknownSupport) ServeHTTP(http.ResponseWriter, *http.Request) {}

type sessionGCUnreadySupport struct{ sessionGCSupport }

func (sessionGCUnreadySupport) ArchiveSupportMembership([]string) (map[string]bool, bool) {
	return nil, false
}

func TestSessionGCSupportMembershipAuthority(t *testing.T) {
	for _, mode := range []string{"absent", "unknown-api", "unknown-result", "owned", "unowned"} {
		t.Run(mode, func(t *testing.T) {
			f := newSessionGCFixture(t)
			switch mode {
			case "absent":
				f.d.support = nil
			case "unknown-api":
				f.d.support = sessionGCUnknownSupport{}
			case "unknown-result":
				f.d.support = sessionGCUnreadySupport{}
			case "owned":
				f.d.support = sessionGCSupport{ids: []string{f.candidate.ReplyID}}
			}
			f.check(t, nil, mode == "unowned")
		})
	}
}

func TestSessionGCDeltaProtectionBeforeFreshProbe(t *testing.T) {
	f := newSessionGCFixture(t)
	ctx := context.Background()
	raw, err := json.Marshal(map[string]any{"reply_id": f.candidate.ReplyID, "backend": "codex", "closed_at": f.old.Format(time.RFC3339)})
	shadowOK(t, err)
	shadowOK(t, f.d.meta.PutRecord(ctx, f.candidate.ReplyID, "", raw))
	for _, protected := range []bool{true, false} {
		patch := map[string]json.RawMessage{"turn_open": json.RawMessage("false")}
		if protected {
			patch["turn_open"] = json.RawMessage("true")
		}
		shadowOK(t, f.d.meta.PatchRecord(ctx, f.candidate.ReplyID, patch))
		before := wsstate.FileIOTotal()
		f.check(t, nil, !protected)
		if protected && wsstate.FileIOTotal() != before {
			t.Fatal("delta-vetoed candidate performed fresh file I/O")
		}
	}
}

func TestSessionGCCheapVetoSkipsFreshProbe(t *testing.T) {
	for _, mode := range []string{"clock", "pending", "support", "runtime", "registration", "hosted-lead", "runtime-lead", "unclassified"} {
		t.Run(mode, func(t *testing.T) {
			f := newSessionGCFixture(t)
			var regs []Registration
			switch mode {
			case "hosted-lead":
				reg := f.reg()
				reg.Hosted = true
				regs = []Registration{reg}
			case "runtime-lead":
				f.runtime[f.candidate.ReplyID] = ArchiveRuntimeFacts{Known: true, Lead: true, Retired: true}
			case "unclassified":
				f.candidate.Missing = false
			case "clock":
				f.row.ExpiryBasisAt = f.now.UnixMilli()
				f.putRow(t)
			case "pending":
				f.d.index.sessions[f.candidate.ReplyID] = &indexEntry{session: Session{Registration: f.reg()}, pendingHydration: true}
			case "support":
				f.d.support = sessionGCSupport{ids: []string{f.candidate.ReplyID}}
			case "runtime":
				f.runtime[f.candidate.ReplyID] = ArchiveRuntimeFacts{Busy: true}
			case "registration":
				reg := f.reg()
				reg.HeartbeatAt = f.now.Format(time.RFC3339)
				regs = []Registration{reg}
			}
			before := wsstate.FileIOTotal()
			f.check(t, regs, false)
			if wsstate.FileIOTotal() != before {
				t.Fatal("vetoed candidate performed fresh file I/O")
			}
		})
	}
}

func TestSessionGCBatchedSurvivorsAndSortedCensus(t *testing.T) {
	f := newSessionGCFixture(t)
	candidates := make([]SessionGCCandidate, 130)
	regs := make([]Registration, len(candidates))
	for i := range candidates {
		id := fmt.Sprintf("gc%08d", i)
		candidates[i] = SessionGCCandidate{ReplyID: id, Harness: "codex", Missing: true}
		regs[i] = f.reg()
		regs[i].ReplyID = id
	}
	// Protect the middle and final registration; the others cross two 64-ID batches.
	for _, i := range []int{65, 129} {
		regs[i].HeartbeatAt = f.now.Format(time.RFC3339)
	}
	f.d.onSessionGC = func(ctx context.Context, _ time.Time, _ time.Duration, check SessionGCCheck) error {
		got, err := check(ctx, candidates)
		if err != nil {
			return err
		}
		for i, c := range candidates {
			if got[c.ReplyID] != (i != 65 && i != 129) {
				t.Errorf("candidate %d permission=%v", i, got[c.ReplyID])
			}
		}
		return nil
	}
	shadowOK(t, f.d.runSessionGC(context.Background(), f.now, regs))
}
