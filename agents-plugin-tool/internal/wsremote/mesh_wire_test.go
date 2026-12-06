package wsremote

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
	"github.com/kang-sw/devenv/internal/wsremoterelay"
)

func meshTestMailPayload() MeshPayload {
	return MeshPayload{V: 1, Kind: "mail", SentAt: "2026-12-06T00:00:00Z",
		Mail: &MeshMail{MailID: strings.Repeat("a", 32), FromSession: "alpha", FromLabel: "Alpha", ToSession: "bravo", Text: "hello", Hops: 0}}
}
func meshTestDirectory() []SessionDirectoryEntry {
	return []SessionDirectoryEntry{{SessionReplyID: "alpha", SessionLabel: "Alpha", BindingMode: RemoteBound}}
}
func TestMeshWireKindsRoundTrip(t *testing.T) {
	base := MeshPayload{V: 1, SentAt: "2026-12-06T00:00:00Z"}
	payloads := []MeshPayload{meshTestMailPayload()}
	p := base
	p.Kind = "directory_snapshot"
	p.Entries = meshTestDirectory()
	payloads = append(payloads, p)
	p = base
	p.Kind = "directory_snapshot"
	p.Entries = []SessionDirectoryEntry{}
	payloads = append(payloads, p)
	p = base
	p.Kind = "directory_delta"
	p.Upsert = meshTestDirectory()
	p.Remove = []string{"bravo"}
	payloads = append(payloads, p)
	p = base
	p.Kind = "directory_delta"
	p.Upsert = []SessionDirectoryEntry{}
	p.Remove = []string{}
	payloads = append(payloads, p)
	p = base
	p.Kind = "roster_head"
	p.Head = &account.Head{Seq: 1, Hash: strings.Repeat("a", 64)}
	payloads = append(payloads, p)
	p = base
	p.Kind = "breaker"
	p.Breaker = &MeshBreaker{"alpha", "bravo", "2026-12-06T00:10:00Z"}
	payloads = append(payloads, p)
	for _, status := range []string{"delivered", "consumed", "refused"} {
		reasons := []string{""}
		if status == "refused" {
			reasons = []string{"mesh_disabled", "not_remote_bound", "unknown_session", "session_unavailable", "loop_breaker"}
		}
		for _, reason := range reasons {
			p = base
			p.Kind = "receipt"
			p.Receipt = &MeshReceipt{strings.Repeat("b", 32), status, reason}
			payloads = append(payloads, p)
		}
	}
	for _, want := range payloads {
		b, err := EncodeMeshPayload(want)
		if err != nil {
			t.Fatal(err)
		}
		got, action, err := DecodeMeshPayload(b)
		if err != nil || action != MeshDecoded || !reflect.DeepEqual(want, got) {
			t.Fatalf("roundtrip failed for %s", want.Kind)
		}
	}
	p = meshTestMailPayload()
	p.Mail.Hops = math.MaxInt64
	p.Mail.FromLabel = strings.Repeat("é", 64)
	if _, err := EncodeMeshPayload(p); err != nil {
		t.Fatal("diagnostic hops or label boundary capped")
	}
}
func TestMeshWireStrictRefusals(t *testing.T) {
	b, err := EncodeMeshPayload(meshTestMailPayload())
	if err != nil {
		t.Fatal(err)
	}
	var valid map[string]json.RawMessage
	if err = json.Unmarshal(b, &valid); err != nil {
		t.Fatal(err)
	}
	var mail map[string]json.RawMessage
	if err = json.Unmarshal(valid["mail"], &mail); err != nil {
		t.Fatal(err)
	}
	reject := func(name string, wire []byte) {
		t.Helper()
		if _, _, err := DecodeMeshPayload(wire); err == nil {
			t.Fatalf("accepted %s", name)
		}
	}
	for _, field := range []string{"v", "kind", "sent_at", "mail"} {
		for _, mode := range []string{"missing", "null"} {
			var m map[string]json.RawMessage
			_ = json.Unmarshal(b, &m)
			if mode == "missing" {
				delete(m, field)
			} else {
				m[field] = json.RawMessage("null")
			}
			wire, _ := json.Marshal(m)
			reject(mode+" "+field, wire)
		}
	}
	for field := range mail {
		for _, mode := range []string{"missing", "null"} {
			var m map[string]json.RawMessage
			_ = json.Unmarshal(valid["mail"], &m)
			if mode == "missing" {
				delete(m, field)
			} else {
				m[field] = json.RawMessage("null")
			}
			nested, _ := json.Marshal(m)
			m = map[string]json.RawMessage{}
			_ = json.Unmarshal(b, &m)
			m["mail"] = nested
			wire, _ := json.Marshal(m)
			reject(mode+" mail."+field, wire)
		}
	}
	for _, mutation := range []struct{ old, next string }{
		{`"v":1`, `"v":2`}, {`"v":1`, `"v":1.0`},
		{`"hops":0`, `"hops":-1`}, {`"hops":0`, `"hops":0.5`},
		{`"hops":0`, `"hops":1e0`}, {`"hops":0`, `"hops":9223372036854775808`},
		{`"from_label":"Alpha"`, `"from_label":""`},
		{`"from_label":"Alpha"`, `"from_label":"\ud800"`},
		{`"from_label":"Alpha"`, `"from_label":"\udc00"`},
		{`"from_label":"Alpha"`, `"from_label":"` + strings.Repeat("é", 65) + `"`},
		{`"from_session":"alpha"`, `"from_session":"id:alpha"`},
		{`"to_session":"bravo"`, `"to_session":"UPPER"`},
		{strings.Repeat("a", 32), strings.Repeat("A", 32)},
		{"2026-12-06T00:00:00Z", "2026-12-06T00:00:00+00:00"},
		{`"hops":0`, `"hops":0,"hops":1`},
		{`"hops":0`, `"hops":0,"unknown":1`},
		{`"v":1`, `"v":1,"extra":true`},
		{`"v":1`, `"v":1,"v":1`},
		{`"text":"hello"`, `"text":42`},
	} {
		wire := strings.Replace(string(b), mutation.old, mutation.next, 1)
		if wire == string(b) {
			t.Fatal("mutation did not apply")
		}
		reject(mutation.next, []byte(wire))
	}
	reject("trailing", append(append([]byte(nil), b...), []byte("{}")...))
	reject("invalid utf8", []byte(strings.Replace(string(b), "Alpha", string([]byte{0xff}), 1)))
	for _, p := range []MeshPayload{
		{V: 1, Kind: "directory_snapshot", SentAt: "2026-12-06T00:00:00Z", Entries: []SessionDirectoryEntry{{SessionReplyID: "alpha", BindingMode: RemoteBound}, {SessionReplyID: "alpha", BindingMode: RemoteBound}}},
		{V: 1, Kind: "directory_snapshot", SentAt: "2026-12-06T00:00:00Z", Entries: []SessionDirectoryEntry{{SessionReplyID: "alpha"}}},
		{V: 1, Kind: "directory_delta", SentAt: "2026-12-06T00:00:00Z", Upsert: meshTestDirectory(), Remove: []string{"alpha"}},
		{V: 1, Kind: "directory_delta", SentAt: "2026-12-06T00:00:00Z", Upsert: []SessionDirectoryEntry{}, Remove: []string{"alpha", "alpha"}},
	} {
		if _, err := EncodeMeshPayload(p); err == nil {
			t.Fatal("invalid directory encoded")
		}
	}
}
func TestMeshWireReceiptsAndBreakerValidation(t *testing.T) {
	for _, r := range []MeshReceipt{
		{strings.Repeat("a", 32), "unknown", ""},
		{strings.Repeat("a", 32), "refused", ""},
		{strings.Repeat("a", 32), "refused", "peer_unavailable"},
		{strings.Repeat("a", 32), "delivered", "loop_breaker"},
		{strings.Repeat("a", 32), "consumed", "mesh_disabled"},
		{"bad", "delivered", ""},
	} {
		p := MeshPayload{V: 1, Kind: "receipt", SentAt: "2026-12-06T00:00:00Z", Receipt: &r}
		if _, err := EncodeMeshPayload(p); err == nil {
			t.Fatal("invalid receipt encoded")
		}
	}
	p := MeshPayload{V: 1, Kind: "breaker", SentAt: "2026-12-06T00:00:00Z", Breaker: &MeshBreaker{"alpha", "bravo", "bad"}}
	if p.Validate() == nil {
		t.Fatal("invalid breaker time")
	}
	p.Breaker.Until = "2026-12-06T00:00:00Z"
	p.Breaker.FromSession = "id:alpha"
	if p.Validate() == nil {
		t.Fatal("invalid breaker session")
	}
	p = meshTestMailPayload()
	p.Receipt = &MeshReceipt{strings.Repeat("a", 32), "delivered", ""}
	if p.Validate() == nil {
		t.Fatal("multiple union members")
	}
}
func TestMeshWireUnknownKindAndLimit(t *testing.T) {
	wire := []byte(`{"v":1,"kind":"future","sent_at":"2026-12-06T00:00:00Z","future":{"new":null}}`)
	p, action, err := DecodeMeshPayload(wire)
	if err != nil || action != MeshIgnore || p.Kind != "future" {
		t.Fatal("unknown kind not ignored")
	}
	if _, err = EncodeMeshPayload(p); err == nil {
		t.Fatal("unknown kind encoded")
	}
	if MeshCiphertextLimit != wsremoterelay.DefaultMaxEnvelopeBytes {
		t.Fatal("mesh relay limit drift")
	}
	// 49,152 raw wire bytes produce exactly 65,536 unpadded base64url bytes.
	max := 49152 - 40
	if !MeshSealedPayloadFits(max) || MeshSealedPayloadFits(max+1) ||
		MeshSealedPayloadFits(-1) || MeshSealedPayloadFits(math.MaxInt) {
		t.Fatal("sealed size boundary")
	}
	key := make([]byte, 32)
	nonce := make([]byte, 24)
	sealed, err := sealWire(key, nonce, make([]byte, max), nil)
	if err != nil || len(sealed) != MeshCiphertextLimit {
		t.Fatal("size helper disagrees with encryption")
	}
	if _, err = sealWire(key, nonce, make([]byte, max+1), nil); err == nil {
		t.Fatal("oversize encrypted")
	}
	seen := map[string]bool{}
	for i := 0; i < 32; i++ {
		id, err := NewMeshMailID()
		if err != nil || !meshAccountPattern.MatchString(id) || seen[id] {
			t.Fatal("invalid random mail ID")
		}
		seen[id] = true
	}
}
