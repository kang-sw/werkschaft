package wsdashboard

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSessionGCChildExpiryBasis(t *testing.T) {
	f, host, reg := closedGCChild(t)
	rec := host.records[reg.ReplyID]
	session := Session{Registration: reg}
	runtime := f.runtime[reg.ReplyID]
	raw, err := json.Marshal(rec)
	shadowOK(t, err)
	check := func(t *testing.T, data json.RawMessage, want bool) int64 {
		t.Helper()
		basis, ok := f.d.childExpiryBasis(f.now, f.row, reg, session, rec, runtime, data)
		if ok != want || (!ok && basis != 0) {
			t.Fatalf("basis=%d eligible=%v, want %v", basis, ok, want)
		}
		return basis
	}
	if basis := check(t, raw, true); basis != f.old.UnixMilli() {
		t.Fatalf("basis=%d", basis)
	}
	t.Run("removed-project", func(t *testing.T) {
		saved := session
		session = Session{}
		check(t, raw, true)
		session.OpenAskIDs = "ask"
		check(t, raw, false)
		session = saved
	})
	for _, field := range []string{"created_at", "last_active_at", "closed_at", "handed_off_at"} {
		for _, value := range []string{"malformed", time.Time{}.Format(time.RFC3339Nano), f.now.Add(time.Hour).Format(time.RFC3339Nano)} {
			t.Run(field+"/"+value, func(t *testing.T) {
				var data map[string]any
				shadowOK(t, json.Unmarshal(raw, &data))
				data[field] = value
				b, e := json.Marshal(data)
				shadowOK(t, e)
				check(t, b, false)
			})
		}
	}
	for field, value := range map[string]any{
		"companion_role": "pet", "mini_owner_reply_id": "owner", "host_pid": 1, "holder_id": "holder", "turn_open": true,
		"mail": []any{1}, "queued": []any{1}, "pending_reports": []any{1}, "reports": []any{1},
		"held_turn": map[string]any{}, "quota_continuation": map[string]any{}, "pending_compaction": map[string]any{}, "durable_turn": map[string]any{},
		"lead": true, "parent": nil, "backend": "unknown", "reply_id": "wrong",
	} {
		t.Run(field, func(t *testing.T) {
			var data map[string]any
			shadowOK(t, json.Unmarshal(raw, &data))
			data[field] = value
			b, e := json.Marshal(data)
			shadowOK(t, e)
			check(t, b, false)
		})
	}
	t.Run("round-up-and-strict-cutoff", func(t *testing.T) {
		at := f.now.Add(-f.d.sessionRetention()).Add(-time.Nanosecond)
		var data map[string]any
		shadowOK(t, json.Unmarshal(raw, &data))
		data["last_active_at"] = at.Format(time.RFC3339Nano)
		b, e := json.Marshal(data)
		shadowOK(t, e)
		basis := check(t, b, true)
		if basis != at.UnixMilli()+1 {
			t.Fatalf("rounded basis=%d want=%d", basis, at.UnixMilli()+1)
		}
		data["last_active_at"] = f.now.Add(-f.d.sessionRetention()).Format(time.RFC3339Nano)
		b, e = json.Marshal(data)
		shadowOK(t, e)
		check(t, b, false)
	})
	t.Run("handoff-only", func(t *testing.T) {
		saved := rec
		rec.ClosedAt, rec.HandedOffAt = "", f.old.Format(time.RFC3339Nano)
		data, err := json.Marshal(rec)
		shadowOK(t, err)
		check(t, data, true)
		rec = saved
	})
	t.Run("maximum-from-every-source", func(t *testing.T) {
		at := f.old.Add(time.Hour)
		stamp := at.Format(time.RFC3339Nano)
		oldRec, oldRuntime, oldReg, oldSession, oldRow := rec, runtime, reg, session, f.row
		mutations := []func(){
			func() { rec.CreatedAt = at }, func() { rec.LastActiveAt = at },
			func() { rec.ClosedAt = stamp }, func() { rec.HandedOffAt = stamp },
			func() { runtime.CreatedAt = at }, func() { runtime.LastActiveAt = at }, func() { runtime.EndedAt = at },
			func() { reg.RegisteredAt = stamp }, func() { reg.HeartbeatAt = stamp }, func() { reg.EndedAt = stamp }, func() { reg.LastCallAt = stamp }, func() { reg.HostStoppedAt = stamp },
			func() { session.RegisteredAt = stamp }, func() { session.HeartbeatAt = stamp }, func() { session.EndedAt = stamp }, func() { session.LastCallAt = stamp }, func() { session.HostStoppedAt = stamp },
			func() { f.row.PromotedAt = at.UnixMilli() }, func() { f.row.ExpiryBasisAt = at.UnixMilli() },
		}
		for i, mutate := range mutations {
			mutate()
			if basis := check(t, raw, true); basis != at.UnixMilli() {
				t.Fatalf("source %d basis=%d want=%d", i, basis, at.UnixMilli())
			}
			rec, runtime, reg, session, f.row = oldRec, oldRuntime, oldReg, oldSession, oldRow
		}
	})
	t.Run("all-clock-sources", func(t *testing.T) {
		recent := f.now
		oldRec, oldRuntime, oldReg, oldSession, oldRow := rec, runtime, reg, session, f.row
		mutations := []func(){
			func() { rec.CreatedAt = recent }, func() { rec.LastActiveAt = recent },
			func() { rec.ClosedAt = recent.Format(time.RFC3339Nano) }, func() { rec.HandedOffAt = "bad" },
			func() { runtime.CreatedAt = recent }, func() { runtime.LastActiveAt = recent }, func() { runtime.EndedAt = recent },
			func() { reg.RegisteredAt = "bad" }, func() { reg.HeartbeatAt = "bad" }, func() { reg.EndedAt = "bad" }, func() { reg.LastCallAt = "bad" }, func() { reg.HostStoppedAt = "bad" },
			func() { session.RegisteredAt = "bad" }, func() { session.HeartbeatAt = "bad" }, func() { session.EndedAt = "bad" }, func() { session.LastCallAt = "bad" }, func() { session.HostStoppedAt = "bad" },
			func() { f.row.PromotedAt = recent.UnixMilli() }, func() { f.row.ExpiryBasisAt = recent.UnixMilli() },
			func() { runtime.Resident = true }, func() { runtime.UnreadMail = 1 }, func() { session.OpenAskIDs = "ask" }, func() { reg.Harness = "unknown" },
		}
		for i, mutate := range mutations {
			mutate()
			basis, ok := f.d.childExpiryBasis(f.now, f.row, reg, session, rec, runtime, raw)
			if ok || basis != 0 {
				t.Fatalf("mutation %d accepted", i)
			}
			rec, runtime, reg, session, f.row = oldRec, oldRuntime, oldReg, oldSession, oldRow
		}
	})
}
