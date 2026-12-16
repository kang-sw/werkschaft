// Package codexshard routes Codex app-server RPCs for shared shard hosts.
package codexshard

import (
	"encoding/json"
	"errors"
	"strconv"
)

// Each route owns a newline-terminated frame. An empty destination writes
// physical stdin. All other destinations write one virtual stdout.
type route struct {
	child string
	line  []byte
}

// IDs have a separate byte limit, so the fixed-size metadata tables are
// bounded even if requests never complete. Only init and early notifications
// retain bodies. The host limits active children and transport queues.
const (
	maxChildren     = 8 // matches the host live-entry limit
	maxPending      = 1024
	maxChildPending = 128
	maxNative       = 256
	maxInitBytes    = 1 << 20
	maxEarlyBytes   = 2 << 20
	maxEarly        = 128
)

var (
	errChild    = errors.New("codexshard: unauthorized or out-of-order child RPC")
	errCapacity = errors.New("codexshard: pending request limit reached")
)

type virtual struct {
	name       string
	initID     json.RawMessage
	ready      bool
	opening    bool
	thread     string
	calls      map[string]bool
	approvals  map[string]bool
	native     []string
	nextNative int
}

type call struct {
	owner  *virtual // nil for a stopped open awaiting unsubscribe
	id     json.RawMessage
	method string
	resume string
	seq    uint64
}

func (req call) isOpen() bool { return req.method == "thread/start" || req.method == "thread/resume" }

type approval struct {
	owner  *virtual
	id     json.RawMessage
	method string
}

type earlyNotice struct {
	seq    uint64
	line   []byte
	native string
}

// The host serializes all calls to a router and calls stop on child errors.
// Never infer the owner of an unsolicited thread from admission order.
type router struct {
	version   string
	seq       uint64
	children  map[string]*virtual
	threads   map[string]*virtual
	native    map[string]*virtual
	pending   map[string]call
	approvals map[string]approval

	initKey   string
	initReply wire
	privacy   privacy

	resuming               map[string]bool
	opening                int
	early                  map[string][]earlyNotice
	earlyCount, earlyBytes int
}

func newRouter(version string) *router {
	return &router{
		version: version, children: make(map[string]*virtual), threads: make(map[string]*virtual),
		native: make(map[string]*virtual), pending: make(map[string]call), approvals: make(map[string]approval),
		resuming: make(map[string]bool),
	}
}

func (r *router) add(child string) {
	if len(r.children) >= maxChildren || child == "" || len(child) > maxIDBytes || r.children[child] != nil {
		return
	}
	r.children[child] = &virtual{name: child, calls: make(map[string]bool), approvals: make(map[string]bool)}
}

func (r *router) nextID(kind string) json.RawMessage {
	r.seq++
	return quoted("wsmux/" + kind + "/" + strconv.FormatUint(r.seq, 10))
}

func (r *router) initialize(c *virtual, id json.RawMessage) ([]route, error) {
	if c.initID != nil || c.ready {
		return nil, errChild
	}
	if r.initReply != nil {
		c.ready = !r.initReply.failed()
		return []route{r.initReply.send(c.name, id)}, nil
	}
	c.initID = id
	if r.initKey != "" {
		return nil, nil
	}
	muxID := r.nextID("init")
	r.initKey = idKey(muxID)
	params, _ := json.Marshal(map[string]any{
		"clientInfo":   map[string]string{"name": "ws", "version": r.version},
		"capabilities": map[string]bool{"experimentalApi": true},
	})
	return []route{wire{"method": quoted("initialize"), "params": params}.send("", muxID)}, nil
}

func (r *router) finishInit(m wire) ([]route, error) {
	r.initReply = m
	r.initKey = ""
	var out []route
	if !m.failed() {
		out = append(out, wire{"method": quoted("initialized")}.send("", nil))
	}
	for _, c := range r.children {
		if c.initID != nil {
			out = append(out, m.send(c.name, c.initID))
			c.initID = nil
			c.ready = !m.failed()
		}
	}
	return out, nil
}

func (r *router) fromChild(child string, line []byte) ([]route, error) {
	c := r.children[child]
	if c == nil {
		return nil, errChild
	}
	m, method, key, err := readWire(line)
	if err != nil {
		return nil, err
	}
	if r.privacy.unsafeIdentity(text(m["id"])) {
		return nil, errChild
	}
	if method == "initialized" && key == "" {
		return nil, nil
	}
	if key == "" {
		return nil, errChild
	}
	if method == "initialize" {
		return r.initialize(c, m["id"])
	}
	if !c.ready {
		return nil, errChild
	}
	if method == "" {
		a, ok := r.approvals[key]
		if !ok || a.owner != c {
			return nil, errChild
		}
		r.clearApproval(key, c)
		return []route{m.send("", a.id)}, nil
	}
	if len(r.pending) >= maxPending || len(c.calls) >= maxChildPending {
		return nil, errCapacity
	}
	var params wire
	if m["params"] != nil && json.Unmarshal(m["params"], &params) != nil {
		return nil, errProtocol
	}
	thread := text(params["threadId"])
	req := call{owner: c, id: m["id"], method: method}
	switch method {
	case "thread/start", "thread/resume":
		if c.opening || c.thread != "" {
			return nil, errChild
		}
		if method == "thread/resume" {
			if !validThread(thread) || r.inUse(thread) || len(r.early[thread]) > 0 || params["path"] != nil || params["history"] != nil {
				return nil, errChild
			}
			req.resume = thread
		} else if params["threadId"] != nil {
			return nil, errChild
		}
		if err := r.privacy.remember(params["config"]); err != nil {
			return nil, err
		}
		if r.privacy.unsafeIdentity(text(m["id"])) {
			return nil, errChild
		}
		if req.resume != "" {
			r.resuming[thread] = true
		}
		c.opening = true
		r.opening++
	case "model/list":
		if params["threadId"] != nil {
			return nil, errChild
		}
	case "turn/start", "turn/steer", "turn/interrupt", "thread/compact/start", "thread/read":
		if c.thread == "" || thread != c.thread {
			return nil, errChild
		}
	default:
		return nil, errChild
	}
	id := r.nextID("client")
	req.seq = r.seq
	muxKey := idKey(id)
	r.pending[muxKey] = req
	c.calls[muxKey] = true
	return []route{m.send("", id)}, nil
}

func (r *router) fromHost(line []byte) ([]route, error) {
	m, method, key, err := readWire(line)
	if err != nil {
		return nil, err
	}
	preMask := hostPreMaskID(m, method, key)
	if err := r.privacy.scrub(m); err != nil {
		return nil, err
	}
	if err := tagPreMaskID(m, preMask); err != nil {
		return nil, err
	}
	if method == "" {
		if key == r.initKey {
			if len(line) > maxInitBytes {
				return nil, errCapacity
			}
			return r.finishInit(m)
		}
		req, ok := r.pending[key]
		if !ok {
			return nil, nil // unsubscribe, duplicate or stopped child
		}
		delete(r.pending, key)
		if req.owner != nil {
			delete(req.owner.calls, key)
		}
		if req.isOpen() {
			return r.finishOpen(m, req)
		}
		if req.method == "thread/read" && !m.failed() {
			var result struct{ Thread struct{ ID string } }
			if json.Unmarshal(m["result"], &result) != nil || result.Thread.ID != "" && result.Thread.ID != req.owner.thread {
				return nil, errProtocol
			}
		}
		return []route{m.send(req.owner.name, req.id)}, nil
	}

	var p struct {
		ThreadID  string                               `json:"threadId"`
		Thread    struct{ ID string }                  `json:"thread"`
		RequestID json.RawMessage                      `json:"requestId"`
		Item      struct{ Type, AgentThreadID string } `json:"item"`
	}
	if key == "" && method == "account/rateLimits/updated" {
		var out []route
		for child := range r.children {
			out = append(out, m.send(child, nil))
		}
		return out, nil
	}
	if json.Unmarshal(m["params"], &p) != nil || (!validThread(p.ThreadID) && method != "thread/started") {
		if key != "" {
			return []route{refuse(m["id"])}, nil
		}
		return nil, nil
	}
	if key != "" {
		return r.serverRequest(m, method, key, r.threads[p.ThreadID])
	}
	thread := p.ThreadID
	if method == "thread/started" {
		if !validThread(p.Thread.ID) || thread != "" && thread != p.Thread.ID {
			return nil, nil
		}
		thread = p.Thread.ID
	}
	var native string
	if (method == "item/started" || method == "item/completed") && p.Item.Type == "subAgentActivity" {
		native = p.Item.AgentThreadID
	}
	c := r.threads[thread]
	if c == nil && method == "thread/tokenUsage/updated" {
		c = r.native[thread]
	}
	if c == nil {
		if r.opening > 0 && (method == "thread/started" || r.resuming[thread] || len(r.early[thread]) > 0) {
			r.buffer(thread, m, native)
		}
		return nil, nil
	}
	if method == "serverRequest/resolved" {
		id := idKey(p.RequestID)
		if a, ok := r.approvals[id]; ok {
			if a.owner != c {
				return nil, nil
			}
			r.clearApproval(id, c)
		}
	}
	r.trackNative(c, native)
	return []route{m.send(c.name, nil)}, nil
}

func (r *router) serverRequest(m wire, method, key string, c *virtual) ([]route, error) {
	if _, exists := r.approvals[key]; exists {
		return nil, errProtocol // two outstanding requests cannot share a physical ID
	}
	if c == nil {
		return []route{refuse(m["id"])}, nil
	}
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval",
		"item/permissions/requestApproval", "mcpServer/elicitation/request", "item/tool/requestUserInput":
	default:
		return []route{refuse(m["id"])}, nil
	}
	if len(c.approvals) >= maxChildPending || len(r.approvals) >= maxPending {
		return []route{decline(method, m["id"])}, nil
	}
	r.approvals[key] = approval{owner: c, id: m["id"], method: method}
	c.approvals[key] = true
	return []route{m.send(c.name, nil)}, nil
}

func (r *router) clearApproval(key string, c *virtual) {
	delete(r.approvals, key)
	delete(c.approvals, key)
}

func (r *router) inUse(thread string) bool {
	return r.threads[thread] != nil || r.resuming[thread] || r.native[thread] != nil
}

func (r *router) trackNative(c *virtual, id string) {
	if !validThread(id) || r.inUse(id) {
		return
	}
	if len(c.native) < maxNative {
		c.native = append(c.native, id)
	} else {
		delete(r.native, c.native[c.nextNative])
		c.native[c.nextNative] = id
		c.nextNative = (c.nextNative + 1) % maxNative
	}
	r.native[id] = c
}

// Unsolicited events can precede an open response. Bound speculative storage
// and replay only events observed after the matching request was submitted.
func (r *router) buffer(thread string, m wire, native string) {
	if r.earlyCount >= maxEarly {
		return
	}
	line := m.send("", nil).line
	if len(line) > maxEarlyBytes-r.earlyBytes {
		return
	}
	if r.early == nil {
		r.early = make(map[string][]earlyNotice)
	}
	if !validThread(native) {
		native = ""
	}
	r.early[thread] = append(r.early[thread], earlyNotice{r.seq, line, native})
	r.earlyBytes += len(line)
	r.earlyCount++
}

// A stopped open needs only its physical ID and resume reservation. Stop
// buffering immediately, even if the server never sends the response.
func (r *router) endOpening(c *virtual) {
	c.opening = false
	r.opening--
	if r.opening == 0 {
		r.early = nil
		r.earlyBytes = 0
		r.earlyCount = 0
	}
}

func (r *router) takeEarly(thread string) []earlyNotice {
	events := r.early[thread]
	delete(r.early, thread)
	for _, e := range events {
		r.earlyBytes -= len(e.line)
	}
	r.earlyCount -= len(events)
	return events
}

func (r *router) finishOpen(m wire, req call) ([]route, error) {
	c := req.owner
	if c != nil {
		defer r.endOpening(c)
	}
	delete(r.resuming, req.resume)
	if m.failed() {
		if req.resume != "" {
			r.takeEarly(req.resume)
		}
		if c == nil {
			return nil, nil
		}
		return []route{m.send(c.name, req.id)}, nil
	}
	var result struct{ Thread struct{ ID string } }
	if json.Unmarshal(m["result"], &result) != nil || !validThread(result.Thread.ID) {
		return nil, errProtocol // a successful subscription with no routable ID
	}
	thread := result.Thread.ID
	// Never expose another session's open result or unsubscribe its thread.
	if r.inUse(thread) {
		if c == nil {
			return nil, nil
		}
		return []route{wire{"error": json.RawMessage(`{"code":-32603,"message":"Codex thread already in use"}`)}.send(c.name, req.id)}, nil
	}
	events := r.takeEarly(thread)
	if c == nil {
		return []route{r.unsubscribe(thread)}, nil
	}
	if req.resume != "" && req.resume != thread {
		return nil, errProtocol
	}
	c.thread = thread
	r.threads[thread] = c
	// The mapper needs the open result before it will accept thread events.
	out := []route{m.send(c.name, req.id)}
	for _, e := range events {
		if e.seq >= req.seq {
			r.trackNative(c, e.native)
			out = append(out, route{child: c.name, line: e.line})
		}
	}
	return out, nil
}

func (r *router) unsubscribe(thread string) route {
	params, _ := json.Marshal(map[string]string{"threadId": thread})
	return wire{"method": quoted("thread/unsubscribe"), "params": params}.send("", r.nextID("unsubscribe"))
}

func (r *router) stop(child string) []route {
	c := r.children[child]
	if c == nil {
		return nil
	}
	delete(r.children, child)
	for key := range c.calls {
		req := r.pending[key]
		if req.isOpen() {
			// Keep the reservation and a bounded tombstone until the host tells
			// us what to release. Child names can be reused in the meantime.
			r.endOpening(c)
			req.owner = nil
			req.id = nil
			r.pending[key] = req
		} else {
			delete(r.pending, key)
		}
	}
	for _, id := range c.native {
		delete(r.native, id)
	}
	var out []route
	for key := range c.approvals {
		a := r.approvals[key]
		out = append(out, decline(a.method, a.id))
		r.clearApproval(key, c)
	}
	if c.thread != "" {
		delete(r.threads, c.thread)
		out = append(out, r.unsubscribe(c.thread))
	}
	return out
}
