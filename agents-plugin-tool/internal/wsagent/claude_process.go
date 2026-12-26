// Claude process controls and stream input protocol.

package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

// claudeProtocol writes Claude Code's stream-json input lines.
type claudeProtocol struct{}

func (claudeProtocol) userLine(text string) any {
	return map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}}
}

func (claudeProtocol) requestLine(id string, request map[string]any) any {
	return map[string]any{"type": "control_request", "request_id": id, "request": request}
}

// claudeProcess adds Claude Code's control requests to a stream process.
type claudeProcess struct {
	*streamProcess
	// lead marks a lead conversation's process.
	lead bool
	// ephemeral marks an EphemeralPool slot that can reset via in-stream /clear.
	ephemeral   bool
	promptBytes int
}

func (p claudeProcess) injectedPromptBytes() int { return p.promptBytes }

func (p claudeProcess) processControls() processControls {
	c := processControls{Process: p, steer: p}
	// Only a lead changes its permission mode. A hosted worker still answers
	// can_use_tool on its own input: native-auto workers (and reattached held
	// ones) launch with --permission-prompt-tool stdio, and their prompts fold
	// to the root or are denied on the child (runner_approval_fold.go). Manual
	// dontAsk workers emit no prompt, so their answerer stays unused.
	// Ephemeral and web-research-only workers get neither control.
	if p.lead {
		c.approval, c.mode = p, p
	}
	if p.supportsMCPRecovery() {
		c.approval, c.mcp = p, p
	}
	if p.ephemeral {
		c.reset = p
	}
	return c
}

// supportsMCPRecovery excludes launches that deliberately have no MCP.
func (p claudeProcess) supportsMCPRecovery() bool {
	if p.ephemeral {
		return false
	}
	if p.streamProcess != nil {
		if m, ok := p.mapper.(*claudeMapper); ok && m.spec.WebResearchOnly {
			return false
		}
	}
	return true
}

// Reset clears conversation context in-stream via Claude's local /clear slash
// command (zero API round-trip) and drains its result boundary so the next
// turn reads a clean event stream. Must be called between turns.
func (p claudeProcess) Reset(ctx context.Context) error {
	if !p.ephemeral {
		return ErrUnsupported
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := p.Send("/clear"); err != nil {
		return err
	}
	for {
		select {
		case ev, ok := <-p.events:
			if !ok {
				return io.ErrClosedPipe
			}
			if ev.Fatal != nil {
				return ev.Fatal
			}
			if ev.TurnEnd {
				if ev.TurnError != "" {
					return errors.New(ev.TurnError)
				}
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (p claudeProcess) Interrupt() error {
	return p.request("interrupt", map[string]any{"subtype": "interrupt"})
}

// Steer writes text as a user message while a turn runs. Claude Code queues
// it and takes it up after the running tool call, inside the same turn:
// one result follows for both messages (seen on 2.1.322).
func (p claudeProcess) Steer(text string) error { return p.Send(text) }

// steerCompaction writes a fire-and-forget mid-turn compaction nudge as a
// stream-json user message line without waiting for UserTaken or touching
// user/mail steer queues. Safe under concurrent stdin writes (serialized by
// streamProcess.writeMu) and on closing/exited pipes.
func (p claudeProcess) steerCompaction(text string) (string, error) {
	if p.streamProcess == nil || p.child == nil {
		return "", io.ErrClosedPipe
	}
	select {
	case <-p.closing:
		return "", io.ErrClosedPipe
	case <-p.exited:
		return "", io.ErrClosedPipe
	default:
	}
	return "", p.writeLine(p.proto.userLine(text))
}

// SetModel uses Claude Code's set_model control, which applies from the
// next turn. A set_model that names no model returns to the default one:
// the model a launch with no --model runs, whatever this launch named
// (seen on 2.1.322).
func (p claudeProcess) SetModel(model string) error {
	req := map[string]any{"subtype": "set_model"}
	if model != "" {
		req["model"] = model
	}
	return p.request("set_model", req)
}

// SetEffort changes the effort with Claude Code's apply_flag_settings
// control (2.1.322 answers it with a bare success), which applies from the
// next turn. The control merges into the settings the launch's --settings
// gave, so a profile's process keeps those. A null level clears the
// override and so returns to the default; the harness then runs the
// model's own default level until its next launch, which reads the user's
// settings again.
func (p claudeProcess) SetEffort(effort string) error {
	var level any
	if effort != "" {
		level = effort
	}
	return p.request("apply_flag_settings", map[string]any{"subtype": "apply_flag_settings", "settings": map[string]any{"effortLevel": level}})
}

// SetPermissionMode changes a lead's permission mode with Claude Code's
// set_permission_mode control. The mode the harness then runs in comes back
// on its stream (a status line's permissionMode).
func (p claudeProcess) SetPermissionMode(mode string) error {
	if !p.lead || mode == "" {
		return ErrUnsupported
	}
	return p.request("set_permission_mode", map[string]any{"subtype": "set_permission_mode", "mode": mode})
}

// mcpReconnectTimeout bounds the wait for an mcp_reconnect's answer, which
// comes once the server has started again.
var mcpReconnectTimeout = time.Minute

// MCPStatus asks the harness for its MCP servers and their status
// (Claude Code's mcp_status control).
func (p claudeProcess) MCPStatus() ([]MCPServer, error) {
	if !p.supportsMCPRecovery() {
		return nil, ErrUnsupported
	}
	body, err := p.requestBody("mcp_status", map[string]any{"subtype": "mcp_status"}, controlTimeout)
	if err != nil {
		return nil, err
	}
	var d struct {
		MCPServers []MCPServer `json:"mcpServers"`
	}
	if len(body) > 0 && json.Unmarshal(body, &d) != nil {
		return nil, errors.New("unreadable mcp_status answer")
	}
	return d.MCPServers, nil
}

// ReconnectMCP reconnects one of the process's MCP servers in-stream (Claude
// Code's mcp_reconnect control, which answers once the server is back or
// failed again). The /mcp reconnect command is refused under print mode;
// the control is not.
func (p claudeProcess) ReconnectMCP(server string) error {
	if !p.supportsMCPRecovery() {
		return ErrUnsupported
	}
	_, err := p.requestBody("mcp_reconnect", map[string]any{"subtype": "mcp_reconnect", "serverName": server}, mcpReconnectTimeout)
	return err
}

// AnswerApproval answers a can_use_tool request on the child's input: allow
// hands the tool call's input back unchanged, deny carries the message the
// model reads.
func (p claudeProcess) AnswerApproval(req ApprovalRequest, allow bool, message string) error {
	return p.writeLine(claudeApprovalResponse(req, allow, message))
}

// claudeApprovalResponse is the control_response line that answers req.
func claudeApprovalResponse(req ApprovalRequest, allow bool, message string) any {
	answer := map[string]any{"behavior": "deny", "message": message}
	if allow {
		input := req.Input
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		answer = map[string]any{"behavior": "allow", "updatedInput": input}
	} else if strings.TrimSpace(message) == "" {
		answer["message"] = "The user denied this tool call."
	}
	return map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": req.ID, "response": answer}}
}

// claudeControlError is the control_response line that refuses the control
// request id with message.
func claudeControlError(id, message string) any {
	return map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": id, "error": message}}
}
