package wsagent

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// SquadChange supplies the optional previous leader for a change notice.
type SquadChange struct{ PrevID, PrevLabel string }

func squadRole(v wsdashboard.SquadView, recipient string) string {
	if v.LeaderID == recipient {
		return "leader"
	}
	return "member"
}

func squadXML(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func squadField(s string) string {
	return squadXML(strings.NewReplacer("<", "‹", ">", "›").Replace(strings.Join(strings.Fields(s), " ")))
}

// RenderSquadBlock is pure: delivery state and projection reads belong to its caller.
func RenderSquadBlock(v wsdashboard.SquadView, recipient, namespace string, change *SquadChange) string {
	attr := func(k, s string) string {
		s = strings.TrimSpace(strings.ReplaceAll(s, "\"", ""))
		return " " + k + "=\"" + squadXML(s) + "\""
	}
	role := squadRole(v, recipient)
	out := "<ws:squad" + attr("worktree", v.Worktree) + attr("role", role)
	if role == "member" {
		out += attr("leader", "id:"+v.LeaderID) + attr("leader-label", v.LeaderLabel)
	}
	if change != nil {
		out += attr("event", "changed")
		if change.PrevID != "" {
			out += attr("previous-leader", "id:"+change.PrevID)
		}
	}
	for _, a := range v.Attrs {
		out += attr(a.Name, a.Value)
	}
	out += ">\n"
	if change != nil {
		out += "Squad Leader changed"
		if change.PrevID != "" {
			out += " (previous: `" + squadField(change.PrevLabel) + "` / `id:" + squadField(change.PrevID) + "`)"
		}
		out += ".\n"
	}
	ns := squadField(namespace)
	id, label := squadField(v.LeaderID), squadField(v.LeaderLabel)
	if role == "leader" {
		out += "You are the Squad Leader for this worktree (top active lead session).\n"
		out += "You own worktree-wide actions (root branch/hotfix changes, shared coordination). Coordinate with peer leads in this worktree via " + ns + "/mailbox.send (" + ns + "/mailbox.workspace_peers) when multiple leads are active; leadership transfers automatically to the next top active lead if you close or hide."
	} else {
		out += "Squad Leader for this worktree: `" + label + "` (`id:" + id + "`).\n"
		out += "Leave worktree-wide actions (root branch/hotfix switching, shared repo coordination) to the Squad Leader; coordinate or request them as a peer lead via " + ns + "/mailbox.send(to: \"id:" + id + "\"), or work in your own pooled worktree (" + ns + "/worktree.acquire)."
	}
	for _, line := range v.Addendum {
		out += "\n" + squadField(line)
	}
	return out + "\n</ws:squad>"
}

// squadDigest deliberately excludes the event and previous leader. Length-framed
// JSON preserves extension order and distinguishes every field without ambiguity.
func squadDigest(v wsdashboard.SquadView, recipient string) string {
	data, _ := json.Marshal(struct {
		WorktreeKey, Role, LeaderID, LeaderLabel string
		Attrs                                    []wsdashboard.SquadAttr
		Addendum                                 []string
	}{v.WorktreeKey, squadRole(v, recipient), v.LeaderID, v.LeaderLabel, v.Attrs, v.Addendum})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

type squadDelivery struct{ digest, worktreeKey, leaderID, leaderLabel string }

func (c *conv) squadBlock() string {
	s := &c.compactionAmbient
	s.pendingSquad = squadDelivery{}
	// A runner-less conversation has no projection source, the same as
	// sessionAddress (session_address.go).
	if c.r == nil || !c.rec.Lead || c.rec.CompanionRole != "" || c.r.opts.SquadContext == nil {
		return ""
	}
	c.mu.Lock()
	rec, proj := c.rec, c.workflowMode
	c.mu.Unlock()
	if activeWorkflowMode(rec, proj) == wsflowmode.ModeVanilla {
		return ""
	}
	v, ok := c.r.opts.SquadContext(rec.ReplyID)
	if !ok {
		return ""
	}
	next := squadDelivery{squadDigest(v, rec.ReplyID), v.WorktreeKey, v.LeaderID, v.LeaderLabel}
	if next.digest == s.squad.digest {
		return ""
	}
	var change *SquadChange
	if s.squad.digest != "" && s.squad.worktreeKey == next.worktreeKey && s.squad.leaderID != next.leaderID {
		change = &SquadChange{s.squad.leaderID, s.squad.leaderLabel}
	}
	s.pendingSquad = next
	return RenderSquadBlock(v, rec.ReplyID, ReservedMCPServer, change)
}
