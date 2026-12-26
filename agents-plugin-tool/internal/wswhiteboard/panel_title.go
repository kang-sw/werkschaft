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

// replyAboutWarning is the soft warning for a fresh wb:reply entry that has
// no about although its batch provenance names at least one input. Raw []
// marks an activation batch that delivered no inputs, and absent Inputs an
// unstamped batch; neither warns.
func replyAboutWarning(topic string, e Entry) string {
	if !e.IsReply() || strings.TrimSpace(e.About) != "" || len(e.Inputs) == 0 {
		return ""
	}
	var inputs []json.RawMessage
	if json.Unmarshal(e.Inputs, &inputs) != nil || len(inputs) == 0 {
		return ""
	}
	return fmt.Sprintf("topic %s entry %s: wb:reply has no about (accepted as stored, do not resend). When answering a user comment or chat input, add a 1-line about=\"...\" summarizing the question", topic, e.ID)
}

// ReplyAboutWarnings lists the missing-about warnings for st's entries newer
// than floor (an entry sequence), after batch provenance has been stamped.
func ReplyAboutWarnings(st *State, floor int) []string {
	if st == nil {
		return nil
	}
	var out []string
	for _, t := range st.Topics {
		for _, e := range t.Entries {
			if folderNumber(e.ID, "e") <= floor {
				continue
			}
			if w := replyAboutWarning(t.Name, e); w != "" {
				out = append(out, w)
				if len(out) == replyAboutWarningCap {
					return out
				}
			}
		}
	}
	return out
}
