package mcp

import "github.com/kang-sw/devenv/internal/wsdashboard"

type registrationLookup func(string, string) (wsdashboard.Registration, bool)

func (s *Server) readDashboardRegistration(dir, replyID string) (wsdashboard.Registration, error) {
	if s.registrationLookup != nil {
		if reg, ok := s.registrationLookup(dir, replyID); ok {
			return reg, nil
		}
	}
	return wsdashboard.ReadRegistration(dir, replyID)
}

// SetRegistrationLookup binds the daemon's index before mailbox watches start.
func (m *LeadMailbox) SetRegistrationLookup(lookup func(string, string) (wsdashboard.Registration, bool)) {
	m.server.registrationLookup = lookup
}

// SetEndpointProvider binds the hosting daemon before mailbox watches start.
func (m *LeadMailbox) SetEndpointProvider(provider wsdashboard.EndpointProvider) {
	m.server.endpoint = provider
}
