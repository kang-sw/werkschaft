package wsagent

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Frozen v0.57.1 compaction.go field set. In particular this must not alias the
// current PendingCompaction: the baseline rewrites that known nested struct.
type pooledRecoveryV0571Compaction struct {
	Note              string  `json:"note"`
	RestoreBundle     bool    `json:"restore_bundle,omitempty"`
	Resume            bool    `json:"resume,omitempty"`
	ResumeInternal    bool    `json:"resume_internal,omitempty"`
	Origin            string  `json:"origin,omitempty"`
	RotatedAfterSends *uint64 `json:"rotated_after_sends,omitempty"`
	Stage             string  `json:"stage,omitempty"`
	AfterSeq          uint64  `json:"after_seq,omitempty"`
	Hint              string  `json:"hint,omitempty"`
}

// Project the baseline Record fields edited by these tests. The rest of the
// record passes through as raw members. As in v0.57.1 record_codec.go:98-179,
// known fields (including PendingCompaction) are decoded and replaced, while
// unknown top-level members survive. No current Record decoder runs here.
type pooledRecoveryV0571Record struct {
	PendingCompaction *pooledRecoveryV0571Compaction `json:"pending_compaction,omitempty"`
	PendingRestoreID  string                         `json:"pending_restore_id,omitempty"`
	Label             string                         `json:"label,omitempty"`
	ReplyID           string                         `json:"reply_id"`
	Backend           string                         `json:"backend"`
	Model             string                         `json:"model,omitempty"`
	SessionID         string                         `json:"backend_session_id,omitempty"`
	HolderID          string                         `json:"holder_id,omitempty"`
	ClosedAt          string                         `json:"closed_at,omitempty"`
	OpenGen           uint64                         `json:"open_gen,omitempty"`
	Sends             uint64                         `json:"sends,omitempty"`
	TurnOpen          bool                           `json:"turn_open,omitempty"`
	TurnMark          uint64                         `json:"turn_mark,omitempty"`
	TurnStartedAt     int64                          `json:"turn_started_at,omitempty"`
	LastTurn          *lastTurn                      `json:"last_turn,omitempty"`
}

func rewritePooledRecoveryV0571(t *testing.T, raw []byte, edit func(*pooledRecoveryV0571Record)) []byte {
	t.Helper()
	var old pooledRecoveryV0571Record
	var unknown map[string]json.RawMessage
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &unknown); err != nil {
		t.Fatal(err)
	}
	fields := reflect.TypeOf(old)
	for i := 0; i < fields.NumField(); i++ {
		name, _, _ := strings.Cut(fields.Field(i).Tag.Get("json"), ",")
		for key := range unknown {
			if strings.EqualFold(key, name) {
				delete(unknown, key)
			}
		}
	}
	edit(&old)
	known := pooledRecoveryJSON(t, old)
	var members map[string]json.RawMessage
	if err := json.Unmarshal(known, &members); err != nil {
		t.Fatal(err)
	}
	for key, value := range unknown {
		if _, ok := members[key]; !ok {
			members[key] = value
		}
	}
	return pooledRecoveryJSON(t, members)
}

func pooledRecoveryJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func pooledRecoveryCodecRecord(path, stage string, resume bool) Record {
	sends := uint64(3)
	pc := &PendingCompaction{
		Stage: stage, Resume: resume, ResumeInternal: resume,
		Origin: "manual", Hint: "fixture hint",
		Recovery: &sessionRecovery{
			TriggerPath: path, Inputs: []string{"owed-input-codec-sentinel", "second input"},
			TurnOpen: true, TurnStartedAt: 100, LastTurnStartedAt: 100, ActivityStartedAt: 90,
			TurnMark: 2, Internal: true, DaemonInternal: true, IdleContinuation: true,
			NativeRetried: path == nativeRecoveryTriggerPath, ACPRetried: path == acpRecoveryTriggerPath,
		},
	}
	if stage == compactStageCompleted {
		pc.Note, pc.RestoreBundle, pc.RotatedAfterSends = "completed checkpoint", true, &sends
	}
	return Record{
		SchemaVersion: recordSchemaVersion, ReplyID: "recovery-codec", WSKey: "fixture-key", Root: "/repo",
		Backend: BackendAgy, Profile: "worker", Model: "fixture-model", OpenGen: 1, Sends: sends,
		TurnOpen: true, TurnMark: 2, TurnStartedAt: 100, LastTurnStartedAt: 100, ActivityStartedAt: 90,
		PendingCompaction: pc,
		unknown:           map[string]json.RawMessage{"future_recovery_metadata": json.RawMessage(`{"n":9007199254740993}`)},
	}
}

func assertPooledRecoveryWire(t *testing.T, raw []byte, want bool) {
	t.Helper()
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		t.Fatal(err)
	}
	_, present := members["pending_session_recovery"]
	if present != want {
		t.Fatalf("top-level recovery present=%v, want %v: %s", present, want, raw)
	}
	var pending map[string]json.RawMessage
	if value := members["pending_compaction"]; len(value) > 0 {
		if err := json.Unmarshal(value, &pending); err != nil {
			t.Fatal(err)
		}
	}
	if _, nested := pending["recovery"]; nested {
		t.Fatalf("nested recovery write: %s", raw)
	}
	if want && bytes.Count(raw, []byte("owed-input-codec-sentinel")) != 1 {
		t.Fatalf("recovery input must be persisted exactly once: %s", raw)
	}
}

func TestPooledRecoveryCodecV0571RoundTrip(t *testing.T) {
	for _, path := range []string{nativeRecoveryTriggerPath, acpRecoveryTriggerPath} {
		for _, stage := range []string{compactStageQueued, compactStageRetired, compactStageCompleted} {
			for _, resume := range []bool{false, true} {
				name := path + "/" + stage + "/without_resume"
				if resume {
					name = path + "/" + stage + "/resume"
				}
				t.Run(name, func(t *testing.T) {
					rec := pooledRecoveryCodecRecord(path, stage, resume)
					raw := pooledRecoveryJSON(t, rec)
					assertPooledRecoveryWire(t, raw, true)
					// Prove the old writer actually drops unknown nested members.
					var members map[string]json.RawMessage
					if err := json.Unmarshal(raw, &members); err != nil {
						t.Fatal(err)
					}
					var pc map[string]json.RawMessage
					if err := json.Unmarshal(members["pending_compaction"], &pc); err != nil {
						t.Fatal(err)
					}
					pc["future_nested"] = json.RawMessage(`true`)
					members["pending_compaction"] = pooledRecoveryJSON(t, pc)
					raw = rewritePooledRecoveryV0571(t, pooledRecoveryJSON(t, members), func(old *pooledRecoveryV0571Record) {
						old.Label = "unrelated baseline edit"
					})
					if bytes.Contains(raw, []byte("future_nested")) || !bytes.Contains(raw, []byte("9007199254740993")) {
						t.Fatalf("baseline must rewrite known compaction and preserve unknown top-level metadata: %s", raw)
					}
					assertPooledRecoveryWire(t, raw, true)
					var reopened Record
					if err := json.Unmarshal(raw, &reopened); err != nil {
						t.Fatal(err)
					}
					if reopened.Label != "unrelated baseline edit" || !reflect.DeepEqual(reopened.PendingCompaction, rec.PendingCompaction) {
						t.Fatalf("reopened handoff=%+v recovery=%+v", reopened.PendingCompaction, sessionRecoveryOf(reopened))
					}
					if reopened.PendingSessionRecovery != nil {
						t.Fatal("wire receipt retained a second in-memory owner")
					}
					assertPooledRecoveryWire(t, pooledRecoveryJSON(t, reopened), true)
				})
			}
		}
	}
}

func TestPooledRecoveryCodecV0571StaleReceipt(t *testing.T) {
	for _, stage := range []string{compactStageQueued, compactStageRetired, compactStageCompleted} {
		for _, tc := range []struct {
			name string
			edit func(*pooledRecoveryV0571Record)
		}{
			{"cleared", func(old *pooledRecoveryV0571Record) { old.PendingCompaction = nil }},
			{"withdrawn", func(old *pooledRecoveryV0571Record) { old.PendingCompaction.Resume = false }},
			{"advanced", func(old *pooledRecoveryV0571Record) { old.PendingCompaction.Stage = compactStageRunning }},
			{"replaced", func(old *pooledRecoveryV0571Record) {
				old.PendingCompaction = &pooledRecoveryV0571Compaction{Stage: stage, Resume: true, Note: "replacement"}
			}},
			{"checkpoint_changed", func(old *pooledRecoveryV0571Record) { old.PendingCompaction.Note += " changed" }},
			{"settled", func(old *pooledRecoveryV0571Record) {
				old.TurnOpen = false
				old.LastTurn = turnStamp(old.TurnMark, TurnDone)
			}},
			{"turn_closed", func(old *pooledRecoveryV0571Record) { old.TurnOpen = false }},
			{"new_turn", func(old *pooledRecoveryV0571Record) { old.TurnMark++ }},
			{"new_turn_boundary", func(old *pooledRecoveryV0571Record) { old.TurnStartedAt++ }},
			{"new_send", func(old *pooledRecoveryV0571Record) { old.Sends++ }},
			{"new_generation", func(old *pooledRecoveryV0571Record) { old.OpenGen++ }},
			{"new_restore", func(old *pooledRecoveryV0571Record) { old.PendingRestoreID = "replacement-restore" }},
			{"new_identity", func(old *pooledRecoveryV0571Record) { old.ReplyID = "other-record" }},
			{"new_target", func(old *pooledRecoveryV0571Record) { old.Model = "replacement-model" }},
			{"new_backend", func(old *pooledRecoveryV0571Record) { old.Backend = BackendClaude }},
			{"new_session", func(old *pooledRecoveryV0571Record) { old.SessionID = "replacement-session" }},
			{"new_holder", func(old *pooledRecoveryV0571Record) { old.HolderID = "replacement-holder" }},
			{"closed", func(old *pooledRecoveryV0571Record) { old.ClosedAt = "2026-12-30T00:00:00Z" }},
		} {
			t.Run(stage+"/"+tc.name, func(t *testing.T) {
				rec := pooledRecoveryCodecRecord(acpRecoveryTriggerPath, stage, true)
				raw := rewritePooledRecoveryV0571(t, pooledRecoveryJSON(t, rec), tc.edit)
				// The old codec preserves even stale unknown metadata. The new
				// decoder, rather than an old writer accidentally dropping it,
				// must reject the stale owner and remove its wire receipt.
				assertPooledRecoveryWire(t, raw, true)
				var reopened Record
				if err := json.Unmarshal(raw, &reopened); err != nil {
					t.Fatal(err)
				}
				if sessionRecoveryOf(reopened) != nil || reopened.PendingSessionRecovery != nil {
					t.Fatalf("stale input revived: %+v", sessionRecoveryOf(reopened))
				}
				assertPooledRecoveryWire(t, pooledRecoveryJSON(t, reopened), false)
			})
		}
	}
}

func TestPooledRecoveryCodecClearOnce(t *testing.T) {
	for _, stage := range []string{compactStageQueued, compactStageRetired, compactStageCompleted} {
		t.Run(stage, func(t *testing.T) {
			rec := pooledRecoveryCodecRecord(nativeRecoveryTriggerPath, stage, true)
			var reopened Record
			if err := json.Unmarshal(pooledRecoveryJSON(t, rec), &reopened); err != nil {
				t.Fatal(err)
			}
			reopened.PendingCompaction = clonePendingCompaction(reopened.PendingCompaction)
			reopened.PendingCompaction.Recovery = nil
			for i := 0; i < 2; i++ {
				raw := pooledRecoveryJSON(t, reopened)
				assertPooledRecoveryWire(t, raw, false)
				if err := json.Unmarshal(raw, &reopened); err != nil {
					t.Fatal(err)
				}
				if sessionRecoveryOf(reopened) != nil {
					t.Fatal("cleared input resurrected")
				}
			}
			if sessionRecoveryOf(rec) == nil {
				t.Fatal("codec mutated another record snapshot")
			}
		})
	}
}

func TestPooledRecoveryCodecWithoutReceipt(t *testing.T) {
	for _, pending := range []bool{false, true} {
		name := "ordinary_record"
		if pending {
			name = "ordinary_compaction"
		}
		t.Run(name, func(t *testing.T) {
			rec := pooledRecoveryCodecRecord(nativeRecoveryTriggerPath, compactStageCompleted, false)
			rec.PendingCompaction.Recovery = nil
			if !pending {
				rec.PendingCompaction = nil
			}
			raw := pooledRecoveryJSON(t, rec)
			assertPooledRecoveryWire(t, raw, false)
			var reopened Record
			if err := json.Unmarshal(raw, &reopened); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(reopened.PendingCompaction, rec.PendingCompaction) {
				t.Fatal("ordinary handoff changed without a receipt")
			}
		})
	}
}
