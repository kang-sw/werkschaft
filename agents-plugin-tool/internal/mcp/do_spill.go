package mcp

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsdo"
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
	if scratch.SessionDir() == "" {
		return nil
	}
	return func(content []byte, ext string) (string, error) {
		var nonce [4]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return "", err
		}
		name := fmt.Sprintf("do-%s-%d-%s.%s", time.Now().UTC().Format("20060102T150405"), seq, hex.EncodeToString(nonce[:]), ext)
		return writeScratchSpill(scratch, doSpillDirName, name, content)
	}
}
