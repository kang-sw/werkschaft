package wsremote

import (
	"encoding/json"
	"regexp"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

const (
	RoomClientID            = "ws-room"
	RoomFanoutPWA           = "pwa"
	RoomFanoutDaemon        = "daemon"
	RoomStopPaused          = "paused"
	RoomStopHopLimit        = "hop_limit"
	RoomStopLoopBreaker     = "loop_breaker"
	RoomStopPeerUnsupported = "peer_unsupported"
	RoomStopMeshUnavailable = "mesh_unavailable"
)

var roomIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
var roomFeaturePattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

type RoomMember struct {
	HostID         string `json:"host_id"`
	SessionReplyID string `json:"session_reply_id"`
	Label          string `json:"label"`
	Muted          bool   `json:"muted"`
}
type RoomManifest struct {
	ConvID          string       `json:"conv_id"`
	ManifestRev     int64        `json:"manifest_rev"`
	UpdatedByDevice string       `json:"updated_by_device"`
	Title           string       `json:"title"`
	FanoutMode      string       `json:"fanout_mode"`
	Members         []RoomMember `json:"members"`
	HopBudget       int64        `json:"hop_budget"`
	Paused          bool         `json:"paused"`
}
type RoomAttachmentRecipient struct {
	HostID         string `json:"host_id"`
	SessionReplyID string `json:"session_reply_id"`
}

type RoomEvent struct {
	AttachmentRecipients []RoomAttachmentRecipient `json:"attachment_recipients,omitempty"`
	Attachments          []wsattach.Descriptor     `json:"attachments,omitempty"`
	OriginEventID        string                    `json:"origin_event_id"`
	ConvID               string                    `json:"conv_id"`
	FromSession          string                    `json:"from_session"`
	FromLabel            string                    `json:"from_label"`
	Text                 string                    `json:"text"`
	Hop                  int64                     `json:"hop"`
	ResetEventID         string                    `json:"reset_event_id"`
	Manifest             RoomManifest              `json:"manifest"`
}
type RoomControl struct {
	ConvID    string       `json:"conv_id"`
	Action    string       `json:"action"`
	ControlID string       `json:"control_id"`
	Manifest  RoomManifest `json:"manifest"`
}

func roomLabel(s string) bool { return len(s) >= 1 && len(s) <= 128 && utf8.ValidString(s) }
func validRoomFeatures(features []string) bool {
	if len(features) > 32 {
		return false
	}
	seen := map[string]bool{}
	for _, f := range features {
		if !roomFeaturePattern.MatchString(f) || seen[f] {
			return false
		}
		seen[f] = true
	}
	return true
}
func (m RoomManifest) Validate() error {
	if !roomIDPattern.MatchString(m.ConvID) || m.ManifestRev < 1 || m.ManifestRev > 1<<53-1 || !relayIDPattern.MatchString(m.UpdatedByDevice) || !utf8.ValidString(m.Title) || len(m.Title) > 256 || len(m.Members) < 1 || len(m.Members) > 64 || m.HopBudget < 0 || m.HopBudget > 10000 || (m.FanoutMode != RoomFanoutPWA && m.FanoutMode != RoomFanoutDaemon) {
		return errMeshPayload
	}
	seen := map[[2]string]bool{}
	for _, v := range m.Members {
		k := [2]string{v.HostID, v.SessionReplyID}
		if !meshHostPattern.MatchString(v.HostID) || !wsmailbox.IsValidReplyID(v.SessionReplyID) || !roomLabel(v.Label) || seen[k] {
			return errMeshPayload
		}
		seen[k] = true
	}
	return nil
}
func RoomManifestNewer(a, b RoomManifest) bool {
	return a.ManifestRev > b.ManifestRev || (a.ManifestRev == b.ManifestRev && a.UpdatedByDevice > b.UpdatedByDevice)
}
func (e RoomEvent) Validate() error {
	if !validOptionalAttachments(e.Attachments) || !e.validAttachmentRecipients() {
		return errMeshPayload
	}
	if !roomIDPattern.MatchString(e.OriginEventID) || !roomIDPattern.MatchString(e.ConvID) || !wsmailbox.IsValidReplyID(e.FromSession) || !roomLabel(e.FromLabel) || !utf8.ValidString(e.Text) || e.Hop < 1 || (e.ResetEventID != "" && !roomIDPattern.MatchString(e.ResetEventID)) || e.Manifest.ConvID != e.ConvID {
		return errMeshPayload
	}
	return e.Manifest.Validate()
}
func roomAction(action string) bool {
	return action == "pause" || action == "resume" || action == "reset_hops"
}
func (c RoomControl) Validate() error {
	if !roomIDPattern.MatchString(c.ConvID) || !roomIDPattern.MatchString(c.ControlID) || !roomAction(c.Action) || c.Manifest.ConvID != c.ConvID || (c.Action == "pause" && !c.Manifest.Paused) || (c.Action == "resume" && c.Manifest.Paused) {
		return errMeshPayload
	}
	return c.Manifest.Validate()
}

// Nested manifests obey the same exact-member rule as top-level payloads.
func roomManifestMembers(raw json.RawMessage) bool {
	if !meshRequired(raw, "conv_id", "manifest_rev", "updated_by_device", "title", "fanout_mode", "members", "hop_budget", "paused") {
		return false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return false
	}
	var members []json.RawMessage
	if json.Unmarshal(obj["members"], &members) != nil {
		return false
	}
	for _, m := range members {
		if !meshRequired(m, "host_id", "session_reply_id", "label", "muted") {
			return false
		}
	}
	return true
}
func roomNestedManifest(raw json.RawMessage) bool {
	var obj map[string]json.RawMessage
	return json.Unmarshal(raw, &obj) == nil && roomManifestMembers(obj["manifest"])
}
