package wssplash

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

const (
	// SubcommandName is the internal ws-mcp subcommand for the standalone splash helper.
	SubcommandName = "startup-splash"

	// EnvNoSplash disables the standalone startup splash when set to "1" or "true".
	EnvNoSplash = "WS_MCP_DAEMON_NO_SPLASH"

	// EnvStartProgress enables opt-in structured pre-HTTP startup progress streaming.
	EnvStartProgress = "WS_MCP_DAEMON_START_PROGRESS"

	// EnvDesktop indicates launch under the Werkschaft desktop shell.
	EnvDesktop = "WERKSCHAFT_DESKTOP"

	// DefaultGraceDelay suppresses the splash window on fast warm boots.
	DefaultGraceDelay = 250 * time.Millisecond

	// TotalStages is the number of canonical daemon startup stages.
	TotalStages = 7

	StageLock       = "lock"
	StageMetadata   = "metadata"
	StageSubsystems = "subsystems"
	StageAgents     = "agents"
	StageServer     = "server"
	StageIndex      = "index"
	StageReady      = "ready"
)

// Event represents a single startup progress milestone streamed over the splash pipe.
type Event struct {
	Stage string `json:"stage"`
	Seq   int    `json:"seq"`
	Total int    `json:"total"`
}

// EventForStage maps a canonical startup stage name to its numbered Event.
func EventForStage(stage string) (Event, bool) {
	switch stage {
	case StageLock:
		return Event{Stage: StageLock, Seq: 1, Total: TotalStages}, true
	case StageMetadata:
		return Event{Stage: StageMetadata, Seq: 2, Total: TotalStages}, true
	case StageSubsystems:
		return Event{Stage: StageSubsystems, Seq: 3, Total: TotalStages}, true
	case StageAgents:
		return Event{Stage: StageAgents, Seq: 4, Total: TotalStages}, true
	case StageServer:
		return Event{Stage: StageServer, Seq: 5, Total: TotalStages}, true
	case StageIndex:
		return Event{Stage: StageIndex, Seq: 6, Total: TotalStages}, true
	case StageReady:
		return Event{Stage: StageReady, Seq: 7, Total: TotalStages}, true
	default:
		return Event{}, false
	}
}

// LabelForStage returns the human-readable status label for a startup stage.
func LabelForStage(stage string) string {
	switch stage {
	case StageLock:
		return "Acquiring daemon lock"
	case StageMetadata:
		return "Loading workspace metadata"
	case StageSubsystems:
		return "Initializing subsystems"
	case StageAgents:
		return "Reattaching sessions"
	case StageServer:
		return "Starting dashboard server"
	case StageIndex:
		return "Refreshing session index"
	case StageReady:
		return "Ready"
	default:
		return "Starting Werkschaft…"
	}
}

// EncodeEvent writes ev as a single compact JSON line terminated by '\n'.
func EncodeEvent(w io.Writer, ev Event) error {
	if w == nil {
		return errors.New("wssplash: nil writer")
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}

// DecodeEvent parses a newline-delimited JSON event line, requiring a non-empty
// stage and filling canonical Seq/Total when the stage is known and missing/zero.
func DecodeEvent(line []byte) (Event, error) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return Event{}, errors.New("wssplash: empty event line")
	}
	var ev Event
	if err := json.Unmarshal(trimmed, &ev); err != nil {
		return Event{}, err
	}
	ev.Stage = strings.TrimSpace(ev.Stage)
	if ev.Stage == "" {
		return Event{}, errors.New("wssplash: missing stage")
	}
	if canonical, ok := EventForStage(ev.Stage); ok {
		if ev.Seq <= 0 {
			ev.Seq = canonical.Seq
		}
		if ev.Total <= 0 {
			ev.Total = canonical.Total
		}
	}
	return ev, nil
}
