package wsagent

import "github.com/kang-sw/devenv/internal/wscompact"

// foldInputBytes saturates one byte beyond the limit. Check each term before
// adding it so even an invalid caller-supplied overhead cannot wrap.
func foldInputBytes(parts ...int) int {
	total := 0
	for _, n := range parts {
		if n < 0 || n > wscompact.MaxFoldInputBytes-total {
			return wscompact.MaxFoldInputBytes + 1
		}
		total += n
	}
	return total
}

func (in summaryFoldInput) fixedBytes(overhead int) (plain, final int) {
	return in.snapshotBytes(in.intermediateSnapshot(), "", overhead), in.snapshotBytes(in.Snapshot, in.Hint, overhead)
}

// Measure a constant-size copy with the real encoder and framing. A one-byte
// placeholder preserves omitempty. Only the escaped contents beyond that byte
// need counting, and neither the prior nor the held mail is copied or changed.
func (in summaryFoldInput) snapshotBytes(s summarySnapshotFields, hint string, overhead int) int {
	extra := foldInputBytes(overhead, len(summaryRepairSuffix), len(in.Seed), len(foldWindowClose))
	text := func(s string) string {
		if s == "" || extra > wscompact.MaxFoldInputBytes {
			return ""
		}
		extra = foldInputBytes(extra, wscompact.SummaryTextBytes(s)-1)
		return "x"
	}
	switch task := s.Task.(type) {
	case nil:
	case string:
		s.Task = text(task)
	case werkSummaryTask:
		s.Task = werkSummaryTask{Ticket: text(task.Ticket), Phase: text(task.Phase), Playbook: text(task.Playbook)}
	default:
		return wscompact.MaxFoldInputBytes + 1
	}
	s.State = text(s.State)
	if s.HeldMail != nil {
		held := text(*s.HeldMail)
		s.HeldMail = &held
	}
	if p := s.PriorSummary; p != nil {
		s.PriorSummary = &wscompact.SummarySnapshot{
			UserPreferences:     text(p.UserPreferences),
			WorkingPractices:    text(p.WorkingPractices),
			UnrecordedDecisions: text(p.UnrecordedDecisions),
			CurrentWork:         text(p.CurrentWork),
			NextStep:            text(p.NextStep),
			MoodRapport:         text(p.MoodRapport),
			ResidualDetails:     text(p.ResidualDetails),
		}
		if len(p.Reread) > 0 {
			s.PriorSummary.Reread = []string{""}
			for i, path := range p.Reread {
				if extra > wscompact.MaxFoldInputBytes {
					break
				}
				if i > 0 {
					extra = foldInputBytes(extra, len(`,""`))
				}
				extra = foldInputBytes(extra, wscompact.SummaryTextBytes(path))
			}
		}
	}
	if hint != "" {
		// The pre-framed hint is raw. Its presence also changes the closing anchor.
		extra = foldInputBytes(extra, len(hint)-1)
		hint = "x"
	}
	return foldInputBytes(extra, len(wscompact.SummaryInput(s, hint, "")))
}

// A seed drops after the first window and the prior can shrink on any merge.
// State, the latest instruction and the hint must still fit in full.
func (in summaryFoldInput) minimumFinalBytes(overhead int) int {
	in.Seed, in.Snapshot.PriorSummary = "", nil
	return in.snapshotBytes(in.Snapshot, in.Hint, overhead)
}

// A cold probe may dispatch the system prompt. Reject impossible fixed input first.
func (in summaryFoldInput) canFit(overhead int) bool {
	plain, final := in.fixedBytes(overhead)
	limit := wscompact.MaxFoldInputBytes - len(foldWindowOpen(1, 1, true))
	if final < limit || final == limit && in.Delta.Len() == 0 {
		return true
	}
	if in.Delta.Len() < 2 || plain+len(foldWindowOpen(1, 2, false)) >= wscompact.MaxFoldInputBytes ||
		(in.Seed == "" && in.Snapshot.PriorSummary == nil) {
		return false
	}
	return in.minimumFinalBytes(overhead) < limit
}
