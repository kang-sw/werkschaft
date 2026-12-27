// Package wsdashboard is the machine-wide dashboard daemon's lifecycle: the
// single-instance OS file lock, the endpoint file, the loopback HTTP server
// with its Host guard, and the ws-mcp side that finds, starts, and replaces
// the daemon.
//
// Liveness rules, all chosen so that "no answer" is never read as "gone":
//
//   - The OS file lock is the only proof a daemon is running. The kernel
//     releases it when the holder exits, so a stale endpoint file never blocks
//     a new daemon, and a pid recorded in that file is never used to signal or
//     kill anything.
//   - Only a daemon process takes the lock. ws-mcp never probes it, so a probe
//     can never make a starting daemon believe another one holds it. The one
//     exception is an offline credential change (ApplyCredentialChange),
//     which holds the lock for the moment of its file write, so no daemon
//     starts mid-write; a starting daemon outwaits it within its lock wait.
//   - A ws-mcp that cannot reach the recorded daemon starts a new one; when the
//     old holder is alive but hung, the new daemon finds the lock held, waits
//     its bounded lock wait, and exits. Nothing is terminated.
package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	// DefaultPort is the dashboard.port built-in value: an IANA-unassigned
	// port below both the Linux (32768+) and Windows (49152+) ephemeral ranges,
	// so an outgoing connection rarely holds it.
	DefaultPort = 29417

	dirName          = "dashboard"
	lockFileName     = "dashboard.lock"
	endpointFileName = "endpoint.json"
	// lastPortFileName holds the port the last daemon bound. It is not the
	// endpoint file: that one signals a live daemon and is removed on exit,
	// while this one must outlive it.
	lastPortFileName = "last-port"

	endpointSchemaVersion = 1
)

// Endpoint is the endpoint file a running daemon writes: where it listens and
// the token its shutdown request requires. Readers ignore unknown fields and
// treat absent ones as empty, so a newer daemon's file stays readable by an
// older ws-mcp and the reverse.
type Endpoint struct {
	SchemaVersion int    `json:"schema_version"`
	Port          int    `json:"port"`
	PID           int    `json:"pid"`
	Version       string `json:"version"`
	Token         string `json:"token"`
	StartedAt     string `json:"started_at"`
}

// Dir returns the daemon's state directory under the machine cache root. Each
// OS environment (a WSL distro, native Windows, a macOS user) has its own
// cache root, so each gets its own daemon.
func Dir(cacheHome string) (string, error) {
	root, err := wsstate.CacheRoot(wsstate.Options{CacheHome: cacheHome})
	if err != nil {
		return "", err
	}
	return filepath.Join(root, dirName), nil
}

// ReadEndpoint reads dir's endpoint file. Unknown fields are ignored.
func ReadEndpoint(dir string) (Endpoint, error) {
	return readEndpoint(dir, 0)
}

func readEndpoint(dir string, lease time.Duration) (Endpoint, error) {
	path := filepath.Join(dir, endpointFileName)
	raw, err := wsstate.ReadFileCachedWithLease(path, lease)
	if err != nil {
		return Endpoint{}, err
	}
	var ep Endpoint
	if err := json.Unmarshal(bytes.TrimSpace(raw), &ep); err != nil {
		wsstate.InvalidateReadCache(path)
		return Endpoint{}, fmt.Errorf("parse endpoint file: %w", err)
	}
	return ep, nil
}

// writeEndpoint replaces dir's endpoint file atomically, readable by the
// owner only because it carries the shutdown token.
func writeEndpoint(dir string, ep Endpoint) error {
	defer wsstate.InvalidateReadCache(filepath.Join(dir, endpointFileName))
	raw, err := json.MarshalIndent(ep, "", "  ")
	if err != nil {
		return err
	}
	return writePrivateFile(dir, endpointFileName, append(raw, '\n'))
}

// writePrivateFile replaces dir/name atomically (temp file + rename) with an
// owner-only file holding data.
func writePrivateFile(dir, name string, data []byte) error {
	return writePrivateFileWithRestrict(dir, name, data, nil)
}

func writePrivateFileWithRestrict(dir, name string, data []byte, restrict func(string) error) error {
	return writePrivateFileStream(dir, name, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	}, restrict)
}

// writePrivateFileStream is writePrivateFileWithRestrict for content write
// produces, so a large file is never held in memory.
func writePrivateFileStream(dir, name string, write func(io.Writer) error, restrict func(string) error) error {
	if restrict == nil {
		restrict = wscred.RestrictPrivateFile
	}
	tmp, err := os.CreateTemp(dir, name+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	published := false
	// Deferred so that a panic in write leaves no open or stray file either.
	defer func() {
		if !published {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := restrict(tmpName); err != nil {
		return fmt.Errorf("restrict %s: %w", name, err)
	}
	if err := write(tmp); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := wsstate.AtomicReplaceFile(tmpName, filepath.Join(dir, name)); err != nil {
		return err
	}
	published = true
	return nil
}

// readLastPort reads the recorded last port; a missing, unreadable, or
// malformed record, or a port outside 1..65535, reads as absent.
func readLastPort(dir string) (int, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, lastPortFileName))
	if err != nil {
		return 0, false
	}
	port, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || port < 1 || port > 65535 {
		return 0, false
	}
	return port, true
}

// writeLastPort records the port the daemon bound.
func writeLastPort(dir string, port int) error {
	return writePrivateFile(dir, lastPortFileName, []byte(strconv.Itoa(port)+"\n"))
}

// removeEndpointIfOwned deletes dir's endpoint file when it still carries
// token, so a daemon never deletes a successor's file.
func removeEndpointIfOwned(dir, token string) {
	// Ownership checks must observe a successor immediately.
	defer wsstate.InvalidateReadCache(filepath.Join(dir, endpointFileName))
	if ep, err := readEndpoint(dir, 0); err == nil && ep.Token == token {
		_ = os.Remove(filepath.Join(dir, endpointFileName))
	}
}
