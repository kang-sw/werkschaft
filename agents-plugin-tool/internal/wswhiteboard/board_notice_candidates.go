package wswhiteboard

import (
	"fmt"
	"slices"
	"strings"
)

// notifyCandidateLocked uses the already-loaded history summaries. No open
// waiting or implementing topic means neither lead notices nor unblocked
// notices can be due. Missing summaries remain unknown and take the full path.
func (b *BoardDB) notifyCandidateLocked() bool {
	if b.state == nil {
		return false
	}
	if b.display == nil {
		return true
	}
	for name := range b.topicDirs {
		if b.state.topicClosed(name) {
			continue
		}
		summary := b.display.Topics[name]
		if summary == nil || eligibleState(summary.Facts.State) {
			return true
		}
	}
	return false
}

// NotifyTicketStems returns the distinct ticket dependencies notification
// planning may resolve. It uses persisted display facts without loading entry
// history, so callers can resolve tickets outside board and admission locks.
// Callers must verify the board instance and revision before using the results.
func (b *BoardDB) NotifyTicketStems() ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, fmt.Errorf("whiteboard board DB is closed")
	}
	if b.state == nil {
		return nil, nil
	}
	if b.display == nil {
		if err := b.ensureFullLocked(); err != nil {
			return nil, err
		}
		b.display = b.buildBoardDisplayLocked(b.state, nil, nil)
	}
	seen := map[string]bool{}
	for name, summary := range b.display.Topics {
		if b.state.topicClosed(name) || summary.Facts.State.State == nil || summary.Facts.State.State.Value != StateWaiting {
			continue
		}
		for _, token := range summary.Facts.Waiting.Targets {
			if stem, ok := strings.CutPrefix(token, "ticket:"); ok {
				seen[stem] = true
			}
		}
	}
	var stems []string
	for stem := range seen {
		stems = append(stems, stem)
	}
	slices.Sort(stems)
	return stems, nil
}
