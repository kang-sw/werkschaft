package wsmailbox

import "time"

// PostSystemOnce uses the remote admission witness to make a system post
// replayable even after the recipient claims it. The caller owns the wake,
// and calls FinalizeRemote only after durably checkpointing delivery of its intent.
func (s Store) PostSystemOnce(key, replyID, label, content string, sentAt time.Time) error {
	_, err := s.AdmitRemote(key, replyID, Envelope{Label: label, Content: content, SentAt: sentAt.UTC().Format(time.RFC3339)})
	return err
}
