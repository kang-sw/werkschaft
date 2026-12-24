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
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// Canonical base resources, in fingerprint order.
var boardSidecarPromptResourcePaths = []string{"whiteboard-executor/whiteboard-executor.md", "whiteboard/whiteboard.md"}

// Convention inputs follow the resources, in fingerprint order. The executor
// playbook serves these documents verbatim, so their bytes are part of the
// prompt identity. Labels are synthetic frame paths, not filesystem paths.
var boardSidecarPromptConventions = []struct{ name, label string }{
	{"ws-view", "conventions/ws-view.md"},
	{"ws-view-recipes", "conventions/ws-view-recipes.md"},
}

// boardSidecarPromptBaseFromFS hashes exact resource bytes, then the injected
// convention bytes, under a versioned path/length/content frame. A nil
// readConvention or any read error is an error (no partial digest).
func boardSidecarPromptBaseFromFS(root fs.FS, readConvention func(name string) (string, error)) (wsagent.BoardSidecarPromptBase, error) {
	if root == nil {
		return "", errors.New("board sidecar prompt resources: filesystem is nil")
	}
	if readConvention == nil {
		return "", errors.New("board sidecar prompt resources: convention reader is nil")
	}
	type input struct {
		label   string
		content []byte
	}
	inputs := make([]input, 0, len(boardSidecarPromptResourcePaths)+len(boardSidecarPromptConventions))
	for _, path := range boardSidecarPromptResourcePaths {
		content, err := fs.ReadFile(root, path)
		if err != nil {
			return "", fmt.Errorf("read %s: %w", path, err)
		}
		inputs = append(inputs, input{path, content})
	}
	for _, c := range boardSidecarPromptConventions {
		content, err := readConvention(c.name)
		if err != nil {
			return "", fmt.Errorf("read convention %s: %w", c.name, err)
		}
		inputs = append(inputs, input{c.label, []byte(content)})
	}
	h := sha256.New()
	fmt.Fprintf(h, "board-sidecar-prompt-digest-v2\nfiles:%d\n", len(inputs))
	for _, in := range inputs {
		fmt.Fprintf(h, "path:%d:%s\ncontent:%d:\n", len(in.label), in.label, len(in.content))
		h.Write(in.content)
		h.Write([]byte{'\n'})
	}
	return wsagent.BoardSidecarPromptBase(hex.EncodeToString(h.Sum(nil))), nil
}

// boardSidecarPromptSnapshotFrom calls loader once and returns a callable
// yielding only the prepared base ("" on failure, including convention read
// failure); no process-global reset.
func boardSidecarPromptSnapshotFrom(loader func() (fs.FS, error), readConvention func(string) (string, error)) func() wsagent.BoardSidecarPromptBase {
	base := wsagent.BoardSidecarPromptBase("")
	if loader != nil {
		if root, err := loader(); err == nil {
			base, _ = boardSidecarPromptBaseFromFS(root, readConvention)
		}
	}
	return func() wsagent.BoardSidecarPromptBase { return base }
}

// processBoardSidecarPromptBase is the single process snapshot, selected
// from daemon resources (never caller input) exactly once.
var processBoardSidecarPromptBase = sync.OnceValue(func() wsagent.BoardSidecarPromptBase {
	base := boardSidecarPromptSnapshotFrom(func() (fs.FS, error) { return wsrsrc.PackageResources("") }, wsdoc.ReadConvention)()
	if base == "" {
		log.Print("ws-mcp: board sidecar prompt digest unavailable; continuing without prompt-digest replacement")
	}
	return base
})
