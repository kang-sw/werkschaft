package wsdashboard

import "net/http"

// companionSignalViewer gates the Companion's low-authority viewer signals
// (focus/away, Messenger presence, knock): none runs code, reads a file or
// writes the project; each only nudges in-memory companion state. A browser on
// this machine passes as TrustedWrite always did (ok is localViewer). In LAN
// mode a remote browser also passes (ok) when it proves the LAN access token
// itself (query or cookie) and is no cross-site fetch, the same proof the Brain
// handshake takes (companionBrainViewer), so a phone that may chat with the
// Companion can also report its focus and open Messenger. Everything else is
// not ok, and a caller answers 404 as if the route did not exist: no LAN mode,
// no token, a wrong token, a cross-site fetch, or a loopback peer that fails
// localViewer (a non-loopback Host). own reports the daemon's own Origin
// (sameOrigin); a caller answers 403 without it. The loopback result is
// identical to TrustedWrite(r).
func (d *Daemon) companionSignalViewer(r *http.Request) (ok, own bool) {
	local, own := TrustedWrite(r)
	if local {
		return true, own
	}
	if loopbackPeer(r.RemoteAddr) || !d.lan || crossSiteFetch(r) || !d.lanTokenProven(r) {
		return false, own
	}
	return true, own
}
