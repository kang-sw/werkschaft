// Package wsruntimeupdate fetches, verifies and stages signed ws-mcp runtime
// packages for the desktop shell to switch to. It never executes the
// downloaded binary and never replaces a staged directory in place.
package wsruntimeupdate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

// DefaultPubkey is the built-in runtime update public key (base64 of a
// minisign public key file). Release builds set it with
//
//	go build -ldflags "-X github.com/kang-sw/devenv/internal/wsruntimeupdate.DefaultPubkey=<base64>" ./cmd/ws-mcp
//
// (DefaultPubkeyLDFlag is that symbol). It must stay a string var whose
// initializer is a constant, or -X does not apply.
var DefaultPubkey = ""

// DefaultPubkeyLDFlag is the -X symbol release builds set DefaultPubkey with.
const DefaultPubkeyLDFlag = "github.com/kang-sw/devenv/internal/wsruntimeupdate.DefaultPubkey"

// PubkeyEnv supplies the key only in builds without an embedded
// DefaultPubkey (dev and test builds); a release build ignores it so an
// inherited environment cannot swap the update trust root.
const PubkeyEnv = "WS_RUNTIME_UPDATE_PUBKEY"

// Fetch result statuses.
const (
	StatusInstalled    = "installed"
	StatusPresent      = "present"
	StatusUpToDate     = "up-to-date"
	StatusIncompatible = "incompatible"
	StatusQuarantined  = "quarantined"
	StatusError        = "error"
)

var defaultManifestURLs = map[string]string{
	"stable": "https://github.com/kang-sw/werkschaft/releases/latest/download/ws-mcp-runtime.json",
	"canary": "https://github.com/kang-sw/werkschaft/releases/download/runtime-canary/ws-mcp-runtime.json",
}

// DefaultManifestURL returns the feed URL for channel, or "" when unknown.
func DefaultManifestURL(channel string) string { return defaultManifestURLs[channel] }

// DefaultPlatform is this binary's "<GOOS>-<GOARCH>" platform key.
func DefaultPlatform() string { return runtime.GOOS + "-" + runtime.GOARCH }

// ResolvePubkey picks the explicit key (the --pubkey argument), then the
// built-in key, then — only when no key is built in — the environment. notice
// is non-empty when a set PubkeyEnv was ignored because a key is built in.
//
// The explicit key stays honoured in release builds: it is a deliberate
// command-line argument, and the desktop shell never passes one, so it does
// not widen what an inherited environment can influence.
func ResolvePubkey(explicit string, getenv func(string) string) (key, notice string) {
	if key := strings.TrimSpace(explicit); key != "" {
		return key, ""
	}
	env := ""
	if getenv != nil {
		env = strings.TrimSpace(getenv(PubkeyEnv))
	}
	if builtin := strings.TrimSpace(DefaultPubkey); builtin != "" {
		if env != "" {
			notice = "ignoring $" + PubkeyEnv + ": this build embeds a runtime update public key"
		}
		return builtin, notice
	}
	return env, ""
}

// Options configures one fetch.
type Options struct {
	Channel        string
	Into           string
	ManifestURL    string // default: DefaultManifestURL(Channel)
	Pubkey         string // already resolved; empty is an error
	ShellAPI       int
	CurrentVersion string // empty: never up-to-date
	MCPProtocol    string
	Platform       string // default: DefaultPlatform()
	HTTPClient     *http.Client
	Now            func() time.Time

	limits     unpackLimits
	archiveMax int64
}

// Result is the outcome of one fetch; it is also the CLI's JSON line.
type Result struct {
	Status        string `json:"status"`
	Channel       string `json:"channel"`
	Version       string `json:"version"`
	Dir           string `json:"dir"`
	ArchiveSHA256 string `json:"archive_sha256"`
	MinShellAPI   int    `json:"min_shell_api"`
	MCPProtocol   string `json:"mcp_protocol"`
	Error         string `json:"error"`
	// Reason explains a non-error, non-installing status for humans.
	Reason string `json:"-"`
}

// Fetch checks the feed and stages a newer compatible runtime under Into.
func Fetch(ctx context.Context, opts Options) Result {
	res := Result{Channel: opts.Channel}
	if err := fetch(ctx, opts, &res); err != nil {
		// A failed fetch leaves nothing behind, so it names no directory.
		res.Status, res.Error, res.Dir = StatusError, err.Error(), ""
	}
	return res
}

func fetch(ctx context.Context, opts Options, res *Result) error {
	if _, ok := defaultManifestURLs[opts.Channel]; !ok {
		return fmt.Errorf("unknown runtime channel %q (want stable or canary)", opts.Channel)
	}
	if opts.Into == "" {
		return errors.New("--into is required")
	}
	into, err := filepath.Abs(opts.Into)
	if err != nil {
		return err
	}
	if opts.Pubkey == "" {
		return errors.New("no runtime update public key configured")
	}
	key, err := ParsePublicKey(opts.Pubkey)
	if err != nil {
		return err
	}
	manifestURL := opts.ManifestURL
	if manifestURL == "" {
		manifestURL = DefaultManifestURL(opts.Channel)
	}
	platform := opts.Platform
	if platform == "" {
		platform = DefaultPlatform()
	}
	var current semver
	if opts.CurrentVersion != "" {
		var ok bool
		if current, ok = parseSemver(opts.CurrentVersion); !ok {
			return fmt.Errorf("invalid current version %q", opts.CurrentVersion)
		}
	}
	client := newHTTPClient(opts.HTTPClient)

	raw, err := fetchBytes(ctx, client, manifestURL, maxManifestBytes, manifestTimeout)
	if err != nil {
		return fmt.Errorf("runtime manifest: %w", err)
	}
	sig, err := fetchBytes(ctx, client, manifestURL+".sig", maxSignatureBytes, manifestTimeout)
	if err != nil {
		return fmt.Errorf("runtime manifest signature: %w", err)
	}
	comment, err := key.verifyPayload(string(sig), raw)
	if err != nil {
		return err
	}
	m, err := parseManifest(raw, comment, opts.Channel)
	if err != nil {
		return err
	}
	res.Version, res.MinShellAPI, res.MCPProtocol = m.Version, m.MinShellAPI, m.MCPProtocol

	// Only a strictly higher SemVer precedence installs; equal or lower
	// (including a prerelease of the running release) is up to date.
	if opts.CurrentVersion != "" {
		offered, _ := parseSemver(m.Version)
		if compareSemver(offered, current) <= 0 {
			res.Status = StatusUpToDate
			return nil
		}
	}
	entry, ok := m.Platforms[platform]
	if !ok {
		res.Status, res.Reason = StatusIncompatible, "no runtime package for platform "+platform
		return nil
	}
	if err := validatePlatformEntry(platform, entry); err != nil {
		return err
	}
	res.ArchiveSHA256 = entry.SHA256
	if m.MinShellAPI > opts.ShellAPI {
		res.Status = StatusIncompatible
		res.Reason = fmt.Sprintf("runtime needs shell API %d, this shell provides %d", m.MinShellAPI, opts.ShellAPI)
		return nil
	}
	if m.MCPProtocol != opts.MCPProtocol {
		res.Status = StatusIncompatible
		res.Reason = fmt.Sprintf("runtime MCP protocol %q differs from %q", m.MCPProtocol, opts.MCPProtocol)
		return nil
	}
	return stage(ctx, opts, client, into, platform, m, entry, res)
}

// stage runs under the fetch lock: quarantine and presence checks, download,
// unpack, validation, marker and the final atomic rename.
func stage(ctx context.Context, opts Options, client *http.Client, into, platform string, m Manifest, entry PlatformEntry, res *Result) (err error) {
	name := stageName(m.Version, entry.SHA256)
	final := filepath.Join(into, name)
	res.Dir = final
	if err := os.MkdirAll(into, 0o755); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(into, lockName))
	locked, err := lock.TryLock()
	if err != nil {
		return fmt.Errorf("lock %s: %w", into, err)
	}
	if !locked {
		return fmt.Errorf("another runtime fetch is in progress in %s", into)
	}
	defer lock.Unlock()

	if hit, err := quarantined(into, name, m.Version); err != nil || hit {
		if hit {
			res.Status, res.Reason = StatusQuarantined, name+" is quarantined"
		}
		return err
	}
	if hit, err := existingStage(final, m.Version, entry.SHA256); err != nil || hit {
		if hit {
			res.Status = StatusPresent
		}
		return err
	}
	removeStaleDownloads(into)

	partial := final + partialSuffix
	if err := os.RemoveAll(partial); err != nil {
		return fmt.Errorf("remove stale %s: %w", filepath.Base(partial), err)
	}
	defer func() {
		if err != nil {
			os.RemoveAll(partial)
		}
	}()
	limit := opts.archiveMax
	if limit <= 0 {
		limit = maxArchiveBytes
	}
	archive, err := downloadArchive(ctx, client, into, entry, limit)
	if err != nil {
		return err
	}
	defer os.Remove(archive)
	if err := os.Mkdir(partial, 0o755); err != nil {
		return err
	}
	limits := opts.limits
	if limits.maxBytes <= 0 || limits.maxEntries <= 0 {
		limits = defaultUnpackLimits
	}
	if err := unpackArchive(archive, entry.Format, partial, limits); err != nil {
		return err
	}
	if err := validatePackage(partial, m, platform); err != nil {
		return err
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	if err := writeMarker(partial, Marker{
		SchemaVersion: 1, Version: m.Version, Channel: m.Channel, ArchiveSHA256: entry.SHA256,
		MinShellAPI: m.MinShellAPI, MCPProtocol: m.MCPProtocol, Platform: platform,
		FetchedAt: now().UTC().Format(time.RFC3339),
	}); err != nil {
		return err
	}
	if err := os.Rename(partial, final); err != nil {
		return fmt.Errorf("activate staged runtime: %w", err)
	}
	res.Status = StatusInstalled
	return nil
}
