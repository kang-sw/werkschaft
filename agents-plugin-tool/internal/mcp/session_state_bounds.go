package mcp

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const sessionTopicLimit = 15
const sessionTopicBytes = 4096

// Only open topics with summaries participate, matching the historical listing.
// Preserve its order and bytes until a bound requires priority selection.
func renderWhiteboardSummaries(board *wswhiteboard.State) string {
	return renderWhiteboardSummariesFor(board, "")
}

// renderWhiteboardTopics renders the restore board section for one
// record: the metadata-only board index when the record was loaded
// through the opt-in narrow read, otherwise the historical summary
// list (and its dashboard-unavailable notice).
func renderWhiteboardTopics(rec sessionRecord, readTool string) string {
	if rec.boardIndex != nil {
		return renderBoardIndex(*rec.boardIndex, readTool)
	}
	if rec.boardUnavailable {
		return "\nOpen-board summaries require the ws dashboard daemon, which owns the board.\n"
	}
	return renderWhiteboardSummariesFor(rec.Whiteboard, readTool)
}

func renderWhiteboardSummariesFor(board *wswhiteboard.State, readTool string) string {
	res, problems := wswhiteboard.Query(board, nil)
	if len(problems) > 0 {
		return ""
	}
	type topicEntry struct {
		topic wswhiteboard.QueryTopic
		row   string
	}
	var items []topicEntry
	totalLen := len("\n### Whiteboard topics\n")
	for _, t := range res.Topics {
		if t.Closed || t.Recap == "" && t.LatestSummary == nil {
			continue
		}
		row := sessionTopicRow(board, t)
		items = append(items, topicEntry{topic: t, row: row})
		totalLen += len(row)
	}
	if len(items) == 0 {
		return ""
	}
	const heading = "\n### Whiteboard topics\n"
	if len(items) <= sessionTopicLimit && totalLen <= sessionTopicBytes {
		var out strings.Builder
		out.Grow(totalLen)
		out.WriteString(heading)
		for _, it := range items {
			out.WriteString(it.row)
		}
		return out.String()
	}
	sort.SliceStable(items, func(i, j int) bool {
		active := func(t wswhiteboard.QueryTopic) bool {
			return t.State != nil && (t.State.Value == wswhiteboard.StateImplementing || t.State.Value == wswhiteboard.StateResearching)
		}
		if active(items[i].topic) != active(items[j].topic) {
			return active(items[i].topic)
		}
		a, _ := time.Parse(time.RFC3339Nano, items[i].topic.LastChange)
		b, _ := time.Parse(time.RFC3339Nano, items[j].topic.LastChange)
		return a.After(b)
	})
	count := min(len(items), sessionTopicLimit)
	tail := ""
	if count < len(items) {
		if readTool == "" {
			readTool = "ws/whiteboard.query"
		}
		tail = fmt.Sprintf("+%d more open topics — call %s\n", len(items)-count, readTool)
	}
	var out strings.Builder
	out.WriteString(heading)
	for i, it := range items[:count] {
		// Share remaining space so one oversized title/summary cannot starve peers.
		budget := (sessionTopicBytes - out.Len() - len(tail)) / (count - i)
		row := strings.TrimSuffix(it.row, "\n")
		if len(row)+1 > budget {
			row = wscompact.BoundedText(row, budget-1)
		}
		out.WriteString(row + "\n")
	}
	out.WriteString(tail)
	return out.String()
}

func sessionTopicRow(board *wswhiteboard.State, t wswhiteboard.QueryTopic) string {
	name := t.Stem
	if name == "" {
		name = t.Name
	}
	// A stored topic recap wins; the latest agent line or panel recap is the
	// fallback.
	summary := t.Recap
	if summary == "" {
		summary = t.LatestSummary.Summary()
	}
	return "- " + name + ": " + strings.ReplaceAll(board.TextRefs(summary), "\n", "\n  ") + "\n"
}

// The shared agent.list classifier and inactive summary remain unchanged.
// Sort only over-cap restore lists, using activity before creation time.
func boundedRestoreChildren(active, children []wsagent.AgentChild) ([]wsagent.AgentChild, int) {
	if len(active) <= 15 {
		return active, 0
	}
	activity := make(map[string]time.Time, len(children))
	awaiting := make(map[string]bool, len(children))
	for _, c := range children {
		var at time.Time
		if c.Activity != nil {
			awaiting[c.Address] = c.Activity.AwaitingReport
			at, _ = time.Parse(time.RFC3339Nano, c.Activity.LastActiveAt)
		}
		if at.IsZero() {
			at, _ = time.Parse(time.RFC3339Nano, c.CreatedAt)
		}
		activity[c.Address] = at
	}
	priority := func(c wsagent.AgentChild) bool {
		return awaiting[c.Address] || c.State == wsagent.AgentRunning || c.State == wsagent.AgentStarting || c.State == wsagent.AgentWaiting || c.Error != ""
	}
	sort.SliceStable(active, func(i, j int) bool {
		if priority(active[i]) != priority(active[j]) {
			return priority(active[i])
		}
		return activity[active[i].Address].After(activity[active[j].Address])
	})
	return active[:15], len(active) - 15
}

func renderRestoreChildren(children []wsagent.AgentChild) string {
	return renderRestoreChildrenWithMode(children, false)
}

func renderRestoreChildrenWithMode(children []wsagent.AgentChild, liveOnly bool) string {
	var childBuf strings.Builder
	if len(children) == 0 {
		if liveOnly {
			return ""
		}
		childBuf.WriteString("none\n")
	} else {
		view := summarizeAgentChildrenWithLimit(children, 3)
		active, omitted := boundedRestoreChildren(view.Active, children)
		for _, child := range active {
			fmt.Fprintf(&childBuf, "- %s", child.Address)
			if child.Label != "" {
				fmt.Fprintf(&childBuf, " (%s)", child.Label)
			}
			fmt.Fprintf(&childBuf, ": %s; tier=%s; authority=%s", child.State, child.Tier, child.Authority)
			if child.Error != "" {
				fmt.Fprintf(&childBuf, "; error=%s", child.Error)
			}
			childBuf.WriteString("\n")
		}
		if !liveOnly {
			for _, name := range view.RecentInactive {
				for _, child := range children {
					if child.Address == name.Address {
						fmt.Fprintf(&childBuf, "- %s: %s\n", name, child.State)
						break
					}
				}
			}
			childBuf.WriteString(view.summary())
		}
		if omitted > 0 {
			fmt.Fprintf(&childBuf, "+%d more active children — call ws/agent.list\n", omitted)
		}
	}
	return childBuf.String()
}
