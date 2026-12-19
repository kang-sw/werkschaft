package mcp

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Input stamps are display provenance on immutable entries, not a cursor or
// another store. The folder transaction already serializes this read/append.
type boardInputStamp = wsagent.BoardInputStamp

// boardInputSnapshot retains only bounded display evidence. The floor
// includes the names of unreadable deliveries, just as for direct updates.
// unavailable lists request-bound deliveries whose read failed at capture;
// it stays empty on direct-update snapshots, which never retain literal
// text or pay to render it.
type boardInputSnapshot struct {
	floor       string
	inputs      []boardInputStamp
	unavailable []string
}

// Real hosted leads publish the exact deliveries for the turn and steers.
// A private host without a resident lead can only offer the retained inbox
// at dispatch. Never query the inbox from an executor apply.
func (s *Server) captureBoardInputs(p *boardExecution) {
	var deliveries []*wsagent.BoardSidecarDelivery
	var resident bool
	if host, ok := s.agents.(interface {
		BoardSidecarDeliveries(string) ([]*wsagent.BoardSidecarDelivery, *wsagent.BoardSidecarWarning, bool)
	}); ok {
		deliveries, p.warning, resident = host.BoardSidecarDeliveries(p.boardKey)
	}
	dir, err := s.sessionInboxDir(p.boardKey)
	if err != nil {
		return
	}
	if resident {
		p.inputs = readResidentBoardInputs(deliveries, func(name string) (wsinbox.Record, error) {
			return wsinbox.ReadDrained(dir, name)
		})
		return
	}
	names, err := wsinbox.DrainedNames(dir)
	if err != nil || len(names) == 0 {
		return
	}
	p.inputs = readBoardInputsLiteral(dir, names[max(0, len(names)-wsinbox.DrainedCap):], true, nil, "")
}

func readResidentBoardInputs(deliveries []*wsagent.BoardSidecarDelivery, read func(string) (wsinbox.Record, error)) *boardInputSnapshot {
	snapshot := &boardInputSnapshot{}
	sort.Slice(deliveries, func(i, j int) bool { return deliveries[i].ID() < deliveries[j].ID() })
	for _, delivery := range deliveries {
		id := delivery.ID()
		name, ok := wsinbox.NameForID(id)
		if !ok {
			continue
		}
		snapshot.floor = id
		input, err := delivery.Stamp(func() (boardInputStamp, error) {
			r, err := read(name)
			if err != nil {
				return boardInputStamp{}, err
			}
			return boardInputForEntryLiteral(id, r.Entry), nil
		})
		if err != nil {
			snapshot.unavailable = append(snapshot.unavailable, id)
			continue
		}
		if input.InboxID != "" {
			snapshot.inputs = append(snapshot.inputs, input)
		}
	}
	return snapshot
}

// readBoardInputs is the direct-update read: stamps only, with no literal
// text retention and no unavailable bookkeeping. Executor dispatch capture
// uses readBoardInputsLiteral instead; both share the same single read per
// delivery and never refill from a later drain.
func readBoardInputs(dir string, names []string, active bool, used map[string]bool, floor string) *boardInputSnapshot {
	return readBoardInputsMode(dir, names, active, used, floor, false)
}

func readBoardInputsLiteral(dir string, names []string, active bool, used map[string]bool, floor string) *boardInputSnapshot {
	return readBoardInputsMode(dir, names, active, used, floor, true)
}

func readBoardInputsMode(dir string, names []string, active bool, used map[string]bool, floor string, literal bool) *boardInputSnapshot {
	snapshot := &boardInputSnapshot{floor: floor}
	for _, name := range names {
		id := (wsinbox.Record{Name: name}).ID()
		snapshot.floor = max(snapshot.floor, id)
		if !active || id <= floor || used[id] {
			continue
		}
		r, err := wsinbox.ReadDrained(dir, name)
		if err != nil {
			if literal {
				snapshot.unavailable = append(snapshot.unavailable, id)
			}
			continue
		}
		var input boardInputStamp
		if literal {
			input = boardInputForEntryLiteral(id, r.Entry)
		} else {
			input = boardInputForEntry(id, r.Entry)
		}
		if input.InboxID != "" {
			snapshot.inputs = append(snapshot.inputs, input)
		}
	}
	return snapshot
}

func boardInputForEntry(id string, e wsinbox.Entry) boardInputStamp {
	if wsdashboard.IsAnswerCheckNudge(e) || e.Command != nil || e.Interrupt || e.Cron != nil || e.EventID != "" {
		return boardInputStamp{}
	}
	input := boardInputStamp{InboxID: id, SentAt: e.SentAt, Excerpt: e.Excerpt()}
	for _, chip := range e.Chips {
		input.ChipIDs = append(input.ChipIDs, chip.ID)
		var at int64
		if chip.Answer != "" || strings.TrimSpace(chip.Note) != "" {
			at = chip.SentAt
		}
		input.ChipTimes = append(input.ChipTimes, at)
	}
	return input
}

// stampBoardInputs stamps st's entries newer than before from the inbox,
// detaching each touched topic's entries first. BoardDB-backed updates use
// stampFreshBoardInputs instead.
func (s *Server) stampBoardInputs(key string, st *wswhiteboard.State, before int) {
	s.stampInitialInputs(key, nil, st, before)
}

func (s *Server) stampInitialInputs(key string, update *boardIntentUpdate, st *wswhiteboard.State, before int) {
	var fresh []*wswhiteboard.Entry
	used := map[string]bool{}
	active, floor := false, ""
	for ti := range st.Topics {
		copied := false
		for ei := range st.Topics[ti].Entries {
			e := &st.Topics[ti].Entries[ei]
			n, _ := strconv.Atoi(strings.TrimPrefix(e.ID, "e"))
			if n > before {
				if !copied {
					st.Topics[ti].MutableEntries()
					copied = true
					e = &st.Topics[ti].Entries[ei]
				}
				fresh = append(fresh, e)
				continue
			}
			if e.Inputs != nil {
				active = true
				markUsedInputs(used, e.Inputs)
			}
			if e.InputsFloor > floor {
				floor = e.InputsFloor
			}
		}
	}
	sort.Slice(fresh, func(i, j int) bool {
		a, _ := strconv.Atoi(fresh[i].ID[1:])
		b, _ := strconv.Atoi(fresh[j].ID[1:])
		return a < b
	})
	s.stampInputs(key, update, st.Seq, active, used, floor, fresh)
}

// stampFreshBoardInputs is stampBoardInputs for wswhiteboard.BoardDB.Apply's
// afterApply hook: fresh is already detached and in entry-ID order, and ctx
// carries the prior entries' evidence.
func (s *Server) stampFreshBoardInputs(key string, update *boardIntentUpdate, ctx wswhiteboard.ApplyInputContext, fresh []wswhiteboard.Entry) {
	used := map[string]bool{}
	for _, inputs := range ctx.PriorInputs {
		markUsedInputs(used, json.RawMessage(inputs))
	}
	ptrs := make([]*wswhiteboard.Entry, len(fresh))
	for i := range fresh {
		ptrs[i] = &fresh[i]
	}
	s.stampInputs(key, update, ctx.Seq, ctx.PriorHasInputs, used, ctx.PriorFloor, ptrs)
}

func markUsedInputs(used map[string]bool, raw json.RawMessage) {
	var inputs []boardInputStamp
	if json.Unmarshal(raw, &inputs) == nil {
		for _, input := range inputs {
			used[input.InboxID] = true
		}
	}
}

// stampInputs stamps one batch's fresh entries, sorted by entry ID, with the
// batch's render sequence and the inbox deliveries newer than the prior
// entries' floor (active: some prior entry already carries inputs) and not
// already credited in used.
func (s *Server) stampInputs(key string, update *boardIntentUpdate, seq int, active bool, used map[string]bool, floor string, fresh []*wswhiteboard.Entry) {
	for _, e := range fresh {
		e.Seq = seq
	}
	if len(fresh) == 0 {
		return // Eventless batches leave delivery for the next visible response.
	}
	var snapshot *boardInputSnapshot
	if update != nil {
		snapshot = update.execution.inputs
	} else {
		dir, err := s.sessionInboxDir(key)
		if err != nil {
			return
		}
		names, err := wsinbox.DrainedNames(dir)
		if err != nil {
			return
		}
		snapshot = readBoardInputs(dir, names, active, used, floor)
	}
	var answerTimes map[int]int64
	if snapshot != nil {
		routed := update != nil && update.execution.route != nil
		answerTimes = snapshot.credit(active || routed, used, floor, fresh[0])
		if routed {
			// This input is owned before any Lead delivery. Credit it even on
			// a new board, then fence the later forwarded copy by its ID.
			fresh[0].InputsFloor = max(floor, snapshot.floor)
		}
		if update != nil {
			// Promote these times only if this entry actually commits.
			update.answerTimes = answerTimes
		}
	} else if update != nil {
		answerTimes = update.execution.answerTimes
	}
	for _, e := range fresh {
		if (wswhiteboard.EntryView{Entry: *e}).OwnerAnswer() {
			e.AnswerSentAt = answerTimes[e.ItemID]
		}
	}
}

// Credit deliveries once, against the committed board's prior evidence.
// A later key can answer an item after the first key consumed its stamp.
func (snapshot *boardInputSnapshot) credit(active bool, used map[string]bool, floor string, first *wswhiteboard.Entry) map[int]int64 {
	if !active {
		first.Inputs = json.RawMessage("[]")
		first.InputsFloor = max(floor, snapshot.floor)
		return nil
	}
	var inputs []boardInputStamp
	answerTimes := map[int]int64{}
	for _, input := range snapshot.inputs {
		if input.InboxID <= floor || used[input.InboxID] {
			continue
		}
		inputs = append(inputs, input)
		for i, chip := range input.ChipIDs {
			id, _ := strconv.Atoi(chip)
			answerTimes[id] = max(answerTimes[id], input.ChipTimes[i])
		}
	}
	if len(inputs) > 0 {
		first.Inputs, _ = json.Marshal(inputs)
	}
	return answerTimes
}
