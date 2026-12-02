package wsdashboard

import (
	"strings"
	"testing"
)

// The snapshot sheds open items and whole topics at its size ceiling and counts
// them in omitted_items and omitted_topics; the auditor prompt must name both
// so it never reads a missing item or topic as proof of absence.
func TestBoardAuditSystemDocumentsCeilingShedding(t *testing.T) {
	for _, field := range []string{"omitted_logs", "omitted_answered", "omitted_items", "omitted_topics"} {
		if !strings.Contains(boardAuditSystem, field) {
			t.Errorf("boardAuditSystem does not document %s", field)
		}
	}
}
