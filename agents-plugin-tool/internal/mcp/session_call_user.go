package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsalerthistory"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

const sessionCallUserTool = "session.call_user"

// UserAlertHost dispatches a validated top-level lead's alert through the daemon.
type UserAlertHost interface {
	CallUser(context.Context, UserAlertRequest) (UserAlertResult, error)
}

type UserAlertRequest struct {
	Command *wsalerthistory.Command `json:"command,omitempty"`
	ReplyID string                  `json:"reply_id"`
	Title   string                  `json:"title,omitempty"`
	Message string                  `json:"message"`
	Urgency string                  `json:"urgency"`
	Topic   string                  `json:"topic,omitempty"`
	AlarmID string                  `json:"alarm_id,omitempty"`
}

type UserAlertResult struct {
	AlertID       string `json:"alert_id"`
	Status        string `json:"status"`
	DeliveredTo   int    `json:"delivered_to"`
	AlarmDisarmed bool   `json:"alarm_disarmed"`
}

func (s *Server) handleSessionCallUser(ctx context.Context, id json.RawMessage, args map[string]any) response {
	key, _ := args["session_key"].(string)
	key = strings.TrimSpace(key)
	entry, ok := s.lookupSession(key)
	if !ok || !entry.isTopLevelLead() {
		return toolTextResponse(id, "", fmt.Errorf("%s requires a top-level lead session key", sessionCallUserTool))
	}
	request := UserAlertRequest{ReplyID: wsmailbox.ReplyID(key)}
	if raw, present := args["command"]; present {
		if s.conversation == "" || request.ReplyID != s.conversation {
			return toolTextResponse(id, "", fmt.Errorf("command requires this connection's own hosted lead session key"))
		}
		host := s.userCommandHost()
		if host == nil {
			return toolTextResponse(id, "", errUserCommandUnavailable)
		}
		if err := host.Lead(s.conversation); err != nil {
			return toolTextResponse(id, "", errUserCommandLeadOnly)
		}
		obj, ok := raw.(map[string]any)
		if !ok {
			return toolTextResponse(id, "", fmt.Errorf("command must be an object"))
		}
		var c wsalerthistory.Command
		for field, dst := range map[string]*string{"label": &c.Label, "line": &c.Line, "cwd": &c.Cwd, "description": &c.Description} {
			if value, exists := obj[field]; exists {
				text, ok := value.(string)
				if !ok {
					return toolTextResponse(id, "", fmt.Errorf("command %s must be a string", field))
				}
				*dst = text
			}
		}
		c, err := c.Definition()
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		request.Command = &c
	}

	request.Message, _ = args["message"].(string)
	request.Message = strings.TrimSpace(request.Message)
	request.Title, _ = args["title"].(string)
	request.Title = strings.TrimSpace(request.Title)
	request.Topic, _ = args["topic"].(string)
	request.Topic = strings.TrimSpace(request.Topic)
	request.AlarmID, _ = args["alarm_id"].(string)
	request.AlarmID = strings.TrimSpace(request.AlarmID)
	request.Urgency, _ = args["urgency"].(string)
	if request.Urgency == "" {
		request.Urgency = "normal"
	}
	format, _ := args["format"].(string)
	if format == "" {
		format = "text"
	}
	var err error
	switch {
	case request.Message == "" || utf8.RuneCountInString(request.Message) > 1000:
		err = fmt.Errorf("message is required and must contain at most 1000 runes")
	case utf8.RuneCountInString(request.Title) > 200:
		err = fmt.Errorf("title must contain at most 200 runes")
	case len(request.Topic) > 256:
		err = fmt.Errorf("topic must contain at most 256 bytes")
	case request.Urgency != "normal" && request.Urgency != "alarm":
		err = fmt.Errorf("urgency must be normal or alarm")
	case format != "text" && format != "json":
		err = fmt.Errorf("format must be text or json")
	}
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	var result UserAlertResult
	if s.userAlerts != nil {
		result, err = s.userAlerts.CallUser(ctx, request)
	} else {
		result, err = s.dispatchUserAlertHTTP(ctx, request)
	}
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	out := map[string]any{"alert_id": result.AlertID, "status": result.Status, "delivered_to": result.DeliveredTo, "urgency": request.Urgency}
	if request.AlarmID != "" {
		out["alarm_disarmed"] = result.AlarmDisarmed
	}
	if format == "json" {
		return toolJSONResponse(id, out, nil)
	}
	text := fmt.Sprintf("alert_id: %s\nstatus: %s\ndelivered_to: %d\nurgency: %s\n", result.AlertID, result.Status, result.DeliveredTo, request.Urgency)
	if request.AlarmID != "" {
		text += fmt.Sprintf("alarm_disarmed: %t\n", result.AlarmDisarmed)
	}
	return toolTextResponse(id, text, nil)
}

func (s *Server) dispatchUserAlertHTTP(ctx context.Context, alert UserAlertRequest) (UserAlertResult, error) {
	var result UserAlertResult
	dir, err := s.dashboard.stateDir()
	if err != nil {
		return result, err
	}
	ep, err := wsdashboard.ReadEndpointFrom(dir, s.endpoint)
	if err != nil {
		return result, fmt.Errorf("%s requires a dashboard daemon; start Werkschaft or connect to a running dashboard daemon: %w", sessionCallUserTool, err)
	}
	raw, err := json.Marshal(alert)
	if err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/internal/user-alert", ep.Port), bytes.NewReader(raw))
	if err != nil {
		return result, err
	}
	req.Header.Set("Authorization", "Bearer "+ep.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return result, fmt.Errorf("contact dashboard daemon for user alert: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return result, fmt.Errorf("user alert: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result)
	return result, err
}
