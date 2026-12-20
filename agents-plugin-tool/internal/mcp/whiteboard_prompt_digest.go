package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"sync"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// Canonical base resources, in fingerprint order.
var boardSidecarPromptResourcePaths = []string{"whiteboard-executor/whiteboard-executor.md", "whiteboard/whiteboard.md"}

// boardSidecarPromptBaseFromFS hashes exact resource bytes under a versioned path/length/content frame.
func boardSidecarPromptBaseFromFS(root fs.FS) (wsagent.BoardSidecarPromptBase, error) {
	if root == nil {
		return "", errors.New("board sidecar prompt resources: filesystem is nil")
	}
	h := sha256.New()
	fmt.Fprintf(h, "board-sidecar-prompt-digest-v1\nfiles:%d\n", len(boardSidecarPromptResourcePaths))
	for _, path := range boardSidecarPromptResourcePaths {
		content, err := fs.ReadFile(root, path)
		if err != nil {
			return "", fmt.Errorf("read %s: %w", path, err)
		}
		fmt.Fprintf(h, "path:%d:%s\ncontent:%d:\n", len(path), path, len(content))
		h.Write(content)
		h.Write([]byte{'\n'})
	}
	return wsagent.BoardSidecarPromptBase(hex.EncodeToString(h.Sum(nil))), nil
}

// boardSidecarPromptSnapshotFrom calls loader once and returns a callable
// yielding only the prepared base ("" on failure); no process-global reset.
func boardSidecarPromptSnapshotFrom(loader func() (fs.FS, error)) func() wsagent.BoardSidecarPromptBase {
	base := wsagent.BoardSidecarPromptBase("")
	if loader != nil {
		if root, err := loader(); err == nil {
			base, _ = boardSidecarPromptBaseFromFS(root)
		}
	}
	return func() wsagent.BoardSidecarPromptBase { return base }
}

// processBoardSidecarPromptBase is the single process snapshot, selected
// from daemon resources (never caller input) exactly once.
var processBoardSidecarPromptBase = sync.OnceValue(func() wsagent.BoardSidecarPromptBase {
	base := boardSidecarPromptSnapshotFrom(func() (fs.FS, error) { return wsrsrc.PackageResources("") })()
	if base == "" {
		log.Print("ws-mcp: board sidecar prompt digest unavailable; continuing without prompt-digest replacement")
	}
	return base
})
