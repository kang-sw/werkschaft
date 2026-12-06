package wsremoterelay

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func TestProtocolVectorsV2(t *testing.T) {
	runProtocolVectors(t, "testdata/protocol_vectors_v2.json", 2)
}

func (h *vectorHarness) serverConfig(store Store) Config {
	h.t.Helper()
	c := Config{HostToken: "host-secret", Store: store, Now: h.clock.Now}
	for key, value := range h.config {
		text := ""
		if value != nil {
			text = *value
		}
		switch key {
		case "host_token":
			c.HostToken = text
		case "account_bootstrap_token":
			c.AccountBootstrapToken = text
		default:
			h.t.Fatalf("unknown vector config %s", key)
		}
	}
	return c
}

func (h *vectorHarness) privateKey(name string) ed25519.PrivateKey {
	h.t.Helper()
	seed, err := hex.DecodeString(h.keys[name])
	if err != nil || len(seed) != ed25519.SeedSize {
		h.t.Fatalf("invalid or missing vector key %q", name)
	}
	return ed25519.NewKeyFromSeed(seed)
}

// Constructors return ordinary decoded JSON, so generated records and headers
// follow the same interpolation, subset matching and HTTP paths as literal data.
func (h *vectorHarness) vectorJSON(v any) any {
	h.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		h.t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(b, &decoded); err != nil {
		h.t.Fatal(err)
	}
	return decoded
}

func (h *vectorHarness) vectorRecord(v any) wsremoteaccount.Record {
	h.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		h.t.Fatal(err)
	}
	var r wsremoteaccount.Record
	if err := json.Unmarshal(b, &r); err != nil {
		h.t.Fatalf("record constructor: %v", err)
	}
	return r
}

// expand has already interpolated variables and expanded nested constructors.
func (h *vectorHarness) construct(v map[string]any) any {
	h.t.Helper()
	if len(v) != 1 {
		return v
	}
	for op, arg := range v {
		switch op {
		case "$ed25519_pub", "$x25519_pub", "$account_id", "$device_id":
			name, ok := arg.(string)
			if !ok {
				h.t.Fatalf("%s requires a key name", op)
			}
			private := h.privateKey(name)
			public := private.Public().(ed25519.PublicKey)
			switch op {
			case "$account_id":
				return wsremoteaccount.AccountID(public)
			case "$device_id":
				return wsremoteaccount.DeviceID(public)
			case "$x25519_pub":
				scalar, err := ecdh.X25519().NewPrivateKey(private.Seed())
				if err != nil {
					h.t.Fatal(err)
				}
				return base64.RawURLEncoding.EncodeToString(scalar.PublicKey().Bytes())
			default:
				return base64.RawURLEncoding.EncodeToString(public)
			}
		case "$sha256":
			text, ok := arg.(string)
			if !ok {
				h.t.Fatal("$sha256 requires text")
			}
			return wsremoteaccount.TokenHash(text)
		case "$record_id":
			if r, ok := arg.(map[string]any); ok && r["type"] == "mesh_pause" {
				id, err := wsremoteaccount.MeshPauseID(h.vectorMeshPause(arg))
				if err != nil {
					h.t.Fatal(err)
				}
				return id
			}
			id, err := wsremoteaccount.RecordID(h.vectorRecord(arg))
			if err != nil {
				h.t.Fatal(err)
			}
			return id
		case "$sign":
			spec, ok := arg.(map[string]any)
			if !ok {
				h.t.Fatal("$sign requires an object")
			}
			name, ok := spec["key"].(string)
			if !ok {
				h.t.Fatal("$sign requires key")
			}
			if r, ok := spec["record"].(map[string]any); ok && r["type"] == "mesh_pause" {
				signed, err := wsremoteaccount.SignMeshPause(h.privateKey(name), h.vectorMeshPause(r))
				if err != nil {
					h.t.Fatal(err)
				}
				return h.vectorJSON(signed)
			}
			signed, err := wsremoteaccount.Sign(h.privateKey(name), h.vectorRecord(spec["record"]))
			if err != nil {
				h.t.Fatal(err)
			}
			return h.vectorJSON(signed)
		case "$device_auth":
			spec, ok := arg.(map[string]any)
			if !ok {
				h.t.Fatal("$device_auth requires an object")
			}
			name, nameOK := spec["key"].(string)
			method, methodOK := spec["method"].(string)
			path, pathOK := spec["path"].(string)
			ts, tsOK := spec["ts"].(float64)
			nonce, nonceOK := spec["nonce"].(string)
			if !nameOK || !methodOK || !pathOK || !tsOK || !nonceOK || ts != float64(int64(ts)) {
				h.t.Fatal("invalid $device_auth arguments")
			}
			headers, err := wsremoteaccount.SignRequest(h.privateKey(name), method, path,
				wsremoteaccount.TokenHash(""), int64(ts), nonce)
			if err != nil {
				h.t.Fatal(err)
			}
			return h.vectorJSON(headers)
		default:
			if strings.HasPrefix(op, "$") {
				h.t.Fatal(fmt.Sprintf("unknown vector constructor %s", op))
			}
		}
	}
	return v
}

func (h *vectorHarness) vectorMeshPause(v any) wsremoteaccount.MeshPause {
	h.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		h.t.Fatal(err)
	}
	var p wsremoteaccount.MeshPause
	if err := json.Unmarshal(b, &p); err != nil {
		h.t.Fatal(err)
	}
	return p
}
