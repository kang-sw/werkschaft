package wsdashboard

import "context"

// HarnessBinaryStatus is the additive discovery projection of a CLI harness.
// It is derived in memory and never stored in account credentials.
type HarnessBinaryStatus struct {
	ConfiguredOverride string                   `json:"configured_override"`
	BinaryPath         string                   `json:"binary_path"`
	BinarySource       string                   `json:"binary_source"`
	Version            string                   `json:"version,omitempty"`
	BinaryError        string                   `json:"binary_error,omitempty"`
	DiscoveredBinaries []HarnessBinaryCandidate `json:"discovered_binaries"`
}

type HarnessBinaryCandidate struct {
	Path        string `json:"path"`
	Source      string `json:"source"`
	Version     string `json:"version,omitempty"`
	Recommended bool   `json:"recommended"`
}

// HarnessBinaryTraits carries backend-owned executable metadata across the
// wsagent/dashboard package boundary. The callbacks share launch resolution.
type HarnessBinaryTraits struct {
	Command     string
	ConfigKey   string
	Directories []string
	Status      func() HarnessBinaryStatus
	Launch      func() (string, []string, error)
	Environment func([]string) []string
	Validate    func(string) error
	Select      func(string) error
	Rescan      func(context.Context)
}

func (d *Daemon) harnessBinary(harness string) *HarnessBinaryTraits {
	return d.harnesses[harness].Binary
}
