package mcp

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsrsrc"
	"github.com/kang-sw/devenv/internal/wswake"
)

// SupervisorAlertPoster is the daemon runner's Options.SupervisorAlert: it
// posts a worker supervisor alert to an external lead's reply-id queue as a
// system message and wakes the mailbox waits. It posts directly rather than
// through PostChildMail (Options.ChildMail). A failed post is logged to log.
func SupervisorAlertPoster(log io.Writer) func(wsagent.ParentRef, string) {
	return func(parent wsagent.ParentRef, text string) {
		if parent.Kind != wsagent.ParentLead || parent.ReplyID == "" {
			return
		}
		if err := (wsmailbox.Paths{}).Store().PostSystem(parent.ReplyID, wsmailbox.SystemLabel, text, time.Now()); err != nil {
			if log != nil {
				fmt.Fprintf(log, "supervisor: alert to %s: %v\n", parent.ReplyID, err)
			}
			return
		}
		wswake.Mailbox.Wake()
	}
}

// packagedSupervisorStages loads once the ws package's two supervisor stage
// roles.
var packagedSupervisorStages = sync.OnceValues(func() (wsagent.SupervisorStages, error) {
	root, err := wsrsrc.PackageResources("ws")
	if err != nil {
		return wsagent.SupervisorStages{}, err
	}
	return supervisorStagesFrom(root)
})

// PackagedSupervisorStages is the daemon's SupervisorWiring.Stages: the
// triage and alert roles of the ws package's resources.
func PackagedSupervisorStages() (wsagent.SupervisorStages, error) {
	return packagedSupervisorStages()
}

// supervisorStagesFrom reads both stage roles from a resource tree.
func supervisorStagesFrom(root fs.FS) (wsagent.SupervisorStages, error) {
	triage, err := supervisorStageFrom(root, wsagent.SupervisorTriageRole)
	if err != nil {
		return wsagent.SupervisorStages{}, err
	}
	alert, err := supervisorStageFrom(root, wsagent.SupervisorAlertRole)
	if err != nil {
		return wsagent.SupervisorStages{}, err
	}
	return wsagent.SupervisorStages{Triage: triage, Alert: alert}, nil
}

// supervisorStageFrom is one internal stage resource: its body is the
// system prompt and its one fenced json block the reply schema.
func supervisorStageFrom(root fs.FS, name string) (wsagent.SupervisorStage, error) {
	pb, err := wsrsrc.LoadFS(root, name, "", "", nil)
	if err != nil {
		return wsagent.SupervisorStage{}, err
	}
	if pb.Meta.Kind != wsrsrc.KindInternal {
		return wsagent.SupervisorStage{}, fmt.Errorf("supervisor resource %q is not kind %q", name, wsrsrc.KindInternal)
	}
	schema, err := fencedJSON(pb.Body)
	if err != nil {
		return wsagent.SupervisorStage{}, fmt.Errorf("supervisor resource %q: %w", name, err)
	}
	role := pb.Meta.TierRole
	if role == "" {
		role = name
	}
	return wsagent.SupervisorStage{Role: role, Size: pb.Meta.Tier, SystemPrompt: strings.TrimSpace(pb.Body), Schema: schema}, nil
}

// fencedJSON is the content of body's first ```json fence, checked to parse.
func fencedJSON(body string) (json.RawMessage, error) {
	const open = "```json"
	start := strings.Index(body, open)
	if start < 0 {
		return nil, fmt.Errorf("no %s block", open)
	}
	rest := body[start+len(open):]
	end := strings.Index(rest, "```")
	if end < 0 {
		return nil, fmt.Errorf("unterminated %s block", open)
	}
	raw := json.RawMessage(strings.TrimSpace(rest[:end]))
	if !json.Valid(raw) {
		return nil, fmt.Errorf("%s block is not valid JSON", open)
	}
	return raw, nil
}
