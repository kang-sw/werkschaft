package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

func TestMailboxMeshSendEligibilityRefusesBeforeAnyWrite(t *testing.T) {
	t.Parallel()
	for _, disabled := range []bool{false, true} {
		name, want := "unbound", "session_not_bound"
		if disabled {
			name, want = "disabled", "mesh_disabled"
		}
		t.Run(name, func(t *testing.T) {
			f := newRemoteMailboxFixture(t, wsremote.ManualPoll)
			gate := &mailboxMeshGate{}
			f.remote.SetMeshContext(wsremote.MeshContext{HostID: "host-local"})
			f.remote.SetMeshGate(gate)
			f.remote.SetMeshDirectory([]wsremote.MeshPeerSession{{HostID: "host-peer", HostLabel: "Peer", SessionID: "remote", SessionLabel: "Remote"}})
			owner := wsmailbox.ReplyID(f.key)
			if err := f.remote.SetBinding(owner, wsremote.RemoteBound); err != nil {
				t.Fatal(err)
			}
			handle := f.remote.MeshPeers(owner)[0].Address
			if disabled {
				gate.localErr = &wsremote.Error{Code: wsremote.MeshDisabled, Detail: "agent mesh is disabled on this server"}
			} else if err := f.remote.SetBinding(owner, wsremote.LocalOnly); err != nil {
				t.Fatal(err)
			}
			before, err := f.store.LoadReply()
			if err != nil {
				t.Fatal(err)
			}
			history, err := f.store.History(f.key)
			if err != nil {
				t.Fatal(err)
			}
			response := callToolWithKey(t, f.server, 10, f.key, "mailbox.send", map[string]any{"to": handle, "content": "must not write"})
			if !strings.Contains(response, want) {
				t.Fatalf("send refusal: %s", response)
			}
			after, err := f.store.LoadReply()
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatalf("refusal changed mailbox: %v", err)
			}
			afterHistory, err := f.store.History(f.key)
			if err != nil || !reflect.DeepEqual(history, afterHistory) {
				t.Fatalf("refusal changed history: %v", err)
			}
			out := map[string]json.RawMessage{}
			raw := callToolWithKey(t, f.server, 11, f.key, "mailbox.lookup_peers", map[string]any{"scope": "worktree", "format": "json"})
			if err := json.Unmarshal([]byte(raw), &out); err != nil {
				t.Fatal(err)
			}
			if _, ok := out["remote_mesh"]; ok {
				t.Fatalf("ineligible caller enumerated mesh: %s", raw)
			}
			// The sidecar holds an exclusive SQLite connection for its lifetime.
			// Release it before the independent on-disk no-write audit.
			if err := f.remote.Close(); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(f.dir, wsremote.DBName)))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, table := range []string{"remote_mesh_peers", "remote_mesh_dedupe", "remote_mesh_outbox", "remote_peers", "inbound_dedupe", "outbound_outbox"} {
				var n int
				if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil || n != 0 {
					t.Fatalf("refusal wrote %s: rows=%d err=%v", table, n, err)
				}
			}
		})
	}
}

func TestMailboxMeshMatchingLocalPeerLabelKeepsRemoteRelation(t *testing.T) {
	f := newProcessEnvRemoteMailboxFixture(t, wsremote.AutoWake)
	owner, localPeer := wsmailbox.ReplyID(f.key), wsmailbox.ReplyID(f.otherKey)
	const label = "same session label"
	labels := func(_ string, id string) string {
		if id == localPeer {
			return label
		}
		return ""
	}
	f.server.mailLabels = labels
	if got := f.server.mailLabel(f.root, localPeer); got != label {
		t.Fatalf("local peer label=%q", got)
	}
	f.remote.SetMeshContext(wsremote.MeshContext{HostID: "host-local"})
	f.remote.SetMeshGate(&mailboxMeshGate{})
	f.remote.SetMeshDirectory([]wsremote.MeshPeerSession{{HostID: "host-peer", HostLabel: "Peer", SessionID: "remote", SessionLabel: label}})
	if err := f.remote.SetBinding(owner, wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	// A real second local lead sends to the same recipient and resolves peer.
	raw := callToolWithKey(t, f.server, 10, f.otherKey, "mailbox.send", map[string]any{"to": "id:" + owner, "content": "local peer body"})
	if !strings.Contains(raw, "sent to") {
		t.Fatal(raw)
	}
	admitted, err := f.remote.AdmitMesh(context.Background(), wsremote.MeshInbound{
		SrcHostID: "host-peer", SrcHostLabel: "Peer", MailID: strings.Repeat("a", 32), FromSession: "remote",
		FromLabel: label, ToSession: owner, Text: "remote mesh body",
	})
	if err != nil {
		t.Fatal(err)
	}
	lead := NewLeadMailbox(f.dir).WithRemote(f.remote, f.remote).WithLabels(labels)
	mail, err := lead.Drain(f.root, f.key, func(string) string { return "peer" })
	if err != nil || len(mail) != 2 {
		t.Fatalf("local plus mesh mail: %+v %v", mail, err)
	}
	localSeen, meshSeen := false, false
	for _, m := range mail {
		if strings.Contains(m.Text, "local peer body") {
			localSeen = strings.Contains(m.Text, "[relation: peer]")
		}
		if strings.Contains(m.Text, "remote mesh body") {
			meshSeen = strings.Contains(m.Text, "[relation: remote]\n[remote-mesh: Peer / "+label+"]\n") &&
				!strings.Contains(m.Text, "[relation: peer]") && !strings.Contains(m.Text, "[relation: remote-owner]")
		}
	}
	if !localSeen || !meshSeen {
		t.Fatalf("matching labels confused relation: %+v", mail)
	}
	peer, err := f.remote.ValidatePeer(owner, admitted.Handle)
	if err != nil || remotePeerRelation(peer) != "remote" {
		t.Fatalf("mesh relation=%q err=%v", remotePeerRelation(peer), err)
	}
	out := lookupPeersJSON(t, f.server, 11, f.key, "worktree")
	found := false
	for _, c := range out.Correspondents {
		if c.Address == admitted.Handle {
			found = c.Relation == "remote"
		}
	}
	if !found {
		t.Fatalf("matching-label correspondent lost remote relation: %+v", out.Correspondents)
	}
}
