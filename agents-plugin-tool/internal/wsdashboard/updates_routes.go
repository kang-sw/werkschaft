package wsdashboard

// HTTP surface of the harness update helper (ticket 261226 section 1):
//
//	GET  /api/updates                    cached update state (no stop, no update)
//	POST /api/updates/check              forced remote check + local rescan
//	POST /api/harness/{name}/stop        dry-run plan or confirmed harness stop
//	POST /api/harness/{name}/update      allowlisted one-click update
//
// Every answer is the envelope {"ok": true, "data": ...} or
// {"ok": false, "error": {"code", "message", "details"?}} with
// Cache-Control: no-store. Only a browser on this machine is served (LAN
// viewers get 404, as if the routes did not exist), an agent's
// ws/daemon.curl self-request is refused (and blocked before it reaches the
// handler, daemon_curl.go), a POST must carry the daemon's own Origin, and
// a GET must be either the daemon's own Origin or an Origin-less
// same-origin fetch (Sec-Fetch-Site: same-origin). Error messages are fixed
// phrases; raw errors, update output beyond the redacted tail, and child
// environment never reach the wire or the log.
//
// Stop and update work is serialized per harness: concurrent /update calls
// join the one in flight (singleflight) and share its answer, while a stop
// or dry run during any operation on that harness, or an update during a
// stop, answers 409 harness_busy. Operations run on a context detached from
// the request (a closed tab never interrupts an update midway) and canceled
// when the daemon stops; the update child is bounded by
// wsharnessupdate.UpdateTimeout.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsharnessupdate"
	"github.com/kang-sw/devenv/internal/wsproctree"
)

const (
	updatesRoute       = "/api/updates"
	updatesCheckRoute  = "/api/updates/check"
	harnessRoutePrefix = "/api/harness/"

	// updatesRequestMax caps one request body.
	updatesRequestMax = 16 << 10
	// harnessConfirmMax caps confirmed_processes entries.
	harnessConfirmMax = 256
	// harnessBirthMax caps one confirmed incarnation token.
	harnessBirthMax = 128
	// harnessPIDMax is the largest PID a confirmation may name (Windows
	// PIDs are DWORDs).
	harnessPIDMax = 1<<32 - 1
)

// Route error codes beyond the stop helpers' and wsharnessupdate's.
const (
	updatesCodeInvalid        = "invalid_request"
	updatesCodeOrigin         = "origin_required"
	updatesCodeForbidden      = "forbidden"
	updatesCodeMethod         = "method_not_allowed"
	updatesCodeBusy           = "harness_busy"
	updatesCodeBinaryChanged  = "binary_changed"
	updatesCodeInternal       = "internal_error"
	harnessOpStop             = "stop"
	harnessOpUpdate           = "update"
	harnessOpInstall          = "install"
	harnessActionStop         = "stop"
	harnessActionUpdate       = "update"
	updatesMsgInvalid         = "invalid request body"
	updatesMsgOrigin          = "request must come from the dashboard page"
	updatesMsgForbidden       = "harness update routes are not available to agents"
	updatesMsgMethod          = "method not allowed"
	updatesMsgNotFound        = "not found"
	updatesMsgUnsupported     = "harness stop and one-click update run only on Windows"
	updatesMsgBusy            = "another stop, update or install of this harness is in progress"
	updatesMsgBinaryChanged   = "the harness binary changed; rescan before updating"
	updatesMsgInternal        = "internal error"
	updatesMsgManual          = "this install cannot be updated automatically; update it manually, then rescan"
	updatesMsgChildLocked     = "the harness binary is locked by a running process"
	updatesMsgUpdateFailed    = "harness update failed"
	updatesMsgUpdateCancelled = "harness update canceled"
)

// errHarnessBinaryChanged is the preflight refusal when the resolved
// binary moved after the update was classified.
var errHarnessBinaryChanged = errors.New("harness binary changed since classification")

// updatesEnvelope is every route's answer.
type updatesEnvelope struct {
	OK    bool               `json:"ok"`
	Data  any                `json:"data,omitempty"`
	Error *updatesErrorReply `json:"error,omitempty"`
}

type updatesErrorReply struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

// harnessBusyDetails names the operation holding the harness.
type harnessBusyDetails struct {
	Operation string `json:"operation"`
}

// harnessManualDetails is manual_update_required's details.
type harnessManualDetails struct {
	Channel string `json:"channel"`
	Cmd     string `json:"cmd"`
}

// harnessUpdateLockDetails is binary_locked's details on /update: the stop
// helper's shape, plus the update child's tail when the child itself hit
// the lock.
type harnessUpdateLockDetails struct {
	BinaryPath string                 `json:"binary_path"`
	PIDs       []int                  `json:"pids"`
	Sessions   []HarnessUpdateSession `json:"sessions,omitempty"`
	Output     string                 `json:"output,omitempty"`
	ExitCode   *int                   `json:"exit_code,omitempty"`
}

// harnessUpdateFailedDetails is update_failed's details.
type harnessUpdateFailedDetails struct {
	Output          string `json:"output"`
	OutputTruncated bool   `json:"output_truncated"`
	ExitCode        int    `json:"exit_code"`
	TimedOut        bool   `json:"timed_out"`
}

// harnessUpdateDone is /update's success data.
type harnessUpdateDone struct {
	Harness harnessUpdate `json:"harness"`
}

// harnessOp is one in-flight stop or update of a harness; done closes once
// status and body are final.
type harnessOp struct {
	kind string
	done chan struct{}
	// joined counts callers waiting on this operation (guarded by the
	// gate's mu).
	joined int
	status int
	body   updatesEnvelope
}

// harnessOpGate serializes stop and update per harness. Its zero value is
// ready.
type harnessOpGate struct {
	mu  sync.Mutex
	ops map[string]*harnessOp
}

// begin claims name for kind. With join, an in-flight operation of the same
// kind is returned for the caller to wait on (leader false). Any other
// in-flight operation answers its kind as busy.
func (g *harnessOpGate) begin(name, kind string, join bool) (op *harnessOp, leader bool, busy string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if cur := g.ops[name]; cur != nil {
		if join && cur.kind == kind {
			cur.joined++
			return cur, false, ""
		}
		return nil, false, cur.kind
	}
	if g.ops == nil {
		g.ops = map[string]*harnessOp{}
	}
	op = &harnessOp{kind: kind, done: make(chan struct{})}
	g.ops[name] = op
	return op, true, ""
}

// running answers the kind of name's in-flight operation, "" when idle.
func (g *harnessOpGate) running(name string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if cur := g.ops[name]; cur != nil {
		return cur.kind
	}
	return ""
}

// finish publishes op's answer and releases name.
func (g *harnessOpGate) finish(name string, op *harnessOp, status int, body updatesEnvelope) {
	g.mu.Lock()
	op.status, op.body = status, body
	if g.ops[name] == op {
		delete(g.ops, name)
	}
	g.mu.Unlock()
	close(op.done)
}

func (d *Daemon) registerUpdatesRoutes(mux *http.ServeMux) {
	mux.HandleFunc(updatesRoute, d.handleUpdates)
	mux.HandleFunc(updatesCheckRoute, d.handleUpdatesCheck)
	mux.HandleFunc(harnessRoutePrefix, d.handleHarnessRoute)
}

func writeUpdates(w http.ResponseWriter, status int, body updatesEnvelope) {
	writeJSON(w, status, body)
}

func updatesSuccess(data any) updatesEnvelope { return updatesEnvelope{OK: true, Data: data} }

func updatesFail(code, message string, details any) updatesEnvelope {
	return updatesEnvelope{Error: &updatesErrorReply{Code: code, Message: message, Details: details}}
}

// updatesLocal runs the gates every route shares before routing: no-store,
// a browser on this machine (404 otherwise), and no agent self-request.
func updatesLocal(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	if !localViewer(r) {
		writeUpdates(w, http.StatusNotFound, updatesFail(harnessStopCodeNotFound, updatesMsgNotFound, nil))
		return false
	}
	if r.Context().Value(daemonCurlKey{}) != nil {
		writeUpdates(w, http.StatusForbidden, updatesFail(updatesCodeForbidden, updatesMsgForbidden, nil))
		return false
	}
	return true
}

// updatesAllowed runs the method gate (405 with Allow) and the origin gate
// (403 origin_required).
func updatesAllowed(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		w.Header().Set("Allow", method)
		writeUpdates(w, http.StatusMethodNotAllowed, updatesFail(updatesCodeMethod, updatesMsgMethod, nil))
		return false
	}
	if !updatesOriginOK(r) {
		writeUpdates(w, http.StatusForbidden, updatesFail(updatesCodeOrigin, updatesMsgOrigin, nil))
		return false
	}
	return true
}

// updatesOriginOK accepts the daemon's own single Origin, or, for a GET
// only, an Origin-less request the browser marked same-origin (browsers
// omit Origin on same-origin GET fetches). A cross-site fetch, several
// Origin or Sec-Fetch-Site values, or a request carrying neither header is
// refused.
func updatesOriginOK(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	sites := r.Header.Values("Sec-Fetch-Site")
	if crossSiteFetch(r) || len(origins) > 1 || len(sites) > 1 {
		return false
	}
	if len(origins) == 1 {
		return sameOrigin(r)
	}
	return r.Method == http.MethodGet && len(sites) == 1 && sites[0] == "same-origin"
}

func (d *Daemon) handleUpdates(w http.ResponseWriter, r *http.Request) {
	if !updatesLocal(w, r) || !updatesAllowed(w, r, http.MethodGet) {
		return
	}
	writeUpdates(w, http.StatusOK, updatesSuccess(d.updatesState(r.Context(), false)))
}

func (d *Daemon) handleUpdatesCheck(w http.ResponseWriter, r *http.Request) {
	if !updatesLocal(w, r) || !updatesAllowed(w, r, http.MethodPost) {
		return
	}
	if !updatesEmptyBody(w, r) {
		return
	}
	writeUpdates(w, http.StatusOK, updatesSuccess(d.updatesState(r.Context(), true)))
}

func (d *Daemon) handleHarnessRoute(w http.ResponseWriter, r *http.Request) {
	if !updatesLocal(w, r) {
		return
	}
	name, action, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, harnessRoutePrefix), "/")
	if !ok || name == "" || (action != harnessActionStop && action != harnessActionUpdate && action != "install" && action != "install/cancel") {
		writeUpdates(w, http.StatusNotFound, updatesFail(harnessStopCodeNotFound, updatesMsgNotFound, nil))
		return
	}
	if !updatesAllowed(w, r, http.MethodPost) {
		return
	}
	target, binary, ok := d.harnessUpdateTarget(name)
	if !ok {
		writeUpdates(w, http.StatusNotFound, updatesFail(harnessStopCodeNotFound, harnessStopMsgUnknownTarget, nil))
		return
	}
	if action == "install" || action == "install/cancel" {
		d.handleHarnessInstall(w, r, target, binary, action == "install/cancel")
		return
	}
	if action == harnessActionStop {
		d.handleHarnessStop(w, r, target)
		return
	}
	d.handleHarnessUpdate(w, r, target, binary)
}

// harnessUpdateTarget validates name against the update catalog and the
// daemon's registered harness binaries.
func (d *Daemon) harnessUpdateTarget(name string) (wsharnessupdate.Target, *HarnessBinaryTraits, bool) {
	for _, t := range wsharnessupdate.Catalog() {
		if t.Name != name {
			continue
		}
		binary := d.harnessBinary(name)
		if binary == nil || binary.Status == nil {
			return wsharnessupdate.Target{}, nil, false
		}
		return t, binary, true
	}
	return wsharnessupdate.Target{}, nil, false
}

// --- request bodies -------------------------------------------------------

// readUpdatesBody reads at most updatesRequestMax bytes and parses one
// strict JSON object: no duplicate keys, no trailing data, no other
// top-level value (null included).
func readUpdatesBody(w http.ResponseWriter, r *http.Request) (map[string]json.RawMessage, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, updatesRequestMax))
	if err == nil {
		var obj map[string]json.RawMessage
		if obj, err = strictJSONObject(raw); err == nil {
			return obj, true
		}
	}
	writeUpdates(w, http.StatusBadRequest, updatesFail(updatesCodeInvalid, updatesMsgInvalid, nil))
	return nil, false
}

func updatesEmptyBody(w http.ResponseWriter, r *http.Request) bool {
	obj, ok := readUpdatesBody(w, r)
	if ok && len(obj) != 0 {
		writeUpdates(w, http.StatusBadRequest, updatesFail(updatesCodeInvalid, updatesMsgInvalid, nil))
		return false
	}
	return ok
}

var errStrictJSON = errors.New("not one strict JSON object")

func strictJSONObject(raw []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errStrictJSON
	}
	out := map[string]json.RawMessage{}
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return nil, errStrictJSON
		}
		if _, dup := out[key]; dup {
			return nil, errStrictJSON
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, errStrictJSON
		}
		out[key] = v
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, errStrictJSON
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errStrictJSON
	}
	return out, nil
}

// harnessStopRequest is a parsed stop body: exactly {"dry_run": true} or
// {"confirmed_processes": [...]} (an empty array confirms no external
// process).
type harnessStopRequest struct {
	dryRun    bool
	confirmed []wsproctree.HarnessProcessRef
}

func parseHarnessStopBody(obj map[string]json.RawMessage) (harnessStopRequest, bool) {
	if len(obj) != 1 {
		return harnessStopRequest{}, false
	}
	if v, ok := obj["dry_run"]; ok {
		return harnessStopRequest{dryRun: true}, bytes.Equal(v, []byte("true"))
	}
	v, ok := obj["confirmed_processes"]
	if !ok || len(v) == 0 || v[0] != '[' {
		return harnessStopRequest{}, false
	}
	var items []json.RawMessage
	if json.Unmarshal(v, &items) != nil || len(items) > harnessConfirmMax {
		return harnessStopRequest{}, false
	}
	refs := make([]wsproctree.HarnessProcessRef, 0, len(items))
	for _, item := range items {
		ref, ok := parseHarnessProcessRef(item)
		if !ok {
			return harnessStopRequest{}, false
		}
		refs = append(refs, ref)
	}
	return harnessStopRequest{confirmed: refs}, true
}

func parseHarnessProcessRef(raw json.RawMessage) (wsproctree.HarnessProcessRef, bool) {
	obj, err := strictJSONObject(raw)
	if err != nil || len(obj) != 2 {
		return wsproctree.HarnessProcessRef{}, false
	}
	pidRaw, birthRaw := obj["pid"], obj["birth"]
	if len(pidRaw) == 0 || len(birthRaw) == 0 || birthRaw[0] != '"' {
		return wsproctree.HarnessProcessRef{}, false
	}
	var pid int64
	var birth string
	if json.Unmarshal(pidRaw, &pid) != nil || pid <= 0 || pid > harnessPIDMax ||
		json.Unmarshal(birthRaw, &birth) != nil || !validBirthToken(birth) {
		return wsproctree.HarnessProcessRef{}, false
	}
	return wsproctree.HarnessProcessRef{PID: int(pid), Birth: birth}, true
}

func validBirthToken(s string) bool {
	if s == "" || len(s) > harnessBirthMax || !utf8.ValidString(s) {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) }) < 0
}

// --- state ----------------------------------------------------------------

func (d *Daemon) harnessUpdatePlatformName() string {
	if d.harnessUpdatePlatform != "" {
		return d.harnessUpdatePlatform
	}
	return runtime.GOOS
}

func (d *Daemon) runHarnessUpdateChild(ctx context.Context, name, binaryPath string, preflight func() error) wsharnessupdate.Result {
	if d.harnessUpdateRun != nil {
		return d.harnessUpdateRun(ctx, name, binaryPath, preflight)
	}
	return wsharnessupdate.Run(ctx, name, binaryPath, preflight)
}

// updatesRemote answers the runner directory and whether remote checks may
// run: only with the production update host wired (a daemon without one,
// such as a page fixture, never reaches the network) and the global setting
// on.
func (d *Daemon) updatesRemote() (string, bool) {
	host := d.harnessUpdateRunner()
	if host == nil {
		return "", false
	}
	return host.HarnessUpdateDir(), harnessUpdateCheckEnabled(d.config)
}

// updatesState builds the GET /api/updates payload. force is POST
// /api/updates/check: a forced remote check plus a local rescan of every
// catalog harness (the cache keeps its 2s minimum interval).
func (d *Daemon) updatesState(ctx context.Context, force bool) updatesPayload {
	dir, enabled := d.updatesRemote()
	var rescan func(context.Context)
	if force {
		rescan = d.rescanUpdateHarnesses
	}
	snap := d.updates.check(ctx, dir, enabled, force, rescan)
	return d.updatesPayloadFrom(snap, enabled)
}

func (d *Daemon) updatesPayloadFrom(snap updatesSnapshot, enabled bool) updatesPayload {
	platform := d.harnessUpdatePlatformName()
	out := updatesPayload{
		CheckedAt:          snap.CheckedAt,
		CheckError:         snap.CheckError,
		RemoteCheckEnabled: enabled,
		TTLSeconds:         int(updatesCacheTTL / time.Second),
		Platform:           platform,
		Harnesses:          []harnessUpdate{},
	}
	for _, t := range wsharnessupdate.Catalog() {
		binary := d.harnessBinary(t.Name)
		if binary == nil || binary.Status == nil {
			continue
		}
		out.Harnesses = append(out.Harnesses, d.harnessUpdateEntry(t, binary, snap.Latest[t.Name], platform))
	}
	return out
}

// rescanUpdateHarnesses re-probes each catalog harness's local binary
// (Rescan invalidates that harness's discovery cache itself).
func (d *Daemon) rescanUpdateHarnesses(ctx context.Context) {
	for _, t := range wsharnessupdate.Catalog() {
		if binary := d.harnessBinary(t.Name); binary != nil && binary.Rescan != nil {
			binary.Rescan(ctx)
		}
	}
}

// harnessUpdateEntry projects one harness's binary status, cached remote
// result, install channel and live sessions.
func (d *Daemon) harnessUpdateEntry(t wsharnessupdate.Target, binary *HarnessBinaryTraits, latest updatesLatest, platform string) harnessUpdate {
	status := binary.Status()
	available := harnessUpdateBinaryAvailable(status)
	in := wsharnessupdate.Install{Channel: wsharnessupdate.ChannelUnknown}
	if available {
		in = wsharnessupdate.Classify(platform, t.Name, status.BinaryPath)
	}
	current := harnessSemver(status.Version)
	sessions := d.harnessUpdateSessions(t.Name)
	if sessions == nil {
		sessions = []HarnessUpdateSession{}
	}
	return harnessUpdate{
		Name:            t.Name,
		Label:           t.Label,
		Available:       available,
		Current:         current,
		CurrentRaw:      status.Version,
		Latest:          latest.Version,
		UpdateAvailable: available && latest.Status == remoteCheckOK && harnessUpdateAvailable(current, latest.Version),
		RemoteCheck:     latest.Status,
		Channel:         in.Channel,
		CanAutoUpdate:   platform == "windows" && available && len(in.Argv) > 0,
		Cmd:             in.Cmd,
		BinaryPath:      status.BinaryPath,
		Sessions:        sessions,
	}
}

// harnessUpdateBinaryAvailable matches the account status's availability.
func harnessUpdateBinaryAvailable(s HarnessBinaryStatus) bool {
	return s.BinaryPath != "" && s.BinarySource != "missing_override" && s.BinaryError == ""
}

// peek answers the cached snapshot without binding, loading or starting
// any remote work.
func (c *updatesCache) peek(enabled bool) updatesSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.viewLocked(enabled)
}

// --- stop and update ------------------------------------------------------

// harnessOpContext detaches an operation from its request (a closed tab
// must not cut an update or stop midway) and cancels it when the daemon
// stops.
func (d *Daemon) harnessOpContext(r *http.Request) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	if d.stop != nil {
		go func() {
			select {
			case <-d.stop:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	return ctx, cancel
}

func (d *Daemon) handleHarnessStop(w http.ResponseWriter, r *http.Request, t wsharnessupdate.Target) {
	obj, ok := readUpdatesBody(w, r)
	if !ok {
		return
	}
	req, ok := parseHarnessStopBody(obj)
	if !ok {
		writeUpdates(w, http.StatusBadRequest, updatesFail(updatesCodeInvalid, updatesMsgInvalid, nil))
		return
	}
	if d.harnessOps.running(t.Name) == harnessOpInstall {
		writeUpdates(w, http.StatusConflict, updatesFail(updatesCodeBusy, updatesMsgBusy, harnessBusyDetails{Operation: harnessOpInstall}))
		return
	}
	if d.harnessUpdatePlatformName() != "windows" {
		writeUpdates(w, http.StatusConflict, updatesFail(wsharnessupdate.CodeUnsupportedPlatform, updatesMsgUnsupported, nil))
		return
	}
	if req.dryRun {
		// A plan taken while an update runs would list the update's own
		// processes as external ones to terminate.
		if busy := d.harnessOps.running(t.Name); busy != "" {
			writeUpdates(w, http.StatusConflict, updatesFail(updatesCodeBusy, updatesMsgBusy, harnessBusyDetails{Operation: busy}))
			return
		}
		plan, err := d.planHarnessStop(r.Context(), t.Name)
		if err != nil {
			status, body := harnessStopFailure(err)
			writeUpdates(w, status, body)
			return
		}
		writeUpdates(w, http.StatusOK, updatesSuccess(plan))
		return
	}
	op, _, busy := d.harnessOps.begin(t.Name, harnessOpStop, false)
	if busy != "" {
		writeUpdates(w, http.StatusConflict, updatesFail(updatesCodeBusy, updatesMsgBusy, harnessBusyDetails{Operation: busy}))
		return
	}
	status, body := http.StatusInternalServerError, updatesFail(updatesCodeInternal, updatesMsgInternal, nil)
	defer func() { d.harnessOps.finish(t.Name, op, status, body) }()
	ctx, cancel := d.harnessOpContext(r)
	defer cancel()
	res, err := d.stopHarness(ctx, t.Name, req.confirmed)
	if err != nil {
		status, body = harnessStopFailure(err)
	} else {
		status, body = http.StatusOK, updatesSuccess(res)
	}
	d.logHarnessOp(t.Name, harnessOpStop, body)
	writeUpdates(w, status, body)
}

// harnessStopFailure maps a stop/plan/preflight error to the envelope.
func harnessStopFailure(err error) (int, updatesEnvelope) {
	var se *harnessStopError
	if !errors.As(err, &se) {
		return http.StatusInternalServerError, updatesFail(updatesCodeInternal, updatesMsgInternal, nil)
	}
	switch se.Code {
	case harnessStopCodeNotFound:
		return http.StatusNotFound, updatesFail(se.Code, se.Message, nil)
	case harnessStopCodeLocked:
		var details any
		if se.Details != nil {
			details = se.Details
		}
		return http.StatusConflict, updatesFail(se.Code, se.Message, details)
	}
	return http.StatusInternalServerError, updatesFail(updatesCodeInternal, updatesMsgInternal, nil)
}

func (d *Daemon) handleHarnessUpdate(w http.ResponseWriter, r *http.Request, t wsharnessupdate.Target, binary *HarnessBinaryTraits) {
	if !updatesEmptyBody(w, r) {
		return
	}
	if d.harnessOps.running(t.Name) == harnessOpInstall {
		writeUpdates(w, http.StatusConflict, updatesFail(updatesCodeBusy, updatesMsgBusy, harnessBusyDetails{Operation: harnessOpInstall}))
		return
	}
	if d.harnessUpdatePlatformName() != "windows" {
		writeUpdates(w, http.StatusConflict, updatesFail(wsharnessupdate.CodeUnsupportedPlatform, updatesMsgUnsupported, nil))
		return
	}
	op, leader, busy := d.harnessOps.begin(t.Name, harnessOpUpdate, true)
	if busy != "" {
		writeUpdates(w, http.StatusConflict, updatesFail(updatesCodeBusy, updatesMsgBusy, harnessBusyDetails{Operation: busy}))
		return
	}
	if !leader {
		select {
		case <-op.done:
			writeUpdates(w, op.status, op.body)
		case <-r.Context().Done():
		}
		return
	}
	status, body := http.StatusInternalServerError, updatesFail(updatesCodeInternal, updatesMsgInternal, nil)
	defer func() { d.harnessOps.finish(t.Name, op, status, body) }()
	ctx, cancel := d.harnessOpContext(r)
	defer cancel()
	status, body = d.runHarnessUpdate(ctx, t, binary)
	d.logHarnessOp(t.Name, harnessOpUpdate, body)
	writeUpdates(w, status, body)
}

// runHarnessUpdate classifies the binary, refuses a non-allowlisted
// install, runs the allowlisted child behind a fresh preflight (the binary
// path must not have moved, no session may be live, and one lock scan must
// find nothing), and rescans the harness on success.
func (d *Daemon) runHarnessUpdate(ctx context.Context, t wsharnessupdate.Target, binary *HarnessBinaryTraits) (int, updatesEnvelope) {
	platform := d.harnessUpdatePlatformName()
	status := binary.Status()
	binaryPath := status.BinaryPath
	in := wsharnessupdate.Install{Channel: wsharnessupdate.ChannelUnknown}
	if harnessUpdateBinaryAvailable(status) {
		in = wsharnessupdate.Classify(platform, t.Name, binaryPath)
	}
	if len(in.Argv) == 0 {
		return http.StatusConflict, updatesFail(wsharnessupdate.CodeManualUpdateRequired, updatesMsgManual, harnessManualDetails{Channel: in.Channel, Cmd: in.Cmd})
	}
	preflight := func() error {
		if binary.Status().BinaryPath != binaryPath {
			return errHarnessBinaryChanged
		}
		return d.preflightHarnessUpdate(ctx, t.Name)
	}
	res := d.runHarnessUpdateChild(ctx, t.Name, binaryPath, preflight)
	if !res.OK() {
		return harnessUpdateFailure(res, binaryPath)
	}
	if binary.Rescan != nil {
		binary.Rescan(ctx)
	}
	_, enabled := d.updatesRemote()
	latest := d.updates.peek(enabled).Latest[t.Name]
	return http.StatusOK, updatesSuccess(harnessUpdateDone{Harness: d.harnessUpdateEntry(t, binary, latest, platform)})
}

// harnessUpdateFailure maps a failed wsharnessupdate.Result per decision
// (9163). Messages are fixed phrases; Err stays server-side.
func harnessUpdateFailure(res wsharnessupdate.Result, binaryPath string) (int, updatesEnvelope) {
	switch res.Code {
	case wsharnessupdate.CodeUnsupportedPlatform:
		return http.StatusConflict, updatesFail(res.Code, updatesMsgUnsupported, nil)
	case wsharnessupdate.CodeManualUpdateRequired:
		return http.StatusConflict, updatesFail(res.Code, updatesMsgManual, harnessManualDetails{Channel: res.Channel, Cmd: res.Cmd})
	case wsharnessupdate.CodeBinaryLocked:
		if errors.Is(res.Err, errHarnessBinaryChanged) {
			return http.StatusConflict, updatesFail(updatesCodeBinaryChanged, updatesMsgBinaryChanged, nil)
		}
		var se *harnessStopError
		if !res.Started && errors.As(res.Err, &se) {
			if se.Code != harnessStopCodeLocked {
				return harnessStopFailure(se)
			}
			details := harnessUpdateLockDetails{BinaryPath: binaryPath, PIDs: []int{}}
			if se.Details != nil {
				details.BinaryPath, details.Sessions = se.Details.BinaryPath, se.Details.Sessions
				if se.Details.PIDs != nil {
					details.PIDs = se.Details.PIDs
				}
			}
			return http.StatusConflict, updatesFail(se.Code, se.Message, details)
		}
		details := harnessUpdateLockDetails{BinaryPath: binaryPath, PIDs: []int{}, Output: res.Output}
		if res.Started {
			code := res.ExitCode
			details.ExitCode = &code
		}
		return http.StatusConflict, updatesFail(wsharnessupdate.CodeBinaryLocked, updatesMsgChildLocked, details)
	case wsharnessupdate.CodeUpdateFailed:
		msg := updatesMsgUpdateFailed
		switch {
		case res.TimedOut:
			msg = fmt.Sprintf("harness update timed out after %s", wsharnessupdate.UpdateTimeout)
		case res.Started && res.ExitCode > 0:
			msg = fmt.Sprintf("harness update exited with status %d", res.ExitCode)
		case errors.Is(res.Err, context.Canceled):
			msg = updatesMsgUpdateCancelled
		}
		return http.StatusBadGateway, updatesFail(res.Code, msg, harnessUpdateFailedDetails{
			Output: res.Output, OutputTruncated: res.OutputTruncated, ExitCode: res.ExitCode, TimedOut: res.TimedOut,
		})
	}
	return http.StatusInternalServerError, updatesFail(updatesCodeInternal, updatesMsgInternal, nil)
}

// logHarnessOp records an operation's outcome code only: no paths, output
// or error text.
func (d *Daemon) logHarnessOp(name, kind string, body updatesEnvelope) {
	if d.log == nil {
		return
	}
	outcome := "ok"
	if body.Error != nil {
		outcome = body.Error.Code
	}
	fmt.Fprintf(d.log, "dashboard: harness %s %s: %s\n", kind, name, outcome)
}
