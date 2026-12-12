package wsdashboard

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

const (
	callerVersionHeader  = "X-WS-Caller-Version"
	shutdownIntentHeader = "X-WS-Shutdown-Intent"
	shutdownNewerCode    = "newer_daemon_running"
)

// ShutdownIntent identifies why a caller is draining the daemon.
type ShutdownIntent string

const (
	ShutdownIntentUpgrade        ShutdownIntent = "upgrade"
	ShutdownIntentReplace        ShutdownIntent = "replace"
	ShutdownIntentForceReplace   ShutdownIntent = "force-replace"
	ShutdownIntentManual         ShutdownIntent = "manual"
	ShutdownIntentPreUpdateDrain ShutdownIntent = "pre-update-drain"
)

// ShutdownMetadata accompanies daemon-only shutdowns; it does not apply to Full Quit.
type ShutdownMetadata struct {
	CallerVersion string
	Intent        ShutdownIntent
}

// ErrShutdownRefusedNewer identifies a definite version-policy refusal, before drain.
var ErrShutdownRefusedNewer = errors.New("shutdown refused: newer daemon running")

// ShutdownRefusal is the version-policy 409 body, retained by RequestShutdown.
type ShutdownRefusal struct {
	Code           string         `json:"error"`
	Message        string         `json:"message"`
	RunningVersion string         `json:"running_version"`
	CallerVersion  string         `json:"caller_version"`
	Intent         ShutdownIntent `json:"intent"`
}

func (e *ShutdownRefusal) Error() string {
	return fmt.Sprintf("%s (running %q, caller %q, intent %q): %s", ErrShutdownRefusedNewer, e.RunningVersion, e.CallerVersion, e.Intent, e.Message)
}

func (e *ShutdownRefusal) Unwrap() error { return ErrShutdownRefusedNewer }

func shutdownMetadata(opts EnsureOptions, intent StartIntent) ShutdownMetadata {
	meta := ShutdownMetadata{CallerVersion: opts.Version, Intent: ShutdownIntentReplace}
	if intent == StartIntentUpgrade {
		meta.Intent = ShutdownIntentUpgrade
	} else if opts.Replace {
		// Automatic build/LAN replacement must never inherit the manual override.
		meta.Intent = ShutdownIntentForceReplace
	}
	return meta
}

func (d *Daemon) allowShutdown(w http.ResponseWriter, r *http.Request) bool {
	caller := strings.TrimSpace(r.Header.Get(callerVersionHeader))
	intent := ShutdownIntent(strings.TrimSpace(r.Header.Get(shutdownIntentHeader)))
	if caller == "" {
		// Patch rollout: legacy clients remain compatible until the minor boundary.
		fmt.Fprintf(d.log, "dashboard: level=warn event=legacy_headerless_shutdown path=/shutdown running_version=%q intent=%q\n", d.endpoint.Version, intent)
		return true
	}
	switch intent {
	case ShutdownIntentForceReplace, ShutdownIntentManual:
		fmt.Fprintf(d.log, "dashboard: event=shutdown_override running_version=%q caller_version=%q intent=%q\n", d.endpoint.Version, caller, intent)
		return true
	case ShutdownIntentUpgrade, ShutdownIntentReplace, ShutdownIntentPreUpdateDrain:
	default:
		fmt.Fprintf(d.log, "dashboard: level=warn event=shutdown_unknown_intent caller_version=%q intent=%q\n", caller, intent)
	}
	if CompareVersions(caller, d.endpoint.Version) < 0 {
		writeJSON(w, http.StatusConflict, ShutdownRefusal{
			Code: shutdownNewerCode, Message: "caller version is older than the running daemon",
			RunningVersion: d.endpoint.Version, CallerVersion: caller, Intent: intent,
		})
		return false
	}
	return true
}
