package wsagent

import (
	"strings"
	"unicode"
)

// measurePendingCompactionNote observes only the carryover rendered for this
// send. Rendering never acknowledges delivery: a retry replaces this sample.
func (c *conv) measurePendingCompactionNote(source, rendered string) {
	c.pendingCompactionBytes = 0
	if !strings.HasPrefix(source, compactionRestoreMarker) &&
		!strings.HasPrefix(source, "<ws-restore cause=\"compaction\"") {
		return
	}
	// The renderer trims the tail's outer whitespace. Try that exact static
	// span too; every subtraction still requires the text in this render,
	// so stale metadata cannot subtract absent launch instructions.
	static := c.compactNoteStatic
	for _, span := range []string{static, strings.TrimLeftFunc(static, unicode.IsSpace), strings.TrimRightFunc(static, unicode.IsSpace), strings.TrimSpace(static)} {
		if span != "" && strings.Contains(rendered, span) {
			rendered = strings.Replace(rendered, span, "", 1)
			break
		}
	}
	c.pendingCompactionBytes = int64(len(strings.TrimSpace(rendered)))
}

// acceptPendingCompactionNote promotes only accepted or durably committed
// input. Duplicate acceptance cannot replace a still-undelivered sample.
func (c *conv) acceptPendingCompactionNote() {
	if c.pendingCompactionBytes > 0 {
		c.deliveredCompactionBytes = c.pendingCompactionBytes
		if c.compactFloorCheck == compactionFloorAwaitDelivery {
			c.compactFloorCheck = compactionFloorAwaitUsage
		}
		c.pendingCompactionBytes = 0
	}
}
