package mcp

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

func dashboardTierRoutingPath(opts wsconfig.Options, scope wsconfig.Scope) (string, error) {
	switch scope {
	case wsconfig.ScopeGlobal:
		return wsconfig.GlobalPath(opts)
	case wsconfig.ScopeProject:
		return wsconfig.Path(opts)
	default:
		return "", fmt.Errorf("%w: tier routing supports global or project scope", wsconfigservice.ErrScope)
	}
}
