package mcp

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// The tracker names tool calls beside a heap capture. It holds registered tool
// names, times and sizes only: never arguments, results, session keys, request
// ids, client names or unregistered tool names.

const (
	callTrackerRing  = 64
	callTrackerSlow  = time.Second
	callTrackerLarge = 1 << 20
	unknownToolName  = "unknown"
)

// CallTracker records the MCP calls in flight and the recent slow or large
// ones. One is shared by every hosted server of a daemon.
type CallTracker struct {
	now func() time.Time

	mu       sync.Mutex
	inFlight map[*trackedCall]struct{}
	done     [callTrackerRing]wsdashboard.ProfileCall
	next     int
	count    int
}

// NewCallTracker returns an empty tracker.
func NewCallTracker() *CallTracker {
	return &CallTracker{now: time.Now, inFlight: map[*trackedCall]struct{}{}}
}

// trackedCall is one call's handle. A nil handle is inert.
type trackedCall struct {
	tracker  *CallTracker
	start    time.Time // keeps the monotonic reading for the duration
	reqBytes int64
	// respBytes belongs to the dispatching goroutine; Snapshot never reads it.
	respBytes int64
	name      string // guarded by tracker.mu
}

func (t *CallTracker) begin(reqBytes int) *trackedCall {
	call := &trackedCall{tracker: t, start: t.now(), reqBytes: int64(reqBytes), name: unknownToolName}
	t.mu.Lock()
	t.inFlight[call] = struct{}{}
	t.mu.Unlock()
	return call
}

// setToolName names the call once, and only for a registered tool. The stored
// string is the registry's, so no request memory is retained.
func (c *trackedCall) setToolName(name string) {
	if c == nil {
		return
	}
	tool, ok := readOnlyTool(name)
	if !ok {
		return
	}
	registered, ok := tool["name"].(string)
	if !ok {
		return
	}
	c.tracker.mu.Lock()
	if c.name == unknownToolName {
		c.name = registered
	}
	c.tracker.mu.Unlock()
}

func (c *trackedCall) setResponse(resp response) {
	if c == nil {
		return
	}
	c.respBytes = responseDataBytes(resp)
}

func (c *trackedCall) end() {
	if c == nil {
		return
	}
	t := c.tracker
	end := t.now()
	keep := end.Sub(c.start) >= callTrackerSlow || c.respBytes >= callTrackerLarge
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.inFlight, c)
	if !keep {
		return
	}
	entry := c.profile()
	entry.EndUnixMS, entry.RespBytes = end.UnixMilli(), c.respBytes
	t.done[t.next] = entry
	t.next = (t.next + 1) % callTrackerRing
	t.count = min(t.count+1, callTrackerRing)
}

// profile requires tracker.mu.
func (c *trackedCall) profile() wsdashboard.ProfileCall {
	return wsdashboard.ProfileCall{ToolName: c.name, StartUnixMS: c.start.UnixMilli(), ReqBytes: c.reqBytes}
}

// Snapshot returns caller-owned copies of both lists, ordered by start time.
func (t *CallTracker) Snapshot() wsdashboard.ProfileCalls {
	t.mu.Lock()
	inFlight := make([]wsdashboard.ProfileCall, 0, len(t.inFlight))
	for call := range t.inFlight {
		inFlight = append(inFlight, call.profile())
	}
	completed := make([]wsdashboard.ProfileCall, t.count)
	copy(completed, t.done[:t.count])
	t.mu.Unlock()

	byStart := func(a, b wsdashboard.ProfileCall) int { return cmp.Compare(a.StartUnixMS, b.StartUnixMS) }
	slices.SortStableFunc(inFlight, byStart)
	slices.SortStableFunc(completed, byStart)
	return wsdashboard.ProfileCalls{InFlight: inFlight, Completed: completed}
}

// responseDataBytes sums the text and image data of the in-memory result. It
// never marshals or copies content, which would allocate the memory being
// measured; a representation it does not know counts as 0.
func responseDataBytes(resp response) int64 {
	result, ok := resp.Result.(map[string]any)
	if !ok {
		return 0
	}
	var n int64
	switch blocks := result["content"].(type) {
	case []contentBlock:
		for i := range blocks {
			n += int64(len(blocks[i].Text) + len(blocks[i].Data))
		}
	case []map[string]string:
		for _, block := range blocks {
			n += int64(len(block["text"]) + len(block["data"]))
		}
	}
	return n
}
