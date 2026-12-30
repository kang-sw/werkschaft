package wsagent

import (
	"encoding/json"
	"reflect"
	"strings"
)

// Frozen relevant-member codec from v0.57.2, commit
// d39976a33668e991a5c44b11cffdd23342cb6929 (captured with git show).
// Source paths below are relative to agents-plugin-tool/internal/wsagent/.
// record.go:107,242-252,382,405,456,460 supplies the exact field tags.
// record_codec.go:15-17,83-96 supplies clearHolderIdle/resetHolder/heldNativeAuto.
// UnmarshalJSON copies :100-109,124-150,154-155,159-160; MarshalJSON copies
// :164-165,171-185,189-190, specializing the nil-journal condition at :172.
// Record's type name and the reserved-body constant name are renamed.
// unanswered_record.go:10 supplies the frozen reserved prefix.
//
// This fixture covers the release's top-level unknown-member codec and holder
// lifecycle, not its journal, legacy parent-report migration, or board/staged
// input codecs. Those inputs are absent in these tests. Other Record members
// pass through unchanged; only the declared release-known members are mutated.
// WorkerTurn is opaque (always nil here); its exact tag and nil reset remain.
// No current Record codec or git command participates in the old writer.
type recordCodecV0572 struct {
	Lead               bool             `json:"lead,omitempty"`
	HolderID           string           `json:"holder_id,omitempty"`
	HostPID            int              `json:"host_pid,omitempty"`
	HolderSeq          uint64           `json:"holder_seq,omitempty"`
	HolderIdleSeq      uint64           `json:"holder_idle_seq,omitempty"`
	HolderIdleSends    uint64           `json:"holder_idle_sends,omitempty"`
	HolderNativeAutoID string           `json:"holder_native_auto_id,omitempty"`
	Sends              uint64           `json:"sends,omitempty"`
	TurnPromptSeq      uint64           `json:"turn_prompt_seq,omitempty"`
	WorkerTurn         *json.RawMessage `json:"worker_turn,omitempty"`
	unknown            map[string]json.RawMessage
}

const recordCodecV0572BodyPrefix = "unanswered_body_"

func (rec *recordCodecV0572) clearHolderIdle() {
	rec.HolderIdleSeq, rec.HolderIdleSends = 0, 0
}

func (rec *recordCodecV0572) resetHolder(id string, pid int) {
	rec.HolderID, rec.HostPID, rec.HolderSeq = id, pid, 0
	rec.HolderNativeAutoID = ""
	rec.TurnPromptSeq = 0
	rec.WorkerTurn = nil
	rec.clearHolderIdle()
}

// heldNativeAuto reports that the record's current holder runs a worker this
// daemon launched under native auto. An empty or stale HolderNativeAutoID
// (bound to another holder) never qualifies.
func (rec recordCodecV0572) heldNativeAuto() bool {
	return !rec.Lead && rec.HolderNativeAutoID != "" && rec.HolderNativeAutoID == rec.HolderID
}

// UnmarshalJSON keeps fields this daemon does not know without treating known
// optional fields as unknown when their next value is omitted.
func (rec *recordCodecV0572) UnmarshalJSON(data []byte) error {
	type plain recordCodecV0572
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil {
		return err
	}
	fields := reflect.TypeOf(decoded)
	for i := 0; i < fields.NumField(); i++ {
		field := fields.Field(i)
		if !field.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		// encoding/json accepts case-insensitive spellings of known names.
		for key := range members {
			if strings.EqualFold(key, name) {
				delete(members, key)
			}
		}
	}
	// The entire body namespace is reserved. An older writer can leave
	// orphaned bodies even when the journal is gone. Drop them on rewrite.
	for key := range members {
		if strings.HasPrefix(key, recordCodecV0572BodyPrefix) {
			delete(members, key)
		}
	}
	*rec = recordCodecV0572(decoded)
	rec.unknown = members
	return nil
}

// MarshalJSON overlays the current known fields without changing the retained
// unknown members (other copies of this recordCodecV0572 may still use them).
func (rec recordCodecV0572) MarshalJSON() ([]byte, error) {
	type plain recordCodecV0572
	raw, err := json.Marshal(plain(rec))
	if err != nil || len(rec.unknown) == 0 {
		return raw, err
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return nil, err
	}
	for key, value := range rec.unknown {
		// A failed startup migration must not replace the retained body with
		// the current status-only stamp on the next write.
		if _, known := members[key]; !known || key == "last_turn" {
			members[key] = value
		}
	}
	return json.Marshal(members)
}
