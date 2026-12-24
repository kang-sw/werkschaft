//go:build darwin

package wssecret

import (
	"bytes"
	"encoding/xml"
	"os/exec"
	"sync"

	"github.com/google/uuid"
)

// systemIdentity runs ioreg at most once per process: the hardware UUID does
// not change while the process runs, and each spawn is a scanned launch.
var systemIdentity = sync.OnceValue(func() string {
	// IOKit exposes this identity only through ioreg; there is no portable
	// in-process Go API without CGo.
	out, err := exec.Command("/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice", "-a").Output()
	if err != nil {
		return ""
	}
	return parseIOPlatformUUID(out)
})

var systemProtector = MachineProtector(ProtectorIOPlatformUUID, systemIdentity)

// SystemProtector returns this host's protector: the macOS IOPlatformUUID
// scheme, falling back to salt-only at mint time when ioreg yields no UUID.
func SystemProtector() Protector { return systemProtector }

// parseIOPlatformUUID returns the canonical lowercase IOPlatformUUID from
// ioreg's plist output, or "" when it is missing, malformed, or all zero.
func parseIOPlatformUUID(plist []byte) string {
	d := xml.NewDecoder(bytes.NewReader(plist))
	for {
		token, err := d.Token()
		if err != nil {
			return ""
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "key" {
			continue
		}
		var key string
		if d.DecodeElement(&key, &start) != nil {
			return ""
		}
		if key != "IOPlatformUUID" {
			continue
		}
		for {
			if token, err = d.Token(); err != nil {
				return ""
			}
			if start, ok = token.(xml.StartElement); ok {
				break
			}
		}
		if start.Name.Local != "string" {
			return ""
		}
		var value string
		if d.DecodeElement(&value, &start) != nil {
			return ""
		}
		id, err := uuid.Parse(value)
		if err != nil || id == uuid.Nil {
			return ""
		}
		return id.String()
	}
}
