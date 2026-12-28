package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsfs"
)

const (
	curlTool       = "curl"
	curlResultTool = "curl.result"
	curlListTool   = "curl.list"
	curlStopTool   = "curl.stop"
)

const (
	curlDefaultWait    = 15 * time.Second
	curlDefaultTimeout = 60 * time.Second
	// curlDoResponseMargin is the part of a script's remaining budget kept for
	// handing the detached job ID back to the script.
	curlDoResponseMargin = 2 * time.Second
)

// isCurlTool names ws/curl and its job accessors. They share one live gate, and
// none of their arguments or results may reach a preview, trace or audit row.
func isCurlTool(name string) bool {
	switch name {
	case curlTool, curlResultTool, curlListTool, curlStopTool:
		return true
	}
	return false
}

// curlAccessRefusal says why the bound conversation may not call the curl tool
// name now, "" when it may or when name is another tool. The runner repeats the
// check for each request and decides on stored credential slots.
func (s *Server) curlAccessRefusal(name string) string {
	if !isCurlTool(name) {
		return ""
	}
	if why := s.curlAccessWhy(); why != "" {
		return name + ": permission denied: " + why
	}
	return ""
}

func (s *Server) curlAccessWhy() string {
	if s.conversation == "" || s.curlHost == nil || s.curlAccessReader == nil || s.recordReader == nil {
		return "HTTP access requires a dashboard-hosted session"
	}
	rec, ok := s.recordReader.RecordByReplyID(s.conversation)
	if !ok || rec.ClosedAt != "" || rec.HandedOffAt != "" || rec.CompanionRole != "" || rec.WebResearchOnly {
		return "HTTP access requires an open hosted lead or subagent session"
	}
	if s.readOnlyAuthority() {
		return "HTTP access requires writable live authority"
	}
	if s.fileWrites == nil {
		return "the session file boundary is unavailable"
	}
	level := s.fileWrites.AuthorityForCall()
	if level != wsfs.AuthorityFull && level != wsfs.AuthorityWorkdirWrite {
		return "HTTP access requires writable live file authority"
	}
	return s.curlAccessReader.CurlAccessRefusal(s.conversation)
}

// curlKeyRefused keeps the lead's own connection to the lead's own key: a
// native subagent shares that connection, and a request sent there could use
// the lead's stored credential slots. A worker connection is bound to its own
// conversation, so its delegate key is accepted. Leaf keys never are.
func (s *Server) curlKeyRefused(entry sessionEntry) bool {
	if entry.isTopLevelLead() {
		return false
	}
	if entry.scope == roleLeaf || s.recordReader == nil {
		return true
	}
	rec, ok := s.recordReader.RecordByReplyID(s.conversation)
	return !ok || rec.Lead && rec.Parent == nil
}

// maxCurlSlotArgBytes bounds the caller slot selector (an ID or a name).
const maxCurlSlotArgBytes = 256

// curlSlotArgValid refuses blank, padded, control-bearing, invalid UTF-8, or
// oversized selectors before the host sees them. Errors never echo the value.
func curlSlotArgValid(slot string) bool {
	if slot == "" || len(slot) > maxCurlSlotArgBytes || !utf8.ValidString(slot) || strings.TrimSpace(slot) != slot {
		return false
	}
	for _, r := range slot {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func (s *Server) curlToolsListed() bool { return s.curlAccessRefusal(curlTool) == "" }

type curlAuditContextKey struct{}

// curlCallAudit writes one ws/curl call's two audit rows. It holds values
// only: a detached request settles long after its call, connection and script
// ended, so nothing here may keep them alive.
type curlCallAudit struct {
	sink                    wsaudit.Sink
	conversation, harness   string
	callID, parentID        string
	started                 time.Time
	doInner, placed, finish bool
	seq                     uint64
	step, line              int
}

// emit records sanitized metadata. Never add arguments, response bodies or
// headers, or a transfer's own error text: res.Error must be the runner's.
func (a curlCallAudit) emit(res wsagent.CurlJobResult, sent wsdashboard.CurlAudit) {
	if a.sink == nil || a.conversation == "" {
		return
	}
	if res.DurationMS == 0 {
		res.DurationMS = time.Since(a.started).Milliseconds()
	}
	for _, kind := range []wsaudit.Kind{wsaudit.KindToolCall, wsaudit.KindToolResult} {
		result := kind == wsaudit.KindToolResult
		ev, _ := wsaudit.NewEnvelope(a.conversation, a.harness, time.Now(), kind)
		ev.Subkind, ev.CallID = curlTool, a.callID
		ev.Meta = map[string]any{"method": sent.Method, "host": sent.Host, "path": sent.Path,
			"status": res.Status, "duration_ms": res.DurationMS, "req_bytes": sent.ReqBytes,
			"resp_bytes": sent.RespBytes, "ok": !result || res.State == wsagent.CurlJobCompleted, "state": res.State}
		if res.JobID != "" {
			ev.Meta["curl_job_id"] = res.JobID
		}
		if res.ApprovalID != "" {
			ev.Meta["approval_id"] = res.ApprovalID
		}
		if res.ManagedProvider != "" {
			ev.Meta["managed_provider"] = res.ManagedProvider
		}
		// Only the result row counts usage, so a request is charged once.
		if result && res.Usage != nil {
			ev.Meta["usage"] = *res.Usage
		}
		if result && res.Error != "" {
			ev.Meta["error"] = res.Error
		}
		if a.doInner {
			ev.Meta["parent_tool"] = "do"
			ev.ParentID = a.parentID
			if a.placed {
				ev.ID = doInnerAuditID(a.seq, a.step, kind)
				ev.Meta["line"], ev.Meta["step"], ev.Meta["finally"] = a.line, a.step, a.finish
			}
		}
		_ = a.sink.Append(context.Background(), ev)
	}
}

// curlCallState is one call's audit identity while its handler runs.
// admitted says the runner took the request and settles its audit itself.
type curlCallState struct {
	audit    curlCallAudit
	admitted bool
}

// beginCurlAudit prepares the call's audit. The returned func ends the call: it
// records a refusal, unless the runner admitted the request.
func (s *Server) beginCurlAudit(ctx context.Context, id json.RawMessage, meta map[string]any, opts dispatchOptions) (context.Context, func()) {
	parent, _ := meta[mcpframe.ToolCallIDMeta].(string)
	audit := curlCallAudit{sink: s.auditSink, conversation: s.conversation, callID: parent, started: time.Now(), doInner: opts.doInner}
	if audit.callID == "" {
		audit.callID = string(id)
	}
	if opts.doInner {
		if parent != "" {
			audit.parentID = wsaudit.NormalizeID(parent)
		}
		if opts.inner != nil {
			audit.placed, audit.seq = true, opts.curlAuditSeq
			audit.step, audit.line, audit.finish = opts.inner.Step, opts.inner.Line, opts.inner.Finally
			audit.callID = fmt.Sprintf("do-%d-%d", audit.seq, audit.step)
		}
	}
	call := &curlCallState{audit: audit}
	return context.WithValue(ctx, curlAuditContextKey{}, call), func() {
		if !call.admitted {
			call.audit.harness = s.curlAuditHarness()
			call.audit.emit(wsagent.CurlJobResult{State: "refused"}, wsdashboard.CurlAudit{})
		}
	}
}

func (s *Server) curlAuditHarness() string {
	if harness := s.currentHarness(); harness != "" {
		return harness
	}
	return "mcp"
}

// curlRawHasTokenKey reports a raw files entry that carries a field or
// placeholder key, whatever its value.
func curlRawHasTokenKey(args map[string]any) bool {
	files, _ := args["files"].([]any)
	for _, item := range files {
		file, _ := item.(map[string]any)
		if file["as"] != "raw" {
			continue
		}
		_, field := file["field"]
		_, placeholder := file["placeholder"]
		if field || placeholder {
			return true
		}
	}
	return false
}

// curlCallInput is the request with the two options that steer only the wait.
type curlCallInput struct {
	wsdashboard.CurlRequest
	Async   bool     `json:"async"`
	WaitSec *float64 `json:"wait_sec"`
}

// wait is how long the call holds before the request detaches. A present zero
// detaches at once, as async does. The request's own timeout bounds it.
func (in curlCallInput) wait() time.Duration {
	if in.Async {
		return 0
	}
	wait, timeout := curlDefaultWait, curlDefaultTimeout
	if in.WaitSec != nil {
		wait = time.Duration(*in.WaitSec * float64(time.Second))
	}
	if in.TimeoutSec > 0 {
		timeout = time.Duration(in.TimeoutSec * float64(time.Second))
	}
	return min(wait, timeout)
}

func (s *Server) handleCurl(ctx context.Context, id json.RawMessage, args map[string]any, inner *wsdo.CallRequest) response {
	refuse := func(why string) response { return curlErrorResponse(id, curlTool, why) }
	owner, why := s.curlCaller(curlTool, args)
	if why != "" {
		return refuse(why)
	}
	// Checked on the raw arguments: a decoded string cannot tell an empty
	// field or placeholder from an omitted one.
	if curlRawHasTokenKey(args) {
		return refuse("curl: a raw file takes no field or placeholder")
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return refuse("curl: invalid request")
	}
	var in curlCallInput
	if err = json.Unmarshal(raw, &in); err != nil {
		return refuse("curl: invalid request types")
	}
	// Validate the caller's raw value: JSON re-encoding would launder invalid
	// UTF-8 into replacement runes.
	if v, present := args["slot"]; present {
		if slot, ok := v.(string); !ok || !curlSlotArgValid(slot) || slot != in.Slot {
			return refuse("curl: slot must be a non-blank HTTP auth slot ID or name")
		}
	}
	wait := in.wait()
	if inner != nil && inner.HasBudget {
		// The script's budget bounds only the wait: a request it cannot wait
		// for detaches and keeps its own timeout.
		if inner.RemainingBudget <= 0 {
			return refuse("curl: the script has no time budget left; the request was not sent")
		}
		wait = max(0, min(wait, inner.RemainingBudget-curlDoResponseMargin))
	}
	req := wsagent.CurlJobRequest{Owner: owner.ID, OpenGen: owner.Gen, Request: in.CurlRequest, Wait: wait, Prepare: s.curlHost.PrepareCurl}
	call, _ := ctx.Value(curlAuditContextKey{}).(*curlCallState)
	if call != nil {
		audit := call.audit
		audit.harness = s.curlAuditHarness()
		req.Audit = audit.emit
	}
	res, err := s.curlAccessReader.RunCurlJob(ctx, req)
	if call != nil {
		call.admitted = res.State != ""
	}
	if err != nil && res.Error == "" {
		res.Error = err.Error()
	}
	return curlJobResponse(id, res, err != nil)
}

// handleCurlJob answers the job accessors. They reach only the bound
// conversation's jobs, whatever session_key the call carries.
func (s *Server) handleCurlJob(id json.RawMessage, name string, args map[string]any) response {
	owner, why := s.curlCaller(name, args)
	if why != "" {
		return curlErrorResponse(id, name, why)
	}
	jobID, _ := args["curl_job_id"].(string)
	var out any
	var err error
	switch name {
	case curlResultTool:
		var res wsagent.CurlJobResult
		if res, err = s.curlAccessReader.CurlResult(owner.ID, owner.Gen, jobID); err == nil {
			// Reading a failed job succeeds: its state and error are data.
			return curlJobResponse(id, res, false)
		}
	case curlListTool:
		list := curlListResponse{Jobs: []wsagent.CurlJobMetadata{}}
		var jobs []wsagent.CurlJobMetadata
		jobs, err = s.curlAccessReader.CurlList(owner.ID, owner.Gen)
		list.Jobs = append(list.Jobs, jobs...)
		out = list
	case curlStopTool:
		out, err = s.curlAccessReader.CurlStop(owner.ID, owner.Gen, jobID)
	default:
		err = fmt.Errorf("%s: unknown curl tool", name)
	}
	if err != nil {
		return curlErrorResponse(id, name, err.Error())
	}
	return curlJSONResponse(id, out, false)
}

// curlCaller re-reads the live gate, enforces the complete schema on direct and
// script calls alike, and names the bound conversation the runner serves.
// Arguments, session_key included, cannot select another one.
func (s *Server) curlCaller(name string, args map[string]any) (wsagent.ExecOwner, string) {
	if why := s.curlAccessRefusal(name); why != "" {
		return wsagent.ExecOwner{}, why
	}
	if why := strictDoArguments(name, args, true); why != "" {
		return wsagent.ExecOwner{}, why
	}
	owner, err := s.curlAccessReader.ExecOwner(s.conversation)
	if err != nil {
		return wsagent.ExecOwner{}, name + ": " + err.Error()
	}
	return owner, ""
}

// curlToolResponse is what ws/curl and ws/curl.result return.
type curlToolResponse struct {
	wsdashboard.CurlResponse
	State string `json:"state,omitempty"`
	JobID string `json:"curl_job_id,omitempty"`
	// ApprovalID names the request that must be approved first. State is then
	// pending: there is no job and nothing was sent.
	ApprovalID string `json:"approval_id,omitempty"`
	Error      string `json:"error,omitempty"`
}

type curlListResponse struct {
	Jobs []wsagent.CurlJobMetadata `json:"jobs"`
}

func curlJobResponse(id json.RawMessage, res wsagent.CurlJobResult, failed bool) response {
	if res.Headers == nil {
		res.Headers = map[string]string{}
	}
	return curlJSONResponse(id, curlToolResponse{CurlResponse: res.CurlResponse, State: res.State, JobID: res.JobID, ApprovalID: res.ApprovalID, Error: res.Error}, failed)
}

// curlErrorResponse keeps a refusal in the tool's JSON form. ws/curl always
// carries its response fields.
func curlErrorResponse(id json.RawMessage, name, why string) response {
	if name == curlTool {
		return curlJobResponse(id, wsagent.CurlJobResult{Error: why}, true)
	}
	return curlJSONResponse(id, map[string]string{"error": why}, true)
}

func curlJSONResponse(id json.RawMessage, payload any, failed bool) response {
	raw, err := json.Marshal(payload)
	if err != nil {
		return toolTextResponse(id, "", errors.New("curl: invalid response metadata"))
	}
	if failed {
		return toolErrorTextResponse(id, string(raw))
	}
	return toolTextResponse(id, string(raw), nil)
}
