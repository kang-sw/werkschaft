package wsmailbox

import "strings"

// RemoteHandle normalizes a remote sender stamp and recognizes remote peers.
func RemoteHandle(sender string) (string, bool) {
	if !strings.HasPrefix(sender, ReplyIDPrefix) {
		sender = ReplyIDPrefix + sender
	}
	addr, err := ParseAddress(sender)
	return sender, err == nil && addr.Kind == RemotePeer
}
