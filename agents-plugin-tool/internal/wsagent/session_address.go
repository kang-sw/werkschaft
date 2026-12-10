package wsagent

import (
	"bytes"
	"encoding/xml"
	"path/filepath"
	"strings"
)

// SessionAddress formats model-only identity without exposing the session key.
func SessionAddress(repo, dir, branch, replyID, label string) string {
	attr := func(key, value string) string {
		value = strings.TrimSpace(strings.ReplaceAll(value, "\"", ""))
		if value == "" {
			return ""
		}
		var out bytes.Buffer
		_ = xml.EscapeText(&out, []byte(value))
		return " " + key + "=\"" + out.String() + "\""
	}
	result := "<ws:session-address"
	if repo != "" {
		result += attr("repo", filepath.Base(repo)) + attr("branch", branch)
	} else if dir != "" {
		result += attr("dir", filepath.Base(dir))
	}
	if replyID != "" {
		result += attr("mailbox", "id:"+replyID)
	}
	return result + attr("label", label) + "/>"
}

// sessionAddressDirective is evaluated on normal turn and mail-steer admission.
// Identity changes ride the next turn or steer; they neither wake idle sessions
// nor synthesize an interrupt while a turn is running.
func (c *conv) sessionAddressDirective() string {
	if c.r == nil || c.r.opts.SessionAddressContext == nil {
		return ""
	}
	repo, branch, label := c.r.opts.SessionAddressContext(c.rec.ReplyID, c.rec.Root, c.rec.Label)
	address := SessionAddress(repo, c.rec.Root, branch, c.rec.ReplyID, label)
	c.compactionAmbient.pendingAddress = address
	if address == c.compactionAmbient.address {
		return ""
	}
	return address
}
