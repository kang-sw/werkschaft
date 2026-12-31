package wsagent

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// A complete external-worker record exercises more than the zero-value proof.
func recordMatchFixture() Record {
	return Record{
		SchemaVersion: recordSchemaVersion, ReplyID: "recordproof", WSKey: "fixture-key",
		Backend: BackendClaude, Profile: "worker", Root: "/fixture/workspace",
		CreatedAt: "2026-12-31T00:00:00Z", Listed: true, Label: "fixture",
		Parent:   &ParentRef{Kind: ParentLead, ReplyID: "fixture-parent"},
		HolderID: "fixture-holder", HolderSeq: 41, Sends: 7,
		MCPEnv:        map[string]string{"Z_FIXTURE": "last", "A_FIXTURE": "first"},
		ExtChatAccess: []string{"fixture-chat", "fixture-bridge"},
	}
}

func recordMatchJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func assertRecordMatch(t *testing.T, rec Record, raw []byte, want bool) {
	t.Helper()
	if got := recordMatchesPlainJSON(rec, raw); got != want {
		t.Fatalf("proof = %v, want %v; baseline=%s", got, want, raw)
	}
	// Every acceptance must match the public codec byte for byte.
	if want && !bytes.Equal(raw, recordMatchJSON(t, rec)) {
		t.Fatalf("accepted bytes differ from json.Marshal oracle: %s", raw)
	}
}

func TestRecordMatchCanonicalPlain(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Record)
	}{
		{"fixture", func(*Record) {}},
		{"zero", func(rec *Record) { *rec = Record{} }},
		{"omitted empty collections", func(rec *Record) {
			rec.MCPEnv = map[string]string{}
			rec.ExtChatAccess = []string{}
			rec.Answered = []string{}
			rec.Listed, rec.HolderSeq, rec.Sends = false, 0, 0
		}},
		{"integer extremes", func(rec *Record) {
			rec.ActiveMs, rec.CreatedUnixNano = math.MinInt64, math.MaxInt64
			rec.HolderSeq, rec.Sends = math.MaxUint64, math.MaxUint64
			rec.HostPID, rec.InjectedPromptBytes = -17, 32767
		}},
		{"named strings and nested structs", func(rec *Record) {
			rec.ParentWorkflowMode = "vanilla"
			rec.WorkflowModeBinding = &workflowModeBinding{ReplyID: rec.ReplyID, Backend: rec.Backend}
			rec.PendingWorkflowMode = &workflowModeIntent{Target: "default", ForceRotate: true}
			rec.AccountSlotStamp = &AccountSlotStamp{Harness: BackendClaude, SlotID: "fixture-slot"}
			rec.LastTurn = turnStamp(9, TurnDone)
			rec.Queued = []QueuedInput{{Text: "queued", After: 5, InboxClaims: []string{"fixture-claim"}}}
		}},
		{"nonpersisted fields", func(rec *Record) {
			rec.historicalAssociation, rec.retiredHistory, rec.cloneStaged = true, true, true
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := recordMatchFixture()
			tc.edit(&rec)
			oracle := recordMatchJSON(t, rec)
			if !bytes.Equal(oracle, recordMatchJSON(t, recordPlainFields(rec))) {
				t.Fatal("plain fixture unexpectedly requires codec overlays")
			}
			assertRecordMatch(t, rec, oracle, true)
			changed := rec
			changed.Label += " changed"
			assertRecordMatch(t, changed, oracle, false)
		})
	}
}

func TestRecordMatchEscapingAndInjection(t *testing.T) {
	for _, value := range []string{
		"plain", "", "\"", "\\", "\x00\b\f\n\r\t",
		"<script>&</script>", "\u2028\u2029", "こんにちは",
		string([]byte{'a', 0xff, 0xfe, 'z'}),
		`fixture","lead":true,"label":"fixture`,
	} {
		t.Run(value, func(t *testing.T) {
			rec := recordMatchFixture()
			rec.Label = value
			rec.MCPEnv["A_FIXTURE"] = value
			rec.ExtChatAccess[0] = value
			raw := recordMatchJSON(t, rec)
			assertRecordMatch(t, rec, raw, true)
			assertRecordMatch(t, rec, append(bytes.Clone(raw), ' '), false)
			if value == `fixture","lead":true,"label":"fixture` {
				injected := bytes.Replace(raw, recordMatchJSON(t, value),
					[]byte(`"fixture","lead":true,"label":"fixture"`), 1)
				assertRecordMatch(t, rec, injected, false)
			}
		})
	}

	rec := recordMatchFixture()
	raw := recordMatchJSON(t, rec)
	for name, candidate := range map[string][]byte{
		"nil": nil, "null": []byte("null"), "empty object": []byte("{}"),
		"prefix whitespace":  append([]byte(" "), raw...),
		"suffix":             append(bytes.Clone(raw), []byte("{}")...),
		"truncated":          raw[:len(raw)-1],
		"unknown":            append(append(bytes.Clone(raw[:len(raw)-1]), []byte(`,"future":true`)...), '}'),
		"duplicate":          append(append(bytes.Clone(raw[:len(raw)-1]), []byte(`,"label":"fixture"`)...), '}'),
		"alternate escape":   bytes.Replace(raw, []byte(`"label":"fixture"`), []byte(`"label":"\u0066ixture"`), 1),
		"noncanonical order": recordMatchJSON(t, unansweredRecordMembers(t, raw)),
	} {
		t.Run(name, func(t *testing.T) { assertRecordMatch(t, rec, candidate, false) })
	}
}

func TestRecordMatchDifferentialMutations(t *testing.T) {
	rec := recordMatchFixture()
	rec.Label = "quoted \" & \u2028 " + string([]byte{0xff})
	rec.HostPID, rec.ActiveMs, rec.TurnOpen = -12, 100, true
	raw := recordMatchJSON(t, rec)
	assertRecordMatch(t, rec, raw, true)
	for at := range raw {
		for _, replacement := range []byte{'{', '}', '"', '\\', ':', ',', ' ', '0', 'a', '\n'} {
			if replacement == raw[at] {
				continue
			}
			candidate := bytes.Clone(raw)
			candidate[at] = replacement
			assertRecordMatch(t, rec, candidate, false)
		}
		assertRecordMatch(t, rec, raw[:at], false)
	}
}

func TestRecordMatchNestedAliases(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Record)
	}{
		{"map", func(rec *Record) { rec.MCPEnv["A_FIXTURE"] = "changed" }},
		{"slice", func(rec *Record) { rec.ExtChatAccess[0] = "changed" }},
		{"pointer", func(rec *Record) { rec.Parent.ReplyID = "changed" }},
		{"nested slice", func(rec *Record) { rec.Queued[0].InboxClaims[0] = "changed" }},
		{"nested struct", func(rec *Record) { rec.LastTurn.Result.Status = TurnFailed }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := recordMatchFixture()
			rec.Queued = []QueuedInput{{Text: "queued", InboxClaims: []string{"original"}}}
			rec.LastTurn = turnStamp(1, TurnDone)
			raw := recordMatchJSON(t, rec)
			assertRecordMatch(t, rec, raw, true)
			alias := rec
			tc.edit(&alias)
			assertRecordMatch(t, rec, raw, false)
			assertRecordMatch(t, rec, recordMatchJSON(t, rec), true)
		})
	}
}

func TestRecordMatchDerivedFieldsAndOverlays(t *testing.T) {
	t.Run("stale carriers are normalized", func(t *testing.T) {
		rec := recordMatchFixture()
		raw := recordMatchJSON(t, rec)
		rec.BoardSidecarQueue = json.RawMessage(`{"stale":true}`)
		rec.StagedInputs = json.RawMessage(`{"stale":true}`)
		rec.PendingSessionRecovery = &sessionRecoveryReceipt{Fence: "stale", Recovery: &sessionRecovery{}}
		rec.BoardSidecarActive = &boardActiveStamp{IDs: []string{"invalid"}, Fingerprint: "stale"}
		assertRecordMatch(t, rec, raw, true)
		if rec.BoardSidecarQueue == nil || rec.BoardSidecarActive == nil {
			t.Fatal("proof mutated the caller's record")
		}
	})

	for _, tc := range []struct {
		name  string
		edit  func(*Record)
		field string
	}{
		{"journal", func(rec *Record) {
			journal := unansweredRecordSampleJournal()
			rec.UnansweredInputs = &journal
		}, "unanswered_inputs"},
		{"unknown", func(rec *Record) {
			rec.unknown = map[string]json.RawMessage{"future": json.RawMessage(`{"n":9007199254740993}`)}
		}, "future"},
		{"integer map keys", func(rec *Record) { rec.SteerMarks = map[int]uint64{1: 2} }, "steer_marks"},
		{"custom raw encoder", func(rec *Record) {
			rec.Lead, rec.Parent, rec.BoardSidecarEnabled = true, nil, true
			rec.Queued = []QueuedInput{{User: true, Text: "board", inboxIDs: []string{stagedTestID(1)}}}
		}, "board_sidecar_queue"},
		{"derived staged inputs", func(rec *Record) {
			rec.Queued = []QueuedInput{{Text: "staged", stagedIDs: []string{stagedTestID(2)}}}
		}, "staged_inputs"},
		{"dynamic profile", func(rec *Record) { rec.ResolvedDefinition = &Profile{} }, "resolved_definition"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := recordMatchFixture()
			tc.edit(&rec)
			raw := recordMatchJSON(t, rec)
			if unansweredRecordMembers(t, raw)[tc.field] == nil {
				t.Fatalf("fixture did not exercise %s", tc.field)
			}
			assertRecordMatch(t, rec, raw, false)
		})
	}

	t.Run("recovery owner derives receipt", func(t *testing.T) {
		rec := recordMatchFixture()
		rec.PendingCompaction = &PendingCompaction{Recovery: &sessionRecovery{
			TriggerPath: "fixture-recovery", Inputs: []string{"retained input"},
		}}
		raw := recordMatchJSON(t, rec)
		if unansweredRecordMembers(t, raw)["pending_session_recovery"] == nil {
			t.Fatal("missing derived recovery receipt")
		}
		assertRecordMatch(t, rec, raw, true)
		rec.PendingCompaction.Recovery.Inputs[0] = "changed input"
		assertRecordMatch(t, rec, raw, false)
	})
	t.Run("valid active stamp and changed holder", func(t *testing.T) {
		rec := recordMatchFixture()
		rec.Lead, rec.Parent, rec.BoardSidecarEnabled = true, nil, true
		rec.ReplyID = wsmailbox.ReplyID(rec.WSKey)
		rec.TurnStartedAt = 1000
		rec.checkpointBoardInputs([]string{stagedTestID(3)})
		if rec.BoardSidecarActive == nil {
			t.Fatal("fixture did not stamp an active board turn")
		}
		raw := recordMatchJSON(t, rec)
		assertRecordMatch(t, rec, raw, true)
		rec.HolderID = "another-holder"
		assertRecordMatch(t, rec, raw, false)
		raw = recordMatchJSON(t, rec)
		if unansweredRecordMembers(t, raw)["board_sidecar_active"] != nil {
			t.Fatal("changed holder retained a stale active stamp")
		}
		assertRecordMatch(t, rec, raw, true)
	})
}

type recordMatchNamedString string
type recordMatchRecursive struct{ Next *recordMatchRecursive }
type recordMatchCustomJSON string

func (*recordMatchCustomJSON) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

type recordMatchCustomText string

func (*recordMatchCustomText) MarshalText() ([]byte, error) { return []byte("custom"), nil }

func TestRecordMatchReflectFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		want  bool
	}{
		{"scalar", uint64(7), true},
		{"alias", recordMatchNamedString("named"), true},
		{"array", [2]int{1, 2}, true},
		{"map", map[string][]string{}, true},
		{"pointer", &ParentRef{}, true},
		{"integer keys", map[int]string{}, false},
		{"interface", struct{ Value any }{}, false},
		{"recursive", recordMatchRecursive{}, false},
		{"embedded", struct{ ParentRef }{}, false},
		{"custom JSON", recordMatchCustomJSON("x"), false},
		{"custom text", recordMatchCustomText("x"), false},
		{"raw JSON", json.RawMessage("{}"), false},
		{"channel", make(chan int), false},
		{"function", func() {}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := recordJSONType(reflect.TypeOf(tc.value), make(map[reflect.Type]bool)); got != tc.want {
				t.Fatalf("type eligibility = %v, want %v", got, tc.want)
			}
		})
	}
	ambiguous := reflect.StructOf([]reflect.StructField{
		{Name: "A", Type: reflect.TypeOf(""), Tag: `json:"same"`},
		{Name: "B", Type: reflect.TypeOf(""), Tag: `json:"same"`},
	})
	for _, value := range []any{
		struct{ ParentRef }{},
		struct {
			A string `json:"a,string"`
		}{},
		struct {
			A string `json:"a,unknown"`
		}{},
		struct {
			A string `json:"a-b"`
		}{},
		reflect.Zero(ambiguous).Interface(),
	} {
		if got := recordJSONFields(reflect.TypeOf(value)); got != nil {
			t.Errorf("unsupported field layout %T remained eligible", value)
		}
	}
}

func TestRecordMatchScalarOracle(t *testing.T) {
	for _, value := range []any{
		"", "text", true, false, int(-12), int8(-128), int16(-32768), int32(-123456),
		int64(math.MinInt64), uint(1), uint8(255), uint16(65535), uint32(math.MaxUint32),
		uint64(math.MaxUint64), float32(1.25), float64(-1e100), math.Copysign(0, -1),
		recordMatchNamedString("<named>"), [2]int{1, 2}, []byte{0, 255},
		[]string(nil), map[string]string(nil), (*ParentRef)(nil), &ParentRef{ReplyID: "nested"},
		QueuedInput{Command: &wsinbox.Command{Name: "cost"}},
	} {
		raw := recordMatchJSON(t, value)
		withTail := append(bytes.Clone(raw), []byte(",tail")...)
		tail, ok := recordJSONValue(withTail, reflect.ValueOf(value))
		if !ok || string(tail) != ",tail" {
			t.Fatalf("%T: did not consume precisely the oracle value %s", value, raw)
		}
		if _, ok := recordJSONValue([]byte("!"), reflect.ValueOf(value)); ok {
			t.Fatalf("%T: accepted a mismatched value", value)
		}
	}
	if _, ok := recordJSONValue([]byte("null"), reflect.ValueOf(math.NaN())); ok {
		t.Fatal("accepted unsupported NaN")
	}
}
