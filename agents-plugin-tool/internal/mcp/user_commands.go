package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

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

func (s *Server) handleUserCommandTool(id json.RawMessage, name string, args map[string]any) response {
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
		if wantsJSON(args) {
			return toolJSONResponse(id, commands, nil)
		}
		if len(commands) == 0 {
			return toolTextResponse(id, "(no user commands registered)", nil)
		}
		var out strings.Builder
		for _, cmd := range commands {
			fmt.Fprintf(&out, "id: %s\nsource: %s\nlabel: %s\ncwd: %s\nline: %s\nprompt: %s\nrevision: %d\n\n", cmd.ID, cmd.Source, cmd.Label, cmd.Cwd, cmd.Line, cmd.Prompt, cmd.Revision)
		}
		return toolTextResponse(id, out.String(), nil)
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

func userCommandTools() []map[string]any {
	return generatedToolDefsByNames(listUserCommandsTool, "session.register_user_command", "session.unregister_user_command")
}
