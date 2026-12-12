package wslock

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

var queueMachine = sync.OnceValue(machineIdentity)

// QueueID identifies a physical host's canonical lock root, excluding lanes.
// Callers cache the result at initialization; unavailable evidence yields empty.
func QueueID(root string) string { return queueID(root, queueMachine(), runtime.GOOS) }
func queueID(root, machine, goos string) string {
	if root == "" || machine == "" {
		return ""
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return ""
	}
	root = filepath.Clean(root)
	if goos == "windows" {
		root = strings.ToLower(filepath.ToSlash(root))
		// Extended Win32 path spelling must not split an otherwise identical root.
		if strings.HasPrefix(root, "//?/unc/") {
			root = "//" + strings.TrimPrefix(root, "//?/unc/")
		} else {
			root = strings.TrimPrefix(root, "//?/")
		}
	}
	sum := sha256.Sum256([]byte("wslock-queue-v1\x00" + goos + "\x00" + machine + "\x00" + root))
	return hex.EncodeToString(sum[:])
}

// ValidatedLaneCapacity requires loaded configuration rather than a snapshot clamp.
func (p Profile) ValidatedLaneCapacity(lane string) bool {
	if p.Lanes == nil || (!p.Declares(lane) && lane != DefaultLane) {
		return false
	}
	_, notice := p.EffectiveLane(lane)
	return notice == ""
}
