package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
)

// workerForwardTimeout bounds a forwarded call.
const workerForwardTimeout = 60 * time.Second

// scrubbedWorkerToken reports whether this connection carries the exec
// placeholder instead of an issued capability. A bound worker never reads
// its environment's token, so it is never scrubbed.
func (s *Server) scrubbedWorkerToken() bool {
	return s.workerMCP == nil && strings.TrimSpace(s.getenv(wsharnessenv.WorkerToken)) == wsharnessenv.WorkerTokenSentinel
}

// nestedWorkerRefusal refuses a runner-backed tool called by a ws-mcp nested
// in a worker's exec job, whose environment holds no usable capability. An
// issued token, a conversation-bound connection, and a server the daemon
// granted a runner keep their own routes.
func (s *Server) nestedWorkerRefusal(name string) string {
	if !isAgentTool(name) && !isPiTool(name) && name != "compact" {
		return ""
	}
	if s.conversation != "" || s.workerMCP != nil {
		return ""
	}
	if !s.scrubbedWorkerToken() {
		if s.agents != nil || strings.TrimSpace(s.getenv(wsharnessenv.WorkerToken)) != "" {
			return ""
		}
		env := os.Environ()
		if s.env != nil {
			env = s.env.list
		}
		if !wsharnessenv.IsWorker(env) {
			return ""
		}
	}
	return name + ": not available to a ws-mcp command started from a worker's shell or exec job. Nothing was sent or changed. Call " + name + " through this session's own MCP tools instead"
}

// workerForwardCredentials looks up a forwarding worker's current
// capability and endpoint from its token-resolved binding. It runs per
// forwarded call, never falls back to the hello's original environment
// snapshot, and fails closed when the binding cannot authenticate this
// conversation right now (parked, rotated away, or mismatched).
func (s *Server) workerForwardCredentials() (token, endpoint string, ok bool) {
	binding := s.workerMCP
	if binding == nil || binding.Credentials == nil || s.conversation == "" {
		return "", "", false
	}
	token, endpoint, ok = binding.Credentials(s.conversation)
	token = strings.TrimSpace(token)
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if !ok || token == "" || endpoint == "" {
		return "", "", false
	}
	return token, endpoint, true
}

// workerForward uses the hosting daemon endpoint in memory, or discovers the
// current daemon for standalone processes that can outlive a replacement.
// The inherited endpoint remains a fallback for older setups and tests.
// A token-resolved worker with a binding never uses that snapshot path:
// its current credential comes from the binding alone.
func (s *Server) workerForward() (token, endpoint string, ok bool) {
	if s.workerMCP != nil {
		return s.workerForwardCredentials()
	}
	// Existing worker processes pass these environment names across the daemon boundary.
	token = strings.TrimSpace(s.getenv(wsagent.EnvPiToken))
	endpoint = strings.TrimRight(strings.TrimSpace(s.getenv(wsagent.EnvPiEndpoint)), "/")
	if token != "" {
		if dir, err := s.dashboard.stateDir(); err == nil {
			if ep, err := wsdashboard.ReadEndpointFrom(dir, s.endpoint); err == nil && ep.Port > 0 && ep.Port <= 65535 {
				endpoint = fmt.Sprintf("http://127.0.0.1:%d", ep.Port)
			}
		}
	}
	return token, endpoint, token != "" && endpoint != ""
}

// workerForwards reports whether this server forwards worker tools: it has
// no runner of its own and the runner gave it a token. With a
// token-resolved binding the role is fixed by the binding itself
// (Credentials present only for forwarding workers), so discovery keeps
// listing the tools while the current credential is momentarily
// unavailable; each actual forwarded call re-checks Credentials and
// fails closed instead. A forwarding binding wins over any agents
// handle present on this server: a bound worker forwards on its own
// credential (or fails closed) and never falls back to a lead runner.
// A bound worker without Credentials likewise never revives the hello's
// environment snapshot below.
func (s *Server) workerForwards() bool {
	if s.workerMCP != nil {
		return s.workerMCP.Credentials != nil
	}
	if s.agents != nil {
		return false
	}
	_, _, ok := s.workerForward()
	return ok
}

// daemonRefusal is a non-2xx answer the daemon wrote to a forwarded call: a
// definite refusal. Every other workerCall error (no answer, a timeout, a lost
// connection, an unreadable or undecodable answer) leaves unknown whether
// the daemon acted on the call before its answer was lost.
type daemonRefusal struct {
	status int
	msg    string
}

func (e *daemonRefusal) Error() string { return e.msg }

type unsupportedAgentOperation struct{ fallback string }

func (e *unsupportedAgentOperation) Error() string {
	return "unsupported operation on the current daemon; " + e.fallback
}

func agentRouteCapability(err error, fallback string) error {
	var refusal *daemonRefusal
	if errors.As(err, &refusal) && refusal.status == http.StatusNotFound && refusal.msg == "unknown agent route" {
		return &unsupportedAgentOperation{fallback: fallback}
	}
	return err
}

// definiteDaemonRefusal reports whether err is a daemon's written refusal,
// not a call whose outcome is unknown.
func definiteDaemonRefusal(err error) bool {
	var refusal *daemonRefusal
	return errors.As(err, &refusal)
}

// workerCall posts one forwarded call to the token route and decodes its
// answer into out; a non-2xx answer is a *daemonRefusal. The exec
// placeholder is refused here, before endpoint discovery, and never sent.
func (s *Server) workerCall(ctx context.Context, op string, body any, timeout time.Duration, out any) error {
	if s.scrubbedWorkerToken() {
		return errors.New("this command runs in a worker's exec job, which holds no worker credential; use this session's own MCP tools instead")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	token, endpoint, ok := s.workerForward()
	if s.workerMCP != nil && !ok {
		return errors.New("worker forwarding credentials unavailable for this session")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+wsagent.RoutePrefix+"/by-token/"+op, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("the dashboard daemon did not answer at %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return fmt.Errorf("read the dashboard daemon's answer: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		return &daemonRefusal{status: resp.StatusCode, msg: strings.TrimSpace(string(answer))}
	}
	if err := json.Unmarshal(answer, out); err != nil {
		return fmt.Errorf("the dashboard daemon's answer is not JSON: %w", err)
	}
	return nil
}
