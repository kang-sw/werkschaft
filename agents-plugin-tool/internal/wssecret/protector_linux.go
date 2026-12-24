//go:build linux

package wssecret

import (
	"encoding/hex"
	"os"
	"strings"
	"sync"
)

// machineIDPaths are read in order; the dbus copy covers hosts without
// /etc/machine-id.
var machineIDPaths = []string{"/etc/machine-id", "/var/lib/dbus/machine-id"}

// systemIdentity reads the machine-id at most once per process.
var systemIdentity = sync.OnceValue(func() string { return readMachineID(machineIDPaths) })

var systemProtector = MachineProtector(ProtectorMachineID, systemIdentity)

// SystemProtector returns this host's protector: the Linux/WSL machine-id
// scheme, falling back to salt-only at mint time when no valid machine-id
// exists.
func SystemProtector() Protector { return systemProtector }

// readMachineID returns the first valid machine-id among paths, or "".
func readMachineID(paths []string) string {
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if id := parseMachineID(b); id != "" {
			return id
		}
	}
	return ""
}

// parseMachineID accepts only 32 hex digits (surrounding whitespace allowed)
// that are not all zero, returned lowercase; anything else yields "".
func parseMachineID(b []byte) string {
	id := strings.ToLower(strings.TrimSpace(string(b)))
	decoded, err := hex.DecodeString(id)
	if err != nil || len(decoded) != 16 || id == strings.Repeat("0", 32) {
		return ""
	}
	return id
}
