package wslockremote

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"runtime"
	"strings"
	"unicode/utf8"
)

// MaxSharedCacheRoots bounds one job's declared managed roots across native
// consumers, payload leases and trimming, before pairwise overlap checks.
const MaxSharedCacheRoots = 64

// ParseDiskGuards ignores unknown fields for forward-compatible reads, while
// malformed or invalid known policy fields always fail visibly.
func ParseDiskGuards(raw string) (map[string]DiskGuard, error) {
	return parseDiskGuards(raw, false)
}

// ValidateDiskGuardsJSON rejects unknown fields on registry writes.
func ValidateDiskGuardsJSON(raw string) error {
	_, err := parseDiskGuards(raw, true)
	return err
}

func parseDiskGuards(raw string, strict bool) (map[string]DiskGuard, error) {
	if !utf8.ValidString(raw) || !strings.HasPrefix(strings.TrimSpace(raw), "{") {
		return nil, fmt.Errorf("%s must be a valid UTF-8 JSON object", DiskGuardsConfigKey)
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return nil, fmt.Errorf("%s: %w", DiskGuardsConfigKey, err)
	}
	guards := make(map[string]DiskGuard, len(entries))
	for name, data := range entries {
		if err := ValidateProfileName(name); err != nil {
			return nil, fmt.Errorf("%s: %w", DiskGuardsConfigKey, err)
		}
		guard, err := decodeDiskGuard(data, strict)
		if err != nil {
			return nil, fmt.Errorf("%s profile %q: %w", DiskGuardsConfigKey, name, err)
		}
		guards[name] = guard
	}
	return guards, nil
}

func decodeDiskGuard(data []byte, strict bool) (DiskGuard, error) {
	var guard DiskGuard
	if !utf8.Valid(data) || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return guard, fmt.Errorf("disk_guard must be a valid UTF-8 JSON object")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return guard, err
	}
	for field, value := range fields {
		for _, known := range []string{"min_free_bytes", "require_guard", "post_fetch_cleanup", "backing_mounts", "shared_cache_budgets"} {
			if strings.EqualFold(field, known) && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return guard, fmt.Errorf("%s must not be null", field)
			}
		}
		var capField string
		switch {
		case strings.EqualFold(field, "backing_mounts"):
			capField = "min_free_bytes"
		case strings.EqualFold(field, "shared_cache_budgets"):
			capField = "max_bytes"
		default:
			continue
		}
		var entries []json.RawMessage
		if err := json.Unmarshal(value, &entries); err != nil {
			return guard, fmt.Errorf("%s: %w", field, err)
		}
		for i, entry := range entries {
			if !bytes.HasPrefix(bytes.TrimSpace(entry), []byte("{")) {
				return guard, fmt.Errorf("%s[%d] must be an object", field, i)
			}
			var entryFields map[string]json.RawMessage
			if err := json.Unmarshal(entry, &entryFields); err != nil {
				return guard, fmt.Errorf("%s[%d]: %w", field, i, err)
			}
			for key, value := range entryFields {
				if (strings.EqualFold(key, "path") || strings.EqualFold(key, capField)) && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
					return guard, fmt.Errorf("%s[%d].%s must not be null", field, i, key)
				}
			}
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if strict {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(&guard); err != nil {
		return guard, err
	}
	return guard, validateDiskGuard(guard, "")
}

// validateDiskGuard checks populated controls independently of JSON decoding.
// An empty goos accepts either supported absolute path form for config writes;
// the worker supplies its actual OS before any filesystem query.
func validateDiskGuard(guard DiskGuard, goos string) error {
	if len(guard.SharedCacheBudgets) > MaxSharedCacheRoots {
		return fmt.Errorf("shared_cache_budgets exceeds %d roots", MaxSharedCacheRoots)
	}
	if guard.MinFreeBytes != nil && *guard.MinFreeBytes <= 0 {
		return fmt.Errorf("min_free_bytes must be a positive integer when present")
	}
	for i, mount := range guard.BackingMounts {
		if mount.MinFreeBytes <= 0 {
			return fmt.Errorf("backing_mounts[%d].min_free_bytes must be a positive integer", i)
		}
		if err := validateDiskGuardPath(mount.Path, goos); err != nil {
			return fmt.Errorf("backing_mounts[%d].path: %w", i, err)
		}
	}
	for i, budget := range guard.SharedCacheBudgets {
		if budget.MaxBytes <= 0 {
			return fmt.Errorf("shared_cache_budgets[%d].max_bytes must be a positive integer", i)
		}
		if err := validateSharedCachePath(budget.Path, goos); err != nil {
			return fmt.Errorf("shared_cache_budgets[%d].path: %w", i, err)
		}
		for j := 0; j < i; j++ {
			if sharedCachePathsOverlap(budget.Path, guard.SharedCacheBudgets[j].Path) {
				return fmt.Errorf("shared_cache_budgets[%d].path overlaps shared_cache_budgets[%d].path", i, j)
			}
		}
	}
	return nil
}

func validateDiskGuardPath(value, goos string) error {
	if err := ValidateHostAbsPath(value); err != nil {
		return err
	}
	windows := len(value) >= 3 && asciiLetter(value[0]) && value[1] == ':'
	if (goos == "windows" && !windows) || (goos != "" && goos != "windows" && windows) {
		return fmt.Errorf("path %q must be absolute on target OS %s", value, goos)
	}
	clean := value
	if windows {
		clean = strings.ReplaceAll(value[2:], `\`, "/")
		if strings.ContainsAny(clean, `<>:"|?*`) {
			return fmt.Errorf("path %q contains invalid Windows characters", value)
		}
		for _, part := range strings.Split(clean[1:], "/") {
			if part != "" && (strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || diskGuardWindowsDevice(part)) {
				return fmt.Errorf("path %q contains an unsafe Windows component", value)
			}
		}
	} else if strings.ContainsRune(clean, '\\') {
		return fmt.Errorf("path %q must use POSIX separators", value)
	}
	if path.Clean(clean) != clean {
		return fmt.Errorf("path %q must be an absolute clean path", value)
	}
	return nil
}

func diskGuardWindowsDevice(part string) bool {
	name, _, _ := strings.Cut(strings.ToUpper(part), ".")
	switch name {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	return len(name) == 4 && (strings.HasPrefix(name, "COM") || strings.HasPrefix(name, "LPT")) && name[3] >= '1' && name[3] <= '9'
}

// ValidateSharedCacheRoot performs native lexical safety checks for one cache
// root. remoteRoot is required; lockRoot may be empty before lock-root resolution.
// Callers must separately check filesystem identity, ownership, links/reparse
// points and leases, and report a failed root without abandoning unrelated roots.
func ValidateSharedCacheRoot(cachePath, remoteRoot, lockRoot string) error {
	if err := validateSharedCachePath(cachePath, runtime.GOOS); err != nil {
		return err
	}
	if err := validateDiskGuardPath(remoteRoot, runtime.GOOS); err != nil {
		return fmt.Errorf("remote_root: %w", err)
	}
	// Never trim a remote root or an ancestor containing it. Dedicated roots
	// inside it are permitted outside the worker-owned namespaces below.
	if sharedCachePathWithin(remoteRoot, cachePath) {
		return fmt.Errorf("shared cache path %q contains remote_root", cachePath)
	}
	for _, name := range []string{"Projects", "Common"} {
		protected := strings.TrimRight(remoteRoot, `/\`) + "/" + name
		if sharedCachePathsOverlap(cachePath, protected) {
			return fmt.Errorf("shared cache path %q overlaps protected %s namespace", cachePath, name)
		}
	}
	for cur := sharedCacheFoldPath(cachePath); cur != "." && cur != "/"; cur = path.Dir(cur) {
		part := path.Base(cur)
		// Common remote-root ancestors are installation paths, not cache
		// namespaces (for example a checkout below .ws-worktrees).
		reserved := strings.HasPrefix(part, ".ws-") && !sharedCachePathWithin(remoteRoot, cur)
		if reserved || part == ".ws" || part == ".werkschaft" || strings.HasPrefix(part, "ws@") {
			return fmt.Errorf("shared cache path %q contains a protected control/lock namespace", cachePath)
		}
	}
	if lockRoot != "" {
		if err := validateDiskGuardPath(lockRoot, runtime.GOOS); err != nil {
			return fmt.Errorf("lock root: %w", err)
		}
		if sharedCachePathsOverlap(cachePath, lockRoot) {
			return fmt.Errorf("shared cache path %q overlaps lock root", cachePath)
		}
	}
	return nil
}

func validateSharedCachePath(value, goos string) error {
	if err := validateDiskGuardPath(value, goos); err != nil {
		return err
	}
	folded := sharedCacheFoldPath(value)
	if folded == "/" || (len(folded) == 3 && folded[1:] == ":/") {
		return fmt.Errorf("shared cache path %q must not be a filesystem root", value)
	}
	// Keep the existing shared-storage protection independently of the
	// configured remote root. Deeper dedicated roots remain eligible.
	if folded == "/storage" || path.Dir(folded) == "/storage" {
		return fmt.Errorf("shared cache path %q is protected shared storage", value)
	}
	return nil
}

// Fold both case and drive separators even on case-sensitive controllers so
// configurations cannot enroll aliases or overlapping roots on another host.
func sharedCacheFoldPath(value string) string {
	return strings.ToLower(strings.ReplaceAll(value, `\`, "/"))
}

func sharedCachePathWithin(value, root string) bool {
	value, root = sharedCacheFoldPath(value), sharedCacheFoldPath(root)
	return value == root || strings.HasPrefix(value, strings.TrimRight(root, "/")+"/")
}

func sharedCachePathsOverlap(a, b string) bool {
	return sharedCachePathWithin(a, b) || sharedCachePathWithin(b, a)
}
