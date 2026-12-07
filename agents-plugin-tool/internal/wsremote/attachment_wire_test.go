package wsremote

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsattach"
)

func attachmentWireDescriptor() wsattach.Descriptor {
	return wsattach.Descriptor{AttachID: strings.Repeat("a", 16), BlobID: strings.Repeat("b", 32),
		CEK: base64.RawURLEncoding.EncodeToString(make([]byte, 32)), Nonce: base64.RawURLEncoding.EncodeToString(make([]byte, 24)),
		SHA256: strings.Repeat("c", 64), Mime: "text/plain", Name: "note.txt", Kind: "file"}
}
func attachmentWirePayload() MeshPayload {
	return MeshPayload{V: 1, Kind: "attach_mail", SentAt: "2026-12-07T00:00:00Z", AttachMail: &MeshAttachMail{
		MailID: strings.Repeat("d", 32), FromSession: "alpha", FromLabel: "Alpha", ToSession: "beta", Text: "hi",
		TransferID: strings.Repeat("e", 32), Attachments: []wsattach.Descriptor{attachmentWireDescriptor()}}}
}
func TestAttachmentMeshWire(t *testing.T) {
	attach := attachmentWirePayload()
	room := roomTestPayloads()[2]
	room.RoomEvent.Attachments = attach.AttachMail.Attachments
	room.RoomEvent.AttachmentRecipients = []RoomAttachmentRecipient{{"host_one", "alpha"}}
	for _, p := range []MeshPayload{attach, room} {
		wire, err := EncodeMeshPayload(p)
		if err != nil {
			t.Fatal(err)
		}
		got, disp, err := DecodeMeshPayload(wire)
		if err != nil || disp != MeshDecoded || !reflect.DeepEqual(got, p) {
			t.Fatalf("roundtrip %s: %v", p.Kind, err)
		}
		var outer map[string]json.RawMessage
		json.Unmarshal(wire, &outer)
		var nested map[string]json.RawMessage
		json.Unmarshal(outer[p.Kind], &nested)
		reject := func(label string, obj map[string]json.RawMessage) {
			t.Helper()
			body, _ := json.Marshal(obj)
			changed := map[string]json.RawMessage{}
			for k, v := range outer {
				changed[k] = v
			}
			changed[p.Kind] = body
			bad, _ := json.Marshal(changed)
			if _, _, err := DecodeMeshPayload(bad); err == nil {
				t.Fatalf("%s accepted %s", p.Kind, label)
			}
		}
		for key := range nested {
			obj := map[string]json.RawMessage{}
			for k, v := range nested {
				obj[k] = v
			}
			delete(obj, key)
			reject("missing "+key, obj)
			obj[key] = json.RawMessage("null")
			reject("null "+key, obj)
		}
		for _, value := range []string{"null", "[]", "{}", "[null]"} {
			nested["attachments"] = json.RawMessage(value)
			reject("attachments "+value, nested)
		}
		descriptors, _ := json.Marshal([]wsattach.Descriptor{attachmentWireDescriptor()})
		nested["attachments"] = descriptors
		var list []map[string]json.RawMessage
		json.Unmarshal(descriptors, &list)
		for key := range list[0] {
			var fresh []map[string]json.RawMessage
			json.Unmarshal(descriptors, &fresh)
			delete(fresh[0], key)
			nested["attachments"], _ = json.Marshal(fresh)
			reject("descriptor missing "+key, nested)
			fresh[0][key] = json.RawMessage("null")
			nested["attachments"], _ = json.Marshal(fresh)
			reject("descriptor null "+key, nested)
		}
		list[0]["unknown"] = json.RawMessage("true")
		nested["attachments"], _ = json.Marshal(list)
		reject("unknown descriptor", nested)
		for _, bad := range []string{
			strings.Replace(string(descriptors), strings.Repeat("b", 32), "BAD", 1),
			strings.Replace(string(descriptors), `"size":0`, `"size":26214401`, 1),
			strings.Replace(string(descriptors), `"kind":"file"`, `"kind":"image"`, 1),
			"[" + string(descriptors[1:len(descriptors)-1]) + "," + string(descriptors[1:len(descriptors)-1]) + "]",
		} {
			nested["attachments"] = json.RawMessage(bad)
			reject("bad descriptor values", nested)
		}
		nested["attachments"] = descriptors
		nested["unknown"] = json.RawMessage("true")
		reject("unknown nested", nested)
	}
	for _, id := range []string{"", strings.Repeat("A", 32), strings.Repeat("a", 31), strings.Repeat("g", 32)} {
		p := attachmentWirePayload()
		p.AttachMail.TransferID = id
		if p.Validate() == nil {
			t.Fatalf("transfer id accepted %q", id)
		}
	}
	p := attachmentWirePayload()
	p.Mail = &MeshMail{}
	if p.Validate() == nil {
		t.Fatal("union accepted")
	}
	p = attachmentWirePayload()
	p.AttachMail.Attachments = append(p.AttachMail.Attachments, p.AttachMail.Attachments[0])
	if p.Validate() == nil {
		t.Fatal("duplicate descriptors accepted")
	}
}
func TestAttachmentMeshFrozenPeer(t *testing.T) {
	for _, p := range []MeshPayload{attachmentWirePayload(), {V: 1, Kind: "host_capabilities", SentAt: "2026-12-07T00:00:00Z", Features: []string{"attachments"}}} {
		wire, err := EncodeMeshPayload(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, disp, err := decodePreRoomMeshPayload(wire); err != nil || disp != MeshIgnore {
			t.Fatalf("legacy %s: %v %v", p.Kind, disp, err)
		}
		mail := MeshPayload{V: 1, Kind: "mail", SentAt: p.SentAt, Mail: &MeshMail{MailID: strings.Repeat("a", 32), FromSession: "alpha", FromLabel: "Alpha", ToSession: "beta", Text: "legacy"}}
		wire, err = EncodeMeshPayload(mail)
		if err != nil {
			t.Fatal(err)
		}
		old, disp, err := decodePreRoomMeshPayload(wire)
		if err != nil || disp != MeshDecoded || !reflect.DeepEqual(old, mail) {
			t.Fatalf("legacy mail: %v", err)
		}
	}
}

func TestAttachmentEnvelopeOmission(t *testing.T) {
	for _, env := range []any{MessageEnvelope{}, ReplyEnvelope{}, RoomSyncEventEnvelope{}, RoomEvent{}} {
		wire, err := json.Marshal(env)
		if err != nil || strings.Contains(string(wire), "attachments") {
			t.Fatalf("empty attachments emitted: %s %v", wire, err)
		}
	}
	for _, env := range []any{
		MessageEnvelope{Attachments: []wsattach.Descriptor{attachmentWireDescriptor()}},
		ReplyEnvelope{Attachments: []wsattach.Descriptor{attachmentWireDescriptor()}},
		RoomSyncEventEnvelope{Attachments: []wsattach.Descriptor{attachmentWireDescriptor()}},
	} {
		wire, err := json.Marshal(env)
		if err != nil || !strings.Contains(string(wire), "attachments") {
			t.Fatalf("attachments missing: %s %v", wire, err)
		}
	}
}
