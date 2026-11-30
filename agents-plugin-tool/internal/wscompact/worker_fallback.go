package wscompact

import (
	"encoding/json"
	"path"
	"strings"

	"github.com/kang-sw/devenv/internal/wslive"
)

const (
	// FallbackRereadMaxPaths caps auto-extracted worktree reread candidates
	// when a worker rotates without supplying a manual summary.
	FallbackRereadMaxPaths = 8
	maxFallbackToolTargets = 4
)

// BuildWorkerFallbackSummary synthesizes a best-effort carry-forward summary
// and worktree reread path list from the active ring segment (strictly after
// the newest successful RingCompact) when a worker rotates without submitting
// a manual summary. Returns an empty summary when no file or tool activity is
// present in the active segment.
func BuildWorkerFallbackSummary(records []wslive.RingRecord, root string, secrets ...string) *LeadSummary {
	out := &LeadSummary{Prose: make([]string, len(ProseFields()))}
	start := 0
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Kind == wslive.RingCompact && !records[i].CompactFailed {
			start = i + 1
			break
		}
	}
	var (
		edited      []string
		read        []string
		recentTools []string
		seenEdited  = make(map[string]bool)
		seenRead    = make(map[string]bool)
		seenTools   = make(map[string]bool)
	)
	for i := len(records) - 1; i >= start; i-- {
		e := records[i].RingEntry
		if e.Kind != wslive.RingTools || e.Tools == nil {
			continue
		}
		for b := len(e.Tools.Batches) - 1; b >= 0; b-- {
			calls := e.Tools.Batches[b].CallArgs
			for c := len(calls) - 1; c >= 0; c-- {
				call := calls[c]
				name := strings.TrimSpace(call.Name)
				if name == "" {
					continue
				}
				kind := classifyFallbackFileTool(name)
				if kind != "" {
					if rels := extractFallbackWorktreePaths(name, call.ArgsPreview, root); len(rels) > 0 {
						for _, rel := range rels {
							if kind == "edit" {
								if !seenEdited[rel] {
									seenEdited[rel] = true
									edited = append(edited, rel)
								}
							} else if !seenEdited[rel] && !seenRead[rel] {
								seenRead[rel] = true
								read = append(read, rel)
							}
						}
						continue
					}
				}
				if len(recentTools) < maxFallbackToolTargets {
					summary := formatFallbackToolTarget(name, call.ArgsPreview, call.Failed, secrets...)
					if summary != "" && !seenTools[summary] {
						seenTools[summary] = true
						recentTools = append(recentTools, summary)
					}
				}
			}
		}
	}
	if len(edited) == 0 && len(read) == 0 && len(recentTools) == 0 {
		return out
	}

	// Prioritize edited files ahead of read-only files within FallbackRereadMaxPaths.
	paths := make([]string, 0, min(FallbackRereadMaxPaths, len(edited)+len(read)))
	for _, p := range edited {
		if len(paths) >= FallbackRereadMaxPaths {
			break
		}
		paths = append(paths, p)
	}
	for _, p := range read {
		if len(paths) >= FallbackRereadMaxPaths {
			break
		}
		if seenEdited[p] {
			continue
		}
		paths = append(paths, p)
	}
	out.Paths = paths

	// Index 3 = current_work, Index 6 = residual_details (ProseFields order).
	var work strings.Builder
	work.WriteString("Automatic carry-forward after rotation without manual summary.")
	if len(edited) > 0 {
		shown := edited[:min(len(edited), FallbackRereadMaxPaths)]
		work.WriteString("\nEdited files: ")
		work.WriteString(strings.Join(shown, ", "))
	}
	if len(read) > 0 {
		var readOnly []string
		for _, p := range read {
			if !seenEdited[p] {
				readOnly = append(readOnly, p)
				if len(readOnly) >= FallbackRereadMaxPaths {
					break
				}
			}
		}
		if len(readOnly) > 0 {
			work.WriteString("\nRecently inspected files: ")
			work.WriteString(strings.Join(readOnly, ", "))
		}
	}
	out.Prose[3] = BoundedText(Scrub(work.String(), secrets...), ProseFieldBytes)

	if len(recentTools) > 0 {
		var details strings.Builder
		details.WriteString("Recent tool targets:")
		for _, item := range recentTools {
			details.WriteString("\n- ")
			details.WriteString(item)
		}
		out.Prose[6] = BoundedText(Scrub(details.String(), secrets...), ProseFieldBytes)
	}
	return out
}

func classifyFallbackFileTool(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return ""
	}
	// Strip common MCP or namespace prefixes (e.g. mcp_ws_, ws/, default_api:).
	for _, sep := range []string{"/", ":"} {
		if idx := strings.LastIndex(lower, sep); idx >= 0 {
			lower = lower[idx+1:]
		}
	}
	lower = strings.TrimPrefix(lower, "mcp_ws_")
	lower = strings.TrimPrefix(lower, "mcp_wsflow_")
	switch lower {
	case "edit", "write", "multiedit", "edit_file", "write_file", "write_to_file",
		"replace_file_content", "multi_replace_file_content", "apply_patch", "filechange",
		"fs.edit", "fs.write", "fs_edit", "fs_write":
		return "edit"
	case "read", "read_file", "view_file", "fs.read", "fs_read":
		return "read"
	}
	return ""
}

func extractFallbackWorktreePaths(toolName, argsPreview, root string) []string {
	raw := strings.TrimSpace(argsPreview)
	if raw == "" {
		return nil
	}
	if strings.HasPrefix(raw, "[") {
		var entries []struct {
			Path     string          `json:"path"`
			FilePath string          `json:"file_path"`
			Kind     json.RawMessage `json:"kind"`
		}
		if json.Unmarshal([]byte(raw), &entries) == nil && len(entries) > 0 {
			var out []string
			seen := make(map[string]bool, len(entries))
			for _, entry := range entries {
				cand := strings.TrimSpace(entry.Path)
				if len(entry.Kind) > 0 {
					var kindObj struct {
						MovePath      string `json:"move_path"`
						MovePathCamel string `json:"movePath"`
					}
					if json.Unmarshal(entry.Kind, &kindObj) == nil {
						if p := strings.TrimSpace(kindObj.MovePath); p != "" {
							cand = p
						} else if p := strings.TrimSpace(kindObj.MovePathCamel); p != "" {
							cand = p
						}
					}
				}
				if cand == "" {
					cand = strings.TrimSpace(entry.FilePath)
				}
				if rel := normalizeFallbackWorktreePath(strings.Trim(cand, `"'`), root); rel != "" && !seen[rel] {
					seen[rel] = true
					out = append(out, rel)
				}
			}
			return out
		}
	}
	if strings.EqualFold(strings.TrimSpace(toolName), "fileChange") &&
		!strings.HasPrefix(raw, "{") && !strings.HasPrefix(raw, "[") && strings.Contains(raw, ", ") {
		parts := strings.Split(raw, ", ")
		var out []string
		seen := make(map[string]bool, len(parts))
		for _, part := range parts {
			cand := strings.Trim(strings.TrimSpace(part), `"'`)
			if cand == "" || strings.HasSuffix(cand, "...") || strings.HasSuffix(cand, "…") {
				continue
			}
			if rel := normalizeFallbackWorktreePath(cand, root); rel != "" && !seen[rel] {
				seen[rel] = true
				out = append(out, rel)
			}
		}
		return out
	}
	if rel := extractFallbackWorktreePath(raw, root); rel != "" {
		return []string{rel}
	}
	return nil
}

func extractFallbackWorktreePath(argsPreview, root string) string {
	raw := strings.TrimSpace(argsPreview)
	if raw == "" {
		return ""
	}
	candidate := ""
	if strings.HasPrefix(raw, "{") {
		var obj map[string]any
		if json.Unmarshal([]byte(raw), &obj) == nil {
			for _, key := range []string{"Path", "path", "file_path", "TargetFile", "AbsolutePath", "file", "File"} {
				if v, ok := obj[key].(string); ok && strings.TrimSpace(v) != "" {
					candidate = strings.TrimSpace(v)
					break
				}
			}
		} else {
			candidate = extractTruncatedJSONStringField(raw, "Path", "path", "file_path", "TargetFile", "AbsolutePath", "file", "File")
		}
	}
	if candidate == "" {
		for _, prefix := range []string{"file_path:", "path:", "Path:", "TargetFile:", "AbsolutePath:", "file:"} {
			if rest, ok := strings.CutPrefix(raw, prefix); ok {
				rest = strings.TrimSpace(rest)
				if cut, _, found := strings.Cut(rest, ", "); found {
					rest = strings.TrimSpace(cut)
				}
				candidate = rest
				break
			}
		}
	}
	if candidate == "" && !strings.HasPrefix(raw, "{") && !strings.HasPrefix(raw, "[") {
		// Plain path preview produced by argsPreview(raw) for file_path/path.
		candidate = raw
	}
	candidate = strings.Trim(strings.TrimSpace(candidate), `"'`)
	return normalizeFallbackWorktreePath(candidate, root)
}

func normalizeFallbackWorktreePath(candidate, root string) string {
	if !validRereadPath(candidate) || strings.ContainsAny(candidate, "*?") {
		return ""
	}
	norm := strings.ReplaceAll(candidate, "\\", "/")
	isWinAbs := len(norm) >= 3 && isASCIIAlpha(norm[0]) && norm[1] == ':' && norm[2] == '/'
	isPOSIXAbs := strings.HasPrefix(norm, "/")

	if isWinAbs || isPOSIXAbs {
		normRoot := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(root), "\\", "/"), "/")
		if normRoot == "" {
			return ""
		}
		prefix := normRoot + "/"
		if isWinAbs {
			if len(norm) <= len(prefix) || !strings.EqualFold(norm[:len(prefix)], prefix) {
				return ""
			}
			norm = norm[len(prefix):]
		} else {
			if !strings.HasPrefix(norm, prefix) {
				return ""
			}
			norm = norm[len(prefix):]
		}
	}
	cleaned := path.Clean(norm)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return ""
	}
	if !validRereadPath(cleaned) {
		return ""
	}
	return cleaned
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// extractTruncatedJSONStringField extracts a complete JSON string value for one
// of keys from a JSON object preview that was truncated at ArgsPreviewCap.
func extractTruncatedJSONStringField(raw string, keys ...string) string {
	for _, key := range keys {
		needle := `"` + key + `"`
		idx := strings.Index(raw, needle)
		if idx < 0 {
			continue
		}
		rest := strings.TrimSpace(raw[idx+len(needle):])
		if !strings.HasPrefix(rest, ":") {
			continue
		}
		rest = strings.TrimSpace(rest[1:])
		if !strings.HasPrefix(rest, `"`) {
			continue
		}
		// Find the matching unescaped closing quote.
		escaped := false
		for i := 1; i < len(rest); i++ {
			if escaped {
				escaped = false
				continue
			}
			if rest[i] == '\\' {
				escaped = true
				continue
			}
			if rest[i] == '"' {
				var val string
				if json.Unmarshal([]byte(rest[:i+1]), &val) == nil && strings.TrimSpace(val) != "" {
					return strings.TrimSpace(val)
				}
				break
			}
		}
	}
	return ""
}

func formatFallbackToolTarget(name, args string, failed bool, secrets ...string) string {
	cleanName := normalizeInlineWhitespace(Scrub(name, secrets...))
	if cleanName == "" {
		return ""
	}
	cleanArgs := normalizeInlineWhitespace(Scrub(args, secrets...))
	var b strings.Builder
	b.WriteString(cleanName)
	if cleanArgs != "" {
		b.WriteByte(' ')
		b.WriteString(BoundedText(cleanArgs, 140))
	}
	if failed {
		b.WriteString(" (failed)")
	}
	return BoundedText(b.String(), 180)
}
