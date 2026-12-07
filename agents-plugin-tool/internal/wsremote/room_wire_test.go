package wsremote

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func roomTestManifest() RoomManifest {
	return RoomManifest{ConvID: "room:1", ManifestRev: 1, UpdatedByDevice: "device-a", Title: "Room", FanoutMode: RoomFanoutDaemon, Members: []RoomMember{{HostID: "host_one", SessionReplyID: "alpha", Label: "Alpha"}}, HopBudget: 12}
}
func TestRoomManifestValidation(t *testing.T) {
	if err := roomTestManifest().Validate(); err != nil {
		t.Fatal(err)
	}
	cases := []func(*RoomManifest){
		func(m *RoomManifest) { m.ConvID = "bad id" }, func(m *RoomManifest) { m.ConvID = strings.Repeat("a", 129) },
		func(m *RoomManifest) { m.ManifestRev = 0 }, func(m *RoomManifest) { m.ManifestRev = 1 << 53 },
		func(m *RoomManifest) { m.UpdatedByDevice = "bad id" }, func(m *RoomManifest) { m.Title = strings.Repeat("a", 257) },
		func(m *RoomManifest) { m.Title = string([]byte{255}) }, func(m *RoomManifest) { m.FanoutMode = "other" },
		func(m *RoomManifest) { m.Members = nil }, func(m *RoomManifest) { m.Members = append(m.Members, m.Members[0]) },
		func(m *RoomManifest) { m.Members = make([]RoomMember, 65) }, func(m *RoomManifest) { m.Members[0].HostID = "bad" },
		func(m *RoomManifest) { m.Members[0].SessionReplyID = "bad id" }, func(m *RoomManifest) { m.Members[0].Label = "" },
		func(m *RoomManifest) { m.Members[0].Label = strings.Repeat("a", 129) }, func(m *RoomManifest) { m.HopBudget = -1 }, func(m *RoomManifest) { m.HopBudget = 10001 },
	}
	for i, f := range cases {
		m := roomTestManifest()
		f(&m)
		if m.Validate() == nil {
			t.Fatalf("case %d accepted", i)
		}
	}
	m := roomTestManifest()
	m.ManifestRev = 1<<53 - 1
	m.HopBudget = 10000
	m.Title = strings.Repeat("a", 256)
	if m.Validate() != nil {
		t.Fatal("valid boundaries rejected")
	}
	m.HopBudget = 0
	m.FanoutMode = RoomFanoutPWA
	if m.Validate() != nil {
		t.Fatal("unlimited pwa")
	}
}
func TestRoomManifestOrder(t *testing.T) {
	a := roomTestManifest()
	b := a
	if RoomManifestNewer(a, b) {
		t.Fatal("equality")
	}
	b.UpdatedByDevice = "device-b"
	if !RoomManifestNewer(b, a) || RoomManifestNewer(a, b) {
		t.Fatal("tie break")
	}
	a.ManifestRev++
	if !RoomManifestNewer(a, b) || RoomManifestNewer(b, a) {
		t.Fatal("revision")
	}
}
func roomTestPayloads() []MeshPayload {
	m := roomTestManifest()
	base := MeshPayload{V: 1, SentAt: "2026-12-07T00:00:00Z"}
	out := []MeshPayload{}
	for _, kind := range []string{"host_capabilities", "room_manifest", "room_event", "room_control"} {
		p := base
		p.Kind = kind
		switch kind {
		case "host_capabilities":
			p.Features = []string{}
		case "room_manifest":
			p.Manifest = &m
		case "room_event":
			p.RoomEvent = &RoomEvent{OriginEventID: "event:1", ConvID: m.ConvID, FromSession: "alpha", FromLabel: "Alpha", Text: "hello", Hop: 1, Manifest: m}
		case "room_control":
			p.Control = &RoomControl{ConvID: m.ConvID, Action: "resume", ControlID: "control:1", Manifest: m}
		}
		out = append(out, p)
	}
	return out
}
func TestRoomMeshRoundTripAndStrictManifest(t *testing.T) {
	for _, p := range roomTestPayloads() {
		raw, err := EncodeMeshPayload(p)
		if err != nil {
			t.Fatal(err)
		}
		got, disp, err := DecodeMeshPayload(raw)
		if err != nil || disp != MeshDecoded || !reflect.DeepEqual(got, p) {
			t.Fatalf("%s: %v", p.Kind, err)
		}
		if p.Kind == "host_capabilities" {
			continue
		}
		for _, pair := range [][2]string{
			{`"paused":false`, `"paused":null`},
			{`"paused":false`, `"paused":false,"extra":0`},
			{`"paused":false`, `"paused":false,"paused":false`},
			{`,"paused":false`, ""},
			{`"muted":false`, `"muted":null`},
			{`"muted":false`, `"muted":false,"extra":0`},
			{`"muted":false`, `"muted":false,"muted":false`},
			{`,"muted":false`, ""},
		} {
			bad := strings.Replace(string(raw), pair[0], pair[1], 1)
			if bad == string(raw) {
				t.Fatalf("mutation absent: %s", pair[0])
			}
			if _, _, err := DecodeMeshPayload([]byte(bad)); err == nil {
				t.Fatalf("%s accepted %s", p.Kind, bad)
			}
		}
	}
	p := meshTestMailPayload()
	raw, _ := EncodeMeshPayload(p)
	raw = []byte(strings.Replace(string(raw), `"hops":0`, `"hops":0,"extra":0`, 1))
	if _, _, err := DecodeMeshPayload(raw); err == nil {
		t.Fatal("mail unknown")
	}
	if _, d, err := DecodeMeshPayload([]byte(`{"v":1,"kind":"future_room","sent_at":"2026-12-07T00:00:00Z","future":1}`)); err != nil || d != MeshIgnore {
		t.Fatal(d, err)
	}
}
func TestRoomDeviceEnvelopes(t *testing.T) {
	for _, features := range []string{`[]`, `["room_sync"]`} {
		if _, err := ParseDeviceCapabilities([]byte(`{"v":1,"type":"device_capabilities","features":` + features + `}`)); err != nil {
			t.Fatal(err)
		}
	}
	for _, features := range []string{`null`, `["BAD"]`, `["room_sync","room_sync"]`, `[""]`} {
		_, err := ParseDeviceCapabilities([]byte(`{"v":1,"type":"device_capabilities","features":` + features + `}`))
		var typed *Error
		if !errors.As(err, &typed) || typed.Code != InvalidRequest {
			t.Fatal("expected typed error", err)
		}
	}
	m := roomTestManifest()
	raw, _ := json.Marshal(RoomManifestUpsertEnvelope{V: 1, Type: "room_manifest_upsert", Manifest: m, TS: "2026-12-07T00:00:00Z"})
	if _, err := ParseRoomManifestUpsert(raw); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"pause", "resume", "reset_hops"} {
		for _, with := range []bool{false, true} {
			e := RoomControlEnvelope{V: 1, Type: "room_control", ConvID: m.ConvID, Action: action, ControlID: "control", TS: "2026-12-07T00:00:00Z"}
			m.Paused = action == "pause"
			if with {
				e.Manifest = &m
			}
			raw, _ := json.Marshal(e)
			_, err := ParseRoomControlEnvelope(raw)
			want := with != (action == "reset_hops")
			if (err == nil) != want {
				t.Fatalf("%s manifest=%v: %v", action, with, err)
			}
			if with && action != "reset_hops" {
				m.Paused = !m.Paused
				raw, _ = json.Marshal(e)
				if _, err := ParseRoomControlEnvelope(raw); err == nil {
					t.Fatal("paused mismatch")
				}
			}
		}
	}
}
func TestRoomHostEnvelopeShape(t *testing.T) {
	raw, err := MarshalRoomSyncEvent(RoomSyncEventEnvelope{})
	if err != nil {
		t.Fatal(err)
	}
	if !meshRequired(raw, "v", "type", "event_id", "origin_event_id", "conv_id", "display_only", "role", "origin_host_id", "session_reply_id", "sender_label", "text", "hop", "manifest_rev", "forwarding_stopped", "stop_reason", "skipped_hosts", "ts") {
		t.Fatal(string(raw))
	}
	var obj map[string]any
	json.Unmarshal(raw, &obj)
	if obj["display_only"] != true {
		t.Fatal(obj)
	}
	raw, _ = MarshalRoomSyncManifest(RoomSyncManifestEnvelope{Manifest: roomTestManifest()})
	if !meshRequired(raw, "v", "type", "event_id", "manifest", "ts") {
		t.Fatal(string(raw))
	}
	raw, _ = json.Marshal(RoomDirectorySnapshotEnvelope{})
	if !strings.Contains(string(raw), `"daemon_room_fanout":false`) {
		t.Fatal(string(raw))
	}
	raw, _ = json.Marshal(RoomDirectoryDeltaEnvelope{})
	if strings.Contains(string(raw), "daemon_room_fanout") {
		t.Fatal(string(raw))
	}
}

func TestRoomHopResetMetadataKeepsLegacyEnvelopeShape(t *testing.T) {
	f := newRoomFanoutFixture(t)
	st := roomState{Manifest: roomTestManifest(), ResetEventID: "reset-one"}
	rows, err := f.s.roomEventSync(st, RoomSyncEventEnvelope{
		OriginEventID: "origin-one", Role: "agent", SessionReplyID: "alpha",
		SenderLabel: "Alpha", Text: "stop", Hop: 13, ForwardingStopped: true, StopReason: RoomStopHopLimit,
	}, "")
	if err != nil || len(rows) == 0 {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rows[0].PayloadJSON, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) != 17 {
		t.Fatalf("legacy event shape changed: %s", rows[0].PayloadJSON)
	}
	var env RoomSyncEventEnvelope
	if err := json.Unmarshal(rows[0].PayloadJSON, &env); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(env.EventID, ":hop-reset:WzAsInJlc2V0LW9uZSIsIiJd") {
		t.Fatalf("missing causal reset: %s", env.EventID)
	}
	if rows[0].EventID != NormalizeWireEnvelopeID("room-sync:origin-one") {
		t.Fatal("transport ID changed")
	}
}

func TestRoomResetSyncNotifiesClientsWithCausalToken(t *testing.T) {
	f := newRoomFanoutFixture(t)
	st := roomState{Manifest: roomTestManifest(), ResetEventID: "reset-one"}
	rows, err := f.s.roomResetSync(st)
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	for _, row := range rows {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(row.PayloadJSON, &raw); err != nil {
			t.Fatal(err)
		}
		if len(raw) != 5 {
			t.Fatalf("legacy manifest shape changed: %s", row.PayloadJSON)
		}
		var env RoomSyncManifestEnvelope
		if err := json.Unmarshal(row.PayloadJSON, &env); err != nil {
			t.Fatal(err)
		}
		if env.EventID != row.EventID+":hop-reset:WzAsInJlc2V0LW9uZSIsIiJd" {
			t.Fatalf("reset metadata: %+v", env)
		}
	}
}

func TestRoomManifestHydratesCurrentResetGeneration(t *testing.T) {
	f := newRoomFanoutFixture(t)
	st := roomState{Manifest: roomTestManifest(), ResetEventID: "R7", ResetSeq: 7}
	f.s.mu.Lock()
	f.s.rooms.manifests[st.Manifest.ConvID] = st
	rows, err := f.s.roomManifestSync(st.Manifest, f.s.roomOwnerSlots(), "")
	f.s.mu.Unlock()
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
	var env RoomSyncManifestEnvelope
	if err := json.Unmarshal(rows[0].PayloadJSON, &env); err != nil {
		t.Fatal(err)
	}
	if env.EventID != rows[0].EventID+":hop-reset:WzcsIlI3IiwiIl0" {
		t.Fatalf("joining client did not learn current generation: %s", env.EventID)
	}
}

func TestOrderedRoomResetControlCannotRegress(t *testing.T) {
	st := roomState{ResetSeq: 2, ResetEventID: "R2:rs:2"}
	if roomResetNewer(st, "R1:rs:1") || roomResetNewer(st, "R1:rs:2") {
		t.Fatal("older or losing concurrent reset advanced generation")
	}
	if !roomResetNewer(st, "R3:rs:3") || !roomResetNewer(st, "R3:rs:2") {
		t.Fatal("newer or winning concurrent reset rejected")
	}
	if nextRoomResetSeq(2, "legacy-reset") != 3 {
		t.Fatal("legacy reset must still advance generation")
	}
}
