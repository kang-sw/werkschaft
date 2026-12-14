package werk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/mcpframe"
)

// mcpclient.go is the harness's ws tool client: MCP Streamable HTTP with JSON
// responses against the daemon's per-session route (wsdashboard
// proxy_http.go), authenticated by the session bearer. Each POST carries one
// JSON-RPC message and a request is answered in the response body. The daemon
// serves a session from the token alone and replays an initialize for a
// client that initialized against an earlier daemon, so a call after a daemon
// replacement needs no new handshake.

// mcpProtocolVersion is the protocol version the client asks for.
const mcpProtocolVersion = "2025-06-18"

// MCPTool is one ws tool as the daemon lists it.
type MCPTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// MCP is a ws tool client. It is safe for concurrent calls.
type MCP struct {
	URL   string
	Token string
	HTTP  *http.Client
	// Version is the clientInfo version of the handshake.
	Version string

	seq    atomic.Int64
	initMu sync.Mutex
	inited bool
	// ConnectWait bounds how long a call that cannot reach the daemon keeps
	// trying: a daemon replacement leaves the route down for a few seconds.
	ConnectWait time.Duration
}

// DefaultConnectWait is how long a call waits for an unreachable route.
const DefaultConnectWait = 30 * time.Second

// maxMCPBody bounds a route response.
const maxMCPBody = 64 << 20

// String keeps the bearer out of any printed client.
func (m *MCP) String() string   { return "werk.MCP(" + m.URL + ")" }
func (m *MCP) GoString() string { return m.String() }

var (
	defaultMCPClientOnce sync.Once
	defaultMCPClient     *http.Client
)

func defaultMCPHTTPClient() *http.Client {
	defaultMCPClientOnce.Do(func() {
		var tr *http.Transport
		if base, ok := http.DefaultTransport.(*http.Transport); ok {
			tr = base.Clone()
		} else {
			tr = &http.Transport{
				DialContext: (&net.Dialer{
					Timeout:   30 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				ForceAttemptHTTP2:     true,
				MaxIdleConns:          100,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   10 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
			}
		}
		// Disable keep-alives so daemon hot-restarts never leave a stale idle
		// socket in the pool: Go's net/http refuses to retry non-idempotent POST
		// on an EOF/broken-pipe write, bypassing dial-refusal retryConnect.
		tr.DisableKeepAlives = true
		tr.Proxy = nil
		defaultMCPClient = &http.Client{Transport: tr}
	})
	return defaultMCPClient
}

func (m *MCP) client() *http.Client {
	client := m.HTTP
	if client == nil {
		// Honor a non-nil http.DefaultClient.Transport so test fixture
		// interceptors (such as cmd/ws-mcp installWerkFixtureTransport) can
		// wrap worker MCP traffic, while production nil-Transport falls back
		// to defaultMCPHTTPClient() with DisableKeepAlives=true and Proxy=nil.
		if def := http.DefaultClient; def != nil && def.Transport != nil {
			client = def
		} else {
			client = defaultMCPHTTPClient()
		}
	}
	// In particular, a 307 or 308 cannot submit this POST to a second URL.
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &noRedirect
}

// rpcError is a JSON-RPC error answer.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("ws-mcp: %s (%d)", e.Message, e.Code) }

// ErrNotDelivered marks a request that never reached the daemon (the
// connection failed before the request was written, or the daemon refused the
// request pre-dispatch with HTTP 503 Service Unavailable during startup
// recovery/shutdown), so it ran nothing and may be sent again.
var ErrNotDelivered = errors.New("the request did not reach the daemon")

// retryableHTTPError wraps ErrNotDelivered for pre-dispatch HTTP 503 refusals
// from /mcp/session, carrying any server-advised Retry-After delay.
type retryableHTTPError struct {
	status     int
	retryAfter time.Duration
	hasAfter   bool
}

func (e *retryableHTTPError) Error() string {
	return fmt.Sprintf("the daemon is temporarily unavailable (%d)", e.status)
}

func (e *retryableHTTPError) Unwrap() error { return ErrNotDelivered }

// parseMCPRetryAfter parses a positive HTTP Retry-After header (delay-seconds
// or HTTP-date). Zero, negative, malformed, or past values return (0, false).
// Positive delay-seconds values that would overflow time.Duration saturate to
// math.MaxInt64 instead of wrapping negative.
func parseMCPRetryAfter(val string, now time.Time) (time.Duration, bool) {
	val = strings.TrimSpace(val)
	if val == "" {
		return 0, false
	}
	allDigits := true
	for i := 0; i < len(val); i++ {
		if val[i] < '0' || val[i] > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		const maxRetryAfterSeconds = int64(math.MaxInt64 / time.Second)
		secs, err := strconv.ParseInt(val, 10, 64)
		if err != nil {
			if errors.Is(err, strconv.ErrRange) {
				return time.Duration(math.MaxInt64), true
			}
			return 0, false
		}
		if secs <= 0 {
			return 0, false
		}
		if secs > maxRetryAfterSeconds {
			return time.Duration(math.MaxInt64), true
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(val); err == nil {
		d := t.Sub(now)
		if d <= 0 {
			return 0, false
		}
		return d, true
	}
	return 0, false
}

// post sends one message. A request (withID) returns the result; a
// notification returns nil.
func (m *MCP) post(ctx context.Context, method string, params any, withID bool) (json.RawMessage, error) {
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		msg["params"] = params
	}
	var id int64
	if withID {
		id = m.seq.Add(1)
		msg["id"] = id
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.URL, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+m.Token)
	resp, err := m.client().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if notDelivered(err) {
			return nil, fmt.Errorf("%w: %v", ErrNotDelivered, urlFree(err))
		}
		return nil, fmt.Errorf("the connection to the daemon failed: %v", urlFree(err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMCPBody))
	if err != nil {
		return nil, fmt.Errorf("reading the daemon's answer: %v", urlFree(err))
	}
	if resp.StatusCode == http.StatusAccepted && !withID {
		return nil, nil
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("the daemon refused the session token (%d)", resp.StatusCode)
	}
	if resp.StatusCode == http.StatusServiceUnavailable {
		after, ok := parseMCPRetryAfter(resp.Header.Get("Retry-After"), time.Now())
		return nil, &retryableHTTPError{status: resp.StatusCode, retryAfter: after, hasAfter: ok}
	}
	if !withID {
		return nil, nil
	}
	var answer struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(body), &answer); err != nil {
		return nil, fmt.Errorf("the daemon answered %d with no JSON-RPC answer", resp.StatusCode)
	}
	if answer.Error != nil {
		return nil, answer.Error
	}
	return answer.Result, nil
}

// notDelivered reports a failure before any request byte was written: a
// refused or unreachable connection.
func notDelivered(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// urlFree is err's text without the request URL a transport error repeats.
func urlFree(err error) string {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) {
		if inner := ue.Unwrap(); inner != nil {
			return inner.Error()
		}
	}
	return err.Error()
}

// retryConnect runs f, trying again while the daemon is unreachable or refuses
// pre-dispatch with HTTP 503 Service Unavailable (respecting Retry-After).
func (m *MCP) retryConnect(ctx context.Context, f func() (json.RawMessage, error)) (json.RawMessage, error) {
	wait := m.ConnectWait
	if wait <= 0 {
		wait = DefaultConnectWait
	}
	deadline := time.Now().Add(wait)
	delay := 250 * time.Millisecond
	for {
		out, err := f()
		if !errors.Is(err, ErrNotDelivered) {
			return out, err
		}
		waitDelay := delay
		var httpRetry *retryableHTTPError
		if errors.As(err, &httpRetry) && httpRetry.hasAfter && httpRetry.retryAfter > waitDelay {
			waitDelay = httpRetry.retryAfter
		}
		now := time.Now()
		// Never shorten a required backoff or server Retry-After into an early
		// attempt, and never issue another attempt at or after the deadline.
		if !now.Before(deadline) || waitDelay >= deadline.Sub(now) {
			return out, err
		}
		timer := time.NewTimer(waitDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !time.Now().Before(deadline) {
			return out, err
		}
		if delay < 2*time.Second {
			delay *= 2
		}
	}
}

// Initialize opens the session: initialize, then the initialized
// notification. It is idempotent, and a failed attempt is tried again by the
// next call.
func (m *MCP) Initialize(ctx context.Context) error {
	m.initMu.Lock()
	defer m.initMu.Unlock()
	if m.inited {
		return nil
	}
	if _, err := m.retryConnect(ctx, func() (json.RawMessage, error) {
		return m.post(ctx, "initialize", map[string]any{
			"protocolVersion": mcpProtocolVersion,
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "ws-werk", "version": m.Version},
		}, true)
	}); err != nil {
		return err
	}
	if _, err := m.retryConnect(ctx, func() (json.RawMessage, error) {
		return m.post(ctx, "notifications/initialized", nil, false)
	}); err != nil {
		return err
	}
	m.inited = true
	return nil
}

// ListTools lists the ws tools the session may call.
func (m *MCP) ListTools(ctx context.Context) ([]MCPTool, error) {
	if err := m.Initialize(ctx); err != nil {
		return nil, err
	}
	var out []MCPTool
	cursor := ""
	for range 20 {
		var params any
		if cursor != "" {
			params = map[string]any{"cursor": cursor}
		}
		raw, err := m.retryConnect(ctx, func() (json.RawMessage, error) { return m.post(ctx, "tools/list", params, true) })
		if err != nil {
			return nil, err
		}
		var page struct {
			Tools      []MCPTool `json:"tools"`
			NextCursor string    `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("tools/list answered an unreadable list")
		}
		out = append(out, page.Tools...)
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	return out, nil
}

// CallResult is a tools/call answer.
type CallResult struct {
	Text    string
	IsError bool
	Images  []ToolImage
}

// ToolImage holds an MCP image payload, encoded as received from the tool.
// Payloads are request-local; conversation history retains only metadata.
type ToolImage struct {
	MIMEType string
	Data     string
}

// ErrDeliveryUnknown marks a call whose connection failed after the request
// was sent: the tool may or may not have run, so the caller must not send it
// again.
var ErrDeliveryUnknown = errors.New("the connection failed while the call ran")

// Call runs a ws tool. A call that never reached the daemon is retried while
// the daemon is down; one whose delivery is unknown is not, and answers
// ErrDeliveryUnknown.
func (m *MCP) Call(ctx context.Context, name string, args json.RawMessage) (CallResult, error) {
	return m.CallCorrelated(ctx, name, args, "")
}

// CallCorrelated sends the provider call ID as private MCP metadata.
func (m *MCP) CallCorrelated(ctx context.Context, name string, args json.RawMessage, callID string) (CallResult, error) {
	if err := m.Initialize(ctx); err != nil {
		return CallResult{}, err
	}
	var arguments any = map[string]any{}
	if len(bytes.TrimSpace(args)) > 0 {
		arguments = json.RawMessage(args)
	}
	params := map[string]any{"name": name, "arguments": arguments}
	if callID != "" {
		params["_meta"] = map[string]string{mcpframe.ToolCallIDMeta: callID}
	}
	raw, err := m.retryConnect(ctx, func() (json.RawMessage, error) {
		return m.post(ctx, "tools/call", params, true)
	})
	if err != nil {
		var rpc *rpcError
		switch {
		case errors.As(err, &rpc), errors.Is(err, ErrNotDelivered), ctx.Err() != nil:
			return CallResult{}, err
		}
		return CallResult{}, fmt.Errorf("%w: %v", ErrDeliveryUnknown, err)
	}
	var res struct {
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			MIMEType string `json:"mimeType"`
			Data     string `json:"data"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return CallResult{}, fmt.Errorf("tools/call answered an unreadable result")
	}
	var parts []string
	var images []ToolImage
	for _, c := range res.Content {
		if c.Type == "text" || c.Type == "" {
			parts = append(parts, c.Text)
		}
		if c.Type == "image" && supportedToolImage(c.MIMEType) && c.Data != "" {
			images = append(images, ToolImage{MIMEType: c.MIMEType, Data: c.Data})
		}
	}
	return CallResult{Text: strings.Join(parts, "\n"), IsError: res.IsError, Images: images}, nil
}
