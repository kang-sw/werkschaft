package wsdashboard

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wshttpauth"
)

const (
	curlDefaultTimeoutSec = 60
	curlMaxTimeoutSec     = 300
)

var (
	errCurlUnauthorized = errors.New("HTTP access is no longer authorized")
	errCurlAlreadyRun   = errors.New("HTTP transfer has already run")
)

// curlTransfer is one request pinned to its target and slot. Everything except
// the atomics is fixed by prepareCurlTransfer, so check may run beside run.
type curlTransfer struct {
	session CurlSession
	req     CurlRequest
	auth    *HTTPAuth
	port    int
	network curlNetwork
	timeout time.Duration

	requested *url.URL        // the caller's target, for the unmanaged re-check
	url       *url.URL        // the canonical target sent on the wire
	target    *httpAuthTarget // nil: no slot governed the target
	method    string
	headers   http.Header
	provider  string
	audit     CurlAudit
	redact    func(string) string

	preflighted atomic.Bool
	payload     atomic.Pointer[curlPayload] // approved bytes that run sends
	ran         atomic.Bool
	injected    atomic.Bool // the credential was read; its generation is final
}

// prepareCurlTransfer validates req and pins the slot. It opens no session
// file, reads no credential, and touches no network. The transfer it returns
// is never nil; on error it carries only the metadata RunCurl audits.
func prepareCurlTransfer(session CurlSession, req CurlRequest, auth *HTTPAuth, port int, network curlNetwork) (*curlTransfer, error) {
	req.Headers, req.Files = maps.Clone(req.Headers), slices.Clone(req.Files)
	for i := range req.Files {
		file := &req.Files[i]
		file.Offset, file.Length = curlCloneInt64(file.Offset), curlCloneInt64(file.Length)
	}
	x := &curlTransfer{session: session, req: req, auth: auth, port: port, network: network, redact: curlRedactor(req, "")}
	return x, curlRedactError(x.pin(), x.redact)
}

func curlCloneInt64(v *int64) *int64 {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func (x *curlTransfer) pin() error {
	seconds := x.req.TimeoutSec
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 || seconds > curlMaxTimeoutSec {
		return errors.New("timeout_sec must be between 0 and 300")
	}
	if seconds == 0 {
		seconds = curlDefaultTimeoutSec
	}
	x.timeout = time.Duration(seconds * float64(time.Second))
	if x.port < 1 || x.port > 65535 {
		return errors.New("HTTP daemon port is unavailable")
	}
	if x.auth == nil {
		return errHTTPAuthUnavailable
	}
	if x.session.Authorize == nil {
		return errors.New("HTTP session authorization is unavailable")
	}
	if x.session.Authorize() != nil {
		return errors.New("HTTP access is not authorized")
	}
	var err error
	if x.requested, err = curlTarget(x.req); err != nil {
		return err
	}
	if x.url, x.target, err = x.auth.resolveSession(x.requested, x.req.Slot, x.session); err != nil {
		return err
	}
	if x.target != nil {
		if err := curlManagedAuthority(x.url, x.target.slot); err != nil {
			return curlManagedError(x.target, err)
		}
	}
	x.audit.Host, x.audit.Path = x.url.Host, x.url.Path
	if x.audit.Path == "" {
		x.audit.Path = "/"
	}
	x.method = x.req.Method
	if x.method == "" {
		x.method = http.MethodGet
	}
	if !curlHTTPToken(x.method) {
		return errors.New("HTTP method is invalid")
	}
	x.audit.Method = x.method
	x.headers = make(http.Header, len(x.req.Headers)+1)
	for key, value := range x.req.Headers {
		if !curlHTTPToken(key) || !curlHeaderText(value) {
			return errors.New("HTTP header is invalid")
		}
		switch strings.ToLower(key) {
		case "host", "content-length", "transfer-encoding", "connection", "trailer", "upgrade", "proxy-authorization":
			return errors.New("HTTP routing and framing headers cannot be supplied")
		}
		canonical := http.CanonicalHeaderKey(key)
		if _, ok := x.headers[canonical]; ok {
			return errors.New("HTTP headers must not repeat a name with different casing")
		}
		x.headers.Set(key, value)
	}
	if x.target != nil {
		x.provider = curlManagedProvider(x.target.slot)
		if strings.EqualFold(x.method, http.MethodConnect) {
			return curlManagedError(x.target, errCurlManagedConnect)
		}
		// Refuse a caller collision now; run repeats this once the generated
		// Content-Type is known.
		if err := x.target.CheckCaller(x.headers, x.url.RawQuery); err != nil {
			return err
		}
		x.network = x.target.Network(x.network)
	}
	x.network.managedDestination = x.auth.managedDestination
	return nil
}

// finishPrepared runs a transfer, or reports its preparation failure in the
// same envelope.
func (x *curlTransfer) finishPrepared(ctx context.Context, err error) (CurlResponse, CurlAudit, error) {
	if err == nil {
		return x.run(ctx)
	}
	audit := x.audit
	audit.Method, audit.Host, audit.Path = x.redact(audit.Method), x.redact(audit.Host), x.redact(audit.Path)
	return CurlResponse{Headers: map[string]string{}, ManagedProvider: x.redact(x.provider)}, audit, err
}

// revalidate re-reads the live session and slot state behind the pin. An
// unmanaged target must still be ungoverned: a slot created or edited since
// preparation ends the request instead of changing how it is sent. Errors are
// fixed text or name the lead's own pinned slot. rotated admits a newer token
// generation of the same binding.
func (x *curlTransfer) revalidate(rotated bool) error {
	if x.target != nil {
		return x.target.check(rotated && x.rotatable())
	}
	if x.session.Authorize() != nil {
		return errCurlUnauthorized
	}
	_, err := x.auth.resolveUnmanaged(x.requested, errHTTPAuthRerouted)
	return err
}

func (x *curlTransfer) rotatable() bool {
	return x.target.slot.Method == wshttpauth.Device || x.target.slot.Method == wshttpauth.PKCE
}

// authorize gates every step of run. Until the credential is read, another
// request's token refresh is admitted, as Credential itself does.
func (x *curlTransfer) authorize() error { return x.revalidate(!x.injected.Load()) }

// check is the caller's revocation probe. A concurrent token refresh is not a
// revocation, so it never ends a transfer already on the wire.
func (x *curlTransfer) check() error {
	return curlRedactError(x.label(x.revalidate(true)), x.redact)
}

// label names the pinned slot, except to a session refused every slot.
func (x *curlTransfer) label(err error) error {
	if errors.Is(err, errHTTPAuthLeadOnly) {
		return err
	}
	return curlManagedError(x.target, err)
}

// failure prefers the pin's own refusal over a fixed fallback, so a failed
// transfer says why without quoting transport-controlled text.
func (x *curlTransfer) failure(fallback error) error {
	err := x.authorize()
	if errors.Is(err, errHTTPAuthLeadOnly) || (err != nil && x.target == nil) {
		return err
	}
	return curlManagedFailure(x.target, fallback)
}

// payloadError explains a failed payload; authorize is the check it ran under.
func (x *curlTransfer) payloadError(ctx context.Context, err error, authorize func() error) error {
	if curlContextEnded(ctx) {
		return curlContextError(ctx)
	}
	if denied := authorize(); denied != nil {
		return x.label(denied)
	}
	return curlSafePayloadError(err)
}

// takePayload returns what run sends. An approved transfer sends the bytes its
// preflight prepared and never opens the files again.
func (x *curlTransfer) takePayload(ctx context.Context, work CurlSession) (*curlPayload, error) {
	if !x.needsApproval() {
		return prepareCurlPayload(ctx, work, x.req)
	}
	p := x.payload.Swap(nil)
	if p == nil {
		return nil, errHTTPAuthNotApproved
	}
	p.session = work
	return p, nil
}

// curlCountRequest counts the body bytes sent, replays included. It leaves
// http.NoBody bare: net/http knows an empty body only by that value and frames
// any other zero-length one as a body of unknown size.
func curlCountRequest(request *http.Request, sent *atomic.Int64) {
	wrap := func(body io.ReadCloser) io.ReadCloser {
		if body == nil || body == http.NoBody {
			return body
		}
		return &curlCountReader{ReadCloser: body, count: sent}
	}
	request.Body = wrap(request.Body)
	if replay := request.GetBody; replay != nil {
		request.GetBody = func() (io.ReadCloser, error) {
			body, err := replay()
			if err != nil {
				return nil, err
			}
			return wrap(body), nil
		}
	}
}

// run performs the transfer. Its deadline starts here, not at preparation.
func (x *curlTransfer) run(ctx context.Context) (out CurlResponse, audit CurlAudit, err error) {
	started := time.Now()
	var sent, received atomic.Int64
	// active lists every injected credential form plus proxy userinfo; the
	// redactor and the response receiver derive their escaped variants.
	var active []string
	redact := x.redact
	receivedRedacted := false
	out.Headers = map[string]string{}
	out.ManagedProvider = x.provider
	audit = x.audit
	defer func() {
		out.DurationMS = time.Since(started).Milliseconds()
		audit.ReqBytes, audit.RespBytes = sent.Load(), received.Load()
		audit.Method, audit.Host, audit.Path = redact(audit.Method), redact(audit.Host), redact(audit.Path)
		if !receivedRedacted {
			out.StatusText = redact(out.StatusText)
			out.Body, out.Truncated = curlInlineText(redact(out.Body), out.Truncated)
			out.Hint, out.OutputPath = redact(out.Hint), redact(out.OutputPath)
			out.ManagedProvider = redact(out.ManagedProvider)
			out.Headers = curlRedactHeaders(out.Headers, redact)
		} else {
			out.Body, out.Truncated = curlInlineText(out.Body, out.Truncated)
		}
		err = curlRedactError(err, redact)
	}()
	if !x.ran.CompareAndSwap(false, true) {
		return out, audit, errCurlAlreadyRun
	}
	ctx, cancel := context.WithTimeout(ctx, x.timeout)
	defer cancel()
	if err := x.authorize(); err != nil {
		return out, audit, x.label(err)
	}
	// work is the session the payload, dial, redirect, round-trip, and
	// output checks consult: every one re-runs the pin.
	work := x.session
	work.Authorize = x.authorize
	network, target := x.network, x.target
	p, prepErr := x.takePayload(ctx, work)
	if prepErr != nil {
		return out, audit, x.payloadError(ctx, prepErr, x.authorize)
	}
	defer p.close()
	if curlContextEnded(ctx) {
		return out, audit, curlContextError(ctx)
	}
	request, requestErr := http.NewRequestWithContext(ctx, x.method, x.url.String(), p.body)
	if requestErr != nil {
		return out, audit, errors.New("HTTP request cannot be created")
	}
	request.Header = x.headers
	request.ContentLength = p.size
	p.setContentType(request.Header)
	if target != nil {
		// Caller and generated headers and the query are final here; a value
		// at the slot's injection point is refused before any secret is read.
		if err := target.CheckCaller(request.Header, request.URL.RawQuery); err != nil {
			return out, audit, err
		}
		credential, credErr := target.Credential(ctx)
		if credErr != nil {
			if curlContextEnded(ctx) {
				return out, audit, curlContextError(ctx)
			}
			return out, audit, x.label(credErr)
		}
		x.injected.Store(true)
		active = credential.Masks()
		redact = curlRedactor(x.req, "", active...)
		credential.Apply(request)
	}
	if _, _, resolveErr := network.resolve(ctx, x.url.Hostname(), curlURLPort(x.url), x.port); resolveErr != nil {
		if curlContextEnded(ctx) {
			return out, audit, curlContextError(ctx)
		}
		return out, audit, x.label(resolveErr)
	}
	curlCountRequest(request, &sent)
	selectProxy := network.proxy
	network.proxy = func(request *http.Request) (*url.URL, error) {
		proxy, proxyErr := selectProxy(request)
		if proxy != nil && proxy.User != nil {
			username := proxy.User.Username()
			password, _ := proxy.User.Password()
			active = append(active, username, password, base64.StdEncoding.EncodeToString([]byte(username+":"+password)))
			redact = curlRedactor(x.req, "", active...)
		}
		return proxy, proxyErr
	}
	network.observe = func(resp *http.Response) {
		out.Status = resp.StatusCode
		out.StatusText = http.StatusText(resp.StatusCode)
		out.Headers = curlResponseHeaders(resp.Header, redact)
	}
	client, transport := network.client(x.port, work, target != nil, &received)
	defer transport.CloseIdleConnections()
	resp, sendErr := client.Do(request)
	if sendErr != nil {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		if curlContextEnded(ctx) {
			return out, audit, curlContextError(ctx)
		}
		return out, audit, x.failure(errors.New("HTTP request failed destination, redirect, authorization, or transport validation"))
	}
	defer resp.Body.Close()
	out.Status = resp.StatusCode
	// A peer controls the wire status phrase; expose only standard status text.
	out.StatusText = http.StatusText(resp.StatusCode)
	out.Headers = curlResponseHeaders(resp.Header, redact)
	receivedRedacted = true
	if receiveErr := p.receive(ctx, resp, &out, redact, active...); receiveErr != nil {
		if curlContextEnded(ctx) {
			return out, audit, curlContextError(ctx)
		}
		// A wire-side failure of a managed request names its slot; an
		// unmanaged one keeps the fixed message.
		return out, audit, x.failure(curlSafePayloadError(receiveErr))
	}
	return out, audit, nil
}
