package wscompact

import "strings"

// StreamWithMail projects caller-owned framing before and after the dialog in
// the same pass as dialog mail. Tool bodies are excluded from this projection.
// Every render owns its projection and record copy; shedding never changes the
// projected dialog. Stream projects dialog mail independently when no surrounding fields are supplied.
func (t *Transcript) StreamWithMail(retainPercent int, before, after string) (transcript, projectedBefore, projectedAfter string) {
	parts := []string{before}
	if t != nil {
		for _, r := range t.records {
			if r.Type == "dialog" {
				parts = append(parts, r.Text)
			}
		}
	}
	parts = append(parts, after)
	sep := "\n\x00transcript-mail\x00\n"
	joined := strings.Join(parts, "\n")
	for strings.Contains(joined, sep) {
		sep += "\x00"
	}
	// Keep the dialog wrapper for MailProjection's protected-text rules. It
	// recognizes renderer-owned mail/wake frames inside, never ordinary prose.
	payload := parts[0] + sep + "<dialog>\n" + strings.Join(parts[1:len(parts)-1], sep) + "\n</dialog>" + sep + parts[len(parts)-1]
	projected := new(MailProjection).Project(payload)
	fields := strings.Split(projected, sep)
	projectedBefore, projectedAfter = fields[0], fields[len(fields)-1]
	if t == nil {
		return "", projectedBefore, projectedAfter
	}
	dialog := fields[1 : len(fields)-1]
	dialog[0] = strings.TrimPrefix(dialog[0], "<dialog>\n")
	dialog[len(dialog)-1] = strings.TrimSuffix(dialog[len(dialog)-1], "\n</dialog>")
	copy := *t
	copy.records = append([]transcriptRecord(nil), t.records...)
	i := 0
	for n := range copy.records {
		if copy.records[n].Type == "dialog" {
			copy.records[n].Text = dialog[i]
			i++
		}
	}
	return copy.Stream(retainPercent), projectedBefore, projectedAfter
}
