package wsdashboard

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"time"
)

// PrepareCurl validates req and pins its target and credential binding without
// network access, credential reads, or session file access. A refused slot
// fails here, before the caller detaches the transfer. The transfer owns req
// until Run returns. It has a Preflight only when the session needs an approval
// to use the slot; Run then sends nothing without one.
func (d *Daemon) PrepareCurl(session CurlSession, req CurlRequest) (CurlTransfer, error) {
	x, err := d.prepareCurl(session, req)
	if err != nil {
		return CurlTransfer{}, err
	}
	transfer := CurlTransfer{Check: x.check, Run: x.run}
	if x.needsApproval() {
		transfer.Preflight = x.preflight
	}
	return transfer, nil
}

// RunCurl prepares and runs one request in a single call. Managed credentials,
// aliases, and the unmanaged-redirect refusal come only from the daemon's HTTP
// auth service; a daemon without one refuses every request. The MCP caller
// appends the returned scrubbed metadata to its audit sink.
func (d *Daemon) RunCurl(ctx context.Context, session CurlSession, req CurlRequest) (CurlResponse, CurlAudit, error) {
	x, err := d.prepareCurl(session, req)
	return x.finishPrepared(ctx, err)
}

func (d *Daemon) prepareCurl(session CurlSession, req CurlRequest) (*curlTransfer, error) {
	auth := d.HTTPAuth()
	network := defaultCurlNetwork()
	if auth != nil {
		network = auth.network
	}
	return prepareCurlTransfer(session, req, auth, d.Endpoint().Port, network)
}

// runCurlAuth is RunCurl over explicit seams: auth resolves the governing
// slot; network carries the per-invocation DNS, dial, proxy, and transport
// (in production the service's own network).
func runCurlAuth(ctx context.Context, session CurlSession, req CurlRequest, auth *HTTPAuth, port int, network curlNetwork) (CurlResponse, CurlAudit, error) {
	x, err := prepareCurlTransfer(session, req, auth, port, network)
	return x.finishPrepared(ctx, err)
}

// curlContextFailure keeps a fixed or redacted message while errors.Is still
// matches the context sentinel, so a runner can tell a request deadline from a
// cancellation without parsing text.
type curlContextFailure struct {
	message string
	kind    error
}

func (e curlContextFailure) Error() string { return e.message }
func (e curlContextFailure) Unwrap() error { return e.kind }

// curlContextEnded also reports a passed deadline: a dial derives its own
// timer from it and can fail just before the context publishes its error.
func curlContextEnded(ctx context.Context) bool {
	if ctx.Err() != nil {
		return true
	}
	deadline, ok := ctx.Deadline()
	return ok && !time.Now().Before(deadline)
}

// curlContextError classifies an ended context.
func curlContextError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return curlContextFailure{"HTTP request canceled", context.Canceled}
	}
	return curlContextFailure{"HTTP request timed out", context.DeadlineExceeded}
}

// curlRedactError masks err's text, keeping only a context classification.
func curlRedactError(err error, redact func(string) string) error {
	if err == nil {
		return nil
	}
	message := redact(err.Error())
	var ended curlContextFailure
	if errors.As(err, &ended) {
		return curlContextFailure{message, ended.kind}
	}
	return errors.New(message)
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

// Payload helpers in curl_{body,files,extract,response}.go may wrap OS,
// reader, and live-authorization errors. Only fixed messages listed here or
// explicit sentinel classifications reach callers; transport-controlled strings
// never leak.
var curlSafePayloadErrors = []string{
	// curl_files.go
	"HTTP file path is outside the session boundary or protected",
	"HTTP session file boundary is unavailable",
	"HTTP access requires writable session authority",
	"HTTP session worktree boundary cannot be resolved",
	"HTTP session worktree boundary is not a directory",
	"HTTP session working directory is not absolute",
	"HTTP session grant boundary is invalid",
	"HTTP session scratch boundary is invalid",
	"HTTP session scratch boundary cannot be resolved",
	"HTTP session worktree changed during transfer",
	"HTTP output target changed or is no longer authorized",
	// curl_body.go
	"HTTP session boundary cannot be inspected",
	"multipart and encoded placeholder files cannot be mixed",
	"multipart body must be an object",
	"declared file placeholder is absent from body",
	"declared file placeholder is absent or shadowed by an overlapping token",
	"encoded files require a UTF-8 placeholder",
	"file encoding must be multipart, data_url, base64 or raw",
	"a raw file must be the only file, without body, field or placeholder",
	"raw file offset and length must not be negative",
	"file offset and length require raw encoding",
	"raw file offset is past the end of the file",
	"raw file offset and length reach past the end of the file",
	"raw file range exceeds the 100 MiB cap; send a smaller length",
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
	// curl_extract.go
	"extract_base64_path requires output_path",
	"extract_base64_path must be a JSON dot/index path",
	"extract_base64_path target is missing",
	"extract_base64_path target must be a base64 string",
	"extracted data URL must use base64 encoding",
	"media JSON exceeds the nesting or structural complexity limit",
	// curl_response.go
	"HTTP response body is unavailable",
	"media JSON response exceeds the 140 MiB cap",
	"media response must be valid UTF-8 JSON",
	"media response is not valid JSON",
	"media response has invalid trailing JSON data",
	"cannot encode extracted media metadata",
	"HTTP output exceeds the 100 MiB cap",
	"refusing to save a response containing the managed credential",
	"HTTP extracted media contains invalid base64",
}

func curlSafePayloadError(err error) error {
	if err == nil {
		return nil
	}
	var corrupt base64.CorruptInputError
	if errors.Is(err, errCurlInvalidBase64) || errors.As(err, &corrupt) {
		return errCurlInvalidBase64
	}
	msg := err.Error()
	for _, safe := range curlSafePayloadErrors {
		if msg == safe || strings.HasSuffix(msg, ": "+safe) {
			return errors.New(safe)
		}
	}
	if strings.HasPrefix(msg, "open HTTP input file: ") {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("HTTP input file does not exist")
		}
		if errors.Is(err, os.ErrPermission) {
			return errors.New("HTTP input file cannot be accessed")
		}
	}
	if strings.Contains(msg, "illegal base64 data") {
		return errCurlInvalidBase64
	}
	return errors.New("HTTP payload or response failed validation, session authorization, or file processing")
}
