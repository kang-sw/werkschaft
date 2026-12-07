package wsremote

import "encoding/json"

// Recheck capabilities at drain time too: an offline row can outlive a
// device downgrade. Its durable text already contains only placeholders.
func (b *Bridge) roomAttachmentPayload(row RoomSyncRow) ([]byte, error) {
	if row.Kind != "room_sync_event" {
		return row.PayloadJSON, nil
	}
	for _, slot := range b.AttachOwnerSlots() {
		if slot.DeviceID == row.DeviceID && slot.SlotID == row.SlotID {
			return row.PayloadJSON, nil
		}
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(row.PayloadJSON, &raw); err != nil {
		return nil, err
	}
	if _, ok := raw["attachments"]; !ok {
		return row.PayloadJSON, nil
	}
	delete(raw, "attachments")
	return json.Marshal(raw)
}

// Leave the immutable row pending while an old peer is connected. The peer
// must advertise attachments again before it may receive this extended shape.
func (e *MeshEngine) roomAttachmentBlocked(row MeshOutboxRow) bool {
	if row.Kind != "room_event" {
		return false
	}
	var raw struct {
		RoomEvent struct {
			Attachments []json.RawMessage `json:"attachments"`
		} `json:"room_event"`
	}
	return json.Unmarshal(row.PayloadJSON, &raw) != nil || len(raw.RoomEvent.Attachments) > 0 && !e.PeerHasFeature(row.PeerHostID, "attachments")
}
