package wsruntimeupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Manifest is the signed runtime feed document.
type Manifest struct {
	SchemaVersion int                      `json:"schema_version"`
	Channel       string                   `json:"channel"`
	Version       string                   `json:"version"`
	MCPProtocol   string                   `json:"mcp_protocol"`
	MinShellAPI   int                      `json:"min_shell_api"`
	PublishedAt   string                   `json:"published_at,omitempty"`
	Platforms     map[string]PlatformEntry `json:"platforms"`
}

// PlatformEntry describes one platform's runtime archive.
type PlatformEntry struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size,omitempty"`
	Format string `json:"format"`
}

const (
	formatTarGz = "tar.gz"
	formatZip   = "zip"
)

// Release versions: semver core with an optional prerelease, no build
// metadata, so the version is safe as a directory name component.
var (
	releaseVersionRE = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)` +
		`(-(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)(\.(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*))*)?$`)
	sha256HexRE = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

const maxVersionLength = 64

func validReleaseVersion(version string) bool {
	if len(version) > maxVersionLength || !releaseVersionRE.MatchString(version) {
		return false
	}
	_, ok := versionCore(version)
	return ok
}

// versionCore parses the numeric x.y.z core and ignores any "-suffix" for
// ordering, matching how the desktop shell compares daemon versions.
func versionCore(value string) ([3]uint64, bool) {
	var core [3]uint64
	head, _, _ := strings.Cut(strings.TrimSpace(value), "-")
	parts := strings.Split(head, ".")
	if len(parts) != 3 {
		return core, false
	}
	for i, part := range parts {
		if part == "" || strings.TrimLeft(part, "0123456789") != "" {
			return core, false
		}
		n, err := strconv.ParseUint(part, 10, 53)
		if err != nil {
			return core, false
		}
		core[i] = n
	}
	return core, true
}

func compareCore(a, b [3]uint64) int {
	for i := range a {
		switch {
		case a[i] < b[i]:
			return -1
		case a[i] > b[i]:
			return 1
		}
	}
	return 0
}

// parseManifest decodes and validates a manifest whose bytes were already
// signature-verified, binding it to the trusted comment and channel.
func parseManifest(raw []byte, trustedComment, channel string) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("invalid runtime manifest: %w", err)
	}
	if m.SchemaVersion != 1 {
		return Manifest{}, fmt.Errorf("unsupported runtime manifest schema_version %d", m.SchemaVersion)
	}
	if !validReleaseVersion(m.Version) {
		return Manifest{}, fmt.Errorf("invalid runtime manifest version %q", m.Version)
	}
	if err := requireVersionBinding(trustedComment, m.Version); err != nil {
		return Manifest{}, err
	}
	if m.Channel != channel {
		return Manifest{}, fmt.Errorf("runtime manifest channel %q does not match requested channel %q", m.Channel, channel)
	}
	if m.MinShellAPI < 0 {
		return Manifest{}, errors.New("invalid runtime manifest min_shell_api")
	}
	return m, nil
}

// validatePlatformEntry checks the selected platform's archive description.
func validatePlatformEntry(platform string, entry PlatformEntry) error {
	if entry.URL == "" {
		return fmt.Errorf("runtime manifest entry %s has no url", platform)
	}
	if err := checkURL(entry.URL); err != nil {
		return fmt.Errorf("runtime manifest entry %s: %w", platform, err)
	}
	if !sha256HexRE.MatchString(entry.SHA256) {
		return fmt.Errorf("runtime manifest entry %s has an invalid sha256", platform)
	}
	if entry.Size < 0 || entry.Size > maxArchiveBytes {
		return fmt.Errorf("runtime manifest entry %s has an invalid size", platform)
	}
	if entry.Format != formatTarGz && entry.Format != formatZip {
		return fmt.Errorf("runtime manifest entry %s has unsupported format %q", platform, entry.Format)
	}
	return nil
}

// binaryName is the daemon executable name inside a package for platform.
func binaryName(platform string) string {
	if strings.HasPrefix(platform, "windows-") {
		return "ws-mcp.exe"
	}
	return "ws-mcp"
}
