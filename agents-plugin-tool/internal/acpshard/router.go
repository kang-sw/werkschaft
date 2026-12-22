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
	// mcpAlias is the deterministic ws_<8hex> alias seeded only by
	// Host.Start (under Host.mu) from the child's persistent session
	// identity. Router-internal paths must preserve it untouched:
	// ensureChild is creation-only and never sets or clears it.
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

// ensureChild returns the child's state, creating it on first use. It is
// creation-only with respect to the MCP alias: it never sets, overwrites,
// or clears childState.mcpAlias. Only Host.Start seeds the alias.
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

// mcpAliasDomainReply and mcpAliasDomainChild are the separate hash
// domains for the reply_id-derived alias and the ChildID fallback. The
// fallback domain keeps a ChildID-derived alias from ever colliding by
// construction with a reply_id-derived one for the same input string.
const (
	mcpAliasDomainReply = "ws-acp-mcp-alias-v1:"
	mcpAliasDomainChild = "ws-acp-mcp-alias-v1-child:"
	mcpServerNameWS     = "ws"
)

// mcpAliasForChild derives the deterministic ws_<8hex> MCP server alias
// for a child. When session carries a valid (non-empty string) reply_id,
// the alias is exactly "ws_" + hex(SHA-256(domain+reply_id)[:4]), so it
// survives child recycle, session/resume, and holder handoff for the same
// conversation. When reply_id is missing, empty, or unparseable, a
// per-child fallback keyed on childID under a separate hash domain is
// derived instead: the literal "ws" (or any constant alias) is never
// forwarded to a shared host. The fallback therefore rotates whenever
// the ChildID incarnation rotates, and -- like the primary derivation --
// carries the accepted 32-bit suffix collision margin across the small
// number of children concurrent on a single slot.
func mcpAliasForChild(childID string, session json.RawMessage) string {
	if replyID := replyIDFromSession(session); replyID != "" {
		sum := sha256.Sum256([]byte(mcpAliasDomainReply + replyID))
		return "ws_" + hex.EncodeToString(sum[:4])
	}
	sum := sha256.Sum256([]byte(mcpAliasDomainChild + childID))
	return "ws_" + hex.EncodeToString(sum[:4])
}

func replyIDFromSession(session json.RawMessage) string {
	if len(bytes.TrimSpace(session)) == 0 {
		return ""
	}
	var parsed struct {
		ReplyID string `json:"reply_id"`
	}
	if err := json.Unmarshal(session, &parsed); err != nil {
		return ""
	}
	return parsed.ReplyID
}

// effectiveMCPALias returns the child's seeded alias when Host.Start has
// seeded one. For a zero-value standalone router (no seeding path ran),
// it computes the ChildID fallback on the fly without mutating
// childState, so router-internal paths never set the alias.
func (r *router) effectiveMCPALias(child string) string {
	if r.children != nil {
		if c := r.children[child]; c != nil && c.mcpAlias != "" {
			return c.mcpAlias
		}
	}
	return mcpAliasForChild(child, nil)
}

// rewriteOutboundMCPServerNames rewrites params.mcpServers entries named
// exactly "ws" to the child's deterministic alias. Other entries and
// other fields pass through untouched (values stay json.RawMessage, so
// numbers and nested payloads are never decoded or re-encoded). It must
// run before the request line is marshaled for the host.
func rewriteOutboundMCPServerNames(rawMap map[string]json.RawMessage, alias string) error {
	paramsObj, err := inspectParamsObject(rawMap["params"])
	if err != nil || paramsObj == nil {
		return err
	}
	serversRaw, ok := paramsObj["mcpServers"]
	if !ok {
		return nil
	}
	var servers []json.RawMessage
	if err := json.Unmarshal(serversRaw, &servers); err != nil {
		return nil // not an array: leave the payload for the host to judge
	}
	changed := false
	for i, entryRaw := range servers {
		var entry map[string]json.RawMessage
		if err := json.Unmarshal(entryRaw, &entry); err != nil || entry == nil {
			continue
		}
		var name string
		if err := json.Unmarshal(entry["name"], &name); err != nil || name != mcpServerNameWS {
			continue
		}
		entry["name"] = json.RawMessage(strconv.Quote(alias))
		out, err := marshalLine(entry)
		if err != nil {
			return err
		}
		servers[i] = out
		changed = true
	}
	if !changed {
		return nil
	}
	serversOut, err := marshalLine(servers)
	if err != nil {
		return err
	}
	paramsObj["mcpServers"] = serversOut
	paramsOut, err := marshalLine(paramsObj)
	if err != nil {
		return err
	}
	rawMap["params"] = paramsOut
	return nil
}

// rewriteServerNameBlob rewrites the top-level ServerName field of a
// tool input blob (toolCall args/rawInput, update args/rawInput) from
// the routed child's exact decoded alias back to "ws". Only the
// top-level field is considered -- nested values (e.g. an Arguments
// object) and unrelated fields are left as raw JSON, preserving their
// bytes and numeric precision. Non-object blobs and non-matching
// values are returned untouched with changed=false.
func rewriteServerNameBlob(blob json.RawMessage, alias string) (json.RawMessage, bool) {
	if alias == "" || len(bytes.TrimSpace(blob)) == 0 {
		return blob, false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(blob, &obj); err != nil || obj == nil {
		return blob, false
	}
	var serverName string
	if err := json.Unmarshal(obj["ServerName"], &serverName); err != nil || serverName != alias {
		return blob, false
	}
	obj["ServerName"] = json.RawMessage(strconv.Quote(mcpServerNameWS))
	out, err := marshalLine(obj)
	if err != nil {
		return blob, false
	}
	return out, true
}

// rewriteMCPToolName maps an actual AGY MCP tool name for the routed
// child, mcp_<alias>_<tool>, back to the canonical mcp_ws_<tool> the
// child registered under. Only the exact routed child's alias matches;
// any other alias or name passes through untouched.
func rewriteMCPToolName(name, alias string) (string, bool) {
	if alias == "" {
		return name, false
	}
	rest, ok := strings.CutPrefix(name, "mcp_"+alias+"_")
	if !ok || rest == "" {
		return name, false
	}
	return "mcp_" + mcpServerNameWS + "_" + rest, true
}

// rewriteInputBlobs rewrites the top-level ServerName of the args and
// rawInput blob fields present in obj (a toolCall or session-update
// object) from alias back to "ws". It reports whether any blob
// changed. Blobs that are absent, non-objects, or carry any other
// ServerName are left exactly as they were.
func rewriteInputBlobs(obj map[string]json.RawMessage, alias string) bool {
	changed := false
	for _, field := range []string{"args", "rawInput"} {
		blob, ok := obj[field]
		if !ok {
			continue
		}
		if rewritten, did := rewriteServerNameBlob(blob, alias); did {
			obj[field] = rewritten
			changed = true
		}
	}
	return changed
}

// rewriteToolCallServerNames applies rewriteInputBlobs to
// params.toolCall of a host permission request in place on rawMap.
// Unparseable shapes are left untouched for the existing forwarding
// path to marshal as-is; this translation never fails a request.
func rewriteToolCallServerNames(rawMap map[string]json.RawMessage, alias string) {
	paramsObj, err := inspectParamsObject(rawMap["params"])
	if err != nil || paramsObj == nil {
		return
	}
	toolCallObj, err := inspectParamsObject(paramsObj["toolCall"])
	if err != nil || toolCallObj == nil {
		return
	}
	if !rewriteInputBlobs(toolCallObj, alias) {
		return
	}
	toolCallOut, err := marshalLine(toolCallObj)
	if err != nil {
		return
	}
	paramsObj["toolCall"] = toolCallOut
	paramsOut, err := marshalLine(paramsObj)
	if err != nil {
		return
	}
	rawMap["params"] = paramsOut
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

	// Outbound MCP alias translation must happen before the request line
	// is marshaled below (and before ensureChild): only the "ws" entry
	// of session/new and session/resume is rewritten to the child's
	// deterministic alias; all other servers pass through unchanged.
	if kind == reqNew || kind == reqResume {
		if err := rewriteOutboundMCPServerNames(rawMap, r.effectiveMCPALias(child)); err != nil {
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
		return r.fromHostNotification(trimmed, rawMap)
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
	// Rewrite only the routed child's exact alias in the toolCall
	// input blobs (args/rawInput top-level ServerName) back to "ws"
	// before marshaling; unrelated and nested fields stay raw.
	rewriteToolCallServerNames(rawMap, r.effectiveMCPALias(child))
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

func (r *router) fromHostNotification(trimmed []byte, rawMap map[string]json.RawMessage) ([]route, error) {
	sid, _ := extractValidatedSessionID(rawMap["params"], r.sessionIDLimit())
	if sid == "" {
		return nil, nil
	}
	child := r.sessions[sid]
	if child == "" || r.children[child] == nil {
		return nil, nil
	}
	// Inbound alias translation applies only to notifications routed
	// to a known child (ring-skip / unroutable lines above stay
	// untouched) and only when the routed child's exact alias occurs
	// in the line at all. The substring gate keeps hot non-tool
	// traffic (thought/message chunks) on the byte-stable passthrough
	// below with no structural parse; a mere mention of the alias in
	// unrelated text still falls through to that passthrough when no
	// actual tool field matches.
	alias := r.effectiveMCPALias(child)
	if alias == "" || !bytes.Contains(trimmed, []byte(alias)) {
		return []route{{child: child, line: bytes.Clone(trimmed)}}, nil
	}
	if outLine, changed := rewriteNotificationMCPNames(rawMap, alias, trimmed); changed {
		return []route{{child: child, line: outLine}}, nil
	}
	return []route{{child: child, line: bytes.Clone(trimmed)}}, nil
}

// rewriteNotificationMCPNames rewrites, inside params.update only:
// the top-level ServerName of the args/rawInput input blobs from the
// routed child's exact alias back to "ws", and actual MCP tool-name
// fields -- update.name, plus update.title only when name is absent
// or empty (the ACP mapper's tool-name fallback; a title alongside a
// name is display text) -- from mcp_<alias>_<tool> back to
// mcp_ws_<tool>. Every other field (content, nested Arguments,
// non-tool text) is preserved as raw JSON. When nothing matches, it
// reports changed=false and the caller forwards the original bytes.
func rewriteNotificationMCPNames(rawMap map[string]json.RawMessage, alias string, trimmed []byte) ([]byte, bool) {
	paramsObj, err := inspectParamsObject(rawMap["params"])
	if err != nil || paramsObj == nil {
		return trimmed, false
	}
	updateObj, err := inspectParamsObject(paramsObj["update"])
	if err != nil || updateObj == nil {
		return trimmed, false
	}
	changed := rewriteInputBlobs(updateObj, alias)
	_, hasName := updateObj["name"]
	var nameStr string
	if hasName {
		_ = json.Unmarshal(updateObj["name"], &nameStr)
	}
	for _, field := range []string{"name", "title"} {
		if field == "title" && hasName && nameStr != "" {
			continue // title is display text when a tool name is present
		}
		raw, ok := updateObj[field]
		if !ok {
			continue
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			continue
		}
		if rewritten, did := rewriteMCPToolName(value, alias); did {
			updateObj[field] = json.RawMessage(strconv.Quote(rewritten))
			changed = true
		}
	}
	if !changed {
		return trimmed, false
	}
	updateOut, err := marshalLine(updateObj)
	if err != nil {
		return trimmed, false
	}
	paramsObj["update"] = updateOut
	paramsOut, err := marshalLine(paramsObj)
	if err != nil {
		return trimmed, false
	}
	rawMap["params"] = paramsOut
	outLine, err := marshalLine(rawMap)
	if err != nil {
		return trimmed, false
	}
	return outLine, true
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
