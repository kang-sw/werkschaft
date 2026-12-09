// Package wslockremote defines machine-local SSH offload profiles.
package wslockremote

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kang-sw/devenv/internal/wslock"
)

const ProfilesConfigKey = "exec.lock_profiles"

const SyncExcludesConfigKey = "exec.lock_sync_excludes"

type Profile struct {
	Host              string   `json:"host"`
	User              string   `json:"user,omitempty"`
	Port              int      `json:"port,omitempty"`
	IdentityFile      string   `json:"identity_file,omitempty"`
	RemoteRoot        string   `json:"remote_root"`
	KeepaliveSec      int      `json:"keepalive_sec,omitempty"`
	DefaultTimeoutSec int      `json:"default_timeout_sec,omitempty"`
	RemoteBinPath     string   `json:"remote_bin_path,omitempty"`
	SyncExcludes      []string `json:"sync_excludes,omitempty"`
	OSHint            string   `json:"os_hint,omitempty"`

	// Wave 2b additive fields. Lenient reads let older daemons ignore them.
	SyncDriver        string `json:"sync_driver,omitempty"`
	SyncExternalCmd   string `json:"sync_external_cmd,omitempty"`
	SymlinkPolicy     string `json:"symlink_policy,omitempty"`
	PruneTTLHours     int    `json:"prune_ttl_hours,omitempty"`
	PruneMaxBytes     int64  `json:"prune_max_bytes,omitempty"`
	ProbeCPUPercent   int    `json:"probe_cpu_percent,omitempty"`
	ProbeCPUWindowSec int    `json:"probe_cpu_window_sec,omitempty"`

	// Shared remote Go build cache pruning (T0 additive; lenient reads ignore).
	PruneGocacheMaxBytes     int64 `json:"prune_gocache_max_bytes,omitempty"`
	PruneGocacheProtectHours int   `json:"prune_gocache_protect_hours,omitempty"`
}

// Wave 2b profile defaults applied when the field is zero.
const (
	DefaultPruneTTLHours     = 168
	DefaultProbeCPUPercent   = 150
	DefaultProbeCPUWindowSec = 10
	MaxProbeTimeoutSec       = 3600
)

// Shared remote Go build cache prune defaults applied when the field is zero.
const (
	DefaultPruneGocacheMaxBytes     int64 = 20 << 30
	DefaultPruneGocacheProtectHours       = 6
)

// EffectiveSyncDriver returns the configured driver or SyncDriverAuto.
func (p Profile) EffectiveSyncDriver() string {
	if p.SyncDriver == "" {
		return SyncDriverAuto
	}
	return p.SyncDriver
}

// EffectiveSymlinkPolicy returns the configured policy or SymlinkPreserve.
func (p Profile) EffectiveSymlinkPolicy() string {
	if p.SymlinkPolicy == "" {
		return SymlinkPreserve
	}
	return p.SymlinkPolicy
}

// EffectivePruneTTLHours returns the configured idle TTL or the 168h default.
func (p Profile) EffectivePruneTTLHours() int {
	if p.PruneTTLHours == 0 {
		return DefaultPruneTTLHours
	}
	return p.PruneTTLHours
}

// EffectivePruneGocacheMaxBytes returns the configured shared Go build cache
// cap in bytes, the 20 GiB default when zero, or the negative disable sentinel.
func (p Profile) EffectivePruneGocacheMaxBytes() int64 {
	if p.PruneGocacheMaxBytes == 0 {
		return DefaultPruneGocacheMaxBytes
	}
	return p.PruneGocacheMaxBytes
}

// EffectivePruneGocacheProtectHours returns the configured minimum-age window
// in hours for shared Go build cache pruning, or the 6h default when zero.
func (p Profile) EffectivePruneGocacheProtectHours() int {
	if p.PruneGocacheProtectHours == 0 {
		return DefaultPruneGocacheProtectHours
	}
	return p.PruneGocacheProtectHours
}

// EffectiveProbeCPU returns the probe breaker threshold (percent of one core)
// and rolling window in seconds, applying the 150% / 10s defaults.
func (p Profile) EffectiveProbeCPU() (percent, windowSec int) {
	percent, windowSec = p.ProbeCPUPercent, p.ProbeCPUWindowSec
	if percent == 0 {
		percent = DefaultProbeCPUPercent
	}
	if windowSec == 0 {
		windowSec = DefaultProbeCPUWindowSec
	}
	return percent, windowSec
}

var profileName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$`)

func ValidateProfileName(name string) error {
	if !profileName.MatchString(name) {
		return fmt.Errorf("invalid profile name %q: expected a safe token of 1..64 characters", name)
	}
	if strings.EqualFold(name, "local") {
		return fmt.Errorf("invalid profile name %q: %q is reserved", name, "local")
	}
	return nil
}

// ParseProfiles ignores unknown fields for forward-compatible reads.
func ParseProfiles(raw string) (map[string]Profile, error) { return parseProfiles(raw, false) }

// ValidateProfilesJSON rejects unknown fields on writes.
func ValidateProfilesJSON(raw string) error { _, err := parseProfiles(raw, true); return err }
func parseProfiles(raw string, strict bool) (map[string]Profile, error) {
	if !strings.HasPrefix(strings.TrimSpace(raw), "{") {
		return nil, fmt.Errorf("%s must be a JSON object", ProfilesConfigKey)
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return nil, fmt.Errorf("%s: %w", ProfilesConfigKey, err)
	}
	profiles := make(map[string]Profile, len(entries))
	for name, data := range entries {
		if err := ValidateProfileName(name); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(strings.TrimSpace(string(data)), "{") {
			return nil, fmt.Errorf("profile %q must be an object", name)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			return nil, err
		}
		for field, value := range fields {
			switch field {
			case "host", "user", "port", "identity_file", "remote_root", "keepalive_sec", "default_timeout_sec", "remote_bin_path", "sync_excludes", "os_hint",
				"sync_driver", "sync_external_cmd", "symlink_policy", "prune_ttl_hours", "prune_max_bytes", "probe_cpu_percent", "probe_cpu_window_sec":
				if string(value) == "null" {
					return nil, fmt.Errorf("profile %q: %s must not be null", name, field)
				}
			case "prune_gocache_max_bytes", "prune_gocache_protect_hours":
				if string(value) == "null" {
					return nil, fmt.Errorf("profile %q: %s must not be null", name, field)
				}
			}
		}
		var p Profile
		dec := json.NewDecoder(strings.NewReader(string(data)))
		if strict {
			dec.DisallowUnknownFields()
		}
		if err := dec.Decode(&p); err != nil {
			return nil, fmt.Errorf("profile %q: %w", name, err)
		}
		if err := p.validate(); err != nil {
			return nil, fmt.Errorf("profile %q: %w", name, err)
		}
		profiles[name] = p
	}
	return profiles, nil
}
func safeToken(s string, path bool) bool {
	if strings.HasPrefix(s, "-") {
		return false
	}
	for i, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune("; &|"+string(rune(96))+"$()<>\"'*?[]{}!#~", r) {
			return false
		}
		if r == '\\' && !path {
			return false
		}
		if r == ':' && (!path || i != 1 || !asciiLetter(s[0])) {
			return false
		}
		if r > 127 || !(asciiLetter(byte(r)) || r >= '0' && r <= '9' || strings.ContainsRune("._-@/\\:", r)) {
			return false
		}
	}
	return true
}
func asciiLetter(c byte) bool { return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' }
func absolutePath(s string) bool {
	if s == "" || !safeToken(s, true) {
		return false
	}
	windows := len(s) >= 3 && asciiLetter(s[0]) && s[1] == ':' && (s[2] == '/' || s[2] == '\\')
	if !strings.HasPrefix(s, "/") && !windows {
		return false
	}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return false
		}
	}
	return true
}
func (p Profile) validate() error {
	for _, f := range []struct {
		name, value string
		path        bool
	}{{"host", p.Host, false}, {"user", p.User, false}, {"identity_file", p.IdentityFile, true}} {
		if !safeToken(f.value, f.path) || f.name == "host" && f.value == "" {
			return fmt.Errorf("%s is missing or unsafe", f.name)
		}
	}
	if p.Port < 0 || p.Port > 65535 {
		return fmt.Errorf("port must be 0 or 1..65535")
	}
	if !absolutePath(p.RemoteRoot) {
		return fmt.Errorf("remote_root must be a safe absolute path without .. segments")
	}
	if p.RemoteBinPath != "" && !absolutePath(p.RemoteBinPath) {
		return fmt.Errorf("remote_bin_path must be a safe absolute path without .. segments")
	}
	if p.KeepaliveSec != 0 && (p.KeepaliveSec < 5 || p.KeepaliveSec > 3600) {
		return fmt.Errorf("keepalive_sec must be 0 or 5..3600")
	}
	if err := wslock.ValidateTimeoutSec(int64(p.DefaultTimeoutSec)); err != nil {
		return fmt.Errorf("default_timeout_sec: %w", err)
	}
	switch p.OSHint {
	case "", "windows", "linux", "darwin":
	default:
		return fmt.Errorf("os_hint must be windows, linux, or darwin")
	}
	if len(p.SyncExcludes) > 128 {
		return fmt.Errorf("sync_excludes must have at most 128 entries")
	}
	for _, s := range p.SyncExcludes {
		if s == "" || len(s) > 256 || strings.ContainsAny(s, "\r\n\x00") {
			return fmt.Errorf("sync_excludes entries must be 1..256 bytes without newline or NUL")
		}
	}
	switch p.SyncDriver {
	case "", SyncDriverAuto, SyncDriverRsync, SyncDriverSftp, SyncDriverTar, SyncDriverNone, SyncDriverExternal:
	default:
		return fmt.Errorf("sync_driver must be auto, rsync, sftp, tar, none, or external")
	}
	if p.SyncDriver == SyncDriverExternal {
		if p.SyncExternalCmd == "" || len(p.SyncExternalCmd) > 4096 || strings.ContainsAny(p.SyncExternalCmd, "\r\n\x00") {
			return fmt.Errorf("sync_external_cmd must be 1..4096 bytes without newline or NUL when sync_driver is external")
		}
	} else if p.SyncExternalCmd != "" {
		return fmt.Errorf("sync_external_cmd requires sync_driver external")
	}
	switch p.SymlinkPolicy {
	case "", SymlinkPreserve, SymlinkSkip, SymlinkError:
	default:
		return fmt.Errorf("symlink_policy must be preserve, skip, or error")
	}
	if p.PruneTTLHours < 0 || p.PruneTTLHours > 87600 {
		return fmt.Errorf("prune_ttl_hours must be 0 (default 168) or 1..87600")
	}
	if p.PruneMaxBytes < 0 {
		return fmt.Errorf("prune_max_bytes must be 0 (TTL only) or positive")
	}
	// Negative prune_gocache_max_bytes intentionally disables Go cache pruning.
	if p.PruneGocacheProtectHours < 0 || p.PruneGocacheProtectHours > 87600 {
		return fmt.Errorf("prune_gocache_protect_hours must be 0 (default %d) or 1..87600", DefaultPruneGocacheProtectHours)
	}
	if p.ProbeCPUPercent != 0 && (p.ProbeCPUPercent < 10 || p.ProbeCPUPercent > 12800) {
		return fmt.Errorf("probe_cpu_percent must be 0 (default 150) or 10..12800")
	}
	if p.ProbeCPUWindowSec != 0 && (p.ProbeCPUWindowSec < 2 || p.ProbeCPUWindowSec > 600) {
		return fmt.Errorf("probe_cpu_window_sec must be 0 (default 10) or 2..600")
	}
	return nil
}

// EffectiveTimeoutSec is the single invocation/profile precedence rule. Hosted
// launch stores its result before constructing argv; standalone preparation
// uses it before creating the start message and lifecycle wakes. When
// explicitSet is true, invocation (including 0) overrides DefaultTimeoutSec.
func (p Profile) EffectiveTimeoutSec(invocation int, explicitSet ...bool) int {
	if len(explicitSet) > 0 && explicitSet[0] {
		return invocation
	}
	if invocation > 0 {
		return invocation
	}
	return p.DefaultTimeoutSec
}

func (p Profile) Keepalive() time.Duration {
	if p.KeepaliveSec == 0 {
		return 60 * time.Second
	}
	return time.Duration(p.KeepaliveSec) * time.Second
}

// SSHArgs returns argv after ssh; callers pass it directly to a process API.
func (p Profile) SSHArgs(remoteCommand ...string) []string {
	// Three missed probes cover the controller's silence budget.
	interval := int(p.Keepalive()/time.Second) / 3
	if interval < 1 {
		interval = 1
	}
	args := []string{"-T", "-o", "BatchMode=yes", "-o", "ServerAliveInterval=" + strconv.Itoa(interval), "-o", "ServerAliveCountMax=3"}
	if p.Port != 0 {
		args = append(args, "-p", strconv.Itoa(p.Port))
	}
	if p.IdentityFile != "" {
		args = append(args, "-i", p.IdentityFile)
	}
	if p.User != "" {
		args = append(args, "-l", p.User)
	}
	args = append(args, "--", p.Host)
	return append(args, remoteCommand...)
}
