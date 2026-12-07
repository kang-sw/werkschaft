package wsremote

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"
	"unicode/utf8"
)

// Frozen pre-room kind dispatch from e61093e72^; keep the unknown-kind path
// exercised with real room payloads, rather than emulating a future kind.
func decodePreRoomMeshPayload(wire []byte) (MeshPayload, MeshDecodeDisposition, error) {
	bad := func() (MeshPayload, MeshDecodeDisposition, error) { return MeshPayload{}, MeshDecoded, errMeshPayload }
	if !utf8.Valid(wire) || !meshPairedJSONEscapes(wire) {
		return bad()
	}
	d := json.NewDecoder(bytes.NewReader(wire))
	d.UseNumber()
	if meshJSONValue(d) != nil {
		return bad()
	}
	if _, err := d.Token(); err != io.EOF {
		return bad()
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(wire, &raw) != nil || raw == nil {
		return bad()
	}
	var header struct {
		V      int    `json:"v"`
		Kind   string `json:"kind"`
		SentAt string `json:"sent_at"`
	}
	if json.Unmarshal(wire, &header) != nil || header.V != 1 || header.Kind == "" || !meshUTC(header.SentAt) {
		return bad()
	}
	names := []string{"v", "kind", "sent_at"}
	var nested string
	var members []string
	switch header.Kind {
	case "directory_snapshot":
		names = append(names, "entries")
	case "directory_delta":
		names = append(names, "upsert", "remove")
	case "mail":
		nested = "mail"
		members = []string{"mail_id", "from_session", "from_label", "to_session", "text", "hops"}
	case "receipt":
		nested = "receipt"
		members = []string{"mail_id", "status", "reason"}
	case "roster_head":
		nested = "head"
		members = []string{"seq", "hash"}
	case "breaker":
		nested = "breaker"
		members = []string{"from_session", "to_session", "until"}
	default:
		return MeshPayload{V: header.V, Kind: header.Kind, SentAt: header.SentAt}, MeshIgnore, nil
	}
	if nested != "" {
		names = append(names, nested)
		if !meshRequired(raw[nested], members...) {
			return bad()
		}
	}
	if !meshRequired(wire, names...) {
		return bad()
	}
	var p MeshPayload
	d = json.NewDecoder(bytes.NewReader(wire))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || p.Validate() != nil {
		return bad()
	}
	return p, MeshDecoded, nil
}

func TestRoomMeshPreRoomPeerIgnoresAdditionsAndStillDecodesMail(t *testing.T) {
	m := RoomManifest{ConvID: "legacy-room", ManifestRev: 1, UpdatedByDevice: "owner-slot", Title: "room",
		FanoutMode: RoomFanoutDaemon, HopBudget: 12, Members: []RoomMember{
			{HostID: "host-alpha", SessionReplyID: "alpha", Label: "Alpha"},
			{HostID: "host-beta", SessionReplyID: "beta", Label: "Beta"}}}
	event := RoomEvent{OriginEventID: "0123456789abcdef0123456789abcdef", ConvID: m.ConvID, FromSession: "alpha",
		FromLabel: "Alpha", Text: "room reply", Hop: 1, Manifest: m}
	control := RoomControl{ConvID: m.ConvID, Action: "reset_hops", ControlID: "reset-room", Manifest: m}
	payloads := []MeshPayload{
		{Kind: "room_manifest", Manifest: &m},
		{Kind: "room_event", RoomEvent: &event},
		{Kind: "room_control", Control: &control},
		{Kind: "host_capabilities", Features: []string{"daemon_room_fanout"}},
	}
	for _, p := range payloads {
		p.V, p.SentAt = 1, stamp(testTime)
		wire, err := EncodeMeshPayload(p)
		if err != nil {
			t.Fatal(err)
		}
		decoded, disposition, err := decodePreRoomMeshPayload(wire)
		if err != nil || disposition != MeshIgnore || decoded.Kind != p.Kind {
			t.Fatalf("old peer %s: %v %v", p.Kind, disposition, err)
		}
		// A room kind neither poisons the next frame nor changes mail decoding.
		mail := MeshPayload{V: 1, Kind: "mail", SentAt: p.SentAt, Mail: &MeshMail{
			MailID: event.OriginEventID, FromSession: "alpha", FromLabel: "Alpha", ToSession: "beta", Text: "ordinary mail"}}
		wire, err = EncodeMeshPayload(mail)
		if err != nil {
			t.Fatal(err)
		}
		got, disposition, err := decodePreRoomMeshPayload(wire)
		if err != nil || disposition != MeshDecoded || got.Mail == nil || got.Mail.Text != "ordinary mail" {
			t.Fatalf("mail after %s: %+v %v", p.Kind, got, err)
		}
	}
}
