package wsharnessupdate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// Update result codes; they are the HTTP error envelope codes.
const (
	CodeUnsupportedPlatform  = "unsupported_platform"
	CodeManualUpdateRequired = "manual_update_required"
	CodeBinaryLocked         = "binary_locked"
	CodeUpdateFailed         = "update_failed"
)

// Bounds for one update child.
const (
	// UpdateTimeout is the hard lifetime of the update child.
	UpdateTimeout = 120 * time.Second
	// OutputTailLimit caps Result.Output in bytes.
	OutputTailLimit = 64 << 10
	// outputSlack is raw output kept beyond the limit so a secret cut by the
	// ring edge is still whole when redaction runs.
	outputSlack = 4 << 10
)

// Result is the outcome of one Run. Code is empty on success.
type Result struct {
	Code    string
	Message string
	// Channel and Cmd are the reclassified install channel and its copyable
	// command, for manual guidance.
	Channel string
	Cmd     string
	// Started reports that the update child was launched.
	Started bool
	// ExitCode is the child's exit status, or -1 when it did not start or
	// its status is unknown.
	ExitCode int
	// TimedOut reports that the child hit UpdateTimeout.
	TimedOut bool
	// Output is the redacted, valid-UTF-8 tail of the child's combined
	// stdout and stderr, at most OutputTailLimit bytes.
	Output          string
	OutputTruncated bool
	// Err is the underlying cause: the preflight error for a preflight
	// binary_locked, the refusal reason for manual_update_required, or the
	// launch or context error. It never carries child environment values.
	Err error
}

// OK reports a completed update.
func (r Result) OK() bool { return r.Code == "" }

var (
	errNotAllowlisted = errors.New("install channel has no allowlisted one-click update")
	errUpdateTimedOut = errors.New("harness update timed out")
	errNoPreflight    = errors.New("harness update requires a preflight check")
	errUnsupported    = errors.New("harness one-click update runs only on Windows")
)

// command is the child to start. Args follows exec.Cmd.Args: Args[0] is
// Path.
type command struct {
	Path string
	Args []string
	Dir  string
	Env  []string
}

// launchFunc runs c to completion, writing combined output to out. It
// answers the exit status with a nil error for a child that ran and exited,
// or -1 and an error when it could not start or wait. It must stop the
// child's tree when ctx ends.
type launchFunc func(ctx context.Context, c command, out io.Writer) (int, error)

// runner holds Run's seams; tests replace them so no update ever runs.
type runner struct {
	goos        string
	classify    func(platform, name, binaryPath string) Install
	resolveNode func() (string, error)
	environ     func() []string
	launch      launchFunc
	timeout     time.Duration
}

func defaultRunner() runner {
	return runner{
		goos:        runtime.GOOS,
		classify:    Classify,
		resolveNode: resolveNode,
		environ:     os.Environ,
		launch:      launchUpdate,
		timeout:     UpdateTimeout,
	}
}

func resolveNode() (string, error) {
	r, err := wsexec.ResolveNode(nil)
	if err != nil {
		return "", err
	}
	return r.Path, nil
}

// Run updates harness name, whose resolved binary is binaryPath, on Windows.
// It reclassifies binaryPath and runs only the Classify allowlist: npm
// through an absolute node.exe and npm-cli.js pinned to the verified install
// prefix, or the verified native claude.exe update. preflight runs last,
// immediately before the child starts; its error yields binary_locked. The
// child gets a minimal environment, a non-project working directory, at
// most UpdateTimeout, and an OutputTailLimit output tail. Callers serialize
// Runs per harness. Any platform other than Windows is refused.
func Run(ctx context.Context, name, binaryPath string, preflight func() error) Result {
	return defaultRunner().run(ctx, name, binaryPath, preflight)
}

func (r runner) run(ctx context.Context, name, binaryPath string, preflight func() error) Result {
	res := Result{ExitCode: -1}
	if r.goos != "windows" {
		return res.fail(CodeUnsupportedPlatform, "one-click harness update runs only on Windows", errUnsupported)
	}
	in := r.classify("windows", name, binaryPath)
	res.Channel, res.Cmd = in.Channel, in.Cmd
	cmd, secrets, err := r.plan(name, binaryPath, in)
	if err != nil {
		return res.fail(CodeManualUpdateRequired, "this install cannot be updated automatically; update it manually, then rescan", err)
	}
	if preflight == nil {
		return res.fail(CodeUpdateFailed, "harness update refused: no preflight check", errNoPreflight)
	}
	if err := ctx.Err(); err != nil {
		return res.fail(CodeUpdateFailed, "harness update canceled", err)
	}
	if err := preflight(); err != nil {
		return res.fail(CodeBinaryLocked, "the harness binary is still in use", err)
	}

	runCtx, cancel := context.WithTimeoutCause(ctx, r.timeout, errUpdateTimedOut)
	defer cancel()
	tail := &outputTail{}
	res.Started = true
	code, lerr := r.launch(runCtx, cmd, tail)
	res.ExitCode = code
	res.Output, res.OutputTruncated = tail.text(secrets)
	switch {
	case lerr == nil && code == 0:
		return res
	case errors.Is(context.Cause(runCtx), errUpdateTimedOut):
		res.TimedOut = true
		return res.fail(CodeUpdateFailed, fmt.Sprintf("harness update timed out after %s", r.timeout), errUpdateTimedOut)
	case ctx.Err() != nil:
		return res.fail(CodeUpdateFailed, "harness update canceled", ctx.Err())
	case tail.isLocked() || lockedError(lerr):
		return res.fail(CodeBinaryLocked, "the harness binary is locked by a running process", lerr)
	case lerr != nil:
		return res.fail(CodeUpdateFailed, "harness update could not run", lerr)
	default:
		return res.fail(CodeUpdateFailed, fmt.Sprintf("harness update exited with status %d", code), nil)
	}
}

func (r Result) fail(code, message string, err error) Result {
	r.Code, r.Message, r.Err = code, message, err
	return r
}

// plan turns an allowlisted Install into the child to start, re-verifying
// every path it names. It answers the environment values to redact.
func (r runner) plan(name, binaryPath string, in Install) (command, []string, error) {
	t, ok := lookup(name)
	if !ok || len(in.Argv) == 0 {
		return command{}, nil, errNotAllowlisted
	}
	switch in.Channel {
	case ChannelNPM:
		return r.planNPM(t, binaryPath, in)
	case ChannelClaudeNative:
		return r.planNative(t, in)
	}
	return command{}, nil, errNotAllowlisted
}

func (r runner) planNPM(t target, binaryPath string, in Install) (command, []string, error) {
	pkg := t.NPMPackage
	if pkg == "" || !slices.Equal(in.Argv, []string{"npm", "i", "-g", pkg + "@latest"}) {
		return command{}, nil, errNotAllowlisted
	}
	prefix, err := npmInstallPrefix(t.Name, binaryPath, pkg)
	if err != nil {
		return command{}, nil, err
	}
	node, cli, err := r.npmEntry(prefix)
	if err != nil {
		return command{}, nil, err
	}
	env, secrets := childEnv(r.environ(), filepath.Dir(node))
	return command{
		Path: node,
		// --prefix pins the global install to the verified prefix, whatever
		// npm's own configuration would choose.
		Args: []string{node, cli, "i", "-g", "--prefix", prefix, pkg + "@latest"},
		Dir:  prefix,
		Env:  env,
	}, secrets, nil
}

// npmInstallPrefix answers the canonical npm prefix holding harness name's
// verified install of pkg: the shim's directory, or the prefix above
// node_modules/<pkg> for a binary inside the package.
func npmInstallPrefix(name, binaryPath, pkg string) (string, error) {
	resolved, err := filepath.EvalSymlinks(binaryPath)
	if err != nil || !regularFile(resolved) {
		return "", fmt.Errorf("npm install of %s is not a regular file: %w", name, errPackageUnsafe)
	}
	norm := asciiLower(strings.ReplaceAll(filepath.ToSlash(resolved), `\`, "/"))
	var prefix string
	if isCmdShim(resolved) {
		base := filepath.Base(norm)
		if strings.TrimSuffix(base, filepath.Ext(base)) != name {
			return "", fmt.Errorf("npm shim does not name %s: %w", name, errPackageUnsafe)
		}
		prefix = filepath.Dir(resolved)
	} else {
		idx := strings.LastIndex(norm, "/node_modules/"+pkg+"/")
		if idx <= 0 {
			return "", fmt.Errorf("binary is outside %s: %w", pkg, errPackageUnsafe)
		}
		// asciiLower and ToSlash preserve byte offsets, so idx indexes resolved.
		prefix = resolved[:idx]
	}
	realPrefix, realPkg, _, err := verifiedNpmPackage(prefix, pkg)
	if err != nil {
		return "", err
	}
	if !isCmdShim(resolved) && !pathWithin(realPkg, resolved) {
		return "", fmt.Errorf("binary is outside %s: %w", pkg, errPackageUnsafe)
	}
	if !filepath.IsAbs(realPrefix) {
		return "", errPackageUnsafe
	}
	return realPrefix, nil
}

// npmEntry answers an absolute node.exe and the npm-cli.js it runs. Like
// npm's own shims it prefers node.exe beside the prefix and npm installed in
// the prefix, falling back to the resolved node and its bundled npm. Every
// candidate must be a verified regular file; no shell or .cmd is involved.
func (r runner) npmEntry(prefix string) (string, string, error) {
	node := filepath.Join(prefix, "node.exe")
	if !regularFile(node) {
		if r.resolveNode == nil {
			return "", "", errors.New("node.exe is not available")
		}
		p, err := r.resolveNode()
		if err != nil {
			return "", "", fmt.Errorf("resolve node.exe: %w", err)
		}
		node = p
	}
	if !filepath.IsAbs(node) || asciiLower(filepath.Base(strings.ReplaceAll(node, `\`, "/"))) != "node.exe" {
		return "", "", errors.New("node is not an absolute node.exe")
	}
	realNode, err := filepath.EvalSymlinks(node)
	if err != nil || !regularFile(realNode) {
		return "", "", errors.New("node.exe is not a regular file")
	}
	for _, root := range []string{prefix, filepath.Dir(realNode)} {
		_, realNpm, _, err := verifiedNpmPackage(root, "npm")
		if err != nil {
			continue
		}
		cli := filepath.Join(realNpm, "bin", "npm-cli.js")
		if info, err := os.Lstat(cli); err == nil && info.Mode().IsRegular() {
			return realNode, cli, nil
		}
	}
	return "", "", errors.New("npm-cli.js is not installed beside the npm prefix or node.exe")
}

func (r runner) planNative(t target, in Install) (command, []string, error) {
	if t.nativeUpdate == "" || len(in.Argv) != 2 || in.Argv[1] != t.nativeUpdate {
		return command{}, nil, errNotAllowlisted
	}
	exe := in.Argv[0]
	norm := asciiLower(strings.ReplaceAll(filepath.ToSlash(exe), `\`, "/"))
	if !filepath.IsAbs(exe) || !nativePath(t.Name, norm, true) || !regularFile(exe) {
		return command{}, nil, errors.New("native binary is not the installer's absolute .exe")
	}
	if real, err := filepath.EvalSymlinks(exe); err != nil || filepath.Clean(real) != filepath.Clean(exe) {
		return command{}, nil, errors.New("native binary is not its own resolved path")
	}
	env, secrets := childEnv(r.environ(), "", "CLAUDE_CONFIG_DIR")
	return command{Path: exe, Args: []string{exe, t.nativeUpdate}, Dir: filepath.Dir(exe), Env: env}, secrets, nil
}

// childEnvKeys are the variables an update child inherits: Windows system
// and profile locations, network proxies, and CA bundles. Everything else,
// including tokens, NODE_OPTIONS, npm_config_* and workspace variables, is
// dropped.
var childEnvKeys = []string{
	"SystemRoot", "SystemDrive", "windir", "ComSpec", "PATHEXT", "TEMP", "TMP",
	"USERPROFILE", "HOMEDRIVE", "HOMEPATH", "HOME", "APPDATA", "LOCALAPPDATA",
	"ProgramData", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432",
	"CommonProgramFiles", "CommonProgramFiles(x86)", "CommonProgramW6432",
	"USERNAME", "USERDOMAIN", "COMPUTERNAME", "OS", "NUMBER_OF_PROCESSORS",
	"PROCESSOR_ARCHITECTURE", "PROCESSOR_ARCHITEW6432", "PROCESSOR_IDENTIFIER",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "NODE_EXTRA_CA_CERTS",
}

// proxyEnvKeys may embed credentials; their values are redacted from output.
var proxyEnvKeys = []string{"HTTP_PROXY", "HTTPS_PROXY"}

// childEnv filters base (Windows, case-insensitive keys) to childEnvKeys and
// extra, and sets PATH to binDir (when set) and the Windows system
// directories. It answers the environment values output must not show.
func childEnv(base []string, binDir string, extra ...string) ([]string, []string) {
	keep := append(slices.Clone(childEnvKeys), extra...)
	var env, secrets []string
	systemRoot := ""
	seen := map[string]bool{}
	for _, entry := range base {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			continue
		}
		i := slices.IndexFunc(keep, func(k string) bool { return strings.EqualFold(k, key) })
		if i < 0 || seen[asciiLower(key)] {
			continue
		}
		seen[asciiLower(key)] = true
		env = append(env, entry)
		if strings.EqualFold(key, "SystemRoot") {
			systemRoot = value
		}
		if slices.ContainsFunc(proxyEnvKeys, func(k string) bool { return strings.EqualFold(k, key) }) && value != "" {
			secrets = append(secrets, value)
		}
	}
	var path []string
	if binDir != "" {
		path = append(path, binDir)
	}
	if systemRoot != "" {
		root := strings.TrimRight(systemRoot, `\/`)
		path = append(path, root+`\System32`, root, root+`\System32\Wbem`)
	}
	env = append(env, "PATH="+strings.Join(path, ";"))
	return env, secrets
}

// Lock failure markers in update output: npm's EBUSY/EPERM codes and the
// Windows sharing-violation texts.
var (
	lockCodes   = [][]byte{[]byte("EBUSY"), []byte("EPERM")}
	lockPhrases = [][]byte{
		[]byte("resource busy or locked"),
		[]byte("being used by another process"),
		[]byte("sharing violation"),
		[]byte("sharing_violation"),
	}
	lockMarkerMax = func() int {
		n := 0
		for _, m := range append(slices.Clone(lockCodes), lockPhrases...) {
			n = max(n, len(m))
		}
		return n
	}()
)

func hasLockMarker(b []byte) bool {
	for _, m := range lockCodes {
		if bytes.Contains(b, m) {
			return true
		}
	}
	lower := bytes.ToLower(b)
	for _, m := range lockPhrases {
		if bytes.Contains(lower, m) {
			return true
		}
	}
	return false
}

// lockedError reports a launch error that is a Windows lock failure.
func lockedError(err error) bool {
	return err != nil && (sharingViolation(err) || hasLockMarker([]byte(err.Error())))
}

// outputTail keeps the last OutputTailLimit+outputSlack bytes of output and
// watches the whole stream, across write boundaries, for lock markers.
type outputTail struct {
	mu      sync.Mutex
	buf     []byte
	carry   []byte
	dropped bool
	locked  bool
}

func (t *outputTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.locked {
		scan := append(t.carry, p...)
		t.locked = hasLockMarker(scan)
		keep := min(len(scan), lockMarkerMax-1)
		t.carry = append(t.carry[:0:0], scan[len(scan)-keep:]...)
	}
	const raw = OutputTailLimit + outputSlack
	if len(p) >= raw {
		t.dropped = t.dropped || len(t.buf) > 0 || len(p) > raw
		t.buf = append(t.buf[:0], p[len(p)-raw:]...)
		return len(p), nil
	}
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - raw; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
		t.dropped = true
	}
	return len(p), nil
}

func (t *outputTail) isLocked() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.locked
}

// text answers the redacted tail as valid UTF-8 of at most OutputTailLimit
// bytes, and whether earlier output was cut.
func (t *outputTail) text(secrets []string) (string, bool) {
	t.mu.Lock()
	b, truncated := slices.Clone(t.buf), t.dropped
	t.mu.Unlock()
	if truncated {
		b = trimRuneTail(b)
	}
	s := strings.ToValidUTF8(string(b), "�")
	s = wsredact.Secrets(wsredact.Credentials(s, secrets...))
	if len(s) > OutputTailLimit {
		s = string(trimRuneTail([]byte(s[len(s)-OutputTailLimit:])))
		truncated = true
	}
	return s, truncated
}

// trimRuneTail drops the continuation bytes of a rune cut at b's start.
func trimRuneTail(b []byte) []byte {
	for i := 0; i < utf8.UTFMax-1 && len(b) > 0 && !utf8.RuneStart(b[0]); i++ {
		b = b[1:]
	}
	return b
}
