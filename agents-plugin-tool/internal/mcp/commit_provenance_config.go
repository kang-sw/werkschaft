package mcp

import "github.com/kang-sw/devenv/internal/wsconfig"

const (
	commitProvenanceOff    = "off"
	commitProvenanceCommit = "commit"
	commitProvenanceAll    = "all"
)

var commitProvenanceKey = declaredConfigKey{
	Key:          wsconfig.ItemGitCommitProvenance,
	Type:         declaredTypeEnum,
	Enum:         []string{commitProvenanceOff, commitProvenanceCommit, commitProvenanceAll},
	Description:  "Controls commit-message trailers only: off writes nothing; commit appends a WS-Agent: trailer (harness, model, effort, tier, playbook, worktree hash) to commits made by ws/git.commit; all also stamps ws/git.merge commits. Local provenance recording is always on.",
	DefaultScope: wsconfig.ScopeProject,
	Default:      commitProvenanceOff,
	DefaultValue: commitProvenanceOff,
}

// commitProvenanceMode fails closed for trailers without failing a commit.
func (s *Server) commitProvenanceMode(key string) string {
	if key == "" {
		return commitProvenanceOff
	}
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	value, err := resolver.Get(key, wsconfig.ItemGitCommitProvenance)
	if err != nil {
		return commitProvenanceOff
	}
	switch value.Value {
	case commitProvenanceCommit, commitProvenanceAll:
		return value.Value
	default:
		return commitProvenanceOff
	}
}
