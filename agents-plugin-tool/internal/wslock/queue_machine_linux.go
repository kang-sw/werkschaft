package wslock

import (
	"encoding/hex"
	"os"
	"strings"
)

func machineIdentity() string {
	for _, path := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		id := strings.ToLower(strings.TrimSpace(string(b)))
		decoded, err := hex.DecodeString(id)
		if err == nil && len(decoded) == 16 && id != strings.Repeat("0", 32) {
			return id
		}
	}
	return ""
}
