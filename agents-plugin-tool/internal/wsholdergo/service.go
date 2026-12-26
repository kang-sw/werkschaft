package wsholdergo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/childenv"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
)

const DefaultStartupTimeout = 20 * time.Second
const bootstrapEnvironment = "WS_HOLDER_GO_BOOTSTRAP"
const bootstrapIdentityLine = "WS_HOLDER_GO_IDENTITY_LINE"
const bootstrapExpectedHash = "WS_HOLDER_GO_EXPECTED_HASH"

// Bootstrap uses private inherited pipes, never a token in argv or diagnostic
// stdout. The launcher keeps Control open until readiness/authentication. EOF
// before publication aborts startup; EOF after publication has no lifetime role.
type Bootstrap struct {
	Control          io.ReadCloser
	Ready            io.WriteCloser
	ExpectedHash     string
	IdentityLine     bool
	identityVerified bool
}

func BootstrapFromEnvironment() *Bootstrap {
	if os.Getenv(bootstrapEnvironment) != "stdio-v1" {
		return nil
	}
	return &Bootstrap{Control: os.Stdin, Ready: os.Stdout, ExpectedHash: os.Getenv(bootstrapExpectedHash), IdentityLine: os.Getenv(bootstrapIdentityLine) == "1"}
}

// ScrubServiceEnvironment drops daemon bindings and an ended job's GOTMPDIR
// from this holder process.
func ScrubServiceEnvironment() {
	_, _ = childenv.UnsetInheritedGoTmp()
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		upper := strings.ToUpper(key)
		if strings.HasPrefix(upper, "WS_") && (strings.HasPrefix(upper, "WS_MCP_") || strings.HasPrefix(upper, "WS_DAEMON_") || strings.Contains(upper, "ENDPOINT") || strings.Contains(upper, "BOOTSTRAP") || strings.HasSuffix(upper, "_TOKEN") || strings.EqualFold(key, bootstrapExpectedHash) || strings.EqualFold(key, bootstrapIdentityLine) || strings.EqualFold(key, wsexecidentity.ExpectedEnvironment)) {
			os.Unsetenv(key)
		}
	}
}

type ServeOptions struct {
	// InstanceID is the lowercase 32-hex holder ID for a shard only.
	InstanceID string
	// Starter defaults to the native process backend when nil.
	Starter                                    Starter
	ShardAdapters                              ShardAdapterFactory
	ShardDiagnostics                           io.Writer
	Kind                                       string
	CacheDir                                   string
	Executable                                 ExecutableIdentity
	IdleGrace, UnconsumedGrace, StartupTimeout time.Duration
	Limits                                     Limits
	Observe                                    Observer
	Clock                                      Clock
	Bootstrap                                  *Bootstrap
	// RestartSafe reports service isolation. Nil preserves the default for
	// in-process callers; executable entrypoints pass their ownership result.
	RestartSafe *bool
	// Ready is an optional pre-publication barrier. Cleanup runs before guarded
	// retirement; its failure retains the record and permits Shutdown retry.
	Hooks Hooks
}

// ServeCoreHolder takes the generation owner lock before listening. Direct
// callers additionally coordinate startup; bootstrap children rely on their
// launcher's startup lock. Owner release follows Serve's flushed shutdown.
func ServeCoreHolder(ctx context.Context, o ServeOptions) error {
	o.Kind = "core"
	return ServeHolder(ctx, o)
}

// ServeHolder owns one independently locked kind and generation.
func ServeHolder(ctx context.Context, o ServeOptions) error {
	if err := VerifyBootstrapIdentity(o.Bootstrap); err != nil {
		return err
	}
	if o.Bootstrap != nil && o.Bootstrap.IdentityLine {
		var err error
		o.Executable, err = CurrentExecutableIdentity(o.Observe)
		if err != nil {
			return err
		}
	}
	o.Kind = string(holderKind(o.Kind))
	if !validKind(o.Kind) {
		return bad("unsupported holder kind")
	}
	if err := validateStartup(o.IdleGrace, o.UnconsumedGrace, o.StartupTimeout, o.Executable); err != nil {
		return err
	}
	if _, err := instanceGeneration(o.Executable, o.Kind, o.InstanceID); err != nil {
		return err
	}
	if _, err := o.Limits.normalized(); err != nil {
		return err
	}
	dir, err := discoveryDirForKind(o.CacheDir, holderKind(o.Kind))
	if err != nil {
		return err
	}
	if o.StartupTimeout == 0 {
		o.StartupTimeout = DefaultStartupTimeout
	}
	startup, cancel := context.WithTimeout(ctx, o.StartupTimeout)
	defer cancel()
	var publication sync.Mutex
	published := false
	var controlDone chan struct{}
	if o.Bootstrap != nil {
		controlDone = make(chan struct{})
		go func() {
			defer close(controlDone)
			io.Copy(io.Discard, o.Bootstrap.Control)
			publication.Lock()
			defer publication.Unlock()
			if !published {
				cancel()
			}
		}()
		defer func() {
			// EOF lets the launcher close its control writer. Closing an
			// inherited blocking read handle alone need not interrupt io.Copy.
			o.Bootstrap.Ready.Close()
			o.Bootstrap.Control.Close()
			<-controlDone
		}()
	}
	if o.Executable.Hash == "" {
		o.Executable, err = CurrentExecutableIdentity(o.Observe)
		if err != nil {
			return err
		}
	}
	dir, err = initializeDir(dir, o.Observe)
	if err != nil {
		return err
	}
	gen, err := instanceGeneration(o.Executable, o.Kind, o.InstanceID)
	if err != nil {
		return err
	}
	var start *heldLock
	isShard := holderKind(o.Kind).isShard()
	reclaimed := false
	var shardUnlinked atomic.Bool
	if isShard {
		defer func() {
			cleanup := shardUnlinked.Load()
			if !cleanup && reclaimed && start != nil {
				publication.Lock()
				cleanup = !published
				publication.Unlock()
			}
			if cleanup {
				removeShardLocks(dir, gen, o.Observe)
			}
		}()
	}
	replacement := o.Bootstrap != nil && o.Bootstrap.ExpectedHash != "" && o.Bootstrap.ExpectedHash != o.Executable.Hash
	if o.Bootstrap == nil || replacement {
		start, err = acquireLock(startup, filepath.Join(dir, gen+".start.lock"), true, o.Observe)
		if err != nil {
			return err
		}
		defer func() {
			if start != nil {
				start.Close()
			}
		}()
	}
	if replacement {
		// The launcher holds the old generation's startup lock. We hold the
		// actual one here; a concurrent newer launcher may already have won.
		if existing, readErr := readRecord(filepath.Join(dir, gen+".json"), o.Observe); readErr == nil {
			if client, authErr := Attach(startup, existing); authErr == nil {
				client.Close()
				publication.Lock()
				published = true
				publication.Unlock()
				_ = json.NewEncoder(o.Bootstrap.Ready).Encode(existing)
				return nil
			}
		}
	}
	owner, err := acquireLock(startup, filepath.Join(dir, gen+".owner.lock"), false, o.Observe)
	if err != nil {
		return err
	}
	defer owner.Close()
	// An available owner lock is necessary but not sufficient for replacement.
	if err = reclaimRecord(dir, gen, o.Observe); err != nil {
		return err
	}
	reclaimed = true
	if err = reclaimTemps(dir, gen, o.Observe); err != nil {
		return err
	}
	o.Observe.emit("identity", "query_self")
	identity, err := queryProcessIdentity(os.Getpid())
	if err != nil {
		return err
	}
	id := o.InstanceID
	if !holderKind(o.Kind).isShard() {
		id, err = randomHex(16)
		if err != nil {
			return err
		}
	}
	token, err := randomHex(32)
	if err != nil {
		return err
	}
	restartSafe := o.RestartSafe == nil || *o.RestartSafe
	r := Record{RestartSafe: &restartSafe, Schema: 1, ID: id, PID: os.Getpid(), Token: token, Kind: o.Kind, ProtocolVersion: ProtocolVersion, BinaryHash: o.Executable.Hash, StartedAt: identity.started.UTC().Format(time.RFC3339Nano), StartTicks: identity.ticks}
	e := Endpoint{ID: id, Token: token, Kind: o.Kind, ProtocolVersion: ProtocolVersion, BinaryHash: o.Executable.Hash}
	hooks := o.Hooks
	hooks.Ready = func(_ context.Context, endpoint Endpoint) error {
		if o.Hooks.Ready != nil {
			if err := o.Hooks.Ready(startup, endpoint); err != nil {
				return err
			}
		}
		_, port, _ := net.SplitHostPort(endpoint.Address)
		r.Port, _ = strconv.Atoi(port)
		publication.Lock()
		if err := startup.Err(); err != nil {
			publication.Unlock()
			return err
		}
		err := publishRecord(dir, r, o.Observe)
		if err == nil {
			published = true
		}
		publication.Unlock()
		if err != nil {
			return err
		}
		cancel() // Stop the startup deadline; lifetime uses ctx, not startup.
		if o.Bootstrap != nil {
			// Readiness failure after publication cannot cancel a live service.
			_ = json.NewEncoder(o.Bootstrap.Ready).Encode(r)
			o.Bootstrap.Ready.Close()
			o.Bootstrap.Control.Close()
			<-controlDone
		}
		if start != nil {
			start.Close()
			start = nil
		}
		return nil
	}
	hooks.Cleanup = func(cleanup context.Context, endpoint Endpoint) error {
		if o.Hooks.Cleanup != nil {
			if err := o.Hooks.Cleanup(cleanup, endpoint); err != nil {
				return err
			}
		}
		publication.Lock()
		didPublish := published
		publication.Unlock()
		if !didPublish {
			return nil
		}
		// Direct startup failure still owns startup. Ready releases it before
		// accepting, so normal retirement always takes it outside runtime mu.
		if start != nil {
			if err := guardedUnlink(dir, r, o.Observe); err != nil {
				return err
			}
			shardUnlinked.Store(true)
			return nil
		}
		lock, err := acquireLock(cleanup, filepath.Join(dir, gen+".start.lock"), true, o.Observe)
		// Cache removal can retire discovery before shutdown. Nothing remains
		// to unlink; do not recreate coordination files or strand Serve.
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer lock.Close()
		if err := guardedUnlink(dir, r, o.Observe); err != nil {
			return err
		}
		shardUnlinked.Store(true)
		return nil
	}
	shardAdapters := o.ShardAdapters
	shardDiagnostics := o.ShardDiagnostics
	if holderKind(o.Kind) != holderCore {
		shardAdapters = nil
		shardDiagnostics = nil
	}
	s, err := NewService(Options{
		Endpoint:         e,
		IdleGrace:        o.IdleGrace,
		UnconsumedGrace:  o.UnconsumedGrace,
		Limits:           o.Limits,
		Clock:            o.Clock,
		Starter:          o.Starter,
		ShardAdapters:    shardAdapters,
		ShardDiagnostics: shardDiagnostics,
		ShardNeutralDir:  filepath.Join(o.CacheDir, "holders-go", "shards"),
		Hooks:            hooks,
	})
	if err != nil {
		return err
	}
	if err = startup.Err(); err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	return s.Serve(ctx, ln)
}

func reclaimRecord(dir, gen string, observe Observer) error {
	r, err := readRecord(filepath.Join(dir, gen+".json"), observe)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	dead, err := processDeadOrReused(r, observe)
	if err != nil {
		return err
	}
	if !dead {
		return refusal("identity_uncertain", "recorded holder process is still alive; preserved")
	}
	return guardedUnlink(dir, r, observe)
}

func removeShardLocks(dir, gen string, observe Observer) {
	for _, suffix := range []string{".start.lock", ".owner.lock"} {
		observe.emit("state", "unlink_lock")
		_ = os.Remove(filepath.Join(dir, gen+suffix))
	}
}

func reclaimTemps(dir, gen string, observe Observer) error {
	observe.emit("state", "read_dir")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), gen+".") && strings.HasSuffix(entry.Name(), ".tmp") {
			observe.emit("state", "unlink_temp")
			if err = os.Remove(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// VerifyBootstrapIdentity runs before command parsing and process preparation in
// the executable entrypoint, and before any state access for in-process Serve.
// Legacy callers keep the replacement-generation behaviour and JSON-only pipe.
func VerifyBootstrapIdentity(b *Bootstrap) error {
	if b == nil || !b.IdentityLine || b.identityVerified {
		return nil
	}
	if err := wsexecidentity.Verify(b.ExpectedHash, b.Ready); err != nil {
		return err
	}
	b.identityVerified = true
	return nil
}
