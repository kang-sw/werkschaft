package wsagent

import "strings"

const (
	wsToolLossStageHeld       = "held"
	wsToolLossStageAttempted  = "attempted"
	wsToolLossStageContinuing = "continuing"
	wsToolLossStageDeliver    = "deliver"
)

const (
	wsToolLossWarningHeader = "[ws daemon warning]"

	wsToolLossFallbackWarning = wsToolLossWarningHeader +
		" This turn ended without working ws MCP tools, so the assignment may be unfinished. " +
		"Message the child to continue and verify its work."
)

// WSToolLossTurn identifies a turn across daemon restarts using its holder
// boundary and non-zeroed turn start timestamp (Record.TurnStartSeq and
// Record.LastTurnStartedAt).
type WSToolLossTurn struct {
	HolderID  string `json:"holder_id,omitempty"`
	StartSeq  uint64 `json:"start_seq,omitempty"`
	StartedAt int64  `json:"started_at,omitempty"`
}

// WSToolLossMail preserves the pre-close parent mail admission key, target,
// body, and send mark for a held worker turn.
type WSToolLossMail struct {
	Key    string `json:"key"`
	Body   string `json:"body"`
	Target string `json:"target"`
	Mark   uint64 `json:"mark"`
}

// WSToolLossRecovery is the additive optional Record member (T0) tracking
// one ws-tool-loss recovery outage for a conversation. Record copies share
// this pointer, so always replace it with a clone instead of mutating in place.
type WSToolLossRecovery struct {
	BootID           string          `json:"boot_id"`
	Turn             WSToolLossTurn  `json:"turn"`
	ContinuationTurn *WSToolLossTurn `json:"continuation_turn,omitempty"`
	Stage            string          `json:"stage"`
	AttemptHolderID  string          `json:"attempt_holder_id,omitempty"`
	AttemptAfterSeq  uint64          `json:"attempt_after_seq,omitempty"`
	AttemptStartedAt int64           `json:"attempt_started_at,omitempty"`
	Mail             *WSToolLossMail `json:"mail,omitempty"`
}

func cloneWSToolLoss(in *WSToolLossRecovery) *WSToolLossRecovery {
	if in == nil {
		return nil
	}
	out := *in
	if in.ContinuationTurn != nil {
		ct := *in.ContinuationTurn
		out.ContinuationTurn = &ct
	}
	if in.Mail != nil {
		m := *in.Mail
		out.Mail = &m
	}
	return &out
}

// wsToolLossHolds reports whether wl is actively holding an interrupted turn
// awaiting restart, continuation launch, or fallback delivery. Once a
// continuation turn is running (wsToolLossStageContinuing), the continuation
// itself owns liveness and must not make its own settlement look interim.
func wsToolLossHolds(wl *WSToolLossRecovery) bool {
	return wl != nil && wl.Stage != wsToolLossStageContinuing
}

func wsToolLossTurnIdentity(rec Record) WSToolLossTurn {
	return WSToolLossTurn{
		HolderID:  rec.TurnStartHolderID,
		StartSeq:  rec.TurnStartSeq,
		StartedAt: rec.LastTurnStartedAt,
	}
}

func wsToolLossTurnsMatch(a, b WSToolLossTurn) bool {
	if a.StartSeq != b.StartSeq || a.StartedAt != b.StartedAt {
		return false
	}
	if a.HolderID != "" && b.HolderID != "" && a.HolderID != b.HolderID {
		return false
	}
	return true
}

// wsToolLossStale reports whether an older daemon ran a newer turn after wl
// was persisted: the record's latest turn matches neither the interrupted turn
// nor the recorded continuation. Entries already in wsToolLossStageDeliver are
// never stale because a real-input turn advances the record's turn identity
// while scheduling fallback delivery of the held mail.
func wsToolLossStale(rec Record, wl *WSToolLossRecovery) bool {
	if wl == nil || wl.Stage == wsToolLossStageDeliver {
		return false
	}
	cur := wsToolLossTurnIdentity(rec)
	if wsToolLossTurnsMatch(cur, wl.Turn) {
		return false
	}
	if wl.ContinuationTurn != nil && wsToolLossTurnsMatch(cur, *wl.ContinuationTurn) {
		return false
	}
	return true
}

func formatWSToolLossFallback(body string) string {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return "(no final message)\n\n" + wsToolLossFallbackWarning
	}
	return strings.TrimRight(body, "\n") + "\n\n" + wsToolLossFallbackWarning
}

func formatWSToolLossContinuationFallback(contBody, heldBody, detail string) string {
	var parts []string
	if trimmed := strings.TrimSpace(contBody); trimmed != "" {
		parts = append(parts, strings.TrimRight(contBody, "\n"))
	}
	warn := wsToolLossFallbackWarning
	if d := strings.TrimSpace(detail); d != "" {
		warn += " (" + d + ")"
	}
	parts = append(parts, warn)
	if quoted := quoteWSToolLossBody(heldBody); quoted != "" {
		parts = append(parts, "Previous held message:\n"+quoted)
	}
	return strings.Join(parts, "\n\n")
}

func quoteWSToolLossBody(body string) string {
	if strings.TrimSpace(body) == "" {
		return ""
	}
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	for i, line := range lines {
		if line == "" {
			lines[i] = ">"
		} else {
			lines[i] = "> " + line
		}
	}
	return strings.Join(lines, "\n")
}

func wsToolLossContinuePrompt(isWorker bool) string {
	if isWorker {
		return "Your ws MCP tools dropped during a daemon reload and have been reconnected. " +
			"Verify your state and finish any incomplete work. " +
			"Your previous final message was not delivered, so your next final message must be the complete report."
	}
	return "Your ws MCP tools dropped during a daemon reload and have been reconnected. " +
		"Verify your state and finish any incomplete work."
}
