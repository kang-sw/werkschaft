package wslockremote

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wslock"
)

const HoldContextEnv = "WS_LOCK_HOLD_CONTEXT"

type HoldEntry struct {
	Profile    string `json:"profile"`
	Host       string `json:"host"`
	RemoteRoot string `json:"remote_root"`
	Lane       string `json:"lane"`
	LeaseID    string `json:"lease_id"`
	// EffectiveLane is the pool lane the hold's worker reported on its held
	// state control (additive; absent from older entries, compare by Lane).
	EffectiveLane string `json:"effective_lane,omitempty"`
}

// ParseHoldContext fails closed: only an array of complete hold identities is valid.
func ParseHoldContext(raw string) ([]HoldEntry, error) {
	if raw == "" {
		return nil, nil
	}
	var entries []HoldEntry
	if err := json.Unmarshal([]byte(raw), &entries); err != nil || entries == nil {
		return nil, fmt.Errorf("invalid %s: expected a JSON array of hold entries", HoldContextEnv)
	}
	for i := range entries {
		e := &entries[i]
		if e.Profile == "" || e.Host == "" || e.RemoteRoot == "" || e.LeaseID == "" {
			return nil, fmt.Errorf("invalid %s: incomplete hold entry %d", HoldContextEnv, i)
		}
		lane, err := wslock.NormalizeLane(e.Lane)
		if err != nil {
			return nil, fmt.Errorf("invalid %s: %w", HoldContextEnv, err)
		}
		e.Lane = lane
		effective := e.EffectiveLane
		if effective == "" {
			effective = lane
		}
		e.EffectiveLane, err = wslock.NormalizeLane(effective)
		if err != nil {
			return nil, fmt.Errorf("invalid %s: %w", HoldContextEnv, err)
		}
	}
	return entries, nil
}

func AppendHoldContext(raw string, e HoldEntry) (string, error) {
	entries, err := ParseHoldContext(raw)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(append(entries, e))
	if err != nil {
		return "", err
	}
	if _, err = ParseHoldContext(string(data)); err != nil {
		return "", err
	}
	return string(data), nil
}

type HoldNestingError struct{ Entry HoldEntry }

func (e *HoldNestingError) Code() string { return "hold_nesting" }
func (e *HoldNestingError) Error() string {
	h := e.Entry
	return fmt.Sprintf("hold_nesting: active hold profile=%q host=%q remote_root=%q lane=%q lease_id=%q; run nested work unlocked inside the hold, or release the hold first", h.Profile, h.Host, h.RemoteRoot, h.Lane, h.LeaseID)
}

func CheckHoldNesting(entries []HoldEntry, host, remoteRoot, lane string) error {
	lane, err := wslock.NormalizeLane(lane)
	if err != nil {
		return err
	}
	for _, e := range entries {
		activeLane, err := wslock.NormalizeLane(e.Lane)
		if err != nil {
			return err
		}
		effectiveLane, err := holdEffectiveLane(e)
		if err != nil {
			return err
		}
		if e.Host == host && e.RemoteRoot == remoteRoot && (activeLane == lane || effectiveLane == lane) {
			e.Lane = activeLane
			return &HoldNestingError{Entry: e}
		}
	}
	return nil
}

// CheckEffectiveHoldNesting compares pool identities after resolution. The caller
// filters entries to the target host and remote root before sending them.
func CheckEffectiveHoldNesting(entries []HoldEntry, effectiveLane string) error {
	lane, err := wslock.NormalizeLane(effectiveLane)
	if err != nil {
		return err
	}
	for _, e := range entries {
		active, err := holdEffectiveLane(e)
		if err != nil {
			return err
		}
		if active == lane {
			return &HoldNestingError{Entry: e}
		}
	}
	return nil
}

func holdEffectiveLane(e HoldEntry) (string, error) {
	lane := e.EffectiveLane
	if lane == "" {
		lane = e.Lane
	}
	return wslock.NormalizeLane(lane)
}

func CheckHoldNestingEnv(environ []string, host, remoteRoot, lane string) error {
	raw := ""
	for _, v := range environ {
		k, value, _ := strings.Cut(v, "=")
		if strings.EqualFold(k, HoldContextEnv) {
			raw = value
		}
	}
	entries, err := ParseHoldContext(raw)
	if err != nil {
		return err
	}
	return CheckHoldNesting(entries, host, remoteRoot, lane)
}
