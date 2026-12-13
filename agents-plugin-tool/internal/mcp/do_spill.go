package mcp

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// doSpillDirName is the scratchpad folder holding spilled ws/do return bodies.
const doSpillDirName = "do-out"

// doSpiller returns the writer that persists one outer ws/do return body under
// the session scratchpad's do-out folder, or nil when the session has no
// scratchpad (unhosted, Rig Studio, web-research-only). seq is handleDo's
// execution sequence; the file name stays unique across daemon restarts.
func (s *Server) doSpiller(seq uint64) wsdo.Spiller {
	if s.fileWrites == nil {
		return nil
	}
	scratch := s.fileWrites.Scratch
	session := scratch.SessionDir()
	if session == "" {
		return nil
	}
	return func(content []byte, ext string) (string, error) {
		var nonce [4]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return "", err
		}
		name := fmt.Sprintf("do-%s-%d-%s.%s", time.Now().UTC().Format("20060102T150405"), seq, hex.EncodeToString(nonce[:]), ext)
		return writeDoSpill(scratch.CacheRoot, filepath.Join(session, doSpillDirName), name, content)
	}
}

// writeDoSpill atomically writes content as dir/name (0600). Every existing
// component of dir below cacheRoot must be an ordinary directory both before
// and after it is created, so a planted link cannot redirect the write.
func writeDoSpill(cacheRoot, dir, name string, content []byte) (path string, err error) {
	if err := wsfs.CheckScratchBoundary(cacheRoot, dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := wsfs.CheckScratchBoundary(cacheRoot, dir); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".do-out-*.tmp")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	_, werr := tmp.Write(content)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return "", werr
	}
	path = filepath.Join(dir, name)
	if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
		return "", fmt.Errorf("spill target exists: %s", name)
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	if root, ok := wsstate.ScratchRootReplyIDOf(cacheRoot, path); ok {
		wsstate.AddScratchOccupancy(root, int64(len(content)))
	}
	return path, nil
}
