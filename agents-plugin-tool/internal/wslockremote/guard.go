package wslockremote

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NormalizeGuardProcessName normalizes a configured or running process image
// name for guard matching: trim whitespace, extract the basename, lowercase,
// and strip a trailing .exe.
func NormalizeGuardProcessName(name string) string {
	name = strings.TrimSpace(name)
	if at := strings.LastIndexAny(name, `/\`); at >= 0 {
		name = name[at+1:]
	}
	return strings.TrimSuffix(strings.ToLower(name), ".exe")
}

// ValidateProcessGuards validates literal guard_processes entries and opt-in
// guard_process_globs patterns. Literals keep the legacy literal-only contract;
// globs are validated with path.Match after case and trailing-.exe normalization.
func ValidateProcessGuards(literals, globs []string) error {
	if err := ValidateGuardProcesses(literals); err != nil {
		return err
	}
	if len(literals)+len(globs) > maxGuardProcs {
		return fmt.Errorf("guard_processes and guard_process_globs must have at most %d entries combined", maxGuardProcs)
	}
	for _, glob := range globs {
		if err := validateGuardProcessGlob(glob); err != nil {
			return err
		}
	}
	return nil
}

func validateGuardProcessGlob(glob string) error {
	if glob == "" || strings.TrimSpace(glob) != glob || len(glob) > 256 || !utf8.ValidString(glob) {
		return fmt.Errorf("guard_process_globs entry %q must be non-empty, trimmed, and valid UTF-8", glob)
	}
	if strings.ContainsAny(glob, "/\\") {
		return fmt.Errorf("guard_process_globs entry %q must be a process name pattern without path separators", glob)
	}
	for _, r := range glob {
		if unicode.IsControl(r) {
			return fmt.Errorf("guard_process_globs entry %q contains a control character", glob)
		}
	}
	pattern := NormalizeGuardProcessName(glob)
	if pattern == "" {
		return fmt.Errorf("guard_process_globs entry %q normalizes to an empty pattern", glob)
	}
	if _, err := path.Match(pattern, ""); err != nil {
		return fmt.Errorf("guard_process_globs entry %q is not a valid pattern: %w", glob, err)
	}
	if isUniversalGuardGlob(pattern) {
		return fmt.Errorf("guard_process_globs entry %q matches every process name", glob)
	}
	return nil
}

// isUniversalGuardGlob reports whether a normalized pattern matches every
// nonempty normalized process name: only * and ?, with at least one * and at
// most one ?. Character classes such as [*] are not universal.
func isUniversalGuardGlob(pattern string) bool {
	stars, questions := 0, 0
	for _, r := range pattern {
		switch r {
		case '*':
			stars++
		case '?':
			questions++
		default:
			return false
		}
	}
	return stars > 0 && questions <= 1
}

// decodeGuardProcessGlobsJSON rejects null and non-string values, including
// null elements, that encoding/json would otherwise coerce to zero values.
func decodeGuardProcessGlobsJSON(raw json.RawMessage) ([]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, fmt.Errorf("guard_process_globs must not be null")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, fmt.Errorf("guard_process_globs must be an array of strings: %w", err)
	}
	globs := make([]string, 0, len(items))
	for _, item := range items {
		elem := bytes.TrimSpace(item)
		if bytes.Equal(elem, []byte("null")) {
			return nil, fmt.Errorf("guard_process_globs entries must be strings, not null")
		}
		var glob string
		if err := json.Unmarshal(elem, &glob); err != nil {
			return nil, fmt.Errorf("guard_process_globs entries must be strings: %w", err)
		}
		globs = append(globs, glob)
	}
	return globs, nil
}
