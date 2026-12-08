package mcp

import "github.com/kang-sw/devenv/internal/wsdashboard"

// SetRegistrationLookup binds the daemon's raw index lookup before Start.
// The final delivery check deliberately keeps ReadRegistrationFresh.
func (n *WhiteboardNudges) SetRegistrationLookup(lookup func(string) (wsdashboard.Registration, bool)) {
	n.registrationLookup = lookup
}

func (n *WhiteboardNudges) initialRegistration(replyID string) (wsdashboard.Registration, error) {
	if n.registrationLookup != nil {
		if reg, ok := n.registrationLookup(replyID); ok {
			return reg, nil
		}
	}
	return wsdashboard.ReadRegistration(n.dir, replyID)
}
