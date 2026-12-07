package wslock

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Root returns the OS-anchored lock root, independent of environment overrides.
func Root() (string, error) { return defaultRoot() }

// ValidateLane accepts a single portable path segment, including uppercase
// spellings which NormalizeLane folds to their canonical directory name.
func ValidateLane(lane string) error {
	folded := strings.ToLower(lane)
	if len(lane) < 1 || len(lane) > 64 || len(folded) != len(lane) || folded[0] == '.' {
		return fmt.Errorf("wslock: invalid lane %q", lane)
	}
	for i := range folded {
		c := folded[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return fmt.Errorf("wslock: invalid lane %q", lane)
		}
	}
	// Windows treats device names as reserved even with a filename extension.
	base, _, _ := strings.Cut(folded, ".")
	switch base {
	case "con", "prn", "aux", "nul":
		return fmt.Errorf("wslock: reserved lane %q", lane)
	}
	if len(base) == 4 && (base[:3] == "com" || base[:3] == "lpt") && base[3] >= '1' && base[3] <= '9' {
		return fmt.Errorf("wslock: reserved lane %q", lane)
	}
	// Win32 strips trailing dots, which would alias another valid lane on NTFS.
	if strings.HasSuffix(folded, ".") {
		return fmt.Errorf("wslock: lane has trailing dot %q", lane)
	}
	return nil
}

// NormalizeLane selects default for an empty lane and folds ASCII case so APFS,
// NTFS and case-sensitive filesystems address the same logical queue.
func NormalizeLane(lane string) (string, error) {
	if lane == "" {
		lane = "default"
	}
	if err := ValidateLane(lane); err != nil {
		return "", err
	}
	return strings.ToLower(lane), nil
}

// LaneDir returns the lane directory below root without creating it.
func LaneDir(root, lane string) (string, error) {
	lane, err := NormalizeLane(lane)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, lane), nil
}

// ListLanes lists valid lane directories. A missing root has no lanes.
func ListLanes(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	lanes := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() && ValidateLane(e.Name()) == nil {
			lanes = append(lanes, e.Name())
		}
	}
	sort.Strings(lanes)
	return lanes, nil
}
