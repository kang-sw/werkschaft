package wsremote

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
	"golang.org/x/crypto/chacha20poly1305"
)

// MeshCiphertextLimit mirrors the relay's default and is pinned against it in tests.
const MeshCiphertextLimit = 64 * 1024

type MeshDecodeDisposition uint8

const (
	MeshDecoded MeshDecodeDisposition = iota
	MeshIgnore
)

type MeshMail struct {
	MailID      string `json:"mail_id"`
	FromSession string `json:"from_session"`
	FromLabel   string `json:"from_label"`
	ToSession   string `json:"to_session"`
	Text        string `json:"text"`
	Hops        int64  `json:"hops"`
}
type MeshReceipt struct {
	MailID string `json:"mail_id"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}
type MeshBreaker struct {
	FromSession string `json:"from_session"`
	ToSession   string `json:"to_session"`
	Until       string `json:"until"`
}

// MeshPayload is a tagged union. Only the members named by Kind may be set.
// Browser directory_delta mesh_notice is a separate host-to-PWA envelope.
type MeshPayload struct {
	AttachMail *MeshAttachMail         `json:"attach_mail,omitempty"`
	Features   []string                `json:"features,omitempty"`
	Manifest   *RoomManifest           `json:"manifest,omitempty"`
	RoomEvent  *RoomEvent              `json:"room_event,omitempty"`
	Control    *RoomControl            `json:"control,omitempty"`
	V          int                     `json:"v"`
	Kind       string                  `json:"kind"`
	SentAt     string                  `json:"sent_at"`
	Entries    []SessionDirectoryEntry `json:"entries,omitempty"`
	Upsert     []SessionDirectoryEntry `json:"upsert,omitempty"`
	Remove     []string                `json:"remove,omitempty"`
	Mail       *MeshMail               `json:"mail,omitempty"`
	Receipt    *MeshReceipt            `json:"receipt,omitempty"`
	Head       *account.Head           `json:"head,omitempty"`
	Breaker    *MeshBreaker            `json:"breaker,omitempty"`
}

var errMeshPayload = errors.New("wsremote: invalid mesh payload")

func NewMeshMailID() (string, error) { return RandomEnvelopeID() }

// MeshSealedPayloadFits accounts for nonce, authentication tag and base64url.
func MeshSealedPayloadFits(plaintextBytes int) bool {
	overhead := chacha20poly1305.NonceSizeX + chacha20poly1305.Overhead
	return plaintextBytes >= 0 && plaintextBytes <= wsremoterelay.DefaultMaxEnvelopeBytes &&
		base64.RawURLEncoding.EncodedLen(plaintextBytes+overhead) <= MeshCiphertextLimit
}
func meshUTC(s string) bool {
	if !strings.HasSuffix(s, "Z") {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, s)
	return err == nil
}
func validMeshEntries(entries []SessionDirectoryEntry) bool {
	seen := map[string]bool{}
	for _, e := range entries {
		if !wsmailbox.IsValidReplyID(e.SessionReplyID) || e.BindingMode != RemoteBound || seen[e.SessionReplyID] {
			return false
		}
		seen[e.SessionReplyID] = true
	}
	return true
}
func (p MeshPayload) Validate() error {
	if p.V != 1 || !meshUTC(p.SentAt) {
		return errMeshPayload
	}
	groups := 0
	for _, set := range []bool{p.AttachMail != nil, p.Entries != nil, p.Upsert != nil || p.Remove != nil, p.Mail != nil, p.Receipt != nil, p.Head != nil, p.Breaker != nil, p.Features != nil, p.Manifest != nil, p.RoomEvent != nil, p.Control != nil} {
		if set {
			groups++
		}
	}
	if groups != 1 {
		return errMeshPayload
	}
	switch p.Kind {
	case "attach_mail":
		if p.AttachMail == nil || p.AttachMail.Validate() != nil {
			return errMeshPayload
		}
	case "host_capabilities":
		if p.Features == nil || !validRoomFeatures(p.Features) {
			return errMeshPayload
		}
	case "room_manifest":
		if p.Manifest == nil || p.Manifest.Validate() != nil {
			return errMeshPayload
		}
	case "room_event":
		if p.RoomEvent == nil || p.RoomEvent.Validate() != nil {
			return errMeshPayload
		}
	case "room_control":
		if p.Control == nil || p.Control.Validate() != nil {
			return errMeshPayload
		}
	case "directory_snapshot":
		if p.Entries == nil || !validMeshEntries(p.Entries) {
			return errMeshPayload
		}
	case "directory_delta":
		if p.Upsert == nil || p.Remove == nil || !validMeshEntries(p.Upsert) {
			return errMeshPayload
		}
		seen := map[string]bool{}
		for _, e := range p.Upsert {
			seen[e.SessionReplyID] = true
		}
		for _, id := range p.Remove {
			if !wsmailbox.IsValidReplyID(id) || seen[id] {
				return errMeshPayload
			}
			seen[id] = true
		}
	case "mail":
		m := p.Mail
		if m == nil || !meshAccountPattern.MatchString(m.MailID) || !wsmailbox.IsValidReplyID(m.FromSession) ||
			!wsmailbox.IsValidReplyID(m.ToSession) || len(m.FromLabel) < 1 || len(m.FromLabel) > 128 ||
			!utf8.ValidString(m.FromLabel) || !utf8.ValidString(m.Text) || m.Hops < 0 {
			return errMeshPayload
		}
	case "receipt":
		r := p.Receipt
		if r == nil || !meshAccountPattern.MatchString(r.MailID) {
			return errMeshPayload
		}
		switch r.Status {
		case "delivered", "consumed":
			if r.Reason != "" {
				return errMeshPayload
			}
		case "refused":
			switch r.Reason {
			case "mesh_disabled", "not_remote_bound", "unknown_session", "session_unavailable", "loop_breaker":
			default:
				return errMeshPayload
			}
		default:
			return errMeshPayload
		}
	case "roster_head":
		if p.Head == nil || !meshHashPattern.MatchString(p.Head.Hash) || p.Head.Seq > 1<<53-1 {
			return errMeshPayload
		}
	case "breaker":
		b := p.Breaker
		if b == nil || !wsmailbox.IsValidReplyID(b.FromSession) || !wsmailbox.IsValidReplyID(b.ToSession) || !meshUTC(b.Until) {
			return errMeshPayload
		}
	default:
		return errMeshPayload
	}
	return nil
}

func EncodeMeshPayload(p MeshPayload) ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	m := map[string]any{"v": p.V, "kind": p.Kind, "sent_at": p.SentAt}
	switch p.Kind {
	case "attach_mail":
		m["attach_mail"] = p.AttachMail
	case "host_capabilities":
		m["features"] = p.Features
	case "room_manifest":
		m["manifest"] = p.Manifest
	case "room_event":
		m["room_event"] = p.RoomEvent
	case "room_control":
		m["control"] = p.Control
	case "directory_snapshot":
		m["entries"] = p.Entries
	case "directory_delta":
		m["upsert"], m["remove"] = p.Upsert, p.Remove
	case "mail":
		m["mail"] = p.Mail
	case "receipt":
		m["receipt"] = p.Receipt
	case "roster_head":
		m["head"] = p.Head
	case "breaker":
		m["breaker"] = p.Breaker
	}
	return json.Marshal(m)
}

// meshJSONValue rejects duplicate object members at every depth. Ordinary JSON
// decoding otherwise silently accepts the last member, even with strict fields.
func meshJSONValue(d *json.Decoder) error {
	token, err := d.Token()
	if err != nil {
		return errMeshPayload
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[name] {
				return errMeshPayload
			}
			seen[name] = true
			if err = meshJSONValue(d); err != nil {
				return err
			}
		}
	case '[':
		for d.More() {
			if err = meshJSONValue(d); err != nil {
				return err
			}
		}
	default:
		return errMeshPayload
	}
	close, err := d.Token()
	if err != nil || (delim == '{' && close != json.Delim('}')) || (delim == '[' && close != json.Delim(']')) {
		return errMeshPayload
	}
	return nil
}

func meshRequired(raw json.RawMessage, names ...string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || len(m) != len(names) {
		return false
	}
	for _, name := range names {
		if len(m[name]) == 0 || bytes.Equal(bytes.TrimSpace(m[name]), []byte("null")) {
			return false
		}
	}
	return true
}

func DecodeMeshPayload(wire []byte) (MeshPayload, MeshDecodeDisposition, error) {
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
	case "attach_mail":
		nested = "attach_mail"
		members = []string{"mail_id", "from_session", "from_label", "to_session", "text", "hops", "transfer_id", "attachments"}
		if !attachMailMembers(raw[nested]) {
			return bad()
		}
	case "host_capabilities":
		names = append(names, "features")
	case "room_manifest":
		names = append(names, "manifest")
		if !roomManifestMembers(raw["manifest"]) {
			return bad()
		}
	case "room_event":
		nested = "room_event"
		members = roomEventWireMembers(raw[nested])
		if !roomNestedManifest(raw[nested]) {
			return bad()
		}
	case "room_control":
		nested = "control"
		members = []string{"conv_id", "action", "control_id", "manifest"}
		if !roomNestedManifest(raw[nested]) {
			return bad()
		}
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

func meshPairedJSONEscapes(body []byte) bool {
	inString := false
	for i := 0; i < len(body); i++ {
		if body[i] == '"' {
			inString = !inString
			continue
		}
		if !inString || body[i] != '\\' {
			continue
		}
		i++
		if i >= len(body) {
			return false
		}
		if body[i] != 'u' {
			continue
		}
		if i+4 >= len(body) {
			return false
		}
		n, err := strconv.ParseUint(string(body[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if n >= 0xdc00 && n <= 0xdfff {
			return false
		}
		if n < 0xd800 || n > 0xdbff {
			continue
		}
		if i+6 >= len(body) || body[i+1] != '\\' || body[i+2] != 'u' {
			return false
		}
		low, err := strconv.ParseUint(string(body[i+3:i+7]), 16, 16)
		if err != nil || low < 0xdc00 || low > 0xdfff {
			return false
		}
		i += 6
	}
	return true
}
