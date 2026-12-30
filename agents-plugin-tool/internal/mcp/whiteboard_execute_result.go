package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// maxBoardReportBytes bounds the scrubbed executor prose attached to a
// public terminal result.
const maxBoardReportBytes = 4096

type boardExecuteResult struct {
	Status    string                       `json:"status"`
	RequestID string                       `json:"request_id"`
	AgentID   string                       `json:"agent_id,omitempty"`
	Results   map[string]boardIntentResult `json:"results,omitempty"`
	Error     string                       `json:"error,omitempty"`
	Retryable bool                         `json:"retryable,omitempty"`
	// FailureReason classifies a dispatched public execution whose
	// uncommitted keys were promoted from noop to failed
	// (zeroCommitFailureLocked); retryable stays false.
	FailureReason string `json:"failure_reason,omitempty"`
	// Info holds the board notices raised by this execution's writes.
	Info       []string            `json:"info,omitempty"`
	Report     string              `json:"report,omitempty"`
	BoardIndex *boardIndexSnapshot `json:"board_index,omitempty"`
}

type boardIntentResult struct {
	Status  string   `json:"status"`
	IDs     []int    `json:"ids,omitempty"`
	Panels  []string `json:"panels,omitempty"`
	Entries []string `json:"entries,omitempty"`
	// Snoozes names each topic whose stale-check exception changed, with
	// what it was last set to.
	Snoozes []string `json:"snoozes,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// Keep only committed identifiers, not the command text, panels or board.
// Multiple fields of one transition often refer to the same item or entry.
type boardIntentEvidence struct {
	boardIntentResult
	refusal         string
	changed         bool
	ids             map[int]bool
	panels, entries map[string]bool
	// topics holds canonical stems from committed effects and agent links. An item
	// topic move reports Topic=destination with Before=source, so both
	// sides count as touched.
	topics map[string]bool
	// snoozed holds the topic of each Snoozes line.
	snoozed []string
}

func (e *boardIntentEvidence) observe(out wswhiteboard.Outcome, committed bool, problems []string, err error) {
	// A snooze changes no board state, so it leaves neither effect nor ID.
	changes := len(out.Effects) + len(out.IDs) + len(out.Snoozes) + len(out.AgentLinkTopics)
	switch {
	case err != nil && !errors.Is(err, errWhiteboardRefused):
		e.Error = "board commitment not confirmed"
		if committed {
			e.Error = "board committed with a storage error"
		}
	case len(problems) != 0:
		e.refusal = truncateRunes(problems[0], 512)
	case !committed:
		e.Error = "board commitment not confirmed"
	case changes > 0:
		// A clean correction for this key can resolve a refused batch.
		// Storage uncertainty survives every later update.
		e.refusal = ""
	}
	if !committed || changes == 0 {
		return
	}
	if !e.changed {
		e.changed = true
		e.ids, e.panels, e.entries = make(map[int]bool), make(map[string]bool), make(map[string]bool)
	}
	addID := func(id int) {
		if id > 0 && !e.ids[id] {
			e.IDs = append(e.IDs, id)
			e.ids[id] = true
		}
	}
	if e.topics == nil {
		e.topics = make(map[string]bool)
	}
	for _, topic := range out.AgentLinkTopics {
		e.topics[topic] = true
	}
	for _, effect := range out.Effects {
		addID(effect.ID)
		if effect.Topic != "" {
			e.topics[effect.Topic] = true
			if effect.Kind == "item" && effect.Field == "topic" && effect.Before != "" {
				e.topics[effect.Before] = true
			}
		}
		if v := effect.PanelID; v != "" && !e.panels[v] {
			e.Panels = append(e.Panels, v)
			e.panels[v] = true
		}
		if v := effect.EntryID; v != "" && !e.entries[v] {
			e.Entries = append(e.Entries, v)
			e.entries[v] = true
		}
	}
	for _, id := range out.IDs {
		addID(id)
	}
	for _, snooze := range out.Snoozes {
		e.topics[snooze.Topic] = true
		if i := slices.Index(e.snoozed, snooze.Topic); i >= 0 {
			e.Snoozes[i] = snooze.String()
			continue
		}
		e.snoozed = append(e.snoozed, snooze.Topic)
		e.Snoozes = append(e.Snoozes, snooze.String())
	}
}

// Decode the object as a stream because json.Unmarshal silently accepts
// duplicate identifiers. Retained only for duplicate-key validation of the
// caller's intents input (uniqueBoardIntents); executor responses are never
// parsed — settlement derives status from daemon-observed evidence and the
// prose passes through as the loose report.
func boardIntentObject(raw []byte) (map[string]json.RawMessage, bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return nil, false
	}
	values := make(map[string]json.RawMessage)
	for d.More() {
		token, err := d.Token()
		k, ok := token.(string)
		if err != nil || !ok || values[k] != nil || len(values) >= maxBoardIntents {
			return nil, false
		}
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return nil, false
		}
		values[k] = v
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') {
		return nil, false
	}
	_, err := d.Token()
	return values, err == io.EOF
}

func (p *boardExecution) clean(text string) string {
	for _, key := range []string{p.boardKey, p.childKey} {
		if key != "" {
			text = strings.ReplaceAll(text, key, "[redacted]")
		}
	}
	return text
}

func (p *boardExecution) result(status string) boardExecuteResult {
	r := boardExecuteResult{Status: status, RequestID: p.id}
	if p.route != nil {
		r.RequestID = p.route.inputID
	}
	if p.childKey != "" {
		r.AgentID = wsmailbox.ReplyIDPrefix + wsmailbox.ReplyID(p.childKey)
	}
	return r
}

// interruptionLocked snapshots only committed identifiers. Never seal the
// request or include refusal text, which can quote authored commands. Divide
// the budget across the fixed key set so later commits cannot displace an
// earlier key's evidence. Board IDs are decimal with at most one prefix.
func (p *boardExecution) interruptionLocked() string {
	r := p.result("failed")
	r.Error = "executor interrupted by restart"
	r.Info = p.interruptionNudgesLocked()
	r.Results = make(map[string]boardIntentResult, len(p.items))
	limit := 1024 / len(p.items) // each of the three lists, within the runner's 96 KiB cap
	truncated := false
	for key, e := range p.items {
		item := boardIntentResult{Status: "failed"}
		if e.changed {
			r.Status, item.Status = "partial", "partial"
			item.IDs = e.IDs[:min(limit, len(e.IDs))]
			item.Panels = e.Panels[:min(limit, len(e.Panels))]
			item.Entries = e.Entries[:min(limit, len(e.Entries))]
			// Snooze lines carry a topic name, so both their count and their
			// length are bounded.
			for _, line := range e.Snoozes {
				if len(item.Snoozes) < max(1, limit/16) && len(line) <= 256 {
					item.Snoozes = append(item.Snoozes, line)
				}
			}
			if max(len(e.IDs), len(e.Panels), len(e.Entries)) > limit || len(item.Snoozes) < len(e.Snoozes) {
				truncated = true
			}
		}
		r.Results[key] = item
	}
	if truncated {
		r.Error += ". Identifier lists truncated"
	}
	// A crash can separate the board commit from the child checkpoint.
	r.Error += ". Check the board for partial changes before retrying"
	return p.clean(r.format(p.json))
}

// Zero-commit failure reasons for public executions, in precedence order.
const (
	boardFailureUnmatchedHeader = "unmatched_update_header"
	boardFailureToolFailures    = "tool_failures_without_commit"
	boardFailureNoBoardCalls    = "no_board_tool_calls"
)

// zeroCommitFailureLocked returns the turn-wide reason, and the lead's
// recovery guidance, for promoting a clean public turn's uncommitted keys
// from noop to failed, or "" when a noop is legitimate. The caller holds
// p.mu. Precedence: a board write that reached no intent key, then
// harness-reported tool failures, then no daemon-observed board call at
// all (which also catches client-side tool rejections that never reach
// the daemon). Routed executions never promote: read-only and direct
// answers legitimately make no board call.
func (p *boardExecution) zeroCommitFailureLocked(turn wsagent.TurnResult) (reason, guidance string) {
	if p.route != nil || turn.Status != wsagent.TurnDone {
		return "", ""
	}
	switch {
	case p.boardUnattributedUpdates > 0:
		return boardFailureUnmatchedHeader, "executor board writes matched no intent of this request, and nothing was committed for the affected keys. Inspect report and the board before dispatching again; if this repeats, retry with replace_executor: true"
	case turn.ToolFailures > 0:
		return boardFailureToolFailures, "executor tool calls failed, and nothing was committed for the affected keys. Inspect report and the board first; use replace_executor: true only if failures repeat across dispatches or the report shows the executor cannot reach board tools"
	case p.boardReadCalls == 0 && p.boardUpdateCalls == 0:
		return boardFailureNoBoardCalls, "executor made no board tool calls, so nothing was applied. Inspect report and the board, then retry with replace_executor: true"
	}
	return "", ""
}

// prepare runs on the runner's child loop and returns the terminal turn.
func (p *boardExecution) prepare(turn wsagent.TurnResult) wsagent.TurnResult {
	turn, _ = p.prepareWithClean(turn)
	return turn
}

// prepareWithClean is prepare plus a structured verdict: clean is true only
// for a done turn whose overall status is completed or noop. A routed turn is
// never promoted out of noop (zeroCommitFailureLocked), so failed or absent
// board calls without a recorded refusal still count as clean.
//
// Seal writes before taking
// the snapshot, but leave the reservation in place until checkpoint/settle.
// Per-key and overall status derive solely from daemon-observed commits,
// unrecovered refusals or storage errors, and the terminal turn status;
// the executor's prose is never parsed. A private direct answer is
// delivered verbatim by the runner from the original turn text, and
// private checkpoint reports keep their fixed formatting with no report
// field; only public terminal results carry the scrubbed loose prose.
//
// The board index is read only after p.mu is released: board updates
// hold the board slot and then take p.mu in admit, so reading the board
// under p.mu would invert that order. Touched topics are snapshotted
// from committed effects under the lock; the detached read uses the
// shared stores retained on the execution.
func (p *boardExecution) prepareWithClean(turn wsagent.TurnResult) (wsagent.TurnResult, bool) {
	p.mu.Lock()
	p.sealLocked()
	r := p.result("noop")
	direct := p.route != nil && p.route.checkpoint == nil
	if direct && turn.Status == wsagent.TurnDone && strings.TrimSpace(turn.Message) == "" {
		turn.Status = wsagent.TurnFailed
	}
	switch {
	case turn.Status != wsagent.TurnDone:
		r.Error = "executor turn failed"
		if turn.Status == wsagent.TurnInterrupted {
			r.Error = "executor turn interrupted"
		}
		if turn.Error != "" {
			r.Error += " — " + truncateRunes(p.clean(turn.Error), 512)
		}
	}
	if p.route == nil && strings.TrimSpace(turn.Message) != "" {
		// Scrub known keys and credentials before the UTF-8 byte bound so a
		// secret straddling the cap cannot leak as a partial fragment.
		r.Report = wscompact.BoundedText(wscompact.Scrub(p.clean(turn.Message), p.boardKey, p.childKey), maxBoardReportBytes)
	}
	r.Results = make(map[string]boardIntentResult, len(p.items))
	var failed int
	var anyChange, promoted bool
	reason, guidance := p.zeroCommitFailureLocked(turn)
	for key, e := range p.items {
		item := e.boardIntentResult
		anyChange = anyChange || e.changed
		switch {
		case r.Error != "":
			item.Error = r.Error
		case item.Error != "":
		case e.refusal != "": // An accepted prefix alone cannot satisfy the intent.
			item.Error = e.refusal
		case e.changed:
			item.Status = "completed"
		case reason != "":
			// Failure evidence turns a silent noop into a visible failure,
			// including the uncommitted keys of a mixed turn.
			item.Error = guidance
			promoted = true
		default:
			item.Status = "noop" // Clean turn, no committed change for this key.
		}
		if item.Error != "" {
			item.Error = truncateRunes(p.clean(item.Error), 512)
			failed++
			item.Status = "failed"
			if e.changed {
				item.Status = "partial"
			}
		}
		r.Results[key] = item
	}
	switch {
	case failed > 0 && (anyChange || failed < len(p.items)):
		r.Status = "partial"
	case failed > 0:
		r.Status = "failed"
	case anyChange:
		r.Status = "completed"
	}
	if promoted {
		r.Error, r.FailureReason = guidance, reason
	}
	r.Info = slices.Clone(p.leadNudges)
	touched := p.touchedTopicsLocked()
	cleanse := []string{p.boardKey, p.childKey}
	p.mu.Unlock()
	if p.route == nil {
		r.BoardIndex = p.boardIndexSnapshot(touched, cleanse)
	}
	turn.Message = p.clean(r.format(p.json))
	clean := turn.Status == wsagent.TurnDone && (r.Status == "completed" || r.Status == "noop")
	return turn, clean
}

// touchedTopicsLocked unions the canonical topics recorded from
// committed effects across every intent key. The caller holds p.mu.
func (p *boardExecution) touchedTopicsLocked() map[string]bool {
	var touched map[string]bool
	for _, e := range p.items {
		for topic := range e.topics {
			if touched == nil {
				touched = make(map[string]bool)
			}
			touched[topic] = true
		}
	}
	return touched
}

// boardIndexSnapshot projects the post-commit board through the shared
// stores. It runs without p.mu held (see prepare). Untrusted titles and roles are
// scrubbed of session keys before executeBoardIndex bounds every
// representation, so the omission counts and byte budget hold after
// scrubbing; topic stems stay canonical for touched matching. A failed
// or absent board read omits the field rather than failing settlement,
// as does a completely empty board: a clean no-op over existing topics
// still carries them as other_open.
func (p *boardExecution) boardIndexSnapshot(touched map[string]bool, cleanse []string) *boardIndexSnapshot {
	if p.boards == nil {
		return nil
	}
	var snap *boardIndexSnapshot
	_ = p.boards.use(p.root, p.boardKey, nil, false, func(slot *whiteboardSlot) error {
		index := wswhiteboard.BoardIndex{}
		if slot.board != nil {
			index = slot.board.BoardIndex(touched)
		}
		for i := range index.Topics {
			index.Topics[i].Title = cleanseKeys(index.Topics[i].Title, cleanse)
			for j := range index.Topics[i].Panels {
				index.Topics[i].Panels[j].Title = cleanseKeys(index.Topics[i].Panels[j].Title, cleanse)
			}
			for j := range index.Topics[i].OpenItems {
				index.Topics[i].OpenItems[j].Title = cleanseKeys(index.Topics[i].OpenItems[j].Title, cleanse)
			}
		}
		cleanseAgentRoles(&index, cleanse)
		snap = executeBoardIndex(index, touched)
		return nil
	})
	if snap != nil && len(snap.Touched) == 0 && len(snap.OtherOpen) == 0 && snap.OmittedTopics == 0 {
		return nil
	}
	return snap
}

// Scrub only detached links, before either codec measures their encoded size.
func cleanseAgentRoles(index *wswhiteboard.BoardIndex, keys []string) {
	for _, topic := range index.Topics {
		for j := range topic.Agents {
			agent := &topic.Agents[j]
			agent.Role = cleanseKeys(agent.Role, keys)
		}
	}
}

func cleanseKeys(text string, keys []string) string {
	for _, key := range keys {
		if key != "" {
			text = strings.ReplaceAll(text, key, "[redacted]")
		}
	}
	return text
}

func (r boardExecuteResult) format(asJSON bool) string {
	if asJSON {
		raw, _ := json.Marshal(r)
		return string(raw)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "status: %s\nrequest_id: %s", r.Status, r.RequestID)
	if r.AgentID != "" {
		fmt.Fprintf(&b, "\nagent_id: %s", r.AgentID)
	}
	if r.Error != "" {
		fmt.Fprintf(&b, "\nerror: %s", r.Error)
	}
	if r.Retryable {
		fmt.Fprintf(&b, "\nretryable: true")
	}
	if r.FailureReason != "" {
		fmt.Fprintf(&b, "\nfailure_reason: %s", r.FailureReason)
	}
	for _, k := range slices.Sorted(maps.Keys(r.Results)) {
		item := r.Results[k]
		fmt.Fprintf(&b, "\n%s: %s", k, item.Status)
		for _, id := range item.IDs {
			fmt.Fprintf(&b, " %s", wswhiteboard.FormatID(id))
		}
		if len(item.Panels) > 0 {
			fmt.Fprintf(&b, " panels=%s", strings.Join(item.Panels, ","))
		}
		if len(item.Entries) > 0 {
			fmt.Fprintf(&b, " entries=%s", strings.Join(item.Entries, ","))
		}
		if len(item.Snoozes) > 0 {
			fmt.Fprintf(&b, " snoozes=%s", strings.Join(item.Snoozes, ","))
		}
		if item.Error != "" && item.Error != r.Error {
			fmt.Fprintf(&b, " — %s", strings.Join(strings.Fields(item.Error), " "))
		}
	}
	for _, line := range r.Info {
		fmt.Fprintf(&b, "\ninfo: %s", line)
	}
	// The board_index section renders between the per-key lines and the
	// final report section.
	if r.BoardIndex != nil {
		b.WriteString(strings.TrimRight(r.BoardIndex.text(), "\n"))
	}
	if r.Report != "" {
		fmt.Fprintf(&b, "\nreport:\n%s", r.Report)
	}
	return b.String()
}
