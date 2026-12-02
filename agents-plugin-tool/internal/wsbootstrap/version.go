// Package wsbootstrap provides shared AGENTS.md template version parsing,
// formatting, and shipped-template version lookup for both the MCP server and
// the dashboard daemon without introducing an import cycle between them.
package wsbootstrap

import (
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"sync"

	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// TemplateRelPath is the shipped lead-bootstrap AGENTS template path relative
// to the wsflow skills root.
const TemplateRelPath = "lead-bootstrap/AGENTS.template.md"

var (
	// templateVersionTag matches the strict `<!-- Template Version: vNNNN -->`
	// footer comment in AGENTS.md / AGENTS.template.md.
	templateVersionTag = regexp.MustCompile(`<!--\s*Template Version:\s*v(\d+)\s*-->`)

	// templateVersionMarker matches the looser prefix so callers can tell
	// "AGENTS.md has an unparsable template marker" apart from "not bootstrapped".
	templateVersionMarker = regexp.MustCompile(`<!--\s*Template Version:`)

	embeddedShippedOnce   sync.Once
	embeddedShippedVer    int
	embeddedShippedParsed bool
)

// FormatVersion formats a template version integer as `vNNNN` (for example v0052).
func FormatVersion(version int) string {
	return fmt.Sprintf("v%04d", version)
}

// HasTemplateVersionMarker reports whether raw contains a `<!-- Template Version:`
// marker prefix regardless of whether the version digits parse cleanly.
func HasTemplateVersionMarker(raw []byte) bool {
	return templateVersionMarker.Match(raw)
}

// ParseTemplateVersionTag extracts the strict numeric template version from
// content (`<!-- Template Version: vNNNN -->`).
func ParseTemplateVersionTag(content string) (int, bool) {
	m := templateVersionTag.FindStringSubmatch(content)
	if len(m) != 2 {
		return 0, false
	}
	v, err := strconv.Atoi(m[1])
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}

// ParseTemplateVersionTagBytes extracts the strict numeric template version from
// raw file bytes.
func ParseTemplateVersionTagBytes(raw []byte) (int, bool) {
	m := templateVersionTag.FindSubmatch(raw)
	if len(m) != 2 {
		return 0, false
	}
	v, err := strconv.Atoi(string(m[1]))
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}

// ParseInstalledVersionStateBytes inspects raw AGENTS.md bytes and returns the
// strict numeric version (when parsed is true) and whether the looser
// `<!-- Template Version:` marker appeared.
func ParseInstalledVersionStateBytes(raw []byte) (version int, parsed, markerPresent bool) {
	markerPresent = templateVersionMarker.Match(raw)
	if !markerPresent {
		return 0, false, false
	}
	version, parsed = ParseTemplateVersionTagBytes(raw)
	return version, parsed, true
}

// ReadInstalledVersionState reads path and reports the parsed template version
// and whether the Template Version marker prefix was found.
func ReadInstalledVersionState(path string) (version int, parsed, markerPresent bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false, false
	}
	return ParseInstalledVersionStateBytes(data)
}

// LatestKnownTemplateVersion reads the shipped AGENTS template version from
// skillsRoot.
func LatestKnownTemplateVersion(skillsRoot fs.FS) (int, bool) {
	if skillsRoot == nil {
		return 0, false
	}
	data, err := fs.ReadFile(skillsRoot, TemplateRelPath)
	if err != nil {
		return 0, false
	}
	return ParseTemplateVersionTagBytes(data)
}

// ShippedTemplateVersion returns the shipped AGENTS template version from the
// active wsflow skills bundle (respecting WS_RSRC_DEV_CHECKOUT when set; cached
// in memory for embedded assets so repeated calls incur zero disk I/O).
func ShippedTemplateVersion() (int, bool) {
	if os.Getenv("WS_RSRC_DEV_CHECKOUT") == "" {
		embeddedShippedOnce.Do(func() {
			skillsRoot, err := wsrsrc.PackageSkills("")
			if err != nil {
				return
			}
			embeddedShippedVer, embeddedShippedParsed = LatestKnownTemplateVersion(skillsRoot)
		})
		return embeddedShippedVer, embeddedShippedParsed
	}
	skillsRoot, err := wsrsrc.PackageSkills("")
	if err != nil {
		return 0, false
	}
	return LatestKnownTemplateVersion(skillsRoot)
}
