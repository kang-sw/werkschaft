package wsagent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsfs"
)

var errOutsideWriteDenied = errors.New("the user denied this write outside the session's worktree")

// outsideWriteApprovalInput retains only the destination and size of the call,
// never file contents, in dashboard state or live permission event arguments.
func outsideWriteApprovalInput(call wsfs.FileCall, target string) ([]byte, string, error) {
	var args struct {
		Content string            `json:"content"`
		Edits   []json.RawMessage `json:"edits"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return nil, "", err
	}
	tool := "ws/" + call.Tool
	input := map[string]any{"file_path": target, "tool": tool}
	switch call.Tool {
	case "fs.write":
		input["bytes"] = len(args.Content)
	case "fs.edit":
		input["edits"] = len(args.Edits)
	default:
		return nil, "", fmt.Errorf("unsupported outside-write tool %q", call.Tool)
	}
	raw, err := json.Marshal(input)
	return raw, fmt.Sprintf("Allow %s to %s outside this session's worktree/write roots for this one call only?", tool, target), err
}

// daemonOwnedApproval classifies every prompt whose answer belongs to a waiting
// daemon call. Process approval sweeps must use this rather than execAnswers.
func (c *conv) daemonOwnedApproval(id string) bool {
	_, exec := c.execAnswers[id]
	_, outside := c.outsideWriteAnswers[id]
	_, grant := c.grantAnswers[id]
	return exec || outside || grant
}

func (c *conv) approveOutsideWrite(ctx context.Context, call wsfs.FileCall, target string) error {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	id := "fswrite-" + hex.EncodeToString(random[:])
	input, description, err := outsideWriteApprovalInput(call, target)
	if err != nil {
		return err
	}
	answer := make(chan execAnswer, 1)
	var refusal error
	if !c.do(func() {
		if c.closedMirror.Load() {
			refusal = endedError(c.record())
			return
		}
		if !c.record().topLevelInteractiveLead() {
			refusal = errors.New("outside-worktree writes require a top-level interactive hosted lead")
			return
		}
		if err := ctx.Err(); err != nil {
			refusal = err
			return
		}
		if c.outsideWriteAnswers == nil {
			c.outsideWriteAnswers = map[string]chan execAnswer{}
		}
		c.outsideWriteAnswers[id] = answer
		c.setStatus(func() {
			c.approvals = append(c.approvals, ApprovalRequest{
				ID: id, Tool: "ws/" + call.Tool, Input: input,
				Description: description, StartedAt: c.r.opts.Now().UnixMilli(),
			})
		})
		c.checkAction(false)
		c.showApprovals(false)
	}) {
		return endedError(c.record())
	}
	if refusal != nil {
		return refusal
	}
	settle := func(a execAnswer) error {
		if a.allow {
			return nil
		}
		if message := strings.TrimSpace(a.message); message != "" {
			return fmt.Errorf("%w: %s", errOutsideWriteDenied, message)
		}
		return errOutsideWriteDenied
	}
	select {
	case a := <-answer:
		return settle(a)
	case <-ctx.Done():
		c.do(func() { c.withdrawOutsideWriteApproval(id) })
		select {
		case a := <-answer:
			// The answer won the race with withdrawal.
			return settle(a)
		default:
		}
		return ctx.Err()
	case <-c.done:
		return endedError(c.record())
	}
}

// answerOutsideWriteApproval runs in the loop and never forwards to a process
// or persists Record.Answered: the single waiting file call owns this answer.
func (c *conv) answerOutsideWriteApproval(id string, allow bool, message string) bool {
	answer, ok := c.outsideWriteAnswers[id]
	if !ok {
		return false
	}
	delete(c.outsideWriteAnswers, id)
	c.dropApproval(id, false)
	answer <- execAnswer{allow: allow, message: message}
	return true
}

func (c *conv) withdrawOutsideWriteApproval(id string) {
	if _, ok := c.outsideWriteAnswers[id]; !ok {
		return
	}
	delete(c.outsideWriteAnswers, id)
	c.dropApproval(id, false)
}
