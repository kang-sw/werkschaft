package mcp

import (
	"context"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// CurlHost owns HTTP transport and credentials. It returns sanitized audit
// metadata even on failed requests.
type CurlHost interface {
	RunCurl(context.Context, wsdashboard.CurlSession, wsdashboard.CurlRequest) (wsdashboard.CurlResponse, wsdashboard.CurlAudit, error)
}

// CurlAccessReader resolves current permissions for the bound conversation.
type CurlAccessReader interface {
	CurlAccessRefusal(string) string
}
