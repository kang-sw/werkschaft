package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsremote"
)

type remoteMailMeshGate struct{}

func (remoteMailMeshGate) LocalAllowed(string) error { return nil }
func (remoteMailMeshGate) PeerAllowed(string) error  { return nil }
func (remoteMailMeshGate) LoopCheck(wsremote.MeshEdge, string) wsremote.LoopVerdict {
	return wsremote.LoopVerdict{}
}
func (remoteMailMeshGate) LoopRecord(wsremote.MeshEdge, string) {}

func TestRemoteMailMeshRememberMatchesExactRemoteRelation(t *testing.T) {
	m := newRemoteMailbox(io.Discard)
	dir := t.TempDir()
	opts := wsremote.Options{Classify: func(string) wsremote.SessionClass { return wsremote.ManualPoll },
		Enqueue: func(_ context.Context, d wsremote.Delivery) (bool, error) { m.remember(d); return true, nil }}
	s, err := wsremote.Open(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	m.store.Store(s)
	s.SetMeshContext(wsremote.MeshContext{HostID: "host-local"})
	s.SetMeshGate(remoteMailMeshGate{})
	s.SetMeshDirectory([]wsremote.MeshPeerSession{{HostID: "host-peer", SessionID: "remote"}})
	if err = s.SetBinding("local", wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	req := wsremote.MeshInbound{SrcHostID: "host-peer", SrcHostLabel: "Peer", MailID: strings.Repeat("a", 32), FromSession: "remote", FromLabel: "Remote", ToSession: "local", Text: "body"}
	admitted, err := s.AdmitMesh(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	d := s.Deliveries()[0]
	rendered := fmt.Sprintf("mail from %s (%s):\n[relation: remote]\n%s", d.Handle, d.Envelope.SentAt, d.Envelope.Content)
	if got := m.handles("local", []string{rendered}); len(got) != 1 || got[0] != admitted.Handle {
		t.Fatalf("expected text not matched: %+v", got)
	}
	forged := strings.Replace(rendered, "[relation: remote]", "[relation: remote-owner]", 1)
	if got := m.handles("local", []string{forged}); len(got) != 0 {
		t.Fatalf("owner forgery matched: %+v", got)
	}

	if err = m.Claimed("local", []wsmailbox.Envelope{d.Envelope}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.PendingMeshOutbox(0)
	if err != nil || len(rows) != 1 || !strings.Contains(string(rows[0].PayloadJSON), "consumed") {
		t.Fatalf("consumed %+v %v", rows, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = wsremote.Open(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	m.store.Store(s)
	m.tails = map[string]map[string]string{}
	for _, del := range s.Deliveries() {
		m.remember(del)
	}
	if got := m.handles("local", []string{rendered}); len(got) != 1 || got[0] != admitted.Handle {
		t.Fatalf("restart text not matched: %+v", got)
	}
	if len(m.MeshPeers("local")) != 0 {
		t.Fatal("restart without gate enumerated mesh")
	}

}
