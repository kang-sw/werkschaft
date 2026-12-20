package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"strings"
	"sync"
	"unicode"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// Board sidecar prompt-digest preparation ((6210), (6211)).
//
// The digest fingerprints the exact bytes of the two daemon-owned base
// resources, in this fixed order, under a versioned path/length/content
// frame. Caller substitutions, overlays, dynamic settings, and renderer
// code are deliberately not inputs: only a daemon update that carries
// different base-resource bytes (or a restart against a different explicit
// dev checkout) changes the digest.
//
// The snapshot is prepared once per process during server initialization,
// before any dispatch is served, and only the resulting digest string is
// retained. Dispatch therefore never reads the resource filesystem again;
// it compares the in-memory base against the fingerprint stored with the
// sidecar binding, and an unavailable snapshot (empty base) fails open to
// ordinary continuation/recovery.

// boardSidecarPromptResourcePaths are the canonical base resources under
// the daemon-selected package resources root, in fingerprint order.
var boardSidecarPromptResourcePaths = []string{
	"whiteboard-executor/whiteboard-executor.md",
	"whiteboard/whiteboard.md",
}

// boardSidecarPromptSnapshot is one prepared, immutable digest snapshot.
// It retains no filesystem reference, so using it can never trigger a
// post-preparation read. The zero value is the unavailable snapshot.
type boardSidecarPromptSnapshot struct {
	base       wsagent.BoardSidecarPromptBase
	err        error
	diagnostic string
}

// Base returns the framed digest, or "" when preparation failed.
func (s boardSidecarPromptSnapshot) Base() wsagent.BoardSidecarPromptBase {
	return s.base
}

// Available reports whether preparation produced a usable digest.
func (s boardSidecarPromptSnapshot) Available() bool {
	return s.base != ""
}

// boardSidecarPromptLoader selects the daemon-owned resource filesystem.
// It is the seam tests extend with isolated sources (a dev checkout that
// changed across a simulated restart, an invalid source, a filesystem
// that refuses reads); each prepared snapshot is independent of the
// process snapshot and of every other snapshot.
type boardSidecarPromptLoader func() (fs.FS, error)

// prepareBoardSidecarPromptSnapshotFromLoader prepares one snapshot from
// loader. Loader/read failures yield an unavailable snapshot carrying a
// bounded diagnostic; callers fail open rather than blocking dispatch.
func prepareBoardSidecarPromptSnapshotFromLoader(loader boardSidecarPromptLoader) boardSidecarPromptSnapshot {
	if loader == nil {
		err := errors.New("resource loader is nil")
		return boardSidecarPromptSnapshot{err: err, diagnostic: boardSidecarPromptDiagnostic(err)}
	}
	root, err := loader()
	if err != nil {
		return boardSidecarPromptSnapshot{err: err, diagnostic: boardSidecarPromptDiagnostic(err)}
	}
	return prepareBoardSidecarPromptSnapshot(root)
}

// prepareBoardSidecarPromptSnapshot prepares one snapshot from an already
// selected resource filesystem. It reads each canonical resource exactly
// once and retains only the digest.
func prepareBoardSidecarPromptSnapshot(root fs.FS) boardSidecarPromptSnapshot {
	base, err := boardSidecarPromptBaseFromFS(root)
	if err != nil {
		return boardSidecarPromptSnapshot{err: err, diagnostic: boardSidecarPromptDiagnostic(err)}
	}
	return boardSidecarPromptSnapshot{base: base}
}

type boardSidecarPromptResource struct {
	path    string
	content []byte
}

// boardSidecarPromptBaseFromFS returns the framed SHA-256 digest over the
// exact bytes of the two canonical resources in root, in fixed path
// order. It is the testable fs.FS helper: tests supply fstest.MapFS or a
// failing/counting FS here without touching any process-global state.
func boardSidecarPromptBaseFromFS(root fs.FS) (wsagent.BoardSidecarPromptBase, error) {
	if root == nil {
		return "", errors.New("board sidecar prompt resources: filesystem is nil")
	}
	resources := make([]boardSidecarPromptResource, 0, len(boardSidecarPromptResourcePaths))
	for _, path := range boardSidecarPromptResourcePaths {
		content, err := fs.ReadFile(root, path)
		if err != nil {
			return "", fmt.Errorf("read %s: %w", path, err)
		}
		resources = append(resources, boardSidecarPromptResource{path: path, content: content})
	}
	return framedBoardSidecarPromptDigest(resources), nil
}

// framedBoardSidecarPromptDigest hashes a versioned, unambiguous frame:
// a domain line and file count, then for each resource its path length,
// path, content length, and exact content bytes. Length prefixes make
// boundaries unambiguous even when contents contain framing characters,
// so moving bytes between the two files cannot alias a digest.
func framedBoardSidecarPromptDigest(resources []boardSidecarPromptResource) wsagent.BoardSidecarPromptBase {
	h := sha256.New()
	fmt.Fprintf(h, "board-sidecar-prompt-digest-v1\nfiles:%d\n", len(resources))
	for _, resource := range resources {
		fmt.Fprintf(h, "path:%d:%s\ncontent:%d:\n", len(resource.path), resource.path, len(resource.content))
		h.Write(resource.content)
		h.Write([]byte{'\n'})
	}
	return wsagent.BoardSidecarPromptBase(hex.EncodeToString(h.Sum(nil)))
}

// processBoardSidecarPromptSnapshotOnce prepares the single process
// snapshot. It captures no Server and consults no caller (connection)
// environment: PackageResources selects the daemon build's embedded
// resources, or the explicit daemon-process dev checkout that wspackage
// reads from its own process environment. Every server constructed in
// this process — per-connection and render-helper servers included —
// shares this one snapshot, so digest identity is stable until the next
// process initialization. Tests must not reset it; they prepare isolated
// snapshots through prepareBoardSidecarPromptSnapshotFromLoader instead.
var processBoardSidecarPromptSnapshotOnce = sync.OnceValue(func() boardSidecarPromptSnapshot {
	snapshot := prepareBoardSidecarPromptSnapshotFromLoader(func() (fs.FS, error) {
		return wsrsrc.PackageResources("")
	})
	if snapshot.diagnostic != "" {
		// Once per process, bounded and content-free: safe to emit here
		// rather than on every per-connection server construction.
		log.Printf("ws-mcp: %s", snapshot.diagnostic)
	}
	return snapshot
})

// processBoardSidecarPromptSnapshot returns the shared process snapshot,
// preparing it on first use (during server initialization, before
// dispatch service starts).
func processBoardSidecarPromptSnapshot() boardSidecarPromptSnapshot {
	return processBoardSidecarPromptSnapshotOnce()
}

// boardSidecarPromptDiagnostic bounds an unavailable-preparation error
// into a single safe line: control characters become spaces and the
// detail is capped, so a hostile or corrupted path in an error cannot
// grow or split log output. File contents never appear in errors here.
func boardSidecarPromptDiagnostic(err error) string {
	const maxDetailRunes = 160
	detail := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, err.Error())
	detail = strings.TrimSpace(detail)
	if runes := []rune(detail); len(runes) > maxDetailRunes {
		detail = string(runes[:maxDetailRunes]) + "..."
	}
	return "board sidecar prompt digest unavailable; continuing without prompt-digest replacement: " + detail
}
