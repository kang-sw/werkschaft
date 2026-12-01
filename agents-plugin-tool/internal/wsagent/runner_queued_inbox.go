package wsagent

// QueuedInboxTexts reports input retained for a future harness send.
// It reads the runner's existing record; no recovery files are opened.
func (r *Runner) QueuedInboxTexts(replyID string) []string {
	rec, ok := r.RecordByReplyID(replyID)
	if !ok {
		return nil
	}
	var out []string
	for _, input := range rec.Queued {
		out = append(out, input.Text)
	}
	return out
}
