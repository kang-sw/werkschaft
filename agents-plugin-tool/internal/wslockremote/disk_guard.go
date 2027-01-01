package wslockremote

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"
)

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
		if strings.EqualFold(field, "min_free_bytes") || strings.EqualFold(field, "require_guard") || strings.EqualFold(field, "backing_mounts") {
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return guard, fmt.Errorf("%s must not be null", field)
			}
		}
		if strings.EqualFold(field, "backing_mounts") {
			var mounts []json.RawMessage
			if err := json.Unmarshal(value, &mounts); err != nil {
				return guard, fmt.Errorf("backing_mounts: %w", err)
			}
			for i, mount := range mounts {
				if !bytes.HasPrefix(bytes.TrimSpace(mount), []byte("{")) {
					return guard, fmt.Errorf("backing_mounts[%d] must be an object", i)
				}
				var mountFields map[string]json.RawMessage
				if err := json.Unmarshal(mount, &mountFields); err != nil {
					return guard, fmt.Errorf("backing_mounts[%d]: %w", i, err)
				}
				for key, value := range mountFields {
					if (strings.EqualFold(key, "path") || strings.EqualFold(key, "min_free_bytes")) && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
						return guard, fmt.Errorf("backing_mounts[%d].%s must not be null", i, key)
					}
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
