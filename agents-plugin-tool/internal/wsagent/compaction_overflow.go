package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// backendTurnError retains wire evidence without changing the human-facing error.
type backendTurnError struct {
	Code, Message     string
	RPCCode           int
	HasRPCCode        bool
	confirmedOverflow bool
	// Numeric-only token counts parsed from a confirmed Claude overflow.
	overflowActual, overflowLimit int
	Data                          json.RawMessage
}

func (e *backendTurnError) Error() string { return e.Message }

func overflowCode(code string) bool {
	switch strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(code)) {
	case "contextlengthexceeded", "contextwindowexceeded", "prompttoolong":
		return true
	}
	return false
}

// Inspect only code/type fields and externally tagged enum keys, never arbitrary
// message/data strings (which may contain quoted historical model output).
func overflowWireCode(raw json.RawMessage) bool {
	var code string
	if json.Unmarshal(raw, &code) == nil {
		return overflowCode(code)
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return false
	}
	for key, value := range obj {
		if overflowCode(key) {
			return true
		}
		if key == "code" || key == "type" {
			if json.Unmarshal(value, &code) == nil && overflowCode(code) {
				return true
			}
		}
	}
	return false
}

func isCompactionOverflow(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var classified interface{ ContextOverflow() bool }
	if errors.As(err, &classified) {
		return classified.ContextOverflow()
	}
	var coded interface{ ContextErrorCode() string }
	if errors.As(err, &coded) {
		return overflowCode(coded.ContextErrorCode())
	}

	return false
}

func ephemeralTurnError(ev Event) error {
	if ev.TurnErrorVal != nil {
		return ev.TurnErrorVal
	}
	if ev.TurnError != "" {
		return errors.New(ev.TurnError)
	}
	return errors.New(ev.ModelFailure)
}

// ContextOverflow is the typed-error seam used by the shared fold driver.
func (e *backendTurnError) ContextOverflow() bool {
	return e.confirmedOverflow || overflowCode(e.Code) || overflowWireCode(e.Data)
}

// overflowTokens reports the parsed token counts; ok only when actual > limit > 0.
func (e *backendTurnError) overflowTokens() (actual, limit int, ok bool) {
	if e.overflowActual > e.overflowLimit && e.overflowLimit > 0 {
		return e.overflowActual, e.overflowLimit, true
	}
	return 0, 0, false
}
