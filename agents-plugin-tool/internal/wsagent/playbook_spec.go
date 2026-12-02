package wsagent

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// PlaybookSpec is a parsed <stem>[:<group>][:<size>] playbook argument, shared
// by agent.spawn_playbook(playbook) and playbook.render(name). Stem is the only
// part that may name a resource or a file; Group and Size are empty when the
// caller left them to the playbook's own declaration.
type PlaybookSpec struct {
	Stem  string
	Group string
	Size  string
}

// Explicit reports whether the spec carries a group or size token.
func (p PlaybookSpec) Explicit() bool { return p.Group != "" || p.Size != "" }

// ParsePlaybookSpec splits spec into stem, tier group, and size. The group and
// size vocabularies are disjoint, so each token classifies itself; a group, when
// present, comes first.
func ParsePlaybookSpec(spec string) (PlaybookSpec, error) {
	const form = "<stem>[:<group>][:<size>]"
	parts := strings.Split(spec, ":")
	if len(parts) > 3 {
		return PlaybookSpec{}, fmt.Errorf("playbook %q has more than three segments; use %s", spec, form)
	}
	if strings.TrimSpace(parts[0]) == "" {
		return PlaybookSpec{}, fmt.Errorf("playbook %q has an empty stem; use %s", spec, form)
	}
	out := PlaybookSpec{Stem: parts[0]}
	for _, token := range parts[1:] {
		switch {
		case token == "":
			return PlaybookSpec{}, fmt.Errorf("playbook %q has an empty segment; use %s", spec, form)
		case slices.Contains(wsconfig.TierGroups, token):
			if out.Group != "" {
				return PlaybookSpec{}, fmt.Errorf("playbook %q names two groups; use %s", spec, form)
			}
			if out.Size != "" {
				return PlaybookSpec{}, fmt.Errorf("playbook %q puts the group after the size; use %s", spec, form)
			}
			out.Group = token
		case slices.Contains(wsconfig.TierSizes, token):
			if out.Size != "" {
				return PlaybookSpec{}, fmt.Errorf("playbook %q names two sizes; use %s", spec, form)
			}
			out.Size = token
		default:
			return PlaybookSpec{}, fmt.Errorf("playbook %q: %q is not a group (%s) or a size (%s)",
				spec, token, strings.Join(wsconfig.TierGroups, ", "), strings.Join(wsconfig.TierSizes, ", "))
		}
	}
	return out, nil
}
