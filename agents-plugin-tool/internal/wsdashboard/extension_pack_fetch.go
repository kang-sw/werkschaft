package wsdashboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsnetguard"
)

var (
	// errExtensionGitMissing is returned when local git fallback is needed and
	// git is not available on PATH.
	errExtensionGitMissing = errors.New("install Git or use an archive URL")
	// errExtensionGitSchemeRefused is returned when a git clone target uses any
	// scheme other than https:// or ssh://.
	errExtensionGitSchemeRefused = errors.New("local git clone allows only https:// and ssh:// URLs")
)

// extensionSourceOrigin records where an extension marketplace source came from.
type extensionSourceOrigin struct {
	Source        string // configured source string
	SourceKind    string // git | zip | local
	Ref           string // git ref (when SourceKind == "git")
	Commit        string // resolved 40-hex commit (when SourceKind == "git")
	ArchiveSHA256 string // source zip sha256 (when SourceKind == "zip" or "local")
}

// extensionSourceBundle is a fetched and marketplace-parsed extension source,
// backed by either an in-memory zip archive or a temporary cloned directory.
// Callers must call Close when done to clean up any temporary clone directory.
type extensionSourceBundle struct {
	mu         sync.Mutex
	holders    int
	closed     bool
	archive    *companionArchive
	cloneDir   string
	cleanupDir string
	market     ExtensionMarketplace
	origin     extensionSourceOrigin
	inflate    *companionInflate
	sourceURL  string // parsed source URL for same-origin external PAT checks
}

// Retain pins the immutable source tree until Release. Acquisition must precede
// publishing the bundle to a cache that can close it concurrently.
func (b *extensionSourceBundle) Retain() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return false
	}
	b.holders++
	return true
}

func (b *extensionSourceBundle) Release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.holders--
	b.cleanupLocked()
}

// Close retires the cache's ownership; active installs keep their source tree.
func (b *extensionSourceBundle) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.cleanupLocked()
}

func (b *extensionSourceBundle) cleanupLocked() {
	if b.closed && b.holders == 0 && b.cleanupDir != "" {
		_ = os.RemoveAll(b.cleanupDir)
		b.cleanupDir = ""
	}
}

// extensionGitRunner executes a local git command and returns combined output.
type extensionGitRunner func(ctx context.Context, env []string, args ...string) ([]byte, error)

// extensionFetcher fetches extension marketplace sources and external extension
// zips. It shares companionFetcher's SSRF-guarded HTTP client and adds PAT
// Basic auth plus archive-first, local-git-second fallback for Git sources.
type extensionFetcher struct {
	http     *companionFetcher
	lookPath func(file string) (string, error)
	runGit   extensionGitRunner
	tempDir  string
}

func (f *extensionFetcher) httpFetcher() *companionFetcher {
	if f.http == nil {
		f.http = &companionFetcher{}
	}
	return f.http
}

func (f *extensionFetcher) findGit() (string, error) {
	if f.lookPath != nil {
		return f.lookPath("git")
	}
	return exec.LookPath("git")
}

func (f *extensionFetcher) execGit(ctx context.Context, env []string, args ...string) ([]byte, error) {
	if f.runGit != nil {
		return f.runGit(ctx, env, args...)
	}
	gitExe, err := f.findGit()
	if err != nil {
		return nil, err
	}
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, gitExe, args...))
	cmd.Env = env
	return cmd.CombinedOutput()
}

func extensionBasicAuthHeader(token string) string {
	if token == "" {
		return ""
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
}

// fetchSource fetches rawSource (an entry from dashboard.extension_sources)
// using token (optional PAT from wscred) and parses its marketplace.json.
//
// For https:// Git sources:
//  1. Resolves the ref and downloads the zip archive over wsnetguard with the
//     PAT riding as HTTP Basic auth on the source origin.
//  2. Falls back to local git clone ONLY when both archive URL patterns fail
//     (errCompanionNoArchive).
//
// For ssh:// Git sources: uses local git clone directly.
// For https:// .zip sources: downloads the zip over wsnetguard directly.
func (f *extensionFetcher) fetchSource(ctx context.Context, rawSource, token string) (*extensionSourceBundle, error) {
	src, err := parseExtensionSource(rawSource)
	if err != nil {
		return nil, err
	}
	hf := f.httpFetcher()
	ctx, cancel := context.WithTimeout(ctx, hf.limit())
	defer cancel()

	inflate := newCompanionInflate()
	if src.kind == "zip" {
		data, err := hf.get(ctx, src.url, companionGet{
			limit:      companionSourceCap,
			zip:        true,
			authHeader: extensionBasicAuthHeader(token),
		})
		switch {
		case errors.Is(err, errCompanionNotZip):
			return nil, companionFetchFail(err,
				"the URL did not return a zip archive; download the file and import it locally")
		case err != nil:
			return nil, companionFetchStage("the zip could not be downloaded", err)
		}
		sum := sha256.Sum256(data)
		origin := extensionSourceOrigin{
			Source:        src.raw,
			SourceKind:    "zip",
			ArchiveSHA256: hex.EncodeToString(sum[:]),
		}
		return openExtensionArchiveBundle(data, origin, src.url, inflate)
	}

	if src.scheme == "ssh" {
		return f.cloneGitSource(ctx, src, "", "", inflate)
	}

	// https:// Git source: smart-HTTP ref resolution + archive download first.
	csrc := companionSource{
		raw:  src.raw,
		kind: "git",
		url:  src.url,
		site: src.site,
		path: src.path,
		ref:  src.ref,
	}
	authHeader := extensionBasicAuthHeader(token)
	commit, err := hf.resolveGitRefWithAuth(ctx, csrc, authHeader)
	if err != nil {
		var refused *wsnetguard.RefusedError
		if errors.As(err, &refused) {
			return nil, err
		}
		return nil, err
	}
	data, err := hf.gitArchiveWithAuth(ctx, csrc, commit, authHeader)
	if err == nil {
		origin := extensionSourceOrigin{
			Source:     src.raw,
			SourceKind: "git",
			Ref:        src.ref,
			Commit:     commit,
		}
		return openExtensionArchiveBundle(data, origin, src.url, inflate)
	}
	if !errors.Is(err, errCompanionNoArchive) {
		return nil, err
	}
	// Both archive URL patterns failed; fall back to hardened local git clone.
	return f.cloneGitSource(ctx, src, token, commit, inflate)
}

func openExtensionArchiveBundle(data []byte, origin extensionSourceOrigin, sourceURL string, inflate *companionInflate) (*extensionSourceBundle, error) {
	archive, err := openCompanionArchive(data, inflate)
	if err != nil {
		return nil, err
	}
	market, err := readExtensionMarketplaceFromArchive(archive)
	if err != nil {
		return nil, err
	}
	return &extensionSourceBundle{
		archive:   archive,
		market:    market,
		origin:    origin,
		inflate:   inflate,
		sourceURL: sourceURL,
	}, nil
}

func readExtensionMarketplaceFromArchive(a *companionArchive) (ExtensionMarketplace, error) {
	prefix, ok := a.root(companionMarketplaceName)
	if !ok {
		return ExtensionMarketplace{}, companionFail("", companionMarketplaceName, "marketplace.json is missing from the archive root")
	}
	raw, err := a.read(a.files[prefix+companionMarketplaceName], companionMarketplaceCap)
	if errors.Is(err, errCompanionFileLimit) {
		err = errors.New("marketplace.json byte limit exceeded")
	}
	if err != nil {
		return ExtensionMarketplace{}, companionFail("", companionMarketplaceName, "%s", err.Error())
	}
	m, err := parseExtensionMarketplace(raw)
	if err != nil {
		return m, companionFail("", companionMarketplaceName, "%s", err.Error())
	}
	m.prefix = prefix
	return m, nil
}

// cloneGitSource performs a hardened local shallow git clone restricted to
// https:// and ssh:// URLs, with GIT_TERMINAL_PROMPT=0, hooks disabled via an
// empty core.hooksPath directory, submodules disabled, and any HTTPS PAT passed
// exclusively via GIT_CONFIG_* / http.<origin>/.extraHeader in the process
// environment (never in argv or the clone URL).
func (f *extensionFetcher) cloneGitSource(ctx context.Context, src extensionSource, token, resolvedCommit string, inflate *companionInflate) (*extensionSourceBundle, error) {
	// Defense-in-depth scheme guard: never pass http://, file://, or local paths to git.
	if (src.scheme != "https" && src.scheme != "ssh") ||
		(!strings.HasPrefix(src.url, "https://") && !strings.HasPrefix(src.url, "ssh://")) {
		return nil, companionFetchFail(errExtensionGitSchemeRefused, "%s", errExtensionGitSchemeRefused.Error())
	}
	if u, err := url.Parse(src.url); err != nil || u.Host == "" || u.Opaque != "" ||
		(src.scheme == "https" && u.User != nil) {
		return nil, companionFetchFail(errExtensionGitSchemeRefused, "%s", errExtensionGitSchemeRefused.Error())
	}
	if _, err := f.findGit(); err != nil {
		return nil, companionFetchFail(errExtensionGitMissing,
			"git is not installed on PATH; %s", errExtensionGitMissing.Error())
	}

	workDir, err := os.MkdirTemp(f.tempDir, "ws-ext-git-*")
	if err != nil {
		return nil, companionFetchFail(err, "cannot create temporary directory for git clone")
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(workDir)
		}
	}()

	emptyHooksDir := filepath.Join(workDir, "empty-hooks")
	if err := os.Mkdir(emptyHooksDir, 0o700); err != nil {
		return nil, companionFetchFail(err, "cannot create empty hooks directory for git clone")
	}
	repoDir := filepath.Join(workDir, "repo")
	env := buildExtensionGitEnv(os.Environ(), src, token)

	baseArgs := []string{
		"-c", "core.hooksPath=" + emptyHooksDir,
		"-c", "protocol.file.allow=never",
		"-c", "protocol.http.allow=never",
		"-c", "submodule.recurse=false",
	}

	if companionHex40(src.ref) {
		if err := os.Mkdir(repoDir, 0o755); err != nil {
			return nil, companionFetchFail(err, "cannot create repository directory for git fetch")
		}
		if out, err := f.execGit(ctx, env, append(append([]string{}, baseArgs...), "init", "--", repoDir)...); err != nil {
			return nil, companionFetchFail(err, "git init failed: %s", sanitizeGitOutput(out, token))
		}
		fetchArgs := append(append([]string{}, baseArgs...), "-C", repoDir, "fetch", "--depth", "1", "--no-tags", "--", src.url, src.ref)
		if out, err := f.execGit(ctx, env, fetchArgs...); err != nil {
			return nil, companionFetchFail(err, "git fetch failed: %s", sanitizeGitOutput(out, token))
		}
		coArgs := append(append([]string{}, baseArgs...), "-C", repoDir, "checkout", "--detach", "FETCH_HEAD")
		if out, err := f.execGit(ctx, env, coArgs...); err != nil {
			return nil, companionFetchFail(err, "git checkout failed: %s", sanitizeGitOutput(out, token))
		}
	} else {
		cloneArgs := append(append([]string{}, baseArgs...), "clone", "--depth", "1", "--no-recurse-submodules")
		if src.ref != "" && src.ref != "HEAD" {
			cloneArgs = append(cloneArgs, "--branch="+src.ref)
		}
		cloneArgs = append(cloneArgs, "--", src.url, repoDir)
		if out, err := f.execGit(ctx, env, cloneArgs...); err != nil {
			return nil, companionFetchFail(err, "git clone failed: %s", sanitizeGitOutput(out, token))
		}
	}

	commit := resolvedCommit
	if commit == "" {
		if out, err := f.execGit(ctx, env, append(append([]string{}, baseArgs...), "-C", repoDir, "rev-parse", "HEAD")...); err == nil {
			cand := strings.ToLower(strings.TrimSpace(string(out)))
			if companionHex40(cand) {
				commit = cand
			}
		}
	}

	// Remove .git immediately so cloned metadata never enters tree validation.
	_ = os.RemoveAll(filepath.Join(repoDir, ".git"))

	market, err := readExtensionMarketplaceFromDir(repoDir, inflate)
	if err != nil {
		return nil, err
	}
	cleanup = false
	return &extensionSourceBundle{
		cloneDir:   repoDir,
		cleanupDir: workDir,
		market:     market,
		origin: extensionSourceOrigin{
			Source:     src.raw,
			SourceKind: "git",
			Ref:        src.ref,
			Commit:     commit,
		},
		inflate:   inflate,
		sourceURL: src.url,
	}, nil
}

func readExtensionMarketplaceFromDir(repoDir string, inflate *companionInflate) (ExtensionMarketplace, error) {
	if inflate == nil {
		inflate = newCompanionInflate()
	}
	marketPath := filepath.Join(repoDir, companionMarketplaceName)
	info, err := os.Lstat(extensionOSPath(marketPath))
	if err != nil {
		return ExtensionMarketplace{}, companionFail("", companionMarketplaceName, "marketplace.json is missing from the repository root")
	}
	if !info.Mode().IsRegular() {
		return ExtensionMarketplace{}, companionFail("", companionMarketplaceName, "marketplace.json must be a regular file")
	}
	if inflate.left <= 0 {
		return ExtensionMarketplace{}, companionFail("", companionMarketplaceName, "install operation byte limit exceeded")
	}
	limit := min(companionMarketplaceCap, inflate.left)
	raw, err := readRegularFileBounded(extensionOSPath(marketPath), limit)
	if errors.Is(err, errCompanionFileLimit) {
		return ExtensionMarketplace{}, companionFail("", companionMarketplaceName, "marketplace.json byte limit exceeded")
	}
	if err != nil {
		return ExtensionMarketplace{}, companionFail("", companionMarketplaceName, "%s", err.Error())
	}
	inflate.left -= min(len(raw), inflate.left)
	m, err := parseExtensionMarketplace(raw)
	if err != nil {
		return m, companionFail("", companionMarketplaceName, "%s", err.Error())
	}
	return m, nil
}

// buildExtensionGitEnv prepares the subprocess environment for local git clone.
// It strips inherited GIT_CONFIG_* / prompt overrides, sets GIT_TERMINAL_PROMPT=0,
// and for HTTPS sources with a PAT passes Authorization via GIT_CONFIG_COUNT /
// http.<origin>/.extraHeader so the token never appears in argv or the URL.
func buildExtensionGitEnv(baseEnv []string, src extensionSource, token string) []string {
	out := make([]string, 0, len(baseEnv)+4)
	for _, kv := range baseEnv {
		key, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(key)
		switch {
		case upper == "GIT_TERMINAL_PROMPT",
			upper == "GIT_CONFIG_COUNT",
			upper == "GIT_ASKPASS",
			upper == "SSH_ASKPASS",
			strings.HasPrefix(upper, "GIT_CONFIG_KEY_"),
			strings.HasPrefix(upper, "GIT_CONFIG_VALUE_"):
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "GIT_TERMINAL_PROMPT=0")
	if src.scheme == "https" && token != "" {
		out = append(out,
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http."+src.site+"/.extraHeader",
			"GIT_CONFIG_VALUE_0=Authorization: "+extensionBasicAuthHeader(token),
		)
	}
	return out
}

func sanitizeGitOutput(out []byte, token string) string {
	text := strings.TrimSpace(string(bytes.ReplaceAll(out, []byte("\r\n"), []byte("\n"))))
	if token != "" {
		text = strings.ReplaceAll(text, token, "[REDACTED]")
		if hdr := extensionBasicAuthHeader(token); hdr != "" {
			text = strings.ReplaceAll(text, hdr, "[REDACTED]")
		}
	}
	if len(text) > 400 {
		text = text[:400] + "..."
	}
	if text == "" {
		return "unknown git error"
	}
	return text
}

// fetchExternalExtensionZip downloads an external extension zip from entry.URL,
// verifies its sha256 BEFORE opening the zip archive, and opens it under the
// shared decompression budget. A source PAT is attached only when entry.URL
// shares the exact origin of sourceURL.
func (f *extensionFetcher) fetchExternalExtensionZip(
	ctx context.Context,
	sourceURL string,
	entry ExtensionMarketplaceEntry,
	token string,
	inflate *companionInflate,
) (*companionArchive, error) {
	if err := companionHTTPSURL(entry.URL); err != nil {
		return nil, fmt.Errorf("url: %w", err)
	}
	hf := f.httpFetcher()
	ctx, cancel := context.WithTimeout(ctx, hf.limit())
	defer cancel()

	authHeader := ""
	if token != "" && sourceURL != "" {
		su, serr := url.Parse(sourceURL)
		eu, eerr := url.Parse(entry.URL)
		if serr == nil && eerr == nil && sameHTTPOrigin(su, eu) {
			authHeader = extensionBasicAuthHeader(token)
		}
	}
	data, err := hf.get(ctx, entry.URL, companionGet{
		limit:      companionPackZipCap,
		authHeader: authHeader,
	})
	if err != nil {
		return nil, companionFetchStage("the extension zip could not be downloaded", err)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != entry.SHA256 {
		return nil, companionFetchFail(errCompanionPackSHA256,
			"the downloaded extension zip does not match the sha256 the marketplace lists (downloaded %s)", got)
	}
	return openCompanionArchive(data, inflate)
}
