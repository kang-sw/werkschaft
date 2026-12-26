package mcp

import "slices"

// maxBoardInterruptionNudgeBytes keeps notice lines from pushing the
// interruption report past the runner's checkpoint limit.
const maxBoardInterruptionNudgeBytes = 16 << 10

// addLeadNudgesLocked keeps each distinct notice line once, however many
// writes of the execution raised it. The caller holds p.mu and has confirmed
// that the write which raised the lines committed.
func (p *boardExecution) addLeadNudgesLocked(lines []string) {
	for _, line := range lines {
		if !slices.Contains(p.leadNudges, line) {
			p.leadNudges = append(p.leadNudges, line)
		}
	}
}

// interruptionNudgesLocked is the leading notice lines that fit the
// checkpoint budget. The caller holds p.mu.
func (p *boardExecution) interruptionNudgesLocked() []string {
	size := 0
	for i, line := range p.leadNudges {
		if size += len(line); size > maxBoardInterruptionNudgeBytes {
			return slices.Clone(p.leadNudges[:i])
		}
	}
	return slices.Clone(p.leadNudges)
}
