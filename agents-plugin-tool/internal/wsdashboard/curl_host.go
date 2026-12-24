package wsdashboard

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// RunCurl executes a structured HTTP request using trusted session authority.
// The MCP caller appends the returned scrubbed metadata to its audit sink.
func (d *Daemon) RunCurl(ctx context.Context, session CurlSession, req CurlRequest) (CurlResponse, CurlAudit, error) {
	return runCurl(ctx, session, req, d.credentials, d.Endpoint().Port, defaultCurlNetwork())
}

func runCurl(ctx context.Context, session CurlSession, req CurlRequest, source wscred.Source, port int, network curlNetwork) (out CurlResponse, audit CurlAudit, err error) {
	started := time.Now()
	var sent, received atomic.Int64
	secret := ""
	redact := curlRedactor(req, secret)
	out.Headers = map[string]string{}
	defer func() {
		out.DurationMS = time.Since(started).Milliseconds()
		audit.ReqBytes, audit.RespBytes = sent.Load(), received.Load()
		audit.Method, audit.Host, audit.Path = redact(audit.Method), redact(audit.Host), redact(audit.Path)
		out.StatusText = redact(out.StatusText)
		out.Body, out.Hint, out.OutputPath = redact(out.Body), redact(out.Hint), redact(out.OutputPath)
		headers := make(map[string]string, len(out.Headers))
		for k, v := range out.Headers {
			headers[redact(k)] = redact(v)
		}
		out.Headers = headers
		if err != nil {
			err = errors.New(redact(err.Error()))
		}
	}()
	seconds := req.TimeoutSec
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 || seconds > 300 {
		return out, audit, errors.New("timeout_sec must be between 0 and 300")
	}
	if seconds == 0 {
		seconds = 30
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(seconds*float64(time.Second)))
	defer cancel()
	if port < 1 || port > 65535 {
		return out, audit, errors.New("HTTP daemon port is unavailable")
	}
	if source == nil {
		return out, audit, errors.New("HTTP credential store is unavailable")
	}
	if session.Authorize == nil {
		return out, audit, errors.New("HTTP session authorization is unavailable")
	}
	if session.Authorize() != nil {
		return out, audit, errors.New("HTTP access is not authorized")
	}
	u, managed, targetErr := curlTarget(req)
	if targetErr != nil {
		return out, audit, targetErr
	}
	audit.Host, audit.Path = u.Host, u.Path
	if audit.Path == "" {
		audit.Path = "/"
	}
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	if !curlHTTPToken(method) {
		return out, audit, errors.New("HTTP method is invalid")
	}
	audit.Method = method
	headers := make(http.Header, len(req.Headers)+1)
	for key, value := range req.Headers {
		if !curlHTTPToken(key) || !curlHeaderText(value) {
			return out, audit, errors.New("HTTP header is invalid")
		}
		switch strings.ToLower(key) {
		case "host", "content-length", "transfer-encoding", "connection", "trailer", "upgrade", "proxy-authorization":
			return out, audit, errors.New("HTTP routing and framing headers cannot be supplied")
		}
		if managed != nil && strings.EqualFold(key, "Authorization") {
			return out, audit, errors.New("caller Authorization is forbidden for managed HTTP providers")
		}
		canonical := http.CanonicalHeaderKey(key)
		if _, ok := headers[canonical]; ok {
			return out, audit, errors.New("HTTP headers must not repeat a name with different casing")
		}
		headers.Set(key, value)
	}
	if managed != nil {
		out.ManagedProvider = string(managed.provider)
		credential, credErr := source.Credential(ctx, wscred.Request{Provider: managed.provider, AgentSession: true})
		if credErr != nil || credential.Secret.IsZero() {
			if ctx.Err() != nil {
				return out, audit, curlContextError(ctx)
			}
			return out, audit, errors.New("managed HTTP provider credential is unavailable; configure it in Settings Account")
		}
		secret = credential.Secret.Reveal()
		redact = curlRedactor(req, secret)
		if !curlHeaderText(secret) {
			return out, audit, errors.New("managed HTTP provider credential is invalid")
		}
		headers.Set(managed.header, managed.scheme+secret)
	}
	p, prepErr := prepareCurlPayload(ctx, session, req)
	if prepErr != nil {
		if ctx.Err() != nil {
			return out, audit, curlContextError(ctx)
		}
		return out, audit, curlSafePayloadError(prepErr)
	}
	defer p.close()
	if ctx.Err() != nil {
		return out, audit, curlContextError(ctx)
	}
	if _, _, resolveErr := network.resolve(ctx, u.Hostname(), curlURLPort(u), port); resolveErr != nil {
		if ctx.Err() != nil {
			return out, audit, curlContextError(ctx)
		}
		return out, audit, resolveErr
	}
	request, requestErr := http.NewRequestWithContext(ctx, method, u.String(), p.body)
	if requestErr != nil {
		return out, audit, errors.New("HTTP request cannot be created")
	}
	request.Header = headers
	request.ContentLength = p.size
	if p.contentType != "" && (headers.Get("Content-Type") == "" || strings.HasPrefix(p.contentType, "multipart/")) {
		request.Header.Set("Content-Type", p.contentType)
	}
	if request.Body != nil {
		request.Body = &curlCountReader{ReadCloser: request.Body, count: &sent}
		if replay := request.GetBody; replay != nil {
			request.GetBody = func() (io.ReadCloser, error) {
				body, err := replay()
				if err != nil {
					return nil, err
				}
				return &curlCountReader{ReadCloser: body, count: &sent}, nil
			}
		}
	}
	proxySecrets := []string{}
	selectProxy := network.proxy
	network.proxy = func(request *http.Request) (*url.URL, error) {
		proxy, proxyErr := selectProxy(request)
		if proxy != nil && proxy.User != nil {
			username := proxy.User.Username()
			password, _ := proxy.User.Password()
			proxySecrets = append(proxySecrets, username, password, base64.StdEncoding.EncodeToString([]byte(username+":"+password)))
			redact = curlRedactor(req, secret, proxySecrets...)
		}
		return proxy, proxyErr
	}
	network.observe = func(resp *http.Response) {
		out.Status = resp.StatusCode
		out.StatusText = http.StatusText(resp.StatusCode)
		out.Headers = curlResponseHeaders(resp.Header, redact)
	}
	client, transport := network.client(port, session, managed != nil, &received)
	defer transport.CloseIdleConnections()
	resp, sendErr := client.Do(request)
	if sendErr != nil {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		if ctx.Err() != nil {
			return out, audit, curlContextError(ctx)
		}
		return out, audit, errors.New("HTTP request failed destination, redirect, authorization, or transport validation")
	}
	defer resp.Body.Close()
	out.Status = resp.StatusCode
	// A peer controls the wire status phrase; expose only standard status text.
	out.StatusText = http.StatusText(resp.StatusCode)
	out.Headers = curlResponseHeaders(resp.Header, redact)
	if receiveErr := p.receive(ctx, resp, &out, redact, secret); receiveErr != nil {
		if ctx.Err() != nil {
			return out, audit, curlContextError(ctx)
		}
		return out, audit, curlSafePayloadError(receiveErr)
	}
	return out, audit, nil
}

func curlContextError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("HTTP request timed out")
	}
	return errors.New("HTTP request canceled")
}

func curlHTTPToken(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_"+string(rune(96))+"|~", r) {
			continue
		}
		return false
	}
	return true
}

// Payload helpers may wrap OS, reader, and live-authorization errors. Return
// only fixed diagnostics; transport-controlled strings never reach callers.
func curlSafePayloadError(err error) error {
	for _, safe := range []string{
		"extract_base64_path requires output_path",
		"extract_base64_path must be a JSON dot/index path",
		"extract_base64_path target is missing",
		"extract_base64_path target must be a base64 string",
		"extracted data URL must use base64 encoding",
		"media JSON response exceeds the 140 MiB cap",
		"media response must be valid UTF-8 JSON",
		"media response is not valid JSON",
		"media response has invalid trailing JSON data",
		"media JSON exceeds the nesting or structural complexity limit",
		"HTTP output exceeds the 100 MiB cap",
		"refusing to save a response containing the managed credential",
		"HTTP file path is outside the session boundary or protected",
		"multipart and encoded placeholder files cannot be mixed",
		"multipart body must be an object",
		"declared file placeholder is absent from body",
		"declared file placeholder is absent or shadowed by an overlapping token",
		"encoded files require a UTF-8 placeholder",
		"file encoding must be multipart, data_url or base64",
		"file placeholders must be unique",
		"multipart files require a field without control characters",
		"multipart field names must not contain control characters",
		"multipart field must contain JSON values",
		"multipart filename contains control characters",
		"file mime must be a valid media type without control characters",
		"HTTP input files exceed the 100 MiB raw cap or cannot be inspected",
		"HTTP input files exceed the 100 MiB raw cap",
		"HTTP input file changed during preparation",
		"file placeholder substitution would produce invalid JSON",
		"HTTP body must be UTF-8 and at most 140 MiB",
		"HTTP body must be a string, object or array",
		"HTTP body must contain valid JSON values",
		"HTTP body must contain JSON values",
		"encoded HTTP payload exceeds the 140 MiB cap",
		"HTTP JSON body exceeds its size or nesting limit",
		"HTTP JSON body exceeds its size limit or contains invalid UTF-8",
		"HTTP JSON body exceeds its size limit",
		"file placeholder tokens exceed the 64 KiB combined limit",
		"file placeholder pattern is too complex",
	} {
		if err.Error() == safe || strings.HasSuffix(err.Error(), ": "+safe) {
			return errors.New(safe)
		}
	}
	// base64.CorruptInputError is wrapped as a plain string by receive.
	if strings.Contains(err.Error(), "illegal base64 data") {
		return errors.New("HTTP extracted media contains invalid base64")
	}
	return errors.New("HTTP payload or response failed validation, session authorization, or file processing")
}
