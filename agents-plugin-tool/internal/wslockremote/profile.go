// Package wslockremote defines machine-local SSH offload profiles.
package wslockremote

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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

	// Wave 2d additive fields. Lenient reads let older daemons ignore them.
	ControlTransport  string            `json:"control_transport,omitempty"`
	RemoteLinks       map[string]string `json:"remote_links,omitempty"`
	RemoteEnv         map[string]string `json:"remote_env,omitempty"`
	MaxCPUCount       int               `json:"max_cpu_count,omitempty"`
	GuardProcesses    []string          `json:"guard_processes,omitempty"`
	GuardProcessGlobs []string          `json:"guard_process_globs,omitempty"`
	GuardOverrideFile string            `json:"guard_override_file,omitempty"`
	FetchExcludes     []string          `json:"fetch_excludes,omitempty"`
	FetchIncludes     []string          `json:"fetch_includes,omitempty"`

	// Shared remote Go build cache pruning (T0 additive; lenient reads ignore).
	PruneGocacheMaxBytes     int64 `json:"prune_gocache_max_bytes,omitempty"`
	PruneGocacheProtectHours int   `json:"prune_gocache_protect_hours,omitempty"`

	// Transfer compression override (T0 additive; lenient reads normalize unknown values to auto).
	// Empty is CompressionAuto.
	Compression string `json:"compression,omitempty"`

	// Remote storage watermark and job-entry free-space warning (T0 additive;
	// lenient reads ignore). Zero disables each limit.
	PruneMinFreeBytes int64 `json:"prune_min_free_bytes,omitempty"`
	WarnFreeBytes     int64 `json:"warn_free_bytes,omitempty"`

	// Idle-workspace build-cache subpath budget (T0 additive; lenient reads
	// ignore). A zero cap or an empty list disables subpath trimming.
	PruneCacheSubpaths []string `json:"prune_cache_subpaths,omitempty"`
	PruneCacheMaxBytes int64    `json:"prune_cache_max_bytes,omitempty"`
}

// Transfer compression settings selectable through Profile.Compression.
const (
	CompressionAuto    = "auto"
	CompressionFastest = "fastest"
	CompressionDefault = "default"
	CompressionBetter  = "better"
	CompressionOff     = "off"
)

// EffectiveCompression returns the configured compression or CompressionAuto.
func (p Profile) EffectiveCompression() string {
	if p.Compression == "" {
		return CompressionAuto
	}
	return p.Compression
}

// Wave 2b profile defaults applied when the field is zero.
const (
	DefaultPruneTTLHours     = 168
	DefaultProbeCPUPercent   = 150
	DefaultProbeCPUWindowSec = 10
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

// EffectiveControlTransport returns the configured control transport, or
// auto-selects ControlTransportTunnel for Windows targets (os_hint or cachedOS)
// and ControlTransportStdio otherwise.
func (p Profile) EffectiveControlTransport(cachedOS string) string {
	if p.ControlTransport != "" {
		return p.ControlTransport
	}
	targetOS := p.OSHint
	if targetOS == "" {
		targetOS = cachedOS
	}
	if strings.EqualFold(targetOS, "windows") {
		return ControlTransportTunnel
	}
	return ControlTransportStdio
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

var profileFields = []string{
	"host", "user", "port", "identity_file", "remote_root", "keepalive_sec", "default_timeout_sec", "remote_bin_path", "sync_excludes", "os_hint",
	"sync_driver", "sync_external_cmd", "symlink_policy", "prune_ttl_hours", "prune_max_bytes", "probe_cpu_percent", "probe_cpu_window_sec",
	"control_transport", "remote_links", "remote_env", "max_cpu_count", "guard_processes", "guard_process_globs", "guard_override_file", "fetch_excludes", "fetch_includes", "prune_gocache_max_bytes", "prune_gocache_protect_hours", "compression",
	"prune_min_free_bytes", "warn_free_bytes", "prune_cache_subpaths", "prune_cache_max_bytes",
}

func canonicalProfileField(field string) string {
	for _, known := range profileFields {
		if strings.EqualFold(field, known) {
			return known
		}
	}
	return ""
}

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
			canonical := canonicalProfileField(field)
			if canonical == "" {
				continue
			}
			if string(bytes.TrimSpace(value)) == "null" {
				return nil, fmt.Errorf("profile %q: %s must not be null", name, field)
			}
			if canonical == "remote_links" || canonical == "remote_env" {
				if err := rejectNullMapValues(canonical, value); err != nil {
					return nil, fmt.Errorf("profile %q: %w", name, err)
				}
			}
			if canonical == "guard_process_globs" && !utf8.Valid(value) {
				return nil, fmt.Errorf("profile %q: %s must be valid UTF-8", name, field)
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
		if !strict && !validCompression(p.Compression) {
			p.Compression = ""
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
	if !validCompression(p.Compression) {
		return fmt.Errorf("compression must be auto, fastest, default, better, or off")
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
	if err := ValidatePruneStorageLimits(p.PruneMinFreeBytes, p.WarnFreeBytes, p.PruneCacheMaxBytes); err != nil {
		return err
	}
	if _, err := ValidatePruneCacheSubpaths(p.PruneCacheSubpaths); err != nil {
		return err
	}
	if p.ProbeCPUPercent != 0 && (p.ProbeCPUPercent < 10 || p.ProbeCPUPercent > 12800) {
		return fmt.Errorf("probe_cpu_percent must be 0 (default 150) or 10..12800")
	}
	if p.ProbeCPUWindowSec != 0 && (p.ProbeCPUWindowSec < 2 || p.ProbeCPUWindowSec > 600) {
		return fmt.Errorf("probe_cpu_window_sec must be 0 (default 10) or 2..600")
	}
	switch p.ControlTransport {
	case "", ControlTransportStdio, ControlTransportTunnel:
	default:
		return fmt.Errorf("control_transport must be stdio or tunnel")
	}
	if _, err := ValidateRemoteLinks(p.RemoteLinks); err != nil {
		return err
	}
	if err := ValidateRemoteEnv(p.RemoteEnv); err != nil {
		return err
	}
	if p.MaxCPUCount < 0 {
		return fmt.Errorf("max_cpu_count must be 0 (unset) or positive")
	}
	if err := ValidateProcessGuards(p.GuardProcesses, p.GuardProcessGlobs); err != nil {
		return err
	}
	if err := ValidateGuardOverrideFile(p.GuardOverrideFile); err != nil {
		return err
	}
	if err := ValidateFetchPatterns(p.FetchIncludes, "fetch_includes"); err != nil {
		return err
	}
	if err := ValidateFetchPatterns(p.FetchExcludes, "fetch_excludes"); err != nil {
		return err
	}
	return nil
}

func validCompression(value string) bool {
	switch value {
	case "", CompressionAuto, CompressionFastest, CompressionDefault, CompressionBetter, CompressionOff:
		return true
	default:
		return false
	}
}

const (
	maxRemoteLinks     = 64
	maxFetchFilterPats = 128
	maxGuardProcs      = 128
	maxCacheSubpaths   = 64
)

// ValidatePruneStorageLimits rejects negative storage limits; zero disables each.
func ValidatePruneStorageLimits(minFree, warnFree, cacheMax int64) error {
	if minFree < 0 {
		return fmt.Errorf("prune_min_free_bytes must be 0 (disabled) or positive")
	}
	if warnFree < 0 {
		return fmt.Errorf("warn_free_bytes must be 0 (disabled) or positive")
	}
	if cacheMax < 0 {
		return fmt.Errorf("prune_cache_max_bytes must be 0 (disabled) or positive")
	}
	return nil
}

// ValidatePruneCacheSubpaths validates prune_cache_subpaths entries as portable
// workspace-relative directories (ValidateRelPath: no absolute paths, .., the
// workspace root, or control characters) and returns them normalized in input
// order. It rejects worker-owned .ws-staging/.ws-ephemeral segments,
// duplicates, and nested entries, so every configured root is trimmed at most
// once. Symlink and junction escapes are refused at prune time by Lstat
// confinement, which never follows links.
func ValidatePruneCacheSubpaths(subpaths []string) ([]string, error) {
	if len(subpaths) == 0 {
		return nil, nil
	}
	if len(subpaths) > maxCacheSubpaths {
		return nil, fmt.Errorf("prune_cache_subpaths must have at most %d entries", maxCacheSubpaths)
	}
	out := make([]string, 0, len(subpaths))
	folded := make(map[string]string, len(subpaths))
	for _, raw := range subpaths {
		if len(raw) > 256 {
			return nil, fmt.Errorf("prune_cache_subpaths entry %q exceeds 256 bytes", raw)
		}
		clean, err := ValidateRelPath(raw)
		if err != nil {
			return nil, fmt.Errorf("prune_cache_subpaths entry %q: %w", raw, err)
		}
		for _, part := range strings.Split(clean, "/") {
			if part == ".ws-staging" || part == ".ws-ephemeral" {
				return nil, fmt.Errorf("prune_cache_subpaths entry %q is reserved for worker-owned transfers", raw)
			}
		}
		foldedClean := strings.ToLower(clean)
		if prev, dup := folded[foldedClean]; dup {
			return nil, fmt.Errorf("prune_cache_subpaths entries %q and %q normalize to the same path %q", prev, raw, clean)
		}
		folded[foldedClean] = raw
		out = append(out, clean)
	}
	for _, p := range out {
		for cur := path.Dir(p); cur != "." && cur != "/"; cur = path.Dir(cur) {
			if _, overlap := folded[strings.ToLower(cur)]; overlap {
				return nil, fmt.Errorf("prune_cache_subpaths entries %q and %q overlap", cur, p)
			}
		}
	}
	return out, nil
}

// ValidateFetchPatterns validates fetch_includes / fetch_excludes patterns.
// Each entry must be a non-empty trimmed glob pattern without control
// characters and must pass path.Match syntax validation.
func ValidateFetchPatterns(patterns []string, field string) error {
	if field == "" {
		field = "fetch_patterns"
	}
	if len(patterns) > maxFetchFilterPats {
		return fmt.Errorf("%s must have at most %d entries", field, maxFetchFilterPats)
	}
	for _, p := range patterns {
		if p == "" || strings.TrimSpace(p) != p {
			return fmt.Errorf("%s entry %q must be non-empty and trimmed", field, p)
		}
		if len(p) > 256 {
			return fmt.Errorf("%s entry %q exceeds 256 bytes", field, p)
		}
		if !utf8.ValidString(p) {
			return fmt.Errorf("%s entry %q is not valid UTF-8", field, p)
		}
		for _, r := range p {
			if unicode.IsControl(r) {
				return fmt.Errorf("%s entry %q contains a control character", field, p)
			}
		}
		if _, err := path.Match(strings.ReplaceAll(p, `\`, `/`), ""); err != nil {
			return fmt.Errorf("%s entry %q: %w", field, p, err)
		}
	}
	return nil
}

func rejectNullMapValues(field string, raw json.RawMessage) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil // let typed Decode report the schema/type error
	}
	for k, v := range m {
		if string(bytes.TrimSpace(v)) == "null" {
			return fmt.Errorf("%s[%q] must not be null", field, k)
		}
	}
	return nil
}

// RemoteLinkRoots returns the sorted, deduplicated ValidateRelPath-normalized
// workdir-relative roots declared in links.
func RemoteLinkRoots(links map[string]string) []string {
	if len(links) == 0 {
		return nil
	}
	roots := make([]string, 0, len(links))
	seen := make(map[string]bool, len(links))
	for rawKey := range links {
		clean, err := ValidateRelPath(rawKey)
		if err != nil || seen[clean] {
			continue
		}
		seen[clean] = true
		roots = append(roots, clean)
	}
	if len(roots) == 0 {
		return nil
	}
	slices.Sort(roots)
	return roots
}

// escapeSyncExcludeLiteral escapes glob syntax for a normalized relative link
// root. ValidateRelPath already rejects \ ? *; escaping only when a wildcard
// opener (*, ?, [) is present ensures both Go's path.Match and rsync (which
// interprets \ escapes solely in wildcard patterns) match the literal path.
func escapeSyncExcludeLiteral(rel string) string {
	if !strings.ContainsAny(rel, "*?[") {
		return rel
	}
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`).Replace(rel)
}

// RemoteLinkExcludesForSync returns literal-escaped, anchored sync exclude
// patterns relative to syncDir (validated via ValidateSyncRoot) for linkRoots,
// and rejects a syncDir that equals or lies inside any link root. Patterns omit
// a trailing slash so Windows NTFS Directory Junctions (Go os.ModeIrregular)
// match uniformly across sync drivers.
func RemoteLinkExcludesForSync(linkRoots []string, syncDir string) ([]string, error) {
	cleanDir, err := ValidateSyncRoot(syncDir)
	if err != nil {
		return nil, err
	}
	if len(linkRoots) == 0 {
		return nil, nil
	}
	var out []string
	for _, rawRoot := range linkRoots {
		root, err := ValidateRelPath(rawRoot)
		if err != nil {
			return nil, fmt.Errorf("remote_links key %q: %w", rawRoot, err)
		}
		if cleanDir == "." {
			out = append(out, "/"+escapeSyncExcludeLiteral(root))
			continue
		}
		if cleanDir == root || strings.HasPrefix(cleanDir, root+"/") {
			return nil, fmt.Errorf("sync path %q overlaps remote_links root %q", syncDir, root)
		}
		if strings.HasPrefix(root, cleanDir+"/") {
			out = append(out, "/"+escapeSyncExcludeLiteral(strings.TrimPrefix(root, cleanDir+"/")))
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// ValidateHostAbsPath validates a target-host absolute path (POSIX /... or
// Windows drive X:\... / X:/...) without UNC prefixes, control characters,
// invalid UTF-8, or .. traversal segments.
func ValidateHostAbsPath(s string) error {
	if s == "" || len(s) > 4096 || !utf8.ValidString(s) {
		return fmt.Errorf("host path %q must be non-empty valid UTF-8 within 4096 bytes", s)
	}
	if strings.HasPrefix(s, `\`) || strings.HasPrefix(s, "//") {
		return fmt.Errorf("host path %q must not be a UNC or root-backslash path", s)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return fmt.Errorf("host path %q contains a control character", s)
		}
	}
	isWindowsDrive := len(s) >= 3 && asciiLetter(s[0]) && s[1] == ':' && (s[2] == '/' || s[2] == '\\')
	if !isWindowsDrive && !strings.HasPrefix(s, "/") {
		return fmt.Errorf("host path %q must be an absolute POSIX or Windows drive path", s)
	}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return fmt.Errorf("host path %q must not contain .. traversal", s)
		}
	}
	return nil
}

// ValidateRemoteLinks validates remote_links keys and host targets, rejects
// duplicates/overlaps/reserved names, and returns a normalized key->target map.
func ValidateRemoteLinks(links map[string]string) (map[string]string, error) {
	if len(links) == 0 {
		return nil, nil
	}
	if len(links) > maxRemoteLinks {
		return nil, fmt.Errorf("remote_links must have at most %d entries", maxRemoteLinks)
	}
	roots := make([]string, 0, len(links))
	seen := make(map[string]string, len(links))
	normalized := make(map[string]string, len(links))
	for rawKey, target := range links {
		clean, err := ValidateRelPath(rawKey)
		if err != nil {
			return nil, fmt.Errorf("remote_links key %q: %w", rawKey, err)
		}
		for _, part := range strings.Split(clean, "/") {
			if part == ".ws-staging" || part == ".ws-ephemeral" {
				return nil, fmt.Errorf("remote_links key %q is reserved for worker-owned transfers", rawKey)
			}
		}
		if prev, dup := seen[clean]; dup {
			return nil, fmt.Errorf("remote_links keys %q and %q normalize to the same path %q", prev, rawKey, clean)
		}
		if err := ValidateHostAbsPath(target); err != nil {
			return nil, fmt.Errorf("remote_links[%q]: %w", rawKey, err)
		}
		seen[clean] = rawKey
		normalized[clean] = target
		roots = append(roots, clean)
	}
	slices.Sort(roots)
	for _, r := range roots {
		for cur := path.Dir(r); cur != "."; cur = path.Dir(cur) {
			if _, overlap := seen[cur]; overlap {
				return nil, fmt.Errorf("remote_links paths %q and %q overlap", cur, r)
			}
		}
	}
	return normalized, nil
}

// ValidateRemoteEnv validates profile remote_env keys and values.
func ValidateRemoteEnv(env map[string]string) error {
	for k, v := range env {
		if k == "" || len(k) > 4096 || !utf8.ValidString(k) || strings.ContainsRune(k, '=') {
			return fmt.Errorf("remote_env key %q must be non-empty valid UTF-8 within 4096 bytes without =", k)
		}
		for _, r := range k {
			if unicode.IsControl(r) {
				return fmt.Errorf("remote_env key %q contains a control character", k)
			}
		}
		if strings.ContainsRune(v, 0) {
			return fmt.Errorf("remote_env[%q] value must not contain NUL", k)
		}
	}
	return nil
}

// ValidateGuardProcesses validates profile or start guard_processes entries.
func ValidateGuardProcesses(procs []string) error {
	if len(procs) > maxGuardProcs {
		return fmt.Errorf("guard_processes must have at most %d entries", maxGuardProcs)
	}
	for _, proc := range procs {
		if proc == "" || strings.TrimSpace(proc) != proc || len(proc) > 256 || !utf8.ValidString(proc) {
			return fmt.Errorf("guard_processes entry %q must be non-empty, trimmed, and valid UTF-8", proc)
		}
		if strings.ContainsAny(proc, "/\\") {
			return fmt.Errorf("guard_processes entry %q must be a process name without path separators", proc)
		}
		for _, r := range proc {
			if unicode.IsControl(r) {
				return fmt.Errorf("guard_processes entry %q contains a control character", proc)
			}
		}
	}
	return nil
}

// ValidateGuardOverrideFile validates an optional absolute host path or
// remote_root-relative path for guard_override_file.
func ValidateGuardOverrideFile(s string) error {
	if s == "" {
		return nil
	}
	isAbs := strings.HasPrefix(s, "/") || strings.HasPrefix(s, `\`) || (len(s) >= 2 && asciiLetter(s[0]) && s[1] == ':')
	if isAbs {
		return ValidateHostAbsPath(s)
	}
	_, err := ValidateRelPath(strings.ReplaceAll(s, `\`, `/`))
	return err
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
