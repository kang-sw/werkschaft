package wsharnessenv

import (
	"runtime"
	"strings"
)

// The legacy token and endpoint names also cross the daemon boundary.
const (
	WorkerToken      = "WS_MCP_PI_TOKEN"
	WorkerEndpoint   = "WS_MCP_PI_ENDPOINT"
	WorkerSessionKey = "WS_MCP_AGENT_SESSION_KEY"
	WorkerMarker     = "WS_MCP_WORKER"

	// WorkerTokenSentinel keeps older daemons from granting the lead
	// runner to a tokenless exec. It cannot be an issued 64-hex token.
	WorkerTokenSentinel = "worker-exec"
)

func workerEnvName(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}

// IsWorker checks the source before filtering or overlaying its environment.
// A worker without delegation rights may have only a session key or marker.
func IsWorker(env []string) bool {
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		switch workerEnvName(name) {
		case WorkerToken, WorkerSessionKey, WorkerMarker:
			if strings.TrimSpace(value) != "" {
				return true
			}
		}
	}
	return false
}

// WorkerExec returns a copy for a known worker, even if an allowlist or
// overlay has removed its identity. Never change the caller's MCP snapshot.
func WorkerExec(env []string) []string {
	out := make([]string, 0, len(env)+3)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		switch workerEnvName(name) {
		case WorkerToken, WorkerEndpoint, WorkerMarker:
			continue
		}
		out = append(out, kv)
	}
	return append(out, WorkerToken+"="+WorkerTokenSentinel, WorkerEndpoint+"=", WorkerMarker+"=1")
}
