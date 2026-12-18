package wsagent

import (
	"crypto/rand"
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// werkMapper turns the loop's output lines (werk.Line) into events of the
// common contract. It keeps only what a replay rebuilds from the lines
// alone: the running batch, the session's cost, and the open turn.
//
// Lines map as follows:
//   - init: the backend session id and the harness report (its version);
//   - turn_start, turn_end: TurnStart and TurnEnd (an aborted turn names
//     that reason; an error turn carries its text);
//   - reply: the streamed text, and the final message with a source key that
//     keeps a replayed message from being written twice;
//   - tool_start, tool_end: the batch list, one batch per model response;
//   - usage: the context figure and the session's accumulated cost;
//   - retry: the request retry the dashboard shows;
//   - steer_ack, user_taken: the answers a worker's steered reports need.
//
// The runner owns user-message rendering. The lead reasoning widget gets
// only provider-exposed summary text.
type werkMapper struct {
	session string
	batches batchTracker
	// resp counts the model responses of the session: a batch is one
	// response's tool calls.
	resp int
	// cost is the session's accumulated cost in USD; hasCost says the
	// provider reported one.
	cost     float64
	hasCost  bool
	turn     int
	turnID   string
	taken    []string
	provider string
	summary  *wslive.ReasoningSummary
	// Usage attribution pinned by the loop that owns the session. Direct
	// mapper fixtures leave these zero and keep the raw line identity.
	usageProvider  string
	usageModel     string
	usageEphemeral bool
}

func newWerkMapper(session string) *werkMapper {
	return &werkMapper{session: session, batches: batchTracker{epoch: newBatchTracker("werk").epoch, callIDs: true}}
}

func (m *werkMapper) restoreUsage(usage *wslive.Usage) {
	if usage != nil && usage.Cost != nil {
		m.cost, m.hasCost = usage.Cost.USD, true
	}
}

// werkReplySource is the dedup key of a final reply: the session, the turn
// and the message item.
func (m *werkMapper) replySource(l werk.Line) string {
	turn := m.turnID
	if turn == "" {
		turn = strconv.Itoa(l.Turn)
	}
	return "werk/" + m.session + "/" + turn + "/" + l.Item
}

func lineTime(l werk.Line) int64 {
	if l.At > 0 {
		return l.At
	}
	return time.Now().UnixMilli()
}

func (m *werkMapper) mapEvent(l werk.Line) []Event {
	now := lineTime(l)
	switch l.T {
	case werk.LineInit:
		if l.Session != "" {
			m.session = l.Session
		}
		return []Event{
			{SessionID: l.Session},
			{Harness: &HarnessReport{Version: l.Version}},
		}
	case werk.LineTurnStart:
		m.turn, m.turnID, m.summary = l.Turn, l.TurnID, nil
		m.taken = nil
		return []Event{{TurnStart: true, TurnID: l.TurnID}}
	case werk.LineReply:
		ev := &wslive.Event{Kind: wslive.KindReply, Text: l.Text}
		out := Event{Live: ev, TurnID: m.turnID}
		if l.Final {
			ev.Final = true
			ev.Source = m.replySource(l)
			// Werk commits taken IDs before starting its next serial request.
			// Fresh replies name the response and numeric turn. A restored
			// transcript item has no response ID, even on a resumed turn.
			if !l.Replayed && l.Response != "" && l.Text != "" && m.turn > 0 && l.Turn == m.turn &&
				m.turnID != "" && (l.TurnID == "" || l.TurnID == m.turnID) {
				out.answeredSteers, m.taken = m.taken, nil
			}
		}
		return []Event{out}
	case werk.LineReasoning:
		return m.reasoning(l)
	case werk.LineToolStart:
		return m.batches.addCall(m.group(), l.Call, l.Name, l.Args, len(l.Args), now)
	case werk.LineToolEnd:
		return m.batches.endCall(l.Call, l.Failed, len(l.Output), now)
	case werk.LineCheckpoint:
		if l.Replayed {
			return nil
		}
		return []Event{{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}, compactCommandDone: true}}
	case werk.LineCompactFailed:
		return []Event{{CommandError: "compaction: " + l.Error}}
	case werk.LineUsage:
		return m.usage(l, now)
	case werk.LineRetry:
		return []Event{{Retry: &wslive.Retry{Attempt: l.Attempt, MaxRetries: l.MaxRetries, Error: l.Error, Status: l.Status}}}
	case werk.LineTurnEnd:
		m.taken = nil
		out := []Event{}
		if ev := m.batches.finish(now, true); ev != nil {
			out = append(out, *ev)
		}
		end := Event{TurnEnd: true, TurnID: l.TurnID}
		switch l.Reason {
		case werk.ReasonAborted:
			end.TurnReason = wslive.TurnAborted
		case werk.ReasonError:
			end.TurnError = l.Error
			end.TurnErrorVal = &werk.FailedError{Code: l.ErrorCode, Message: l.Error}
			if end.TurnError == "" {
				end.TurnError = "the model request failed"
			}
			if l.UsageLimit {
				out = append(out, Event{
					Alert: &wslive.Notice{
						Kind:     wslive.NoticeUsageLimit,
						Text:     end.TurnError,
						ResetsAt: l.ResetsAt,
					},
					AlertManualOnly: l.PlanPaused,
					TurnID:          l.TurnID,
				})
			}
		}
		return append(out, Event{RetryEnd: true}, end)
	case werk.LineSteerAck:
		return []Event{{SteerAnswer: &SteerAnswer{Refusal: l.Refusal}}}
	case werk.LineUserTaken:
		if l.TurnID != "" {
			if !l.Replayed && l.ID != "" && l.TurnID == m.turnID && (l.Turn == 0 || l.Turn == m.turn) {
				m.taken = append(m.taken, l.ID)
			}
			return []Event{{TurnID: l.TurnID, durableSteerID: l.ID}}
		}
		if l.Text == "" {
			return nil
		}
		return []Event{{UserTaken: l.Text}}
	case werk.LineNotice:
		if l.Text != "" {
			return []Event{{Notice: l.Text}}
		}
	}
	return nil
}

func (m *werkMapper) reasoning(l werk.Line) []Event {
	if m.provider == "" || l.Text == "" || l.Model == "" || m.turn <= 0 || m.resp <= 0 {
		return nil
	}
	var next wslive.ReasoningSummary
	if m.summary == nil {
		next = wslive.ReasoningSummary{V: 1, Producer: uuid.NewString(), Turn: int64(m.turn)}
	} else {
		next = *m.summary
		next.Requests = slices.Clone(next.Requests)
	}
	request := int64(m.resp)
	if len(next.Requests) == 0 || next.Requests[len(next.Requests)-1].Request != request {
		if len(next.Requests) == wslive.SummaryAttemptCap {
			next.Requests = next.Requests[1:]
			next.Truncated = true
		}
		next.Requests = append(next.Requests, wslive.SummaryAttempt{
			Request: request, Attempt: 1, Provider: m.provider, API: "openai-responses",
			Model: l.Model, Status: wslive.SummaryComplete,
		})
	}
	remaining, parts := wslive.SummaryTextBytes, 0
	for _, a := range next.Requests {
		for _, p := range a.Parts {
			remaining -= len(p.Text)
			parts++
		}
	}
	attempt := &next.Requests[len(next.Requests)-1]
	if parts < wslive.SummaryPartCap && remaining > 0 {
		text := l.Text[:min(len(l.Text), remaining)]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
		truncated := len(text) < len(l.Text)
		attempt.Truncated = attempt.Truncated || truncated
		attempt.Parts = append(slices.Clone(attempt.Parts), wslive.SummaryPart{
			Output: int64(len(attempt.Parts)), Text: text, ObservedBytes: int64(len(l.Text)),
			RetainedBytes: int64(len(text)), Truncated: truncated, Status: wslive.SummaryComplete,
		})
	} else {
		attempt.Truncated = true
	}
	next.Truncated = next.Truncated || attempt.Truncated
	next.Revision++
	if wslive.ValidateReasoningSummary(&next) != nil {
		return nil
	}
	m.summary = &next
	return []Event{{ReasoningSummary: m.summary, TurnID: m.turnID}}
}

// group is the batch group of the response whose calls are running.
func (m *werkMapper) group() string { return "t" + strconv.Itoa(m.turn) + "/" + strconv.Itoa(m.resp) }

// usage maps a response's figures: the usage line comes after the response's
// items and before its tool calls, so the response counter moves here and the
// calls that follow belong to it.
func (m *werkMapper) usage(l werk.Line, now int64) []Event {
	if l.Compaction {
		if l.CostUSD != nil {
			m.cost += *l.CostUSD
			m.hasCost = true
		}
		return nil
	}
	m.resp++
	if l.CostUSD != nil {
		m.cost += *l.CostUSD
		m.hasCost = true
	}
	// The event is handed to the runner's goroutine: it shares nothing with
	// the mapper's state.
	tokens := l.Context
	ctx := &wslive.UsageContext{Tokens: &tokens, Window: l.Window}
	if l.Window > 0 {
		percent := float64(l.Context) * 100 / float64(l.Window)
		ctx.Percent = &percent
	}
	if l.InputTokens > 0 {
		hit := float64(l.CachedTokens) * 100 / float64(l.InputTokens)
		ctx.CacheHit = &hit
	}
	ev := wslive.Event{Kind: wslive.KindStatus, Context: ctx}
	if m.hasCost {
		ev.Cost = &wslive.UsageCost{USD: m.cost}
	}
	outEv := Event{Live: &ev}
	if td, ok := m.lineTokenDelta(l, now); ok {
		outEv.TokenUsages = []TokenUsageDelta{td}
	}
	return []Event{outEv}
}

const (
	werkUsageEventMessage    = "werk_message"
	werkUsageEventCompaction = "werk_compaction"
)

var (
	werkUsageFallbackNonce   = newWerkUsageFallbackNonce()
	werkUsageFallbackCounter atomic.Uint64
)

func newWerkUsageFallbackNonce() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 10)
}

// werkUsageEventID names one Werk usage line through the shared kind-separated
// hash helper. A wire response id is replay-stable; a fresh live response
// without one gets an in-process unique fallback. Replay never mints that
// fallback, matching the source-event contract that a replayed no-id line must
// not become a new observation.
func werkUsageEventID(kind, provider, responseID string, replayed bool) string {
	if id := strings.TrimSpace(responseID); id != "" {
		return piUsageStableEventID(kind, provider, id, "")
	}
	if replayed {
		return ""
	}
	token := "local:" + werkUsageFallbackNonce + ":" + strconv.FormatUint(werkUsageFallbackCounter.Add(1), 10)
	return piUsageStableEventID(kind, provider, token, "")
}

// werkReportedCost turns a provider's scalar werk cost into the optional
// reported-cost shape. Absent and non-finite/negative amounts carry no cost;
// an explicit zero stays present and provider-attributed.
func werkReportedCost(usd *float64) wsmeta.ReportedCost {
	if usd == nil {
		return wsmeta.ReportedCost{}
	}
	v := *usd
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return wsmeta.ReportedCost{}
	}
	provider := true
	return wsmeta.ReportedCost{Total: &v, TotalFromProvider: &provider}
}

func (m *werkMapper) lineTokenDelta(l werk.Line, atMs int64) (TokenUsageDelta, bool) {
	provider := m.usageProvider
	if provider == "" {
		provider = m.provider
	}
	return werkTokenUsageDelta(l, provider, m.usageModel, m.usageEphemeral, atMs)
}

func werkTokenUsageDelta(l werk.Line, provider, activeModel string, ephemeral bool, atMs int64) (TokenUsageDelta, bool) {
	var cacheWrite int64
	if l.CacheWriteTokens != nil {
		cacheWrite = *l.CacheWriteTokens
	}
	rawInput := l.InputTokens - l.CachedTokens
	if rawInput < 0 {
		rawInput = 0
	}
	var at time.Time
	if atMs > 0 {
		at = time.UnixMilli(atMs)
	}
	normProvider, model := piUsageIdentity(provider, activeModel, provider, l.Model)
	rawModel := strings.TrimSpace(l.Model)
	if rawModel == "" {
		rawModel = strings.TrimSpace(activeModel)
	}
	kind := werkUsageEventMessage
	if l.Compaction {
		kind = werkUsageEventCompaction
	}
	var detail *wsmeta.WerkUsageDetail
	if normProvider == "openrouter" || (!ephemeral && rawModel != "") {
		detail = &wsmeta.WerkUsageDetail{Model: rawModel, ReasoningTokens: l.ReasoningTokens}
	}
	openRouterFingerprint := ""
	if normProvider == "openrouter" {
		openRouterFingerprint = piOpenRouterFingerprint(l.OpenRouterFingerprint)
	}
	return normalizeTokenUsageDelta(TokenUsageDelta{
		OpenRouterFingerprint: openRouterFingerprint,
		Werk:                  detail,
		Provider:              normProvider,
		EventKind:             kind,
		Cost:                  werkReportedCost(l.CostUSD),
		At:                    at,
		Harness:               BackendWerk,
		Model:                 model,
		Input:                 rawInput,
		Output:                l.OutputTokens,
		CacheRead:             l.CachedTokens,
		CacheWrite:            cacheWrite,
		EventID:               werkUsageEventID(kind, normProvider, l.Response, l.Replayed),
	})
}
