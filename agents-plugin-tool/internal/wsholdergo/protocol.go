package wsholdergo

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"unicode/utf8"
)

type hello struct {
	Features        []string `json:"features,omitempty"`
	Hello           string   `json:"hello"`
	ProtocolVersion int      `json:"protocol_version"`
	Kind            string   `json:"kind"`
	ID              string   `json:"id"`
	BinaryHash      string   `json:"binary_hash"`
}
type request struct {
	Rows            int                    `json:"rows,omitempty"`
	Cols            int                    `json:"cols,omitempty"`
	RequestOnly     bool                   `json:"request_only,omitempty"`
	ShardSession    bool                   `json:"shard_session,omitempty"` // opt-in disposal/expiry evidence; feature-gated
	Text            string                 `json:"text,omitempty"`
	Op              string                 `json:"op"`
	RequestID       uint64                 `json:"request_id"`
	Authorization   string                 `json:"authorization,omitempty"`
	ProtocolVersion int                    `json:"protocol_version,omitempty"`
	ChildID         string                 `json:"child_id,omitempty"`
	AttachmentEpoch uint64                 `json:"attachment_epoch,omitempty"`
	FromSeq         uint64                 `json:"from_seq,omitempty"`
	Data            []byte                 `json:"data,omitempty"`
	EOF             bool                   `json:"eof,omitempty"`
	Signal          string                 `json:"signal,omitempty"`
	OrphanOnly      bool                   `json:"orphan_only,omitempty"` // attach only an unattached child; see Client.AttachOrphan
	Spec            *SpawnSpec             `json:"-"`
	ShardLaunch     *ShardLaunchOptions    `json:"-"`
	ShardDrain      *ShardDrainOptions     `json:"-"`
	ShardInventory  *ShardInventoryOptions `json:"-"`
	shardErr        error
	ListOptions
	ShutdownOptions
}

// Spawn fields live at the frame's top level. An explicit field implementation
// avoids child_id being shadowed by the embedded SpawnSpec during encoding.
func (r request) MarshalJSON() ([]byte, error) {
	type plain request
	b, err := json.Marshal(plain(r))
	if err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	if err = json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if r.Spec != nil {
		if err = mergeFlatJSON(m, r.Spec); err != nil {
			return nil, err
		}
	}
	if r.ShardLaunch != nil {
		if err = mergeFlatJSON(m, r.ShardLaunch); err != nil {
			return nil, err
		}
	}
	if r.ShardDrain != nil {
		if err = mergeFlatJSON(m, r.ShardDrain); err != nil {
			return nil, err
		}
	}
	if r.ShardInventory != nil {
		if err = mergeFlatJSON(m, r.ShardInventory); err != nil {
			return nil, err
		}
	}
	return json.Marshal(m)
}
func (r *request) UnmarshalJSON(b []byte) error {
	r.ShardLaunch = nil
	r.ShardDrain = nil
	r.ShardInventory = nil
	r.shardErr = nil
	type plain request
	if err := json.Unmarshal(b, (*plain)(r)); err != nil {
		return err
	}
	if r.Op == "spawn" {
		r.Spec = new(SpawnSpec)
		if err := json.Unmarshal(b, r.Spec); err != nil {
			return err
		}
		r.ChildID = r.Spec.ChildID
	}
	return decodeShardRequest(r, b)
}

type reply struct {
	RequestID   uint64          `json:"request_id"`
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result,omitempty"`
	Error       *Error          `json:"error,omitempty"`
	streamOrder uint64
}

func response(id uint64, v any, err error) reply {
	r := reply{RequestID: id, OK: err == nil}
	if err != nil {
		if e, ok := err.(*Error); ok {
			r.Error = e
		} else {
			r.Error = &Error{Code: "internal", Message: "holder operation failed"}
		}
	} else {
		r.Result, _ = json.Marshal(v)
	}
	return r
}

// readFrame consumes at most MaxFrameBytes, including the newline. ReadSlice
// returns fragments backed by its fixed buffer; a hostile peer cannot grow an
// unbounded decoder allocation. Invalid UTF-8 is rejected instead of repaired.
func readFrame(r *bufio.Reader, v any) error {
	var data []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(data)+len(part) > MaxFrameBytes {
			return refusal("frame_too_large", "encoded frame exceeds 1 MiB")
		}
		data = append(data, part...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return err
		}
		break
	}
	if !utf8.Valid(data) {
		return refusal("malformed", "frame is not UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(v); err != nil {
		return refusal("malformed", "invalid JSON frame")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return refusal("malformed", "multiple values in frame")
	}
	return nil
}
func encodeFrame(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(b)+1 > MaxFrameBytes {
		return nil, fmt.Errorf("encoded frame exceeds 1 MiB")
	}
	return append(b, '\n'), nil
}
func writeFull(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}
