// Package acpshard implements ACP JSON-RPC multiplexing for shared shard hosts.
package acpshard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const (
	defaultMaxTrackedRequests = 1024
	defaultMaxTrackedBytes    = 1 << 20
	defaultMaxInitResultBytes = 1 << 20
	defaultMaxSessionIDBytes  = 512
	trackedEntryOverheadBytes = 64
	methodInitialize          = "initialize"
	methodSessionNew          = "session/new"
	methodSessionResume       = "session/resume"
	methodSessionClose        = "session/close"
	methodRequestPermission   = "session/request_permission"
	methodSessionUpdate       = "session/update"
	jsonRPCMethodNotFoundCode = -32601
	jsonRPCInternalErrorCode  = -32603
)

type initPhase uint8

const (
	initNone initPhase = iota
	initPending
	initCached
)

type reqKind uint8

const (
	reqOther reqKind = iota
	reqInit
	reqNew
	reqResume
)

// route targets either the physical shard host (child == "") or a named virtual
// child. line never carries a trailing newline.
type route struct {
	child string
	line  []byte
}

type childState struct {
	sessionID   string
	opening     bool
	initPending bool
	// mcpAlias is seeded only by Host.Start; ensureChild never sets it.
	mcpAlias string
}

type initWaiter struct {
	child string
	rawID json.RawMessage
	bytes int
}

type pendingReq struct {
	kind      reqKind
	child     string
	rawID     json.RawMessage
	resumeSID string
	stopped   bool
	bytes     int
}

type pendingPerm struct {
	seq       uint64
	child     string
	hostRawID json.RawMessage
	bytes     int
}

// router multiplexes ACP JSON-RPC lines between virtual children and a single
// physical host process. Its zero value is usable. Callers must serialize all
// method calls on a single owner goroutine.
type router struct {
	maxRequests     int
	maxBytes        int
	maxInitBytes    int
	maxSessionIDLen int

	seq          uint64
	permSeq      uint64
	trackedBytes int

	initState   initPhase
	initResult  json.RawMessage
	initWaiters []initWaiter

	children map[string]*childState
	sessions map[string]string
	pending  map[string]*pendingReq
	perms    map[string]*pendingPerm
}

func (r *router) requestLimit() int {
	if r.maxRequests > 0 {
		return r.maxRequests
	}
	return defaultMaxTrackedRequests
}

func (r *router) byteLimit() int {
	if r.maxBytes > 0 {
		return r.maxBytes
	}
	return defaultMaxTrackedBytes
}

func (r *router) initByteLimit() int {
	if r.maxInitBytes > 0 {
		return r.maxInitBytes
	}
	return defaultMaxInitResultBytes
}

func (r *router) sessionIDLimit() int {
	if r.maxSessionIDLen > 0 {
		return r.maxSessionIDLen
	}
	return defaultMaxSessionIDBytes
}

func (r *router) trackedCount() int {
	return len(r.pending) + len(r.initWaiters) + len(r.perms)
}

func (r *router) canTrack(extraBytes int) bool {
	return r.trackedCount()+1 <= r.requestLimit() && r.trackedBytes+extraBytes <= r.byteLimit()
}

// ensureChild creates child state on first use; it never touches mcpAlias.
func (r *router) ensureChild(child string) *childState {
	if r.children == nil {
		r.children = make(map[string]*childState)
	}
	c := r.children[child]
	if c == nil {
		c = &childState{}
		r.children[child] = c
	}
	return c
}

const (
	mcpAliasDomainReply = "ws-acp-mcp-alias-v1:"
	mcpAliasDomainChild = "ws-acp-mcp-alias-v1-child:"
)

// MCPReplyAlias derives the exact ws_<8hex> MCP server alias for a
// session reply_id: "ws_"+hex(SHA-256("ws-acp-mcp-alias-v1:"+replyID)[:4]).
// Adapters that must recognize this session's alias-prefixed tool names
// (and no other session's) share this derivation instead of trusting any
// ws_<8hex>-shaped server name.
func MCPReplyAlias(replyID string) string {
	sum := sha256.Sum256([]byte(mcpAliasDomainReply + replyID))
	return "ws_" + hex.EncodeToString(sum[:4])
}

// mcpAliasForChild derives ws_<8hex> from reply_id in session (via
// MCPReplyAlias), so it survives recycle/resume/handoff. Without a usable
// reply_id it falls back to a separate domain keyed on childID (never the
// shared literal "ws"); that fallback rotates when the ChildID incarnation
// rotates. Both truncate to 32 bits, so distinct inputs can collide --
// accepted for the few children concurrent on one slot.
func mcpAliasForChild(childID string, session json.RawMessage) string {
	domain, key := mcpAliasDomainChild, childID
	var parsed struct {
		ReplyID string `json:"reply_id"`
	}
	if json.Unmarshal(session, &parsed) == nil && parsed.ReplyID != "" {
		return MCPReplyAlias(parsed.ReplyID)
	}
	sum := sha256.Sum256([]byte(domain + key))
	return "ws_" + hex.EncodeToString(sum[:4])
}

// mcpAlias returns the seeded alias, or the ChildID fallback computed on
// the fly. It never mutates childState; only Host.Start seeds.
func (r *router) mcpAlias(child string) string {
	if c := r.children[child]; c != nil && c.mcpAlias != "" {
		return c.mcpAlias
	}
	return mcpAliasForChild(child, nil)
}

func rawObject(raw json.RawMessage) map[string]json.RawMessage {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	return obj
}

func stringField(obj map[string]json.RawMessage, field string) (string, bool) {
	var s string
	if raw, ok := obj[field]; !ok || json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

// jsonString encodes via the JSON encoder; strconv.Quote is Go syntax
// and is unsafe for arbitrary tool suffixes.
func jsonString(s string) json.RawMessage {
	b, _ := marshalLine(s)
	return b
}

// rewriteOutboundMCPNames rewrites exact "ws" mcpServers entries to
// alias. Values stay RawMessage, so other entries/fields keep their
// bytes and numeric precision. Runs before the request is marshaled.
func rewriteOutboundMCPNames(rawMap map[string]json.RawMessage, alias string) error {
	params := rawObject(rawMap["params"])
	if params == nil {
		return nil
	}
	var servers []json.RawMessage
	if json.Unmarshal(params["mcpServers"], &servers) != nil {
		return nil // not an array: leave for the host to judge
	}
	changed := false
	for i, entry := range servers {
		obj := rawObject(entry)
		if obj == nil {
			continue
		}
		if v, ok := stringField(obj, "name"); !ok || v != "ws" {
			continue
		}
		obj["name"] = jsonString(alias)
		out, err := marshalLine(obj)
		if err != nil {
			return err
		}
		servers[i] = out
		changed = true
	}
	if !changed {
		return nil
	}
	out, err := marshalLine(servers)
	if err != nil {
		return err
	}
	params["mcpServers"] = out
	out, err = marshalLine(params)
	if err != nil {
		return err
	}
	rawMap["params"] = out
	return nil
}

// rewriteToolInputs rewrites, in a toolCall/update object, the
// top-level ServerName of args/rawInput blobs from alias back to "ws"
// (RawMessage elsewhere preserves nested bytes/precision). With
// names, it also rewrites mcp_<alias>_<tool> to mcp_ws_<tool> in the
// first non-empty of name/title -- the mapper's tool-name fallback
// (title alone is display text when a name is present).
func rewriteToolInputs(obj map[string]json.RawMessage, alias string, names bool) bool {
	changed := false
	for _, field := range []string{"args", "rawInput"} {
		inner := rawObject(obj[field])
		if inner == nil {
			continue
		}
		if v, ok := stringField(inner, "ServerName"); !ok || v != alias {
			continue
		}
		inner["ServerName"] = jsonString("ws")
		if out, err := marshalLine(inner); err == nil {
			obj[field] = out
			changed = true
		}
	}
	if names {
		for _, field := range []string{"name", "title"} {
			v, ok := stringField(obj, field)
			if !ok || v == "" {
				continue
			}
			if rest, ok := strings.CutPrefix(v, "mcp_"+alias+"_"); ok && rest != "" {
				obj[field] = jsonString("mcp_ws_" + rest)
				changed = true
			}
			break
		}
	}
	return changed
}

// rewriteNestedTool applies rewriteToolInputs to params[field] in
// place. With names (a session/update payload), an explicit
// sessionUpdate that is not a mapper tool kind (tool_call /
// tool_call_update) leaves the payload intact; an absent/empty one
// still treats tool-shaped fields as a candidate. On any failure or
// non-match rawMap is left untouched.
func rewriteNestedTool(rawMap map[string]json.RawMessage, field, alias string, names bool) bool {
	params := rawObject(rawMap["params"])
	obj := rawObject(params[field])
	if obj == nil {
		return false
	}
	if names {
		if raw, present := obj["sessionUpdate"]; present {
			var kind string
			if json.Unmarshal(raw, &kind) != nil || (kind != "" && kind != "tool_call" && kind != "tool_call_update") {
				return false
			}
		}
	}
	if !rewriteToolInputs(obj, alias, names) {
		return false
	}
	out, err := marshalLine(obj)
	if err != nil {
		return false
	}
	params[field] = out
	out, err = marshalLine(params)
	if err != nil {
		return false
	}
	rawMap["params"] = out
	return true
}

func (r *router) nextMuxID() (rawKey string, quotedKey string) {
	r.seq++
	rawKey = "mux-" + strconv.FormatUint(r.seq, 10)
	return rawKey, strconv.Quote(rawKey)
}

func (r *router) nextPermID() (seq uint64, rawKey string, quotedKey string) {
	r.permSeq++
	rawKey = "mux-p-" + strconv.FormatUint(r.permSeq, 10)
	return r.permSeq, rawKey, strconv.Quote(rawKey)
}

// fromChild routes a single JSON-RPC line received from a virtual child.
func (r *router) fromChild(child string, line []byte) ([]route, error) {
	if child == "" {
		return nil, errors.New("acpshard: empty child id")
	}
	trimmed := bytes.TrimRight(line, "\r\n")
	rawMap, method, compactID, hasID, err := parseRPCMessage(trimmed)
	if err != nil {
		return nil, err
	}

	switch {
	case method != "" && hasID:
		return r.fromChildRequest(child, rawMap, method, compactID)
	case method != "":
		return r.fromChildNotification(child, trimmed, rawMap, method)
	case hasID:
		return r.fromChildResponse(child, rawMap, compactID)
	default:
		return nil, errors.New("acpshard: invalid json-rpc message from child")
	}
}

func (r *router) fromChildRequest(child string, rawMap map[string]json.RawMessage, method string, compactID []byte) ([]route, error) {
	if method == methodInitialize {
		return r.handleChildInitialize(child, rawMap, compactID)
	}

	var curSID string
	var curOpening bool
	if r.children != nil {
		if c := r.children[child]; c != nil {
			curSID = c.sessionID
			curOpening = c.opening
		}
	}

	var kind reqKind
	var resumeSID string
	switch method {
	case methodSessionNew:
		if curSID != "" || curOpening {
			return nil, fmt.Errorf("acpshard: child %q already has or is opening a session", child)
		}
		paramsObj, err := inspectParamsObject(rawMap["params"])
		if err != nil {
			return nil, err
		}
		if _, hasSID := paramsObj["sessionId"]; hasSID {
			return nil, fmt.Errorf("acpshard: child %q sent session/new carrying params.sessionId", child)
		}
		kind = reqNew
	case methodSessionResume:
		if curSID != "" || curOpening {
			return nil, fmt.Errorf("acpshard: child %q already has or is opening a session", child)
		}
		var sidErr error
		resumeSID, sidErr = extractValidatedSessionID(rawMap["params"], r.sessionIDLimit())
		if sidErr != nil {
			return nil, fmt.Errorf("acpshard: session/resume %w", sidErr)
		}
		if resumeSID == "" {
			return nil, errors.New("acpshard: session/resume missing params.sessionId")
		}
		if owner, exists := r.sessions[resumeSID]; exists && owner != child {
			return nil, fmt.Errorf("acpshard: session %q already bound to %q", resumeSID, owner)
		}
		if r.sessions[resumeSID] == child {
			return nil, fmt.Errorf("acpshard: session %q already bound", resumeSID)
		}
		kind = reqResume
	default:
		if err := validateChildSessionParam(child, curSID, method, rawMap["params"], r.sessionIDLimit()); err != nil {
			return nil, err
		}
	}

	entryBytes := len(compactID) + len(child) + len(method) + len(resumeSID) + trackedEntryOverheadBytes
	if !r.canTrack(entryBytes) {
		return nil, errors.New("acpshard: tracked request capacity exceeded")
	}

	// Rewrite before marshaling/ensureChild (see rewriteOutboundMCPNames).
	if kind == reqNew || kind == reqResume {
		if err := rewriteOutboundMCPNames(rawMap, r.mcpAlias(child)); err != nil {
			return nil, err
		}
	}

	_, quotedMuxID := r.nextMuxID()
	rawMap["id"] = json.RawMessage(quotedMuxID)
	outLine, err := marshalLine(rawMap)
	if err != nil {
		return nil, err
	}

	c := r.ensureChild(child)
	switch kind {
	case reqNew:
		c.opening = true
	case reqResume:
		c.sessionID = resumeSID
		c.opening = true
		if r.sessions == nil {
			r.sessions = make(map[string]string)
		}
		r.sessions[resumeSID] = child
	}

	if r.pending == nil {
		r.pending = make(map[string]*pendingReq)
	}
	r.pending[quotedMuxID] = &pendingReq{
		kind:      kind,
		child:     child,
		rawID:     bytes.Clone(compactID),
		resumeSID: resumeSID,
		bytes:     entryBytes,
	}
	r.trackedBytes += entryBytes
	return []route{{child: "", line: outLine}}, nil
}

func (r *router) handleChildInitialize(child string, rawMap map[string]json.RawMessage, compactID []byte) ([]route, error) {
	if r.children != nil {
		if c := r.children[child]; c != nil && c.initPending {
			return nil, fmt.Errorf("acpshard: child %q already has a pending initialize", child)
		}
	}

	if r.initState == initCached {
		if len(compactID)+len(child)+trackedEntryOverheadBytes > r.byteLimit() {
			return nil, errors.New("acpshard: initialize id exceeds maximum size")
		}
		r.ensureChild(child)
		resp, err := makeResultResponse(compactID, r.initResult)
		if err != nil {
			return nil, err
		}
		return []route{{child: child, line: resp}}, nil
	}

	waiterBytes := len(compactID) + len(child) + trackedEntryOverheadBytes
	if r.initState == initPending {
		if !r.canTrack(waiterBytes) {
			return nil, errors.New("acpshard: tracked request capacity exceeded")
		}
		c := r.ensureChild(child)
		c.initPending = true
		r.initWaiters = append(r.initWaiters, initWaiter{
			child: child,
			rawID: bytes.Clone(compactID),
			bytes: waiterBytes,
		})
		r.trackedBytes += waiterBytes
		return nil, nil
	}

	reqBytes := len(methodInitialize) + trackedEntryOverheadBytes
	if r.trackedCount()+2 > r.requestLimit() || r.trackedBytes+waiterBytes+reqBytes > r.byteLimit() {
		return nil, errors.New("acpshard: tracked request capacity exceeded")
	}

	_, quotedMuxID := r.nextMuxID()
	rawMap["id"] = json.RawMessage(quotedMuxID)
	outLine, err := marshalLine(rawMap)
	if err != nil {
		return nil, err
	}

	c := r.ensureChild(child)
	c.initPending = true
	r.initState = initPending
	r.initWaiters = append(r.initWaiters, initWaiter{
		child: child,
		rawID: bytes.Clone(compactID),
		bytes: waiterBytes,
	})
	if r.pending == nil {
		r.pending = make(map[string]*pendingReq)
	}
	r.pending[quotedMuxID] = &pendingReq{
		kind:  reqInit,
		bytes: reqBytes,
	}
	r.trackedBytes += waiterBytes + reqBytes
	return []route{{child: "", line: outLine}}, nil
}

func (r *router) fromChildNotification(child string, trimmed []byte, rawMap map[string]json.RawMessage, method string) ([]route, error) {
	if method == methodSessionNew || method == methodSessionResume {
		return nil, fmt.Errorf("acpshard: child %q sent %s without json-rpc id", child, method)
	}
	var curSID string
	if r.children != nil {
		if c := r.children[child]; c != nil {
			curSID = c.sessionID
		}
	}
	if err := validateChildSessionParam(child, curSID, method, rawMap["params"], r.sessionIDLimit()); err != nil {
		return nil, err
	}
	r.ensureChild(child)
	return []route{{child: "", line: bytes.Clone(trimmed)}}, nil
}

func (r *router) fromChildResponse(child string, rawMap map[string]json.RawMessage, compactID []byte) ([]route, error) {
	if !hasResponsePayload(rawMap) {
		return nil, errors.New("acpshard: response missing result and error")
	}
	permKey := string(compactID)
	perm := r.perms[permKey]
	if perm == nil || perm.child != child {
		return nil, fmt.Errorf("acpshard: unknown or unauthorized permission response id %s for child %q", permKey, child)
	}
	delete(r.perms, permKey)
	r.trackedBytes -= perm.bytes

	rawMap["id"] = perm.hostRawID
	outLine, err := marshalLine(rawMap)
	if err != nil {
		return nil, err
	}
	return []route{{child: "", line: outLine}}, nil
}

// fromHost routes a single JSON-RPC line received from the physical host process.
func (r *router) fromHost(line []byte) ([]route, error) {
	trimmed := bytes.TrimRight(line, "\r\n")
	rawMap, method, compactID, hasID, err := parseRPCMessage(trimmed)
	if err != nil {
		return nil, err
	}

	switch {
	case method != "" && hasID:
		return r.fromHostRequest(rawMap, method, compactID)
	case method != "":
		return r.fromHostNotification(trimmed, rawMap, method)
	case hasID:
		return r.fromHostResponse(rawMap, compactID)
	default:
		return nil, errors.New("acpshard: invalid json-rpc message from host")
	}
}

func (r *router) fromHostRequest(rawMap map[string]json.RawMessage, method string, compactID []byte) ([]route, error) {
	if method != methodRequestPermission {
		resp, err := makeMethodNotFound(compactID, method)
		if err != nil {
			return nil, err
		}
		return []route{{child: "", line: resp}}, nil
	}

	sid, _ := extractValidatedSessionID(rawMap["params"], r.sessionIDLimit())
	child := ""
	if sid != "" {
		child = r.sessions[sid]
	}
	permBytes := len(compactID) + len(child) + trackedEntryOverheadBytes
	if child == "" || r.children[child] == nil || !r.canTrack(permBytes) {
		resp, err := makePermCancel(compactID)
		if err != nil {
			return nil, err
		}
		return []route{{child: "", line: resp}}, nil
	}

	seq, _, quotedPermID := r.nextPermID()
	rawMap["id"] = json.RawMessage(quotedPermID)
	rewriteNestedTool(rawMap, "toolCall", r.mcpAlias(child), false)
	outLine, err := marshalLine(rawMap)
	if err != nil {
		return nil, err
	}

	if r.perms == nil {
		r.perms = make(map[string]*pendingPerm)
	}
	r.perms[quotedPermID] = &pendingPerm{
		seq:       seq,
		child:     child,
		hostRawID: bytes.Clone(compactID),
		bytes:     permBytes,
	}
	r.trackedBytes += permBytes
	return []route{{child: child, line: outLine}}, nil
}

func (r *router) fromHostNotification(trimmed []byte, rawMap map[string]json.RawMessage, method string) ([]route, error) {
	sid, _ := extractValidatedSessionID(rawMap["params"], r.sessionIDLimit())
	if sid == "" {
		return nil, nil
	}
	child := r.sessions[sid]
	if child == "" || r.children[child] == nil {
		return nil, nil
	}
	passthrough := []route{{child: child, line: bytes.Clone(trimmed)}}
	if method != methodSessionUpdate {
		return passthrough, nil
	}
	alias := r.mcpAlias(child)
	// Fast gate: the plain alias, or any \u escape (a valid JSON
	// string may escape alias chars). Common no-alias/no-escape
	// traffic stays on this byte-stable passthrough; structural
	// non-matches below also fall back to it.
	if alias == "" || (!bytes.Contains(trimmed, []byte(alias)) && !bytes.Contains(trimmed, []byte(`\u`))) {
		return passthrough, nil
	}
	if rewriteNestedTool(rawMap, "update", alias, true) {
		if outLine, err := marshalLine(rawMap); err == nil {
			return []route{{child: child, line: outLine}}, nil
		}
	}
	return passthrough, nil
}

func (r *router) fromHostResponse(rawMap map[string]json.RawMessage, compactID []byte) ([]route, error) {
	if !hasResponsePayload(rawMap) {
		return nil, errors.New("acpshard: host response missing result and error")
	}
	key := string(compactID)
	req := r.pending[key]
	if req == nil {
		return nil, nil
	}
	delete(r.pending, key)
	r.trackedBytes -= req.bytes

	hasErr := hasNonNullError(rawMap)
	switch req.kind {
	case reqInit:
		return r.handleHostInitializeResponse(rawMap, hasErr)
	case reqNew:
		return r.handleHostNewSessionResponse(req, rawMap, hasErr)
	case reqResume:
		return r.handleHostResumeSessionResponse(req, rawMap, hasErr)
	default:
		if req.stopped || r.children[req.child] == nil {
			return nil, nil
		}
		rawMap["id"] = req.rawID
		outLine, err := marshalLine(rawMap)
		if err != nil {
			return nil, err
		}
		return []route{{child: req.child, line: outLine}}, nil
	}
}

func (r *router) handleHostInitializeResponse(rawMap map[string]json.RawMessage, hasErr bool) ([]route, error) {
	waiters := r.initWaiters
	r.initWaiters = nil
	for _, w := range waiters {
		r.trackedBytes -= w.bytes
		if c := r.children[w.child]; c != nil {
			c.initPending = false
		}
	}

	if hasErr {
		r.initResult = nil
		r.initState = initNone
		errPayload := compactRaw(rawMap["error"])
		oversized := len(errPayload) > r.initByteLimit()
		var out []route
		for _, w := range waiters {
			if r.children[w.child] == nil {
				continue
			}
			var resp []byte
			var err error
			if oversized {
				resp, err = makeErrorResponse(w.rawID, jsonRPCInternalErrorCode, "initialize error exceeds maximum size")
			} else {
				resp, err = makeErrorRawResponse(w.rawID, errPayload)
			}
			if err != nil {
				return nil, err
			}
			out = append(out, route{child: w.child, line: resp})
		}
		return out, nil
	}

	res := compactRaw(rawMap["result"])
	if len(res) == 0 {
		res = []byte("{}")
	}
	if len(res) > r.initByteLimit() {
		r.initResult = nil
		r.initState = initNone
		var out []route
		for _, w := range waiters {
			if r.children[w.child] == nil {
				continue
			}
			resp, err := makeErrorResponse(w.rawID, jsonRPCInternalErrorCode, "initialize result exceeds maximum size")
			if err != nil {
				return nil, err
			}
			out = append(out, route{child: w.child, line: resp})
		}
		return out, nil
	}

	r.initResult = bytes.Clone(res)
	r.initState = initCached

	var out []route
	for _, w := range waiters {
		if r.children[w.child] == nil {
			continue
		}
		resp, err := makeResultResponse(w.rawID, res)
		if err != nil {
			return nil, err
		}
		out = append(out, route{child: w.child, line: resp})
	}
	return out, nil
}

func (r *router) handleHostNewSessionResponse(req *pendingReq, rawMap map[string]json.RawMessage, hasErr bool) ([]route, error) {
	if req.stopped || r.children[req.child] == nil {
		if !hasErr {
			sid, err := extractValidatedSessionID(rawMap["result"], r.sessionIDLimit())
			if err == nil && sid != "" {
				if _, active := r.sessions[sid]; !active {
					closeID, _ := r.nextMuxID()
					closeLine, err := makeSessionClose(closeID, sid)
					if err != nil {
						return nil, err
					}
					return []route{{child: "", line: closeLine}}, nil
				}
			}
		}
		return nil, nil
	}

	c := r.children[req.child]
	c.opening = false
	if !hasErr {
		sid, err := extractValidatedSessionID(rawMap["result"], r.sessionIDLimit())
		if err != nil {
			return nil, fmt.Errorf("acpshard: session/new result %w", err)
		}
		if sid == "" {
			return nil, errors.New("acpshard: session/new result missing sessionId")
		}
		if owner, exists := r.sessions[sid]; exists {
			return nil, fmt.Errorf("acpshard: session/new returned sessionId %q already bound to %q", sid, owner)
		}
		c.sessionID = sid
		if r.sessions == nil {
			r.sessions = make(map[string]string)
		}
		r.sessions[sid] = req.child
	}

	rawMap["id"] = req.rawID
	outLine, err := marshalLine(rawMap)
	if err != nil {
		return nil, err
	}
	return []route{{child: req.child, line: outLine}}, nil
}

func (r *router) handleHostResumeSessionResponse(req *pendingReq, rawMap map[string]json.RawMessage, hasErr bool) ([]route, error) {
	if req.stopped || r.children[req.child] == nil {
		return nil, nil
	}

	c := r.children[req.child]
	c.opening = false
	if hasErr {
		if c.sessionID == req.resumeSID {
			c.sessionID = ""
		}
		if r.sessions[req.resumeSID] == req.child {
			delete(r.sessions, req.resumeSID)
		}
	} else {
		sid, err := extractValidatedSessionID(rawMap["result"], r.sessionIDLimit())
		if err != nil {
			return nil, fmt.Errorf("acpshard: session/resume result %w", err)
		}
		if sid != "" && sid != c.sessionID {
			return nil, fmt.Errorf("acpshard: session/resume returned mismatched sessionId %q (bound %q)", sid, c.sessionID)
		}
	}

	rawMap["id"] = req.rawID
	outLine, err := marshalLine(rawMap)
	if err != nil {
		return nil, err
	}
	return []route{{child: req.child, line: outLine}}, nil
}

// stop tears down a virtual child, cancelling any pending permission requests
// before closing its bound session on the physical host.
func (r *router) stop(child string) []route {
	if child == "" || r.children == nil {
		return nil
	}
	c := r.children[child]
	if c == nil {
		return nil
	}

	var out []route
	var childPerms []*pendingPerm
	for key, p := range r.perms {
		if p.child == child {
			childPerms = append(childPerms, p)
			delete(r.perms, key)
			r.trackedBytes -= p.bytes
		}
	}
	slices.SortFunc(childPerms, func(a, b *pendingPerm) int {
		if a.seq < b.seq {
			return -1
		}
		if a.seq > b.seq {
			return 1
		}
		return 0
	})
	for _, p := range childPerms {
		if cancelLine, err := makePermCancel(p.hostRawID); err == nil {
			out = append(out, route{child: "", line: cancelLine})
		}
	}

	if c.sessionID != "" {
		if r.sessions[c.sessionID] == child {
			delete(r.sessions, c.sessionID)
		}
		closeID, _ := r.nextMuxID()
		if closeLine, err := makeSessionClose(closeID, c.sessionID); err == nil {
			out = append(out, route{child: "", line: closeLine})
		}
	}

	if len(r.initWaiters) > 0 {
		kept := r.initWaiters[:0]
		for _, w := range r.initWaiters {
			if w.child == child {
				r.trackedBytes -= w.bytes
				continue
			}
			kept = append(kept, w)
		}
		if len(kept) == 0 {
			r.initWaiters = nil
		} else {
			r.initWaiters = kept
		}
	}

	for key, req := range r.pending {
		if req.child != child {
			continue
		}
		if req.kind == reqNew {
			req.stopped = true
			continue
		}
		delete(r.pending, key)
		r.trackedBytes -= req.bytes
	}

	delete(r.children, child)
	return out
}

func validateChildSessionParam(child, boundSID, method string, rawParams json.RawMessage, maxSessionIDLen int) error {
	if !strings.HasPrefix(method, "session/") {
		return fmt.Errorf("acpshard: child %q sent unsupported non-session method %s", child, method)
	}
	paramSID, err := extractValidatedSessionID(rawParams, maxSessionIDLen)
	if err != nil {
		return fmt.Errorf("acpshard: child %q sent %s with %w", child, method, err)
	}
	if boundSID == "" {
		return fmt.Errorf("acpshard: child %q sent %s before session binding", child, method)
	}
	if paramSID == "" || paramSID != boundSID {
		return fmt.Errorf("acpshard: child %q sent %s with sessionId %q (bound %q)", child, method, paramSID, boundSID)
	}
	return nil
}

func parseRPCMessage(line []byte) (map[string]json.RawMessage, string, []byte, bool, error) {
	if len(line) == 0 {
		return nil, "", nil, false, errors.New("acpshard: empty line")
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(line, &rawMap); err != nil {
		return nil, "", nil, false, err
	}
	if rawMap == nil {
		return nil, "", nil, false, errors.New("acpshard: json-rpc line must be an object")
	}

	var method string
	if methodRaw, ok := rawMap["method"]; ok {
		if err := json.Unmarshal(methodRaw, &method); err != nil || method == "" {
			return nil, "", nil, false, errors.New("acpshard: invalid json-rpc method")
		}
	}

	var compactID []byte
	var hasID bool
	if idRaw, ok := rawMap["id"]; ok {
		cid := compactRaw(idRaw)
		if len(cid) > 0 && !bytes.Equal(cid, []byte("null")) {
			if cid[0] != '"' && cid[0] != '-' && (cid[0] < '0' || cid[0] > '9') {
				return nil, "", nil, false, errors.New("acpshard: invalid json-rpc id")
			}
			compactID = cid
			hasID = true
		}
	}

	return rawMap, method, compactID, hasID, nil
}

func inspectParamsObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	c := compactRaw(raw)
	if len(c) == 0 || bytes.Equal(c, []byte("null")) {
		return nil, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(c, &obj); err != nil {
		return nil, errors.New("acpshard: params must be a json object")
	}
	return obj, nil
}

func extractValidatedSessionID(raw json.RawMessage, maxBytes int) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return "", nil
	}
	if maxBytes > 0 && len(p.SessionID) > maxBytes {
		return "", fmt.Errorf("sessionId exceeds maximum length (%d > %d)", len(p.SessionID), maxBytes)
	}
	return p.SessionID, nil
}

func hasResponsePayload(rawMap map[string]json.RawMessage) bool {
	if _, ok := rawMap["result"]; ok {
		return true
	}
	return hasNonNullError(rawMap)
}

func hasNonNullError(rawMap map[string]json.RawMessage) bool {
	errRaw, ok := rawMap["error"]
	if !ok {
		return false
	}
	c := compactRaw(errRaw)
	return len(c) > 0 && !bytes.Equal(c, []byte("null"))
}

func compactRaw(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return nil
	}
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return bytes.Clone(raw)
	}
	return b.Bytes()
}

func marshalLine(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\r\n"), nil
}

var permCancelResult = json.RawMessage(`{"outcome":{"outcome":"cancelled"}}`)

func makeResultResponse(id, result json.RawMessage) ([]byte, error) {
	return marshalLine(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func makePermCancel(id json.RawMessage) ([]byte, error) {
	return makeResultResponse(id, permCancelResult)
}

func makeErrorResponse(id json.RawMessage, code int, message string) ([]byte, error) {
	return marshalLine(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	})
}

func makeErrorRawResponse(id, rawErr json.RawMessage) ([]byte, error) {
	return marshalLine(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   rawErr,
	})
}

func makeMethodNotFound(id json.RawMessage, method string) ([]byte, error) {
	return makeErrorResponse(id, jsonRPCMethodNotFoundCode, "method not found: "+method)
}

func makeSessionClose(id, sessionID string) ([]byte, error) {
	return marshalLine(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  methodSessionClose,
		"params":  map[string]any{"sessionId": sessionID},
	})
}
