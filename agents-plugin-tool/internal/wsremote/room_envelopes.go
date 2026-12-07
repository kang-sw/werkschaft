package wsremote

import (
	"bytes"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wsattach"
	"io"
	"unicode/utf8"
)

type DeviceCapabilitiesEnvelope struct {
	V        int      `json:"v"`
	Type     string   `json:"type"`
	Features []string `json:"features"`
	TS       string   `json:"ts,omitempty"`
}
type RoomManifestUpsertEnvelope struct {
	V        int          `json:"v"`
	Type     string       `json:"type"`
	Manifest RoomManifest `json:"manifest"`
	TS       string       `json:"ts"`
}
type RoomControlEnvelope struct {
	V         int           `json:"v"`
	Type      string        `json:"type"`
	ConvID    string        `json:"conv_id"`
	Action    string        `json:"action"`
	ControlID string        `json:"control_id"`
	Manifest  *RoomManifest `json:"manifest,omitempty"`
	TS        string        `json:"ts"`
}
type RoomSyncManifestEnvelope struct {
	V        int          `json:"v"`
	Type     string       `json:"type"`
	EventID  string       `json:"event_id"`
	Manifest RoomManifest `json:"manifest"`
	TS       string       `json:"ts"`
}
type RoomSyncEventEnvelope struct {
	Attachments       []wsattach.Descriptor `json:"attachments,omitempty"`
	V                 int                   `json:"v"`
	Type              string                `json:"type"`
	EventID           string                `json:"event_id"`
	OriginEventID     string                `json:"origin_event_id"`
	ConvID            string                `json:"conv_id"`
	DisplayOnly       bool                  `json:"display_only"`
	Role              string                `json:"role"`
	OriginHostID      string                `json:"origin_host_id"`
	SessionReplyID    string                `json:"session_reply_id"`
	SenderLabel       string                `json:"sender_label"`
	Text              string                `json:"text"`
	Hop               int64                 `json:"hop"`
	ManifestRev       int64                 `json:"manifest_rev"`
	ForwardingStopped bool                  `json:"forwarding_stopped"`
	StopReason        string                `json:"stop_reason"`
	SkippedHosts      []string              `json:"skipped_hosts"`
	TS                string                `json:"ts"`
}

// Directory wrappers preserve the original envelope positional literal contracts.
type RoomDirectorySnapshotEnvelope struct {
	DirectorySnapshotEnvelope
	DaemonRoomFanout bool `json:"daemon_room_fanout"`
}
type RoomDirectoryDeltaEnvelope struct {
	DirectoryDeltaEnvelope
	DaemonRoomFanout *bool `json:"daemon_room_fanout,omitempty"`
}

func roomEnvelopeError() error { return refusal(InvalidRequest, "invalid room envelope") }
func parseRoomEnvelope(raw []byte, dst any, required []string, optional ...string) bool {
	if !utf8.Valid(raw) || !meshPairedJSONEscapes(raw) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if meshJSONValue(d) != nil {
		return false
	}
	if _, err := d.Token(); err != io.EOF {
		return false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return false
	}
	names := append([]string{}, required...)
	for _, k := range optional {
		if _, ok := obj[k]; ok {
			names = append(names, k)
		}
	}
	if !meshRequired(raw, names...) {
		return false
	}
	if m, ok := obj["manifest"]; ok && !roomManifestMembers(m) {
		return false
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(dst) == nil
}
func ParseDeviceCapabilities(raw []byte) (DeviceCapabilitiesEnvelope, error) {
	var e DeviceCapabilitiesEnvelope
	if !parseRoomEnvelope(raw, &e, []string{"v", "type", "features"}, "ts") || e.V != 1 || e.Type != "device_capabilities" || e.Features == nil || !validRoomFeatures(e.Features) || (e.TS != "" && !meshUTC(e.TS)) {
		return e, roomEnvelopeError()
	}
	return e, nil
}
func ParseRoomManifestUpsert(raw []byte) (RoomManifestUpsertEnvelope, error) {
	var e RoomManifestUpsertEnvelope
	if !parseRoomEnvelope(raw, &e, []string{"v", "type", "manifest", "ts"}) || e.V != 1 || e.Type != "room_manifest_upsert" || !meshUTC(e.TS) || e.Manifest.Validate() != nil {
		return e, roomEnvelopeError()
	}
	return e, nil
}
func ParseRoomControlEnvelope(raw []byte) (RoomControlEnvelope, error) {
	var e RoomControlEnvelope
	if !parseRoomEnvelope(raw, &e, []string{"v", "type", "conv_id", "action", "control_id", "ts"}, "manifest") || e.V != 1 || e.Type != "room_control" || !meshUTC(e.TS) || !roomIDPattern.MatchString(e.ConvID) || !roomIDPattern.MatchString(e.ControlID) || !roomAction(e.Action) {
		return e, roomEnvelopeError()
	}
	if e.Action == "reset_hops" {
		if e.Manifest != nil {
			return e, roomEnvelopeError()
		}
	} else {
		if e.Manifest == nil {
			return e, roomEnvelopeError()
		}
		if (RoomControl{ConvID: e.ConvID, Action: e.Action, ControlID: e.ControlID, Manifest: *e.Manifest}).Validate() != nil {
			return e, roomEnvelopeError()
		}
	}
	return e, nil
}

// Marshal helpers stamp the fixed protocol fields and keep empty arrays explicit.
func MarshalRoomSyncManifest(e RoomSyncManifestEnvelope) ([]byte, error) {
	e.V = 1
	e.Type = "room_sync_manifest"
	return json.Marshal(e)
}
func MarshalRoomSyncEvent(e RoomSyncEventEnvelope) ([]byte, error) {
	e.V = 1
	e.Type = "room_sync_event"
	e.DisplayOnly = true
	if e.SkippedHosts == nil {
		e.SkippedHosts = []string{}
	}
	return json.Marshal(e)
}
