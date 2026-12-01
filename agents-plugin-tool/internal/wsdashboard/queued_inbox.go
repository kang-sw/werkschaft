package wsdashboard

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// queuedInboxTexts is an in-process view of input drained before a send.
// Recovery continues to use the runner's unchanged Queued record.
func queuedInboxTexts(host AgentHost, id string) []string {
	if h, ok := host.(interface{ QueuedInboxTexts(string) []string }); ok {
		return h.QueuedInboxTexts(id)
	}
	return nil
}

func queuedInboxMarks(drained, held []wsinbox.Record, queued []string) ([]wsinbox.Record, []wsinbox.Record) {
	if len(queued) == 0 {
		return drained, held
	}
	delivered := make([]wsinbox.Record, 0, len(drained))
	waiting := append([]wsinbox.Record(nil), held...)
	for _, record := range drained {
		pending := false
		for _, text := range queued {
			if text != "" && strings.TrimSpace(record.Entry.Text()) == strings.TrimSpace(text) {
				pending = true
				break
			}
		}
		if pending {
			waiting = append(waiting, record)
		} else {
			delivered = append(delivered, record)
		}
	}
	return delivered, waiting
}
