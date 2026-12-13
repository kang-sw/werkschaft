package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsusercmd"
)

// The user commands are bash lines an open hosted lead registers so the user
// can run them with a click in that lead's dashboard chat. The registry and
// the runner's authority live in the daemon (UserCommandHost); this file is the
// registration, listing, and withdrawal tools.
// Their owner is always the connection's trusted conversation binding
// (Server.conversation), never a supplied session_key or reply ID.

const (
	listUserCommandsTool      = "session.list_user_commands"
	registerUserCommandTool   = "session.register_user_command"
	unregisterUserCommandTool = "session.unregister_user_command"
)

func userCommandTool(name string) bool {
	return name == listUserCommandsTool || name == registerUserCommandTool || name == unregisterUserCommandTool
}

// UserCommandHost is the daemon's user commands as the tools see them, bound by
// the command layer (ServerOptions.UserCommands). Every method names the hosted
// conversation the connection's trusted binding resolved.
type UserCommandHost interface {
	// Commands reads the merged cards in the conversation's current worktree.
	Commands(conversation string) ([]wsusercmd.Command, error)
	// Lead refuses a conversation that is not an open hosted lead.
	Lead(conversation string) error
	// Register adds or replaces a command of the lead's bound worktree.
	Register(conversation string, in wsusercmd.Input) (wsusercmd.Command, wsusercmd.Outcome, error)
	// Unregister withdraws one; wsusercmd.ErrUnknown when there is none.
	Unregister(conversation, id string) error
}

// Distinct refusals of the user command tools, each raised before anything is
// written.
var (
	errUserCommandNotHosted   = errors.New("user commands belong to a session the dashboard hosts, and this connection is not one (its own session token names the session a command is registered for; a supplied session_key never does)")
	errUserCommandUnavailable = errors.New("user commands are unavailable: the daemon has not opened their store (it is still starting, or it could not open it)")
	errUserCommandLeadOnly    = errors.New("user commands are available to an open hosted lead session only")
)

// userCommandHost is the daemon's user commands, nil where there are none.
func (s *Server) userCommandHost() UserCommandHost {
	if s.userCommands == nil {
		return nil
	}
	return s.userCommands()
}

// userCommandsListed reports whether this connection is an authenticated open
// hosted lead (its trusted binding names the conversation and the runner says
// it is an open lead): only then are the tools advertised. The daemon's render
// of a hosted lead's manual lists them as that lead's connection will.
func (s *Server) userCommandsListed() bool {
	if s.connectionDescriptor().leadRender {
		// A daemon-side render for a hosted lead (RenderLeadManual) has no
		// connection to authenticate: it lists what the lead's own connection will.
		return true
	}
	if s.conversation == "" {
		return false
	}
	// Discovery is the one lookup that may wait for a starting daemon; a
	// registration or withdrawal never waits and refuses until the store is open.
	lookup := s.userCommandsDiscovery
	if lookup == nil {
		lookup = s.userCommands
	}
	if lookup == nil {
		return false
	}
	host := lookup()
	return host != nil && host.Lead(s.conversation) == nil
}

func (s *Server) handleUserCommandTool(ctx context.Context, id json.RawMessage, name string, args map[string]any) response {
	if s.conversation == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, errUserCommandNotHosted))
	}
	host := s.userCommandHost()
	if host == nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, errUserCommandUnavailable))
	}
	if err := host.Lead(s.conversation); err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w (%v)", name, errUserCommandLeadOnly, err))
	}
	if name == listUserCommandsTool {
		commands, err := host.Commands(s.conversation)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
		}
		if commands == nil {
			commands = []wsusercmd.Command{}
		}
		if budget, inDo := wsdo.CallBudgetFrom(ctx); inDo {
			return userCommandsInDo(id, name, budget, commands, wantsJSON(args))
		}
		if wantsJSON(args) {
			return toolJSONResponse(id, boundedUserCommands(commands), nil)
		}
		if len(commands) == 0 {
			return toolTextResponse(id, "(no user commands registered)", nil)
		}
		text := formatUserCommands(commands)
		encoded, _ := json.Marshal(text)
		if len(encoded) > userCommandsJSONBudget {
			notice := fmt.Sprintf(`
[truncated: %d total commands]`, len(commands))
			runes := []rune(text)
			lo, hi := 0, len(runes)
			for lo < hi {
				mid := lo + (hi-lo+1)/2
				encoded, _ = json.Marshal(string(runes[:mid]) + notice)
				if len(encoded) <= userCommandsJSONBudget {
					lo = mid
				} else {
					hi = mid - 1
				}
			}
			text = string(runes[:lo]) + notice
		}
		return toolTextResponse(id, text, nil)
	}
	text := func(key string) (string, error) {
		raw, present := args[key]
		if !present || raw == nil {
			return "", nil
		}
		v, ok := raw.(string)
		if !ok {
			return "", fmt.Errorf("%s: %s must be a string", name, key)
		}
		return v, nil
	}
	commandID, err := text("id")
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	commandID = strings.TrimSpace(commandID)
	if name == unregisterUserCommandTool {
		if err := host.Unregister(s.conversation, commandID); err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
		}
		if wantsJSON(args) {
			return toolJSONResponse(id, map[string]any{"id": commandID, "status": "unregistered"}, nil)
		}
		return toolTextResponse(id, fmt.Sprintf("id: %s\nstatus: unregistered\n", commandID), nil)
	}
	in := wsusercmd.Input{ID: commandID}
	for key, dst := range map[string]*string{
		"label":       &in.Label,
		"description": &in.Description,
		"command":     &in.Line,
		"prompt":      &in.Prompt,
		"cwd":         &in.Cwd,
	} {
		if *dst, err = text(key); err != nil {
			return toolTextResponse(id, "", err)
		}
	}
	cmd, outcome, err := host.Register(s.conversation, in)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, map[string]any{"id": cmd.ID, "revision": cmd.Revision, "status": outcome.String()}, nil)
	}
	return toolTextResponse(id, fmt.Sprintf("id: %s\nrevision: %d\nstatus: %s\n", cmd.ID, cmd.Revision, outcome), nil)
}

func formatUserCommands(commands []wsusercmd.Command) string {
	var out strings.Builder
	for _, cmd := range commands {
		fmt.Fprintf(&out, "id: %s\nsource: %s\nlabel: %s\ncwd: %s\nline: %s\nprompt: %s\nrevision: %d\n\n", cmd.ID, cmd.Source, cmd.Label, cmd.Cwd, cmd.Line, cmd.Prompt, cmd.Revision)
	}
	return out.String()
}

// userCommandsInDo serves the command list to a ws/do script: the plain JSON
// array (never the truncated envelope) or the untruncated text, up to the
// CallBudget ceiling; above it the call fails closed. The list has no
// narrowing arguments.
func userCommandsInDo(id json.RawMessage, name string, budget wsdo.CallBudget, commands []wsusercmd.Command, asJSON bool) response {
	var text string
	switch {
	case asJSON:
		raw, err := json.Marshal(commands)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		text = string(raw) + "\n"
	case len(commands) == 0:
		text = "(no user commands registered)"
	default:
		text = formatUserCommands(commands)
	}
	if !budget.Fits(len(text)) {
		return toolTextResponse(id, "", budget.Exceeded(name, len(text), ""))
	}
	return toolTextResponse(id, text, nil)
}

func userCommandTools() []map[string]any {
	return generatedToolDefsByNames(listUserCommandsTool, registerUserCommandTool, unregisterUserCommandTool)
}

// Reserve headroom below ws/do's 49152-byte return cap for transport formatting.
// Measure encoded bytes: escaping can make a single legal card exceed the cap.
const userCommandsJSONBudget = 32768

type truncatedUserCommands struct {
	Commands      []wsusercmd.Command `json:"commands"`
	Truncated     bool                `json:"truncated"`
	TotalCount    int                 `json:"total_count"`
	ReturnedCount int                 `json:"returned_count"`
}

func boundedUserCommands(commands []wsusercmd.Command) any {
	size := func(v any) int {
		b, _ := json.Marshal(v) // Commands contain only JSON-native fields.
		return len(b)
	}
	if size(commands) <= userCommandsJSONBudget {
		return commands
	}
	result := truncatedUserCommands{Commands: []wsusercmd.Command{}, Truncated: true, TotalCount: len(commands)}
	for _, command := range commands {
		result.Commands = append(result.Commands, command)
		result.ReturnedCount++
		if size(result) <= userCommandsJSONBudget {
			continue
		}
		result.Commands = result.Commands[:len(result.Commands)-1]
		result.ReturnedCount--
		if result.ReturnedCount == 0 {
			// Clip the first command preview on rune boundaries. Other oversized
			// fields may still preclude a card; the empty envelope remains bounded.
			runes := []rune(command.Line)
			lo, hi := 0, len(runes)
			for lo < hi {
				mid := lo + (hi-lo+1)/2
				command.Line = string(runes[:mid])
				probe := truncatedUserCommands{Commands: []wsusercmd.Command{command}, Truncated: true, TotalCount: len(commands), ReturnedCount: 1}
				if size(probe) <= userCommandsJSONBudget {
					lo = mid
				} else {
					hi = mid - 1
				}
			}
			command.Line = string(runes[:lo])
			result.Commands = append(result.Commands, command)
			result.ReturnedCount = 1
			if size(result) > userCommandsJSONBudget {
				result.Commands = result.Commands[:0]
				result.ReturnedCount = 0
			}
		}
		break
	}
	return result
}
