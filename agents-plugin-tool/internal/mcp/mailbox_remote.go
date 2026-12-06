package mcp

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsremote"
)

// validateRemotePeer uses only the caller's derived local reply ID. A remote
// handle never becomes a session key or a local reply queue destination.
func (s *Server) validateRemotePeer(sessionKey, handle string) (wsremote.PeerRecord, error) {
	if s.remotePeers == nil {
		return wsremote.PeerRecord{}, fmt.Errorf("remote peer %s unavailable: no remote mailbox registry configured", handle)
	}
	return s.remotePeers.ValidatePeer(s.mailboxReplyID(sessionKey), handle)
}

func remotePeerRelation(peer wsremote.PeerRecord) string {
	if peer.ConvKind == wsremote.Mesh {
		return "remote"
	}
	if peer.ConvKind == wsremote.Group {
		return "remote-room"
	}
	return "remote-owner"
}

// remoteMeshPeers is optional so existing browser-only hooks and test fakes
// continue to implement PeerHooks. The Store gate owns enumeration eligibility.
func (s *Server) remoteMeshPeers(sessionKey string) []wsremote.MeshPeerView {
	if hooks, ok := s.remotePeers.(interface {
		MeshPeers(string) []wsremote.MeshPeerView
	}); ok {
		return hooks.MeshPeers(s.mailboxReplyID(sessionKey))
	}
	return nil
}
