package wsholdergo

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
)

// FileOperation counts scoped wrapper calls, not syscalls. OS image loading,
// runtime I/O and child program I/O are outside these observations.
type FileOperation struct{ Category, Operation string }
type Observer func(FileOperation)

func (o Observer) emit(category, operation string) {
	if o != nil {
		o(FileOperation{category, operation})
	}
}

// ExecutableIdentity is captured once per launcher lifetime. Retain it across
// an on-disk replacement so Ensure can report the replacement without killing it.
type ExecutableIdentity struct{ Path, Hash string }

func (e ExecutableIdentity) Generation(kind ...string) string {
	// Retain the exported no-argument Core call shape for existing clients.
	if len(kind) > 1 {
		panic("Generation accepts at most one holder kind")
	}
	k := holderCore
	if len(kind) == 1 {
		k = holderKind(kind[0])
	}
	return e.generation(k)
}
func (e ExecutableIdentity) generation(kind holderType) string {
	return string(kind) + "-v1-" + e.Hash
}
func instanceGeneration(e ExecutableIdentity, kind, instance string) (string, error) {
	k := holderKind(kind)
	if !validKind(string(k)) {
		return "", bad("unsupported holder kind")
	}
	gen := e.generation(k)
	if k.isShard() {
		if !validHex(instance, 32) {
			return "", bad("shard holder requires 32-hex instance id")
		}
		return gen + "-" + instance, nil
	}
	if instance != "" {
		return "", bad("instance id is only supported for shard holders")
	}
	return gen, nil
}
func HashExecutable(path string, observe Observer) (ExecutableIdentity, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return ExecutableIdentity{}, err
	}
	observe.emit("executable", "open_hash")
	f, err := os.Open(path)
	if err != nil {
		return ExecutableIdentity{}, err
	}
	h := sha256.New()
	observe.emit("executable", "read_hash")
	_, err = io.Copy(h, f)
	observe.emit("executable", "close_hash")
	err = errors.Join(err, f.Close())
	if err != nil {
		return ExecutableIdentity{}, err
	}
	return ExecutableIdentity{path, hex.EncodeToString(h.Sum(nil))}, nil
}

var currentExecutable struct {
	sync.Once
	identity ExecutableIdentity
	err      error
}

func CurrentExecutableIdentity(observe Observer) (ExecutableIdentity, error) {
	if p, sum := wsexecidentity.Current(); sum != "" {
		return ExecutableIdentity{p, sum}, nil
	}
	currentExecutable.Do(func() {
		p, err := os.Executable()
		if err == nil {
			currentExecutable.identity, err = HashExecutable(p, observe)
		}
		currentExecutable.err = err
	})
	return currentExecutable.identity, currentExecutable.err
}

// Record is an immutable schema-1 discovery record. Token is a bearer secret:
// use Endpoint only for authenticated Dial/Attach, never for diagnostics.
type Record struct {
	Schema          int    `json:"schema"`
	ID              string `json:"id"`
	PID             int    `json:"pid"`
	Port            int    `json:"port"`
	Token           string `json:"token"`
	Kind            string `json:"kind"`
	ProtocolVersion int    `json:"protocol_version"`
	BinaryHash      string `json:"binary_hash"`
	StartedAt       string `json:"started_at"`
	StartTicks      uint64 `json:"start_ticks,omitempty"`
	RestartSafe     *bool  `json:"restart_safe,omitempty"`
}

// IsRestartSafe preserves the isolation contract of records predating this
// optional field. The record is immutable; older readers never rewrite it.
func (r Record) IsRestartSafe() bool { return r.RestartSafe == nil || *r.RestartSafe }

func (r Record) String() string {
	return fmt.Sprintf("holder %s pid=%d generation=%s", r.ID, r.PID, r.Generation())
}
func (r Record) Generation() string {
	base := fmt.Sprintf("%s-v%d-%s", r.Kind, r.ProtocolVersion, r.BinaryHash)
	if holderType(r.Kind).isShard() {
		return base + "-" + r.ID
	}
	return base
}
func (r Record) Validate(filename string) error {
	if r.Schema != 1 || !validKind(r.Kind) || r.ProtocolVersion != ProtocolVersion {
		return refusal("unsupported_record", "unsupported holder record schema, kind or protocol")
	}
	if !validHex(r.ID, 32) || !validHex(r.Token, 64) || !validHex(r.BinaryHash, 64) || r.PID <= 0 || int64(r.PID) > int64(1<<32-1) || r.Port < 1 || r.Port > 65535 {
		return refusal("invalid_record", "invalid holder record identity")
	}
	t, err := time.Parse(time.RFC3339Nano, r.StartedAt)
	if err != nil || !strings.HasSuffix(r.StartedAt, "Z") || t.IsZero() {
		return refusal("invalid_record", "invalid process creation identity")
	}
	if runtime.GOOS == "linux" && r.StartTicks == 0 {
		return refusal("invalid_record", "missing Linux process start ticks")
	}
	if filename != "" && filename != r.Generation()+".json" {
		return refusal("invalid_record", "holder filename does not match generation")
	}
	return nil
}
func (r Record) Endpoint() (Endpoint, error) {
	if err := r.Validate(""); err != nil {
		return Endpoint{}, err
	}
	return Endpoint{Address: net.JoinHostPort("127.0.0.1", strconv.Itoa(r.Port)), ID: r.ID, Kind: r.Kind, ProtocolVersion: r.ProtocolVersion, BinaryHash: r.BinaryHash, Token: r.Token}, nil
}
func Attach(ctx context.Context, r Record, opts ...ClientOptions) (*Client, error) {
	e, err := r.Endpoint()
	if err != nil {
		return nil, err
	}
	return Dial(ctx, e, opts...)
}

type DiscoveryOptions struct {
	Kind     string
	CacheDir string
	Observe  Observer
}

// Discovered retains unsupported and unreadable entries without exposing an
// unverified endpoint. Supported describes the adapter; Authenticated the peer.
type Discovered struct {
	Name                     string
	Record                   Record
	Supported, Authenticated bool
	// Dead is OS proof of death or PID reuse, only for validated records.
	Dead bool
	Err  error
}

func discoveryDir(root string) (string, error) { return discoveryDirForKind(root, holderCore) }
func discoveryDirForKind(root string, k holderType) (string, error) {
	if !validKind(string(k)) {
		return "", bad("unsupported holder kind")
	}
	// Fail closed: an implicit <cacheRoot>/dashboard fallback let unisolated
	// callers (for example, stale test binaries) discover, dial or shut down
	// production holders. Every production caller names its root explicitly.
	if root == "" {
		return "", bad("cache directory is required")
	}
	if !filepath.IsAbs(root) {
		return "", bad("cache directory must be absolute")
	}
	dir := filepath.Join(filepath.Clean(root), "holders-go")
	if k.isPTY() {
		dir = filepath.Join(dir, "pty")
	} else if k.isShard() {
		dir = filepath.Join(dir, "shards")
	}
	return dir, nil
}
func initializeDir(dir string, observe Observer) (string, error) {
	observe.emit("state", "mkdir")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	observe.emit("acl", "restrict_directory")
	if err := restrictPath(dir, true); err != nil {
		return "", err
	}
	observe.emit("state", "canonicalize")
	return filepath.EvalSymlinks(dir)
}
func readRecord(path string, observe Observer) (Record, error) {
	observe.emit("state", "read_record")
	f, err := os.Open(path)
	if err != nil {
		return Record{}, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64<<10+1))
	if err != nil {
		return Record{}, err
	}
	if len(b) > 64<<10 {
		return Record{}, refusal("invalid_record", "holder record exceeds limit")
	}
	var r Record
	if json.Unmarshal(b, &r) != nil {
		return r, refusal("invalid_record", "invalid holder record JSON")
	}
	return r, r.Validate(filepath.Base(path))
}

// missingDiscoveryDir classifies an os.ReadDir ErrNotExist failure. Windows
// reports a non-directory path component as ErrNotExist (ENOTDIR aliases
// ERROR_PATH_NOT_FOUND), so walk existing ancestors to distinguish a genuinely
// absent namespace from a file in the path. Stats run only on this failure path.
func missingDiscoveryDir(dir string, readErr error) error {
	for current := dir; ; {
		info, err := os.Stat(current)
		if err == nil {
			if !info.IsDir() {
				return readErr
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return err
		}
		current = parent
	}
}

// Discover performs one explicit census. It never deletes records: failed
// authentication, unknown formats and uncertain OS identities are preserved.
// Manager retains this result in memory; recovery is explicit, not a heartbeat.
func Discover(ctx context.Context, o DiscoveryOptions) ([]Discovered, error) {
	dir, err := discoveryDirForKind(o.CacheDir, holderKind(o.Kind))
	if err != nil {
		return nil, err
	}
	o.Observe.emit("state", "read_dir")
	files, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		if pathErr := missingDiscoveryDir(dir, err); pathErr != nil {
			return nil, pathErr
		}
		return []Discovered{}, nil
	}
	if err != nil {
		return nil, err
	}
	entries := make([]Discovered, 0, len(files))
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return entries, err
		}
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		r, err := readRecord(filepath.Join(dir, f.Name()), o.Observe)
		if err == nil && holderKind(r.Kind) != holderKind(o.Kind) {
			err = refusal("unsupported_record", "holder record is outside its kind namespace")
		}
		e := Discovered{Name: f.Name(), Record: r, Supported: err == nil, Err: err}
		if err == nil {
			c, dialErr := Attach(ctx, r)
			e.Err = dialErr
			if dialErr == nil {
				e.Authenticated = true
				c.Close()
			} else {
				e.Dead, _ = processDeadOrReused(r, o.Observe)
			}
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}
func publishRecord(dir string, r Record, observe Observer) error {
	if err := r.Validate(r.Generation() + ".json"); err != nil {
		return err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	observe.emit("state", "temp_create")
	f, err := os.CreateTemp(dir, r.Generation()+".*.tmp")
	if err != nil {
		return err
	}
	name := f.Name()
	renamed := false
	defer func() {
		if !renamed {
			observe.emit("state", "unlink_temp")
			os.Remove(name)
		}
	}()
	observe.emit("acl", "restrict_record")
	err = restrictPath(name, false)
	if err == nil {
		observe.emit("state", "write")
		err = writeFull(f, b)
	}
	observe.emit("state", "close")
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	observe.emit("state", "rename")
	if err = os.Rename(name, filepath.Join(dir, r.Generation()+".json")); err != nil {
		return err
	}
	renamed = true
	return nil
}

// guardedUnlink requires the generation startup lock. Stale reclamation also
// requires an available owner lock plus OS death/reuse proof at its call site.
func guardedUnlink(dir string, expected Record, observe Observer) error {
	p := filepath.Join(dir, expected.Generation()+".json")
	r, err := readRecord(p, observe)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// JSON decoding allocates a new bool pointer. Compare its meaning rather
	// than its address while retaining the full incarnation guard.
	sameSafety := r.IsRestartSafe() == expected.IsRestartSafe()
	r.RestartSafe, expected.RestartSafe = nil, nil
	if r != expected || !sameSafety {
		return refusal("incarnation_changed", "holder record changed; preserved")
	}
	observe.emit("state", "unlink")
	return os.Remove(p)
}

type processIdentity struct {
	started time.Time
	ticks   uint64
}

func processDeadOrReused(r Record, observe Observer) (bool, error) {
	observe.emit("identity", "query_process")
	identity, err := queryProcessIdentity(r.PID)
	return classifyIdentity(r, identity, err, runtime.GOOS)
}
func classifyIdentity(r Record, identity processIdentity, err error, platform string) (bool, error) {
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if platform == "linux" {
		return identity.ticks != r.StartTicks, nil
	}
	t, _ := time.Parse(time.RFC3339Nano, r.StartedAt)
	return !identity.started.Equal(t), nil
}

// ProcessExited reports positive OS proof that pid no longer names a live
// process: queryProcessIdentity resolved it as absent (os.ErrNotExist,
// including an exited-but-not-reaped identity on platforms that report one
// that way). A live process yields (false, nil). Any other query failure is
// indeterminate and yields (false, err): callers must never treat an unknown
// identity as death. The PID range mirrors Record.Validate; out-of-range
// values are refused instead of being truncated into a different process.
func ProcessExited(pid int) (bool, error) {
	if pid <= 0 || int64(pid) > int64(1<<32-1) {
		return false, refusal("invalid_pid", "process id out of range")
	}
	_, err := queryProcessIdentity(pid)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, nil
}
