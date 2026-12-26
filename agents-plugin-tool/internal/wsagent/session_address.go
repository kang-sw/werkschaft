package wsagent

import (
	"bytes"
	"encoding/xml"
	"path/filepath"
	"slices"
	"strings"
)

// sessionAddressParentNote tells the two addresses of a child's element apart,
// so a child never mails a report to itself.
const sessionAddressParentNote = "mailbox is your own address; parent is your parent, send reports there"

// SessionAddress formats model-only identity without exposing the session key.
// parentReplyID is "" for a session that is given no parent to report to.
func SessionAddress(repo, dir, branch, replyID, parentReplyID, label string) string {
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
	if parentReplyID != "" {
		result += attr("parent", "id:"+parentReplyID) + attr("note", sessionAddressParentNote)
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
	// The same gate as the instructions' parent line (composeInstructions):
	// that line is sent once, while this element returns after a compaction
	// or a restore. workerAllowedTools is the launch's filtered ws tool list.
	parent := ""
	if c.rec.Parent != nil && slices.Contains(c.workerAllowedTools, "mailbox.send") {
		parent = c.rec.Parent.ReplyID
	}
	address := SessionAddress(repo, c.rec.Root, branch, c.rec.ReplyID, parent, label)
	c.compactionAmbient.pendingAddress = address
	if address == c.compactionAmbient.address {
		return ""
	}
	return address
}
