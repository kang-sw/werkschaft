package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"strings"
)

// panelRecapAliasWarning is the deprecation line for an accepted wb:panel
// that spelled its title as the legacy recap attribute ("" otherwise). The
// write is never refused: recap fills the same stored field as title, and
// title wins when both are given.
func panelRecapAliasWarning(cmd command) string {
	if cmd.Tag != "wb:panel" {
		return ""
	}
	alias, ok := cmd.Attr("recap")
	if !ok {
		return ""
	}
	label := cmd.Label()
	if title, both := cmd.Attr("title"); both {
		if strings.TrimSpace(title) == strings.TrimSpace(alias) {
			return fmt.Sprintf("%s: recap= is a deprecated alias of title=; drop recap= and keep title=", label)
		}
		return fmt.Sprintf("%s: recap= is a deprecated alias of title= and was ignored because title= was also given; use title= only", label)
	}
	return fmt.Sprintf("%s: recap= is deprecated on wb:panel (accepted as stored); use title= instead", label)
}

// replyAboutWarningCap bounds the missing-about warnings one apply returns,
// as changedReplyWarnings bounds its own.
const replyAboutWarningCap = 16

// panelAliasWarningCap bounds the panel recap= deprecation warnings one apply
// returns.
const panelAliasWarningCap = 16

// entryNamesInputs reports whether a stamped Inputs payload lists at least one
// input. Raw [] marks an activation batch that delivered none, and absent
// Inputs an unstamped entry.
func entryNamesInputs(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var inputs []json.RawMessage
	return json.Unmarshal(raw, &inputs) == nil && len(inputs) > 0
}

// replyAboutWarning is the soft warning for a fresh wb:reply entry without an
// about, in a batch whose provenance names at least one input.
func replyAboutWarning(topic string, e Entry) string {
	if !e.IsReply() || strings.TrimSpace(e.About) != "" {
		return ""
	}
	return fmt.Sprintf("topic %s entry %s: wb:reply has no about (accepted as stored, do not resend). When answering a user comment or chat input, add a 1-line about=\"...\" summarizing the question", topic, e.ID)
}

// ReplyAboutWarnings lists the missing-about warnings for st's entries newer
// than floor (an entry sequence), after batch provenance has been stamped.
// Provenance is stamped on the batch's first fresh entry only, so it is judged
// per batch: when any fresh entry's Inputs names at least one input, every
// fresh about-less wb:reply warns. Each topic's entries are scanned newest
// first and stop at the first entry not newer than floor.
func ReplyAboutWarnings(st *State, floor int) []string {
	if st == nil {
		return nil
	}
	type candidate struct {
		topic string
		entry Entry
	}
	var cands []candidate
	hasInputs := false
	for _, t := range st.Topics {
		var fresh []candidate
		for i := len(t.Entries) - 1; i >= 0; i-- {
			e := t.Entries[i]
			if folderNumber(e.ID, "e") <= floor {
				break
			}
			if entryNamesInputs(e.Inputs) {
				hasInputs = true
			}
			if e.IsReply() && strings.TrimSpace(e.About) == "" {
				fresh = append(fresh, candidate{t.Name, e})
			}
		}
		for i := len(fresh) - 1; i >= 0; i-- {
			cands = append(cands, fresh[i])
		}
	}
	if !hasInputs {
		return nil
	}
	var out []string
	for _, c := range cands {
		if w := replyAboutWarning(c.topic, c.entry); w != "" {
			out = append(out, w)
			if len(out) == replyAboutWarningCap {
				break
			}
		}
	}
	return out
}
