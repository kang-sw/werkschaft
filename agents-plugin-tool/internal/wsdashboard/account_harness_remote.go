package wsdashboard

import (
	"net/http"
	"runtime"

	"github.com/kang-sw/devenv/internal/wsharnessupdate"
)

// remoteHarnessAccountAction is the complete account exception for authenticated
// LAN browsers. The account router still enforces method and same-origin checks.
func remoteHarnessAccountAction(action string) bool {
	switch action {
	case "harness-auth/status", "harness-binary/rescan",
		"harness-auth/start", "harness-auth/complete", "harness-auth/cancel", "harness-auth/reverify":
		return true
	default:
		return false
	}
}

// These projections deliberately embed no local response types: adding a local
// account, binary or sign-in field must never make it visible to LAN viewers.
type remoteHarnessAuthView struct {
	Harness      string                  `json:"harness"`
	Label        string                  `json:"label"`
	Available    bool                    `json:"available"`
	Probed       bool                    `json:"probed"`
	Probing      bool                    `json:"probing"`
	AuthRequired bool                    `json:"auth_required"`
	Status       string                  `json:"status,omitempty"`
	SignIn       remoteHarnessAuthSignIn `json:"sign_in"`
	BinarySource string                  `json:"binary_source"`
	Version      string                  `json:"version,omitempty"`
	Install      *remoteHarnessInstall   `json:"install,omitempty"`
}

type remoteHarnessAuthSignIn struct {
	State         string `json:"state"`
	Attempt       string `json:"attempt,omitempty"`
	Harness       string `json:"harness,omitempty"`
	Mode          string `json:"mode,omitempty"`
	Reason        string `json:"reason,omitempty"`
	AuthorizeURL  string `json:"authorize_url,omitempty"`
	VerifyURL     string `json:"verify_url,omitempty"`
	UserCode      string `json:"user_code,omitempty"`
	CallbackReady bool   `json:"callback_ready,omitempty"`
	StdinReady    bool   `json:"stdin_ready,omitempty"`
	BrowserError  bool   `json:"browser_error,omitempty"`
}

type remoteHarnessInstall struct {
	CanRun  bool   `json:"can_run"`
	HostOS  string `json:"host_os"`
	Shell   string `json:"shell"`
	Command string `json:"command"`
}

func remoteHarnessSignIn(s harnessAuthSignInStatus) remoteHarnessAuthSignIn {
	return remoteHarnessAuthSignIn{
		State: s.State, Attempt: s.Attempt, Harness: s.Harness, Mode: s.Mode, Reason: s.Reason,
		AuthorizeURL: s.AuthorizeURL, VerifyURL: s.VerifyURL, UserCode: s.UserCode,
		CallbackReady: s.CallbackReady, StdinReady: s.StdinReady, BrowserError: s.BrowserError,
	}
}

func remoteHarnessAuthSnapshot(s harnessAuthSnapshot) remoteHarnessAuthView {
	out := remoteHarnessAuthView{
		Harness: s.Harness, Label: s.Label, Available: s.Available,
		Probed: s.Probed, Probing: s.Probing, AuthRequired: s.AuthRequired,
		Status: s.Status, SignIn: remoteHarnessSignIn(s.SignIn),
		BinarySource: s.BinarySource, Version: s.Version,
	}
	// Binary-only providers have no auth probe. Availability permits sign-in
	// but does not establish that the default account is authenticated.
	if out.Available && !out.Probed && out.Status == "" {
		out.Status = "unknown"
	}
	if preview, ok := wsharnessupdate.PreviewInstall(runtime.GOOS, s.Harness); ok {
		out.Install = &remoteHarnessInstall{
			CanRun: false, HostOS: preview.HostOS, Shell: preview.Shell, Command: preview.Command,
		}
	}
	return out
}

func (d *Daemon) writeHarnessAuthStatus(w http.ResponseWriter, r *http.Request) {
	snapshots := d.harnessAuthSnapshots()
	signIn := d.harnessAuth.status()
	if !localViewer(r) {
		providers := make([]remoteHarnessAuthView, 0, len(snapshots))
		for _, snap := range snapshots {
			if _, supported := wsharnessupdate.PreviewInstall(runtime.GOOS, snap.Harness); supported {
				providers = append(providers, remoteHarnessAuthSnapshot(snap))
			}
		}
		writeJSON(w, http.StatusOK, struct {
			Providers []remoteHarnessAuthView `json:"providers"`
			SignIn    remoteHarnessAuthSignIn `json:"sign_in"`
		}{providers, remoteHarnessSignIn(signIn)})
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Providers []harnessAuthSnapshot   `json:"providers"`
		SignIn    harnessAuthSignInStatus `json:"sign_in"`
	}{snapshots, signIn})
}

func writeHarnessAuthSignIn(w http.ResponseWriter, r *http.Request, status int, signIn harnessAuthSignInStatus) {
	if !localViewer(r) {
		writeJSON(w, status, remoteHarnessSignIn(signIn))
		return
	}
	writeJSON(w, status, signIn)
}

// Availability comes from the host's discovery snapshot, never a request flag
// or the command test hook. A broken override must not fall back to PATH login.
func (d *Daemon) harnessAuthInstalled(provider harnessAuthProvider) bool {
	if binary := d.harnessBinary(provider.harness); binary != nil && binary.Status != nil {
		return harnessUpdateBinaryAvailable(binary.Status())
	}
	return provider.state().Available
}
