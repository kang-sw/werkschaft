package mcp

import (
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// A single connection retains one bounded display memo. Public config writers
// invalidate it across daemon servers; the short lease also refreshes external
// changes. Execution never consults this memo.
type fsPipeDiscoveryMemo struct {
	mu             sync.Mutex
	key            fsPipeDiscoveryKey
	valid, enabled bool
	generation     uint64
	at             time.Time
}

type fsPipeDiscoveryKey struct {
	session, conversation, root, bindingRoot                string
	recordKey, recordRoot, closed, handedOff, companionRole string
	recordFound                                             bool
	store                                                   *sessionStore
}

// fsPipeListed intersects live configuration with the immutable connection
// ceiling. It never infers a default profile from the contents of an allowlist.
func (s *Server) fsPipeListed() bool {
	if !s.toolAllowed(wsagent.FSPipeTool) || s.routerExplore {
		return false
	}
	key := fsPipeDiscoveryKey{session: s.connectionSessionKey(), conversation: s.conversation, root: s.root, store: s.sessions}
	if s.fileWrites != nil {
		key.bindingRoot = s.fileWrites.Root
	}
	if s.recordReader != nil && s.conversation != "" {
		rec, found := s.recordReader.RecordByReplyID(s.conversation)
		key.recordFound, key.recordKey, key.recordRoot = found, rec.WSKey, rec.Root
		key.closed, key.handedOff, key.companionRole = rec.ClosedAt, rec.HandedOffAt, rec.CompanionRole
	}
	memo := &s.codeCatalog.fsPipe
	memo.mu.Lock()
	defer memo.mu.Unlock()
	now, generation := time.Now(), webResearchConfigGeneration.Load()
	if memo.valid && memo.key == key && memo.generation == generation && now.Sub(memo.at) >= 0 && now.Sub(memo.at) < time.Second {
		return memo.enabled
	}
	enabled, err := s.fsPipeEnabled()
	enabled = err == nil && enabled && !s.isRigStudioConnection()
	memo.key, memo.generation, memo.at = key, generation, now
	// Retry faults on the next projection; never let transient config errors
	// become a healthy false memo that hides the diagnostic path.
	memo.enabled, memo.valid = enabled, err == nil
	return enabled
}

// fsPipeSurfaceRefusal runs before prepare/schema preflight so a configuration
// fault remains visible even though discovery correctly omits the tool. The
// adapter independently repeats admission before filesystem access.
func (s *Server) fsPipeSurfaceRefusal(id json.RawMessage, state *doCallState) *response {
	enabled, err := s.fsPipeEnabled()
	if err == nil && enabled && !s.routerExplore && !s.isRigStudioConnection() {
		return nil
	}
	var resp response
	if err != nil {
		var direct fsReadDiagnostics
		diagnostics := &direct
		if state != nil {
			diagnostics = &state.fsReadDiagnostics
		}
		_, root, _ := s.fsPipeIdentity()
		reason := "config_error"
		if errors.Is(err, errFSReadConfinement) {
			reason = "identity_error"
		}
		diagnostics.addPipe(root, "", reason)
		resp = toolTextResponse(id, "", err)
		if state == nil {
			resp = direct.appendTo(resp, fsResultBudget)
		}
	} else if !enabled {
		resp = toolErrorTextResponse(id, "fs.pipe: fs.pipe.enabled is false")
	} else {
		resp = toolErrorTextResponse(id, "fs.pipe: this connection does not admit pipelines")
	}
	return &resp
}
