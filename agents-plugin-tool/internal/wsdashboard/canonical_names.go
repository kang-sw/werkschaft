package wsdashboard

import "strings"

func canonicalAsideName(name string) bool {
	const prefix = "ws-mcp-dashboard.exe.ws-mcp-dashboard."
	return strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".tmp.old") && len(name) > len(prefix)+len(".tmp.old")
}
