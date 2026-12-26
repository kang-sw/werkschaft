package mcp

import (
	"context"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// sessionOpenCardTool opens a file preview or directory explorer card in the
// caller's own dashboard session page.
const sessionOpenCardTool = "session.open_card"

// CardOpenHost is the dashboard daemon's card opener. It applies the session
// root confinement and the credential-location denial itself; the tool passes
// the connection's trusted conversation as the only session identity.
type CardOpenHost interface {
	OpenSessionCard(ctx context.Context, req wsdashboard.CardOpenRequest) (wsdashboard.CardOpenResult, error)
}
