// Package wsprovenance defines the commit provenance value shared by the
// local commit_provenance store (wsdostate), the commit/merge handlers and
// read enrichment (mcp), the rationale and log result types (wsrationale,
// wsgit), and the dashboard Git drawer (wsdashboard).
//
// It has no dependencies, so the Git and rationale packages can carry the
// value without importing SQLite. The source of a read value is always the
// local store row; WS-Agent trailers are never parsed back.
package wsprovenance

import (
	"strings"
	"unicode"
)

// Kind values name the tool that created a commit, not its parent count: a
// conflicted git.merge later finalized through git.commit is KindCommit.
const (
	KindCommit = "commit"
	KindMerge  = "merge"
)

// TrailerToken is the Git trailer token the optional stamp uses.
const TrailerToken = "WS-Agent"

// Provenance is one commit's agent provenance: the local store row (keyed by
// commit SHA, which is not a field here) and the additive "provenance"
// response object of git.log, rationale.query, and the dashboard Git drawer.
// Every field is a string and is omitted when empty.
type Provenance struct {
	// Harness is the caller's backend (the agent record's Backend).
	Harness  string `json:"harness,omitempty"`
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Tier     string `json:"tier,omitempty"`
	// Playbook is the bare stem of the playbook that started the caller.
	Playbook string `json:"playbook,omitempty"`
	// WT is the 8-character hash of the caller's worktree root.
	WT string `json:"wt,omitempty"`
	// ReplyID is the caller's local routable handle. It is stored locally
	// and never written into a Git trailer.
	ReplyID string `json:"reply_id,omitempty"`
	// Branch is the branch the commit landed on.
	Branch string `json:"branch,omitempty"`
	// Kind is KindCommit or KindMerge.
	Kind string `json:"kind,omitempty"`
	// CreatedAt is the record time, UTC RFC 3339.
	CreatedAt string `json:"created_at,omitempty"`
}

// Trailer renders the WS-Agent trailer line for c:
//
//	WS-Agent: harness=<h> model=<m> effort=<e> tier=<t> playbook=<p> wt=<w>
//
// Pairs keep that fixed order and an empty field is omitted. Provider,
// reply ID, branch, kind, and time are never written. Whitespace and control
// characters inside a value become "_" so the line stays one space-separated
// key=value list. It returns "" when no trailer field has a value.
func (c Provenance) Trailer() string {
	pairs := [...]struct{ key, value string }{
		{"harness", c.Harness},
		{"model", c.Model},
		{"effort", c.Effort},
		{"tier", c.Tier},
		{"playbook", c.Playbook},
		{"wt", c.WT},
	}
	var b strings.Builder
	for _, p := range pairs {
		v := trailerValue(p.value)
		if v == "" {
			continue
		}
		if b.Len() == 0 {
			b.WriteString(TrailerToken)
			b.WriteString(":")
		}
		b.WriteByte(' ')
		b.WriteString(p.key)
		b.WriteByte('=')
		b.WriteString(v)
	}
	return b.String()
}

func trailerValue(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, v)
}
