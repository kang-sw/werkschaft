package mcp

import (
	"errors"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

var errFSPipeConfig = errors.New("fs.pipe: configuration could not be resolved; see the guard diagnostic")

// fsPipeIdentity selects only connection facts. Arguments never choose the
// configuration, artifact identity, root, or split base of a bound caller.
func (s *Server) fsPipeIdentity() (key, root string, err error) {
	key, root = s.connectionSessionKey(), s.root
	if s.conversation != "" {
		if s.recordReader != nil {
			if rec, ok := s.recordReader.RecordByReplyID(s.conversation); ok {
				if rec.ReplyID != s.conversation || rec.ClosedAt != "" || rec.HandedOffAt != "" ||
					rec.WSKey != "" && wsmailbox.ReplyID(rec.WSKey) != s.conversation {
					return "", root, errFSReadConfinement
				}
				if rec.WSKey != "" {
					key = rec.WSKey
				}
				if rec.Root != "" {
					root = rec.Root
				}
			}
		}
		if key == "" || wsmailbox.ReplyID(key) != s.conversation {
			return "", root, errFSReadConfinement
		}
	} else if key != "" {
		if entry, found := s.lookupSession(key); found {
			root = entry.root
		}
	}
	if s.fileWrites != nil && s.fileWrites.Root != "" {
		root = s.fileWrites.Root
	}
	return key, root, nil
}

// fsPipeEnabled is the live configuration predicate, independent of launch
// allowlists and prepare's display latch. Resolve once per surface projection,
// outside its per-tool loop; execution resolves again on every invocation.
func (s *Server) fsPipeEnabled() (bool, error) {
	key, root, err := s.fsPipeIdentity()
	if err != nil {
		return false, errFSPipeConfig
	}
	opts := s.configOptions()
	opts.RepoRoot, opts.ProjectRoot = root, root
	var reader wsconfig.SessionReader
	var strict *fsReadConfigSession
	if key != "" && s.sessions != nil {
		// Synthetic launch projections do not own a key record yet. Keep the
		// existing policy-parent projection, just as agentless/keyless calls
		// retain their file-scope resolution.
		projected := s.sessions.pendingPrepare != nil && s.sessions.pendingPrepare.key == key
		if s.conversation != "" && !projected && !wsagent.IsRouterExploreKey(key) {
			strict = &fsReadConfigSession{store: s.sessions}
			reader = strict
		} else {
			reader = sessionConfigAdapter{s: s.sessions}
		}
	} else if key != "" && s.conversation != "" {
		return false, errFSPipeConfig
	}
	enabled, err := wsagent.ResolveFSPipeEnabled(opts, reader, key)
	if err != nil || strict != nil && strict.err != nil {
		return false, errFSPipeConfig
	}
	return enabled, nil
}
