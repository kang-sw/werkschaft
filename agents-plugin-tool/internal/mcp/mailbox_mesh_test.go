package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsremote"
)

type mailboxMeshGate struct{ localErr error }

func (g *mailboxMeshGate) LocalAllowed(string) error { return g.localErr }
func (g *mailboxMeshGate) PeerAllowed(string) error  { return nil }
func (g *mailboxMeshGate) LoopCheck(wsremote.MeshEdge, string) wsremote.LoopVerdict {
	return wsremote.LoopVerdict{}
}
func (g *mailboxMeshGate) LoopRecord(wsremote.MeshEdge, string) {}

func TestMailboxMeshDiscoveryOptionalAndRemoteRelation(t *testing.T) {
	f := newProcessEnvRemoteMailboxFixture(t, wsremote.ManualPoll)
	gate := &mailboxMeshGate{}
	f.remote.SetMeshContext(wsremote.MeshContext{HostID: "host-local"})
	f.remote.SetMeshGate(gate)
	f.remote.SetMeshDirectory([]wsremote.MeshPeerSession{{HostID: "host-peer", HostLabel: "Peer", SessionID: "remote", SessionLabel: "matching local label"}})
	owner := wsmailbox.ReplyID(f.key)
	if err := f.remote.SetBinding(owner, wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	list := func(key string) map[string]json.RawMessage {
		t.Helper()
		raw := callToolWithKey(t, f.server, 10, key, "mailbox.lookup_peers", map[string]any{"scope": "worktree", "format": "json"})
		out := map[string]json.RawMessage{}
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatalf("list %s: %v", raw, err)
		}
		return out
	}
	views := []wsremote.MeshPeerView{}
	out := list(f.key)
	if err := json.Unmarshal(out["remote_mesh"], &views); err != nil || len(views) != 1 {
		t.Fatalf("views %s %v", out["remote_mesh"], err)
	}
	if _, ok := list(f.otherKey)["remote_mesh"]; ok {
		t.Fatal("unbound caller enumerated mesh")
	}
	gate.localErr = &wsremote.Error{Code: wsremote.MeshPaused, Detail: "agent mesh is paused for this account"}
	if _, ok := list(f.key)["remote_mesh"]; !ok {
		t.Fatal("pause hid eligible directory")
	}
	gate.localErr = &wsremote.Error{Code: wsremote.MeshDisabled, Detail: "agent mesh is disabled on this server"}
	if _, ok := list(f.key)["remote_mesh"]; ok {
		t.Fatal("OFF exposed directory")
	}
	gate.localErr = nil
	req := wsremote.MeshInbound{SrcHostID: "host-peer", SrcHostLabel: "Peer", MailID: strings.Repeat("a", 32),
		FromSession: "remote", FromLabel: "matching local label", ToSession: owner, Text: "mesh body"}
	admitted, err := f.remote.AdmitMesh(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := f.remote.ValidatePeer(owner, admitted.Handle)
	if err != nil || remotePeerRelation(peer) != "remote" {
		t.Fatalf("relation %s %v", remotePeerRelation(peer), err)
	}
	mail := NewLeadMailbox(f.dir).WithRemote(f.remote, f.remote)
	drained, err := mail.Drain(f.root, f.key, nil)
	if err != nil || len(drained) != 1 {
		t.Fatalf("drain %+v %v", drained, err)
	}
	if !strings.Contains(drained[0].Text, "\n[relation: remote]\n[remote-mesh: Peer / matching local label]\n") ||
		strings.Contains(drained[0].Text, "[relation: peer]") || strings.Contains(drained[0].Text, "[relation: remote-owner]") {
		t.Fatal(drained[0].Text)
	}
	out = list(f.key)
	correspondents := []mailboxCorrespondentOut{}
	if err := json.Unmarshal(out["correspondents"], &correspondents); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range correspondents {
		if c.Address == admitted.Handle {
			found = true
			if c.Relation != "remote" {
				t.Fatal(c)
			}
		}
	}
	if !found {
		t.Fatalf("mesh correspondent missing: %+v", correspondents)
	}
	// Wrap in a browser-only fake without MeshPeers to prove optional capability.
	f.server.remotePeers = &mailboxReadingRemoteHooks{PeerHooks: f.remote, store: f.store}
	if _, ok := list(f.key)["remote_mesh"]; ok {
		t.Fatal("non-mesh hooks advertised remote_mesh")
	}
}
func TestRemotePeerRelationMeshNeverInheritsAuthority(t *testing.T) {
	t.Parallel()

	for _, label := range []string{"parent", "child", "peer", "owner", "remote-room"} {
		if got := remotePeerRelation(wsremote.PeerRecord{ConvKind: wsremote.Mesh, RoomTitle: label}); got != "remote" {
			t.Fatalf("%q -> %q", label, got)
		}
	}
}
