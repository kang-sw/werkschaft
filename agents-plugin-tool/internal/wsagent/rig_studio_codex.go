package wsagent

import "encoding/json"

type rigStudioCodexFile struct {
	turn  string
	paths []string
}

func (m *codexMapper) rememberStudioFile(turn string, item codexItem, done bool) {
	if !m.rigStudio || item.Type != "fileChange" || item.ID == "" {
		return
	}
	if done {
		delete(m.studioFiles, item.ID)
		return
	}
	if m.studioFiles == nil {
		m.studioFiles = map[string]rigStudioCodexFile{}
	}
	if len(m.studioFiles) >= 128 {
		clear(m.studioFiles)
	}
	m.studioFiles[item.ID] = rigStudioCodexFile{turn: turn, paths: rigStudioCodexPaths(item.Changes)}
}

// Preserve every source and move destination. Display previews are truncated
// and cannot establish authority. Unknown change shapes have no grant.
func rigStudioCodexPaths(raw json.RawMessage) []string {
	var entries []struct {
		Path     string          `json:"path"`
		FilePath string          `json:"file_path"`
		Kind     json.RawMessage `json:"kind"`
	}
	var paths []string
	add := func(path string, kind json.RawMessage) bool {
		if path == "" {
			return false
		}
		paths = append(paths, path)
		var move struct {
			Snake string `json:"move_path"`
			Camel string `json:"movePath"`
		}
		if len(kind) > 0 && kind[0] == '{' {
			if json.Unmarshal(kind, &move) != nil {
				return false
			}
			if move.Snake != "" {
				paths = append(paths, move.Snake)
			}
			if move.Camel != "" {
				paths = append(paths, move.Camel)
			}
		}
		return true
	}
	if json.Unmarshal(raw, &entries) == nil && len(entries) > 0 {
		for _, e := range entries {
			p := e.Path
			if p == "" {
				p = e.FilePath
			}
			if !add(p, e.Kind) {
				return nil
			}
		}
		return paths
	}
	var byPath map[string]json.RawMessage
	if json.Unmarshal(raw, &byPath) != nil || len(byPath) == 0 {
		return nil
	}
	for path, change := range byPath {
		if !add(path, change) {
			return nil
		}
	}
	return paths
}

func (m *codexMapper) studioFileApproval(turn, id string, raw json.RawMessage) json.RawMessage {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return raw
	}
	// Never replace an explicit broad grant with a narrower-looking correlation.
	for _, key := range []string{"grantRoot", "grant_root", "permissions", "additionalPermissions"} {
		if grant, ok := obj[key]; ok && string(grant) != "null" {
			return raw
		}
	}
	var paths []string
	if changes, ok := obj["changes"]; ok {
		paths = rigStudioCodexPaths(changes)
	} else if known, ok := m.studioFiles[id]; ok && turn != "" && known.turn == turn {
		paths = known.paths
	}
	if len(paths) == 0 {
		return raw
	}
	input, err := json.Marshal(map[string]any{"paths": paths})
	if err != nil {
		return raw
	}
	return input
}
