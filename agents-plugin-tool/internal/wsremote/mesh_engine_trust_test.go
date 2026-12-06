package wsremote

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"testing"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func meshTrustFrame(t *testing.T, from, to *meshEngineFixture, private, payload []byte) meshFrame {
	t.Helper()
	src, dst := from.store.HostIdentity(), to.store.HostIdentity()
	accountID := from.store.accountState().AccountID
	key, err := DeriveMeshKey(private, dst.PublicKey, accountID, src.HostID, dst.HostID)
	if err != nil {
		t.Fatal(err)
	}
	id, err := RandomEnvelopeID()
	if err != nil {
		t.Fatal(err)
	}
	wire, err := SealMesh(key, accountID, src.HostID, dst.HostID, id, payload)
	if err != nil {
		t.Fatal(err)
	}
	// Prove each attack is a valid envelope under the advertised replacement
	// key; refusal must come from using the certified key, not malformed wire.
	if opened, err := OpenMesh(key, accountID, src.HostID, dst.HostID, id, wire); err != nil || !bytes.Equal(opened, payload) {
		t.Fatalf("attack fixture does not open: %v", err)
	}
	return meshFrame{Type: "envelope", SrcHost: src.HostID, EnvelopeID: id, Ciphertext: wire, Seq: 999}
}

func meshTrustMail(t *testing.T, from *meshEngineFixture, text string) []byte {
	t.Helper()
	id, err := NewMeshMailID()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(MeshPayload{V: 1, Kind: "mail", SentAt: stamp(from.now()), Mail: &MeshMail{
		MailID: id, FromSession: "session", FromLabel: "private session", ToSession: "session", Text: text,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestMeshEngineRejectsRelaySuppliedUnsignedKeys(t *testing.T) {
	a, b := newMeshEnginePair(t)
	quietMeshEngine(t, a)
	quietMeshEngine(t, b)
	attacker, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{73}, 32))
	if err != nil {
		t.Fatal(err)
	}
	unsigned := base64.RawURLEncoding.EncodeToString(attacker.PublicKey().Bytes())
	attack := meshTrustFrame(t, b, a, attacker.Bytes(), meshTrustMail(t, b, "forged relay mail"))
	wire, _ := json.Marshal(attack)
	var fields map[string]any
	if err := json.Unmarshal(wire, &fields); err != nil {
		t.Fatal(err)
	}
	fields["x25519_pub"], fields["public_key"] = unsigned, unsigned
	wire, _ = json.Marshal(fields)
	// This is the same JSON decoder used by the real socket reader.
	var decoded meshFrame
	if err := json.Unmarshal(wire, &decoded); err != nil {
		t.Fatal(err)
	}
	// Even an authenticated payload cannot replace its certified sender key.
	var payload map[string]any
	valid := meshTrustMail(t, b, "certified peer remains trusted")
	if err := json.Unmarshal(valid, &payload); err != nil {
		t.Fatal(err)
	}
	payload["x25519_pub"], payload["public_key"] = unsigned, unsigned
	raw, _ := json.Marshal(payload)
	certified := meshTrustFrame(t, b, a, b.store.HostIdentity().PrivateKey, raw)
	positive := meshTrustFrame(t, b, a, b.store.HostIdentity().PrivateKey, valid)
	if err := a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		e := a.bridge.Mesh()
		before := append([]byte(nil), e.peers[attack.SrcHost].key...)
		for _, frame := range []meshFrame{decoded, certified, decoded, positive} {
			if err := e.inbound(ctx, frame); err != nil {
				return err
			}
		}
		if !bytes.Equal(before, e.peers[attack.SrcHost].key) || !bytes.Equal(before, b.store.HostIdentity().PublicKey) {
			return fmt.Errorf("unsigned key replaced verified roster key")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	d := meshEngineDelivered(t, a)
	if !bytes.HasSuffix([]byte(d.Envelope.Content), []byte("certified peer remains trusted")) {
		t.Fatal(d)
	}
	if got := len(a.mailbox.CompletedDeliveries()); got != 1 {
		t.Fatalf("unsigned relay key admitted forged mail: %d deliveries", got)
	}
	rows := meshRows(t, a.mailbox)
	if len(rows) != 1 || meshPayload(t, rows[0]).Receipt.Status != "delivered" {
		t.Fatalf("untrusted frames generated outcomes: %+v", rows)
	}
}

func TestMeshEnginePauseEventDropsNextEnvelopeAndIgnoresStaleResume(t *testing.T) {
	a, b := newMeshEnginePair(t)
	quietMeshEngine(t, b)
	state := a.store.accountState()
	sign := func(seq uint64, paused bool) account.SignedMeshPause {
		t.Helper()
		p, err := account.SignMeshPause(state.ApproverPrivate, account.MeshPause{AccountID: state.AccountID, PauseSeq: seq, Paused: paused, Issuer: "cert:" + state.OwnCertID})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	pause, equal, older := sign(2, true), sign(2, false), sign(1, false)
	frame := meshTrustFrame(t, b, a, b.store.HostIdentity().PrivateKey, meshTrustMail(t, b, "late envelope must drop"))
	if err := a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		e := a.bridge.Mesh()
		if err := e.frame(ctx, meshFrame{Type: "mesh_paused", Pause: &pause}); err != nil {
			return err
		}
		// Stay within one actor event: neither the next loop iteration's
		// refresh nor a timer may be needed to close the delivery gate.
		before := a.store.Counters()
		for _, p := range []account.SignedMeshPause{equal, older} {
			if err := e.frame(ctx, meshFrame{Type: "mesh_resumed", Pause: &p}); err != nil {
				return err
			}
		}
		if before != a.store.Counters() {
			return fmt.Errorf("non-increasing signed pause changed durable state")
		}
		if err := e.LocalAllowed("session"); err == nil || !e.paused || e.pauseSeq != 2 {
			return fmt.Errorf("pause gate reopened: %v", err)
		}
		return e.frame(ctx, frame)
	}); err != nil {
		t.Fatal(err)
	}
	code(t, a.bridge.Mesh().LocalAllowed("session"), MeshPaused)
	if held, ok := a.store.HeldMeshPause(state.AccountID); !ok || !held.Record.Paused || held.Record.PauseSeq != 2 {
		t.Fatalf("stale resume replaced held pause: %+v", held)
	}
	if len(a.mailbox.CompletedDeliveries()) != 0 || len(meshRows(t, a.mailbox)) != 0 {
		t.Fatal("late paused envelope delivered or generated a receipt")
	}
	a.mailbox.mu.Lock()
	defer a.mailbox.mu.Unlock()
	if len(a.mailbox.mesh.admissions) != 0 || a.store.MeshCursors()[frame.SrcHost] != frame.Seq {
		t.Fatal("paused envelope not durably dropped and ACKed")
	}
}
