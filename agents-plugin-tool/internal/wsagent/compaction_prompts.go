package wsagent

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
)

const compactionDetailedContinuityClause = "write detailed, thorough continuity prose without arbitrary compression or size caps, preserving exact file paths, symbol anchors, commit hashes, ticket stems, agent IDs, settled decisions with their rationale, active constraints, verification status (what was run and its results), open questions, and remaining work or next steps"

const compactionDetailedContinuityInstruction = "Write detailed, thorough continuity prose without arbitrary compression or size caps, preserving exact file paths, symbol anchors, commit hashes, ticket stems, agent IDs, settled decisions with their rationale, active constraints, verification status (what was run and its results), open questions, and remaining work or next steps."

func compactionProseFieldList() string {
	fields := wscompact.ProseFields()
	keys := make([]string, len(fields))
	for i, f := range fields {
		keys[i] = f.Key
	}
	return strings.Join(keys, ", ")
}

func workerDetailedSummaryPhrase() string {
	return "summary (" + compactionProseFieldList() + ", and reread file paths; " + compactionDetailedContinuityClause + ")"
}
