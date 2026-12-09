package wslockremote

import "errors"

// ErrRemoteTelemetryUnsupported identifies remotes without the telemetry command
// or capability. Lock acquisition and execution remain available independently.
var ErrRemoteTelemetryUnsupported = errors.New("remote telemetry unsupported")
