package mcp

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsfs"
)

const studioFileDeleteTool = "studio.file_delete"
const studioFileRenameTool = "studio.file_rename"

// Pack files are type 5 blobs. These explicit file actions add no persistent
// metadata and use the existing connection's authority and root binding.
func (s *Server) callStudioFile(id json.RawMessage, name string, args map[string]any) response {
	entry := s.sessionEntryForArgs(args)
	if hosted, ok := s.hostedSessionEntry(); ok {
		entry = hosted
	}
	if entry.companionRole != CompanionRoleRigStudio {
		return toolTextResponse(id, "", fmt.Errorf("%s: a bound Rig Studio session is required", name))
	}
	if s.readOnlyAuthority() || (s.fileWrites != nil && s.fileWrites.AuthorityForCall() != wsfs.AuthorityFull && s.fileWrites.AuthorityForCall() != wsfs.AuthorityWorkdirWrite) {
		return toolTextResponse(id, "", fmt.Errorf("%s: read-only authority", name))
	}
	root := filepath.Clean(entry.root)
	resolve := func(key string) (string, error) {
		raw, _ := args[key].(string)
		// Refuse traversal even when cleaning it would land back inside the pack.
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == '/' || r == '\\' }) {
			if part == ".." {
				return "", fmt.Errorf("path traversal is forbidden")
			}
		}
		_, err := fsResolveRigStudioPath(root, raw, true)
		if err != nil {
			return "", err
		}
		// Keep the lexical path for no-follow handle walking rather than replacing
		// it with the resolver's symlink target.
		rel, err := filepath.Rel(root, fsResolvePath(root, raw))
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("path escapes pack root")
		}
		return rel, nil
	}
	var err error
	if name == studioFileDeleteTool {
		var rel string
		rel, err = resolve("path")
		if err == nil {
			err = studioFileDelete(root, rel)
		}
	} else {
		var from, to string
		from, err = resolve("from")
		if err == nil {
			to, err = resolve("to")
		}
		overwrite, _ := args["overwrite"].(bool)
		if err == nil {
			err = studioFileRename(root, from, to, overwrite)
		}
	}
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
	}
	// Refresh the Studio pack snapshot synchronously so same-turn inspect and
	// preview calls observe renamed or deleted clips right away.
	var note string
	if replyID, err := s.studioReplyID(); err == nil {
		if syncErr := s.studio.NotifyCompanionStudioFiles(replyID); syncErr != nil {
			note = fmt.Sprintf("\nstudio refresh note: %v", syncErr)
		}
	}
	return toolTextResponse(id, name+": done"+note, nil)
}
