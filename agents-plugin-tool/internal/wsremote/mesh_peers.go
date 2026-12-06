package wsremote

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"time"
)

// MeshGate reads the engine's snapshots, never calls the Store, and performs
// no I/O. LoopCheck and LoopRecord are serialized with Store admission commits.
// LoopRecord only updates the detector; MeshContext.OnTrip handles side effects.
type MeshGate interface {
	LocalAllowed(sessionReplyID string) error
	PeerAllowed(peerHostID string) error
	LoopCheck(MeshEdge, string) LoopVerdict
	LoopRecord(MeshEdge, string)
}

// MeshContext supplies local attribution and lock-free engine snapshots.
// OnTrip runs after the Store unlocks: it may post notices and queue a breaker.
// Install context before the gate; replacing it must preserve the host identity.
type MeshContext struct {
	HostID          string
	SessionLabel    func(string) string
	PauseGeneration func() int64
	OnTrip          func(MeshTrip)
}
type MeshTrip struct {
	Edge  MeshEdge
	Until time.Time
	Peer  MeshPeerSession
}
type MeshPeerSession struct{ HostID, HostLabel, SessionID, SessionLabel string }
type MeshPeerView struct {
	Address      string `json:"address"`
	HostLabel    string `json:"host_label"`
	SessionLabel string `json:"session_label"`
}
type meshPeer struct {
	Handle, Owner        string
	Peer                 MeshPeerSession
	CreatedAt, UpdatedAt time.Time
}

func (s *Store) SetMeshContext(c MeshContext) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mesh.context = c
}
func (s *Store) SetMeshGate(g MeshGate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mesh.gate = g
}
func (s *Store) SetMeshDirectory(peers []MeshPeerSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mesh.directory = append([]MeshPeerSession(nil), peers...)
}

func meshHandle(owner, host, session string) string {
	sum := sha256.Sum256([]byte("ws-remote-mesh-v1/handle\n" + owner + "\n" + host + "\n" + session))
	return "id:remote-" + hex.EncodeToString(sum[:])[:24]
}
func (s *Store) meshPeer(owner string, peer MeshPeerSession) (meshPeer, error) {
	handle := meshHandle(owner, peer.HostID, peer.SessionID)
	if _, collision := s.peers[handle]; collision {
		return meshPeer{}, refusal(PeerUnavailable, "mesh peer handle is unavailable")
	}
	if prior, ok := s.mesh.peers[handle]; ok {
		if prior.Owner != owner || prior.Peer.HostID != peer.HostID || prior.Peer.SessionID != peer.SessionID {
			return meshPeer{}, refusal(PeerUnavailable, "mesh peer handle is unavailable")
		}
		prior.Peer = peer
		return prior, nil
	}
	now := s.opts.Now()
	return meshPeer{Handle: handle, Owner: owner, Peer: peer, CreatedAt: now, UpdatedAt: now}, nil
}
func (s *Store) resolveMeshPeer(owner, handle string) (meshPeer, bool) {
	if p, ok := s.mesh.peers[handle]; ok {
		return p, true
	}
	for _, peer := range s.mesh.directory {
		if meshHandle(owner, peer.HostID, peer.SessionID) == handle {
			p, err := s.meshPeer(owner, peer)
			return p, err == nil
		}
	}
	return meshPeer{}, false
}
func (p meshPeer) record() PeerRecord {
	return PeerRecord{Handle: p.Handle, SessionReplyID: p.Owner, ClientID: "mesh/" + p.Peer.HostID,
		ConvID: p.Peer.SessionID, ConvKind: Mesh, RoomTitle: p.Peer.SessionLabel, CreatedAt: p.CreatedAt}
}
func (s *Store) meshLocalAllowed(owner string) error {
	if s.mesh.gate == nil {
		return refusal(MeshDisabled, "agent mesh is disabled on this server")
	}
	if err := s.mesh.gate.LocalAllowed(owner); err != nil {
		return err
	}
	if s.binding(owner) != RemoteBound {
		return refusal(SessionNotBound, "only remote-bound sessions may use the agent mesh")
	}
	return nil
}
func meshBreakerRefusal(until time.Time) error {
	return refusal(MeshLoopBreaker, fmt.Sprintf("agent mesh loop breaker is open for this pair until %s", until.UTC().Format(time.RFC3339)))
}
func (s *Store) meshEdge(p meshPeer) MeshEdge {
	return MeshEdge{Src: MeshEndpoint{s.mesh.context.HostID, p.Owner}, Dst: MeshEndpoint{p.Peer.HostID, p.Peer.SessionID}}
}
func (s *Store) validateMeshPeer(owner, handle string) (meshPeer, error) {
	p, ok := s.resolveMeshPeer(owner, handle)
	if !ok || p.Owner != owner {
		return meshPeer{}, refusal(PeerUnavailable, "mesh peer server is not an active member of this account")
	}
	if err := s.meshLocalAllowed(owner); err != nil {
		return meshPeer{}, err
	}
	if err := s.mesh.gate.PeerAllowed(p.Peer.HostID); err != nil {
		return meshPeer{}, err
	}
	// Empty content probes only an already-open breaker. A predicted repeat
	// trip cannot reject validation, which has no message to observe.
	v := s.mesh.gate.LoopCheck(s.meshEdge(p), "")
	if v.Refused && !v.Tripped {
		return meshPeer{}, meshBreakerRefusal(v.Until)
	}
	return p, nil
}
func (s *Store) MeshPeers(owner string) []MeshPeerView {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.mesh.gate == nil || s.binding(owner) != RemoteBound {
		return nil
	}
	if err := s.mesh.gate.LocalAllowed(owner); err != nil {
		if e, ok := err.(*Error); !ok || e.Code != MeshPaused {
			return nil
		}
	}
	out := []MeshPeerView{}
	seen := map[string]bool{}
	for _, peer := range s.mesh.directory {
		if s.mesh.gate.PeerAllowed(peer.HostID) != nil {
			continue
		}
		p, err := s.meshPeer(owner, peer)
		if err != nil || seen[p.Handle] {
			continue
		}
		seen[p.Handle] = true
		out = append(out, MeshPeerView{p.Handle, peer.HostLabel, peer.SessionLabel})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.HostLabel != b.HostLabel {
			return a.HostLabel < b.HostLabel
		}
		if a.SessionLabel != b.SessionLabel {
			return a.SessionLabel < b.SessionLabel
		}
		return a.Address < b.Address
	})
	return out
}
func (s *Store) meshPauseGen() int64 {
	if s.mesh.context.PauseGeneration != nil {
		return s.mesh.context.PauseGeneration()
	}
	return 0
}
