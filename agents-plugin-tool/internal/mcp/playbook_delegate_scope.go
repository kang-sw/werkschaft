// playbook_delegate_scope.go selects the bounded sub-delegation form of a
// leaf playbook that declares a DelegateScope (explore): the scoped marker
// line and the delegate-scope/leaf-only body blocks.
package mcp

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

const (
	delegateScopeStart = "<!-- ws:delegate-scope:start -->"
	delegateScopeEnd   = "<!-- ws:delegate-scope:end -->"
	leafOnlyStart      = "<!-- ws:leaf-only:start -->"
	leafOnlyEnd        = "<!-- ws:leaf-only:end -->"
)

// delegateScopeMarker returns the scoped marker line a delegating render
// carries beside wsagent.PlaybookNoDelegatesMarker, or "" for every leaf
// render. A render delegates only when all of these hold:
//   - the playbook declares a DelegateScope this runner honors
//     (wsagent.PlaybookDelegateScopeMarker) and stays `delegates: false`;
//   - the resolved size is at least the scope's minimum;
//   - the text is a prompt for another process (not selfExecuted) whose
//     caller delegates through the daemon (daemonAgents), so the child has
//     ws spawn tools and runner admission, outside vanilla and no-agent modes;
//   - the caller is not itself a holder of the same playbook: depth is
//     relative to that chain, so its children are always leaves.
//
// Any doubt about the caller (a record lookup error) renders the leaf.
func (s *Server) delegateScopeMarker(meta wsrsrc.PlaybookMeta, name, size, callerKey string, selfExecuted, daemonAgents bool, inline []*inlinePlaybookRender) string {
	scope := meta.DelegateScope
	if scope == nil || meta.Delegates || selfExecuted || !daemonAgents || s.noAgentMode() || s.vanillaManual() {
		return ""
	}
	marker := wsagent.PlaybookDelegateScopeMarker(name, scope.Target)
	if marker == "" || delegateSizeRank(size) < delegateSizeRank(scope.MinTier) {
		return ""
	}
	callerPlaybook := ""
	if len(inline) > 0 {
		callerPlaybook = inline[0].callerPlaybook
	} else if key := strings.TrimSpace(callerKey); key != "" {
		rec, ok, err := s.callerRecord(key)
		if err != nil {
			return ""
		}
		if ok {
			callerPlaybook = rec.Playbook
		}
	}
	if callerPlaybook == name {
		return ""
	}
	return marker
}

// delegateSizeRank orders sizes by wsconfig.TierSizes; 0 is not a size.
func delegateSizeRank(size string) int {
	return slices.Index(wsconfig.TierSizes, strings.TrimSpace(size)) + 1
}

// selectDelegateScopeBlocks keeps delegate-scope blocks and drops leaf-only
// blocks when delegating, and the reverse otherwise. Marker lines are
// removed, so a leaf render keeps the exact bytes of the unmarked text.
// Nested, stray-end and unterminated blocks are errors.
func selectDelegateScopeBlocks(body string, delegating bool) (string, error) {
	if !strings.Contains(body, delegateScopeStart) && !strings.Contains(body, leafOnlyStart) &&
		!strings.Contains(body, delegateScopeEnd) && !strings.Contains(body, leafOnlyEnd) {
		return body, nil
	}
	lines := strings.Split(body, "\n")
	out := make([]string, 0, len(lines))
	open := ""
	for i, line := range lines {
		switch trimmed := strings.TrimSpace(line); trimmed {
		case delegateScopeStart, leafOnlyStart:
			if open != "" {
				return "", fmt.Errorf("nested delegation block %q at line %d", trimmed, i+1)
			}
			open = trimmed
			continue
		case delegateScopeEnd, leafOnlyEnd:
			if (trimmed == delegateScopeEnd) != (open == delegateScopeStart) || open == "" {
				return "", fmt.Errorf("delegation block end %q without matching start at line %d", trimmed, i+1)
			}
			open = ""
			continue
		}
		if open == delegateScopeStart && !delegating || open == leafOnlyStart && delegating {
			continue
		}
		out = append(out, line)
	}
	if open != "" {
		return "", fmt.Errorf("unterminated delegation block %q", open)
	}
	return strings.Join(out, "\n"), nil
}
