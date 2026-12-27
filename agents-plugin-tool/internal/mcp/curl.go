package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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

const curlTool = "curl"

func (s *Server) curlAccessRefusal(name string) string {
	if name != curlTool {
		return ""
	}
	_, why := s.curlAccessRecord()
	return why
}

// curlAccessRecord returns the bound conversation's current record only when
// every live curl gate admits it; the record is a single snapshot so slot
// grants are read from the same state the gates approved.
func (s *Server) curlAccessRecord() (wsagent.Record, string) {
	deny := func(why string) (wsagent.Record, string) { return wsagent.Record{}, "curl: permission denied: " + why }
	if s.conversation == "" || s.curlHost == nil || s.curlAccessReader == nil || s.recordReader == nil {
		return deny("HTTP access requires a dashboard-hosted top-level lead")
	}
	rec, ok := s.recordReader.RecordByReplyID(s.conversation)
	if !ok || !rec.Lead || rec.Parent != nil || rec.ClosedAt != "" || rec.HandedOffAt != "" || rec.CompanionRole != "" || rec.WebResearchOnly {
		return deny("HTTP access requires an open top-level interactive lead")
	}
	if s.readOnlyAuthority() {
		return deny("HTTP access requires writable live authority")
	}
	if s.fileWrites == nil {
		return deny("the session file boundary is unavailable")
	}
	level := s.fileWrites.AuthorityForCall()
	if level != wsfs.AuthorityFull && level != wsfs.AuthorityWorkdirWrite {
		return deny("HTTP access requires writable live file authority")
	}
	if why := s.curlAccessReader.CurlAccessRefusal(s.conversation); why != "" {
		return deny(why)
	}
	return rec, ""
}

// curlSlotGranted reports a live explicit slot grant for the bound
// conversation. Identity comes only from the authenticated connection; the
// slot ID is matched exactly, and any refused gate or blank ID fails closed.
func (s *Server) curlSlotGranted(slotID string) bool {
	if slotID == "" {
		return false
	}
	rec, why := s.curlAccessRecord()
	return why == "" && slices.Contains(rec.CurlSlotGrants, slotID)
}

// curlManagedAllowed admits stored credential slots only while the live gates
// admit the bound top-level interactive lead.
func (s *Server) curlManagedAllowed() bool {
	_, why := s.curlAccessRecord()
	return why == ""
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
type curlCallMetadata struct {
	result wsdashboard.CurlResponse
	audit  wsdashboard.CurlAudit
}

// beginCurlAudit carries only host-sanitized metadata. Never serialize arguments,
// response bodies/headers, or failure text into generic audit previews.
func (s *Server) beginCurlAudit(ctx context.Context, id json.RawMessage, meta map[string]any, opts dispatchOptions) (context.Context, func(response)) {
	data := &curlCallMetadata{}
	started := time.Now()
	callID, _ := meta[mcpframe.ToolCallIDMeta].(string)
	if callID == "" {
		callID = string(id)
	}
	appendEvent := func(kind wsaudit.Kind, ok bool) {
		if s.auditSink == nil || s.conversation == "" {
			return
		}
		harness := s.currentHarness()
		if harness == "" {
			harness = "mcp"
		}
		ev, _ := wsaudit.NewEnvelope(s.conversation, harness, time.Now(), kind)
		ev.Subkind, ev.CallID = curlTool, callID
		ev.Meta = map[string]any{"method": data.audit.Method, "host": data.audit.Host, "path": data.audit.Path,
			"status": data.result.Status, "duration_ms": data.result.DurationMS, "req_bytes": data.audit.ReqBytes,
			"resp_bytes": data.audit.RespBytes, "ok": ok}
		if data.result.ManagedProvider != "" {
			ev.Meta["managed_provider"] = data.result.ManagedProvider
		}
		if kind == wsaudit.KindToolResult && data.result.Usage != nil {
			ev.Meta["usage"] = *data.result.Usage
		}
		if opts.doInner {
			ev.Meta["parent_tool"] = "do"
			ev.ParentID = ""
			if parent, _ := meta[mcpframe.ToolCallIDMeta].(string); parent != "" {
				ev.ParentID = wsaudit.NormalizeID(parent)
			}
			if opts.inner != nil {
				ev.ID = doInnerAuditID(opts.curlAuditSeq, opts.inner.Step, kind)
				ev.CallID = fmt.Sprintf("do-%d-%d", opts.curlAuditSeq, opts.inner.Step)
				ev.Meta["line"], ev.Meta["step"], ev.Meta["finally"] = opts.inner.Line, opts.inner.Step, opts.inner.Finally
			}
		}
		_ = s.auditSink.Append(ctx, ev)
	}
	return context.WithValue(ctx, curlAuditContextKey{}, data), func(resp response) {
		if data.result.DurationMS == 0 {
			data.result.DurationMS = time.Since(started).Milliseconds()
		}
		appendEvent(wsaudit.KindToolCall, true)
		appendEvent(wsaudit.KindToolResult, !responseIsError(resp) && resp.Error == nil)
	}
}

func (s *Server) handleCurl(ctx context.Context, id json.RawMessage, args map[string]any, inner *wsdo.CallRequest) response {
	if why := s.curlAccessRefusal(curlTool); why != "" {
		return curlResponse(id, wsdashboard.CurlResponse{}, errors.New(why))
	}
	// The new tool enforces the same complete schema on direct and script calls.
	if why := strictDoArguments(curlTool, args, true); why != "" {
		return curlResponse(id, wsdashboard.CurlResponse{}, errors.New(why))
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return curlResponse(id, wsdashboard.CurlResponse{}, errors.New("curl: invalid request"))
	}
	var req wsdashboard.CurlRequest
	if err = json.Unmarshal(raw, &req); err != nil {
		return curlResponse(id, wsdashboard.CurlResponse{}, errors.New("curl: invalid request types"))
	}
	// Validate the caller's raw value: JSON re-encoding would launder invalid
	// UTF-8 into replacement runes.
	if v, present := args["slot"]; present {
		if slot, ok := v.(string); !ok || !curlSlotArgValid(slot) || slot != req.Slot {
			return curlResponse(id, wsdashboard.CurlResponse{}, errors.New("curl: slot must be a non-blank HTTP auth slot ID or name"))
		}
	}
	// Bind the authorization closure to this authenticated connection; arguments
	// (including session_key) cannot select a different lead or authority.
	session := wsdashboard.CurlSession{Files: s.fileWrites, Authorize: func() error {
		if why := s.curlAccessRefusal(curlTool); why != "" {
			return errors.New(why)
		}
		return nil
	}, Granted: s.curlSlotGranted, ManagedAllowed: s.curlManagedAllowed}
	if inner != nil && inner.HasBudget {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, inner.RemainingBudget)
		defer cancel()
	}
	result, audit, err := s.curlHost.RunCurl(ctx, session, req)
	if data, ok := ctx.Value(curlAuditContextKey{}).(*curlCallMetadata); ok {
		data.result, data.audit = result, audit
	}
	return curlResponse(id, result, err)
}

type curlToolResponse struct {
	wsdashboard.CurlResponse
	Error string `json:"error,omitempty"`
}

func curlResponse(id json.RawMessage, result wsdashboard.CurlResponse, err error) response {
	if result.Headers == nil {
		result.Headers = map[string]string{}
	}
	payload := curlToolResponse{CurlResponse: result}
	if err != nil {
		payload.Error = err.Error()
	}
	raw, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return toolTextResponse(id, "", fmt.Errorf("curl: invalid response metadata"))
	}
	if err != nil {
		return toolErrorTextResponse(id, string(raw))
	}
	return toolTextResponse(id, string(raw), nil)
}
