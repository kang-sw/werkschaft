package mcp

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Input stamps are display provenance on immutable entries, not a cursor or
// another store. The folder transaction already serializes this read/append.
type boardInputStamp struct {
	InboxID string   `json:"inbox_id"`
	SentAt  int64    `json:"sent_at"`
	Excerpt string   `json:"excerpt"`
	ChipIDs []string `json:"chip_ids,omitempty"`
}

// stampBoardInputs stamps st's entries newer than before from the inbox,
// detaching each touched topic's entries first. BoardDB-backed updates use
// stampFreshBoardInputs instead.
func (s *Server) stampBoardInputs(key string, st *wswhiteboard.State, before int) {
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
	s.stampInputs(key, st.Seq, active, used, floor, fresh)
}

// stampFreshBoardInputs is stampBoardInputs for wswhiteboard.BoardDB.Apply's
// afterApply hook: fresh is already detached and in entry-ID order, and ctx
// carries the prior entries' evidence.
func (s *Server) stampFreshBoardInputs(key string, ctx wswhiteboard.ApplyInputContext, fresh []wswhiteboard.Entry) {
	used := map[string]bool{}
	for _, inputs := range ctx.PriorInputs {
		markUsedInputs(used, json.RawMessage(inputs))
	}
	ptrs := make([]*wswhiteboard.Entry, len(fresh))
	for i := range fresh {
		ptrs[i] = &fresh[i]
	}
	s.stampInputs(key, ctx.Seq, ctx.PriorHasInputs, used, ctx.PriorFloor, ptrs)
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
func (s *Server) stampInputs(key string, seq int, active bool, used map[string]bool, floor string, fresh []*wswhiteboard.Entry) {
	for _, e := range fresh {
		e.Seq = seq
	}
	if len(fresh) == 0 {
		return // Eventless batches leave delivery for the next visible response.
	}
	dir, err := s.sessionInboxDir(key)
	if err != nil {
		return // No guessed provenance when the separately retained inbox is unreadable.
	}
	records, err := wsinbox.Drained(dir)
	if err != nil {
		return
	}
	if !active {
		names, err := wsinbox.DrainedNames(dir)
		if err != nil {
			return
		}
		fresh[0].Inputs = json.RawMessage(`[]`)
		for _, name := range names {
			if id := (wsinbox.Record{Name: name}).ID(); id > floor {
				floor = id
			}
		}
		fresh[0].InputsFloor = floor
		return
	}
	var inputs []boardInputStamp
	answerTimes := map[int]int64{}
	for _, r := range records {
		if r.ID() <= floor || used[r.ID()] || wsdashboard.IsAnswerCheckNudge(r.Entry) || r.Entry.Command != nil || r.Entry.Interrupt || r.Entry.Cron != nil || r.Entry.EventID != "" {
			continue
		}
		input := boardInputStamp{InboxID: r.ID(), SentAt: r.Entry.SentAt, Excerpt: r.Entry.Excerpt()}
		for _, chip := range r.Entry.Chips {
			input.ChipIDs = append(input.ChipIDs, chip.ID)
			id, _ := strconv.Atoi(chip.ID)
			if (chip.Answer != "" || strings.TrimSpace(chip.Note) != "") && chip.SentAt > answerTimes[id] {
				answerTimes[id] = chip.SentAt
			}
		}
		inputs = append(inputs, input)
	}
	if len(inputs) == 0 {
		return
	}
	fresh[0].Inputs, _ = json.Marshal(inputs)
	for _, e := range fresh {
		if (wswhiteboard.EntryView{Entry: *e}).OwnerAnswer() {
			e.AnswerSentAt = answerTimes[e.ItemID]
		}
	}
}
