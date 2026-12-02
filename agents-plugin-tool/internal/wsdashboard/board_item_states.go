package wsdashboard

import (
	"encoding/json"
	"maps"
	"strconv"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// BoardItemState is presentation metadata, independent of mounted board nodes.
type BoardItemState struct {
	State  string `json:"state"`
	Class  string `json:"class"`
	Title  string `json:"title"`
	Answer string `json:"answer"`
}

// BoardItemStates uses only the already loaded board. No files or extra store
// reads are needed, even for closed topics beyond the rendered history cap.
func BoardItemStates(board *wswhiteboard.State) map[string]BoardItemState {
	states := map[string]BoardItemState{}
	if board != nil {
		for _, item := range board.Items {
			state := "settled"
			if item.Status == wswhiteboard.StatusOpen {
				state = "open"
			}
			answer := item.Answer
			if item.AnswerQuote != "" {
				if answer != "" {
					answer += " · "
				}
				answer += item.AnswerQuote
			}
			states[strconv.Itoa(item.ID)] = BoardItemState{state, item.Class, item.Title, answer}
		}
	}
	return states
}

type boardItemStream struct {
	initialized bool
	previous    map[string]BoardItemState
}

// delta is RAM-only. Each connection starts with a complete reset and then
// carries only changed IDs and tombstones; unchanged renders emit nothing.
func (s *boardItemStream) delta(next map[string]BoardItemState) []byte {
	changed := map[string]BoardItemState{}
	removed := []string{}
	for id, state := range next {
		if old, ok := s.previous[id]; !s.initialized || !ok || old != state {
			changed[id] = state
		}
	}
	for id := range s.previous {
		if _, ok := next[id]; !ok {
			removed = append(removed, id)
		}
	}
	if s.initialized && len(changed) == 0 && len(removed) == 0 {
		return nil
	}
	raw, _ := json.Marshal(struct {
		Reset   bool                      `json:"reset"`
		Items   map[string]BoardItemState `json:"items"`
		Removed []string                  `json:"removed"`
	}{!s.initialized, changed, removed})
	s.previous, s.initialized = maps.Clone(next), true
	return raw
}
