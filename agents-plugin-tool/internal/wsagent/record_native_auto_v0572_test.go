package wsagent

import (
	"encoding/json"
	"testing"
)

// These are Record codec boundary tests: no holder process or live service is
// needed. The complete launch snapshot makes the current rejoin precheck pass
// before downgrade, so a later rejection proves lost holder proof is decisive.
func recordLeadNativeAutoCodecFixture() (Record, *conv) {
	c := &conv{r: &Runner{endpoint: "http://127.0.0.1:1"}}
	rec := Record{
		SchemaVersion:       recordSchemaVersion,
		ReplyID:             "pinned-codec",
		Root:                "/fixture",
		WSKey:               "fixture-key",
		Backend:             BackendClaude,
		Lead:                true,
		HolderID:            "holder-original",
		HostPID:             42,
		HolderSeq:           9,
		HolderIdleSeq:       7,
		HolderIdleSends:     3,
		TurnPromptSeq:       8,
		Sends:               3,
		MCPHolder:           "holder-original",
		MCPToken:            "fixture-token",
		MCPURL:              c.r.mcpURL(),
		MCPEnv:              map[string]string{"fixture": "launch"},
		WorkflowModeApplied: string(workflowModeDefault()),
		WorkflowModeBinding: &workflowModeBinding{
			ReplyID:  "pinned-codec",
			Backend:  BackendClaude,
			HolderID: "holder-original",
		},
		HolderNativeAutoID:          "holder-original",
		HolderNativeAutoAttestation: leadNativeAutoAttestation("holder-original", []string{"mcp__ws__exec_list"}),
	}
	return rec, c
}

func recordLeadNativeAutoJSON(t *testing.T, rec any) []byte {
	t.Helper()
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func recordLeadNativeAutoReopen(t *testing.T, raw []byte) Record {
	t.Helper()
	rec, err := decodeRecord("fixture/agent.json", "pinned-codec", raw)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func recordLeadNativeAutoReleaseRead(t *testing.T, rec Record) recordCodecV0572 {
	t.Helper()
	var old recordCodecV0572
	if err := json.Unmarshal(recordLeadNativeAutoJSON(t, rec), &old); err != nil {
		t.Fatal(err)
	}
	if !old.Lead || old.HolderID != rec.HolderID || old.HostPID != rec.HostPID ||
		old.HolderNativeAutoID != rec.HolderNativeAutoID || old.heldNativeAuto() {
		t.Fatal("release did not decode known holder proof with its conservative lead gate")
	}
	if _, knownWasRetained := old.unknown["holder_native_auto_id"]; knownWasRetained {
		t.Fatal("release treated its known holder proof as an unknown member")
	}
	return old
}

// Compare decoded member values, not JSON bytes: the released writer may change
// whitespace, escapes and member order while preserving the attestation.
func recordLeadNativeAutoAssertMember(t *testing.T, raw []byte, name, want string) {
	t.Helper()
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		t.Fatal(err)
	}
	value, present := members[name]
	if want == "" {
		if present {
			t.Fatalf("cleared %s was serialized", name)
		}
		return
	}
	var got string
	if err := json.Unmarshal(value, &got); err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
	if got != want {
		t.Fatalf("%s = %q, want %q", name, got, want)
	}
}

func TestRecordLeadNativeAutoV0572RoundTrip(t *testing.T) {
	t.Parallel()
	rec, c := recordLeadNativeAutoCodecFixture()
	if _, _, reason := c.leadNativeAutoRejoinSnapshot(rec); reason != "" {
		t.Fatalf("fixture lacks valid current launch proof: %s", reason)
	}
	old := recordLeadNativeAutoReleaseRead(t, rec)
	var retained string
	if err := json.Unmarshal(old.unknown["holder_native_auto_attestation"], &retained); err != nil ||
		retained != rec.HolderNativeAutoAttestation {
		t.Fatal("release did not retain the attestation as an unknown member")
	}
	// Exercise the frozen release's !Lead predicate in both directions.
	worker := old
	worker.Lead = false
	if !worker.heldNativeAuto() {
		t.Fatal("release lost matching worker proof")
	}
	worker.HolderID = "holder-other"
	if worker.heldNativeAuto() {
		t.Fatal("release accepted stale worker proof")
	}
	old.Sends++ // An ordinary release-owned mutation, followed by its real codec.
	raw := recordLeadNativeAutoJSON(t, old)
	recordLeadNativeAutoAssertMember(t, raw, "holder_native_auto_attestation", rec.HolderNativeAutoAttestation)
	back := recordLeadNativeAutoReopen(t, raw)
	if back.Sends != rec.Sends+1 || back.HolderNativeAutoID != rec.HolderNativeAutoID ||
		back.HolderID != rec.HolderID || back.HostPID != rec.HostPID ||
		back.HolderNativeAutoAttestation != rec.HolderNativeAutoAttestation {
		t.Fatal("re-upgrade lost the release mutation or unchanged launch proof")
	}
	if _, _, reason := c.leadNativeAutoRejoinSnapshot(back); reason != "" {
		t.Fatalf("unchanged proof failed current reopen precheck: %s", reason)
	}
	if back.HolderNativeAutoAttestation != leadNativeAutoAttestation(back.HolderID, []string{"mcp__ws__exec_list"}) {
		t.Fatal("retained attestation no longer matches current launch policy")
	}
}

func TestRecordLeadNativeAutoV0572ResetHolder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		id   string
		pid  int
	}{
		{"replacement", "holder-relaunched", 73},
		{"same-id", "holder-original", 42},
		{"detach", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, c := recordLeadNativeAutoCodecFixture()
			old := recordLeadNativeAutoReleaseRead(t, rec)
			old.resetHolder(tc.id, tc.pid)
			if old.HolderNativeAutoID != "" || old.heldNativeAuto() ||
				old.HolderSeq != 0 || old.HolderIdleSeq != 0 || old.HolderIdleSends != 0 || old.TurnPromptSeq != 0 {
				t.Fatal("released reset retained known proof or holder lifecycle state")
			}
			raw := recordLeadNativeAutoJSON(t, old)
			recordLeadNativeAutoAssertMember(t, raw, "holder_native_auto_id", "")
			recordLeadNativeAutoAssertMember(t, raw, "holder_native_auto_attestation", rec.HolderNativeAutoAttestation)
			back := recordLeadNativeAutoReopen(t, raw)
			if back.HolderID != tc.id || back.HostPID != tc.pid || back.HolderNativeAutoID != "" ||
				back.HolderNativeAutoAttestation != rec.HolderNativeAutoAttestation || back.heldNativeAuto() {
				t.Fatal("re-upgrade lost reset state or revived known holder proof")
			}
			// Even reuse of the exact old identity cannot bypass the missing
			// known proof by relying on the retained unknown attestation.
			if _, _, reason := c.leadNativeAutoRejoinSnapshot(back); reason != "launch proof absent" {
				t.Fatalf("reset proof passed current rejoin precheck: %q", reason)
			}
		})
	}
}

func TestRecordLeadNativeAutoCurrentResetAfterV0572(t *testing.T) {
	t.Parallel()
	rec, c := recordLeadNativeAutoCodecFixture()
	old := recordLeadNativeAutoReleaseRead(t, rec)
	back := recordLeadNativeAutoReopen(t, recordLeadNativeAutoJSON(t, old))
	back.resetHolder("holder-current", 91)
	raw := recordLeadNativeAutoJSON(t, back)
	recordLeadNativeAutoAssertMember(t, raw, "holder_native_auto_id", "")
	recordLeadNativeAutoAssertMember(t, raw, "holder_native_auto_attestation", "")
	reset := recordLeadNativeAutoReopen(t, raw)
	if reset.HolderID != "holder-current" || reset.HostPID != 91 ||
		reset.HolderNativeAutoID != "" || reset.HolderNativeAutoAttestation != "" || reset.heldNativeAuto() {
		t.Fatal("current reset failed to clear proof and attestation after re-upgrade")
	}
	if _, _, reason := c.leadNativeAutoRejoinSnapshot(reset); reason != "launch proof absent" {
		t.Fatalf("current reset passed rejoin precheck: %q", reason)
	}
}
