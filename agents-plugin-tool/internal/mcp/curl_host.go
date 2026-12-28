package mcp

import (
	"context"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// CurlHost owns HTTP transport and credentials. It pins one request before
// the runner sends it; the transfer reports sanitized audit metadata even on
// failure.
type CurlHost interface {
	PrepareCurl(wsdashboard.CurlSession, wsdashboard.CurlRequest) (wsdashboard.CurlTransfer, error)
}

// CurlAccessReader resolves the bound conversation's current permissions and
// runs its HTTP requests as in-memory jobs that outlive the MCP connection.
type CurlAccessReader interface {
	CurlAccessRefusal(string) string
	ExecOwner(string) (wsagent.ExecOwner, error)
	RunCurlJob(context.Context, wsagent.CurlJobRequest) (wsagent.CurlJobResult, error)
	CurlResult(owner string, gen uint64, id string) (wsagent.CurlJobResult, error)
	CurlList(owner string, gen uint64) ([]wsagent.CurlJobMetadata, error)
	CurlStop(owner string, gen uint64, id string) (wsagent.CurlJobMetadata, error)
}

var (
	_ CurlHost         = (*wsdashboard.Daemon)(nil)
	_ CurlAccessReader = (*wsagent.Runner)(nil)
)
