package wsdashboard

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"
)

var errCurlInvalidBase64 = errors.New("HTTP extracted media contains invalid base64")

type curlBase64ErrorReader struct {
	in io.Reader
}

func (r curlBase64ErrorReader) Read(p []byte) (int, error) {
	n, err := r.in.Read(p)
	if err != nil && err != io.EOF {
		var corrupt base64.CorruptInputError
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &corrupt) {
			return n, errCurlInvalidBase64
		}
	}
	return n, err
}

// receive reads resp into out. active lists every managed credential value
// injected into this request (raw values plus any header-value, Basic or
// escaped forms the caller knows); their query/path/JSON-escaped and Basic
// forms are derived here as well. Every published field is masked before it
// is truncated, and a saved or decoded file is refused, never transformed,
// when any form appears in it, across any chunk boundary.
func (p *curlPayload) receive(ctx context.Context, resp *http.Response, out *CurlResponse, redact func(string) string, active ...string) (err error) {
	out.Body, out.Hint, out.OutputPath = "", "", ""
	out.Truncated, out.Binary, out.Bytes, out.Usage = false, false, 0, nil
	secrets := newCurlSecretSet(active...)
	scrub := func(s string) string {
		s = secrets.scrub(s)
		if redact != nil {
			s = redact(s)
		}
		return strings.ToValidUTF8(s, "\uFFFD")
	}
	defer func() {
		out.StatusText = scrub(out.StatusText)
		out.Body, out.Truncated = curlInlineText(scrub(out.Body), out.Truncated)
		out.Hint = scrub(out.Hint)
		out.OutputPath = scrub(out.OutputPath)
		out.ManagedProvider = scrub(out.ManagedProvider)
		out.Headers = curlRedactHeaders(out.Headers, scrub)
		out.Usage = curlUsageMasked(out.Usage, secrets)
		if err != nil {
			err = errors.New(scrub(curlSafePayloadError(err).Error()))
		}
	}()
	if resp == nil || resp.Body == nil {
		return errors.New("HTTP response body is unavailable")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Errors and managed redirects are useful HTTP envelopes; never publish them
	// into a requested output path, including in extraction mode.
	if p.output == "" || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return curlReceiveInline(ctx, resp, out, secrets)
	}
	if p.req.ExtractBase64Path != "" {
		return p.receiveExtract(ctx, resp, out, scrub, secrets)
	}
	files, err := p.checkOutput(nil)
	if err != nil {
		return err
	}
	var preview bytes.Buffer
	n, err := files.WriteStream(ctx, p.output, func(w io.Writer) error {
		guard := &curlOutputWriter{out: w, limit: curlFileCap, scan: secrets.scanner()}
		reader := io.TeeReader(curlContextReader{ctx, resp.Body}, curlPreviewWriter{&preview})
		if _, err := io.Copy(guard, reader); err != nil {
			return err
		}
		return guard.finish()
	}, p.admitOutput)
	if err != nil {
		return fmt.Errorf("save HTTP response: %w", err)
	}
	out.OutputPath, out.Bytes = p.output, n
	out.Binary = curlBinary(resp.Header.Get("Content-Type"), preview.Bytes(), n > int64(preview.Len()))
	if n <= curlInlineCap && !out.Binary {
		out.Usage = curlResponseUsage(preview.Bytes())
	}
	return nil
}

func curlReceiveInline(ctx context.Context, resp *http.Response, out *CurlResponse, secrets *curlSecretSet) error {
	// Read one longest form past the cap, so a form starting inside the
	// preview is whole when masked.
	lookahead := 0
	if secrets != nil {
		lookahead = secrets.maxLen
	}
	if lookahead < utf8.UTFMax {
		lookahead = utf8.UTFMax
	}
	raw, err := io.ReadAll(io.LimitReader(curlContextReader{ctx, resp.Body}, int64(curlInlineCap)+int64(lookahead)+1))
	if err != nil {
		return fmt.Errorf("read HTTP response preview: %w", err)
	}
	out.Bytes = int64(len(raw))
	out.Truncated = len(raw) > curlInlineCap
	if out.Truncated {
		raw = curlTrimIncompleteRune(raw)
	}
	if curlBinary(resp.Header.Get("Content-Type"), raw, false) {
		out.Binary = true
		out.Body = ""
		out.Hint = "Binary response; retry with output_path to save the response."
		return nil
	}
	if !out.Truncated {
		out.Usage = curlResponseUsage(raw)
	}
	text := string(raw)
	if out.Truncated {
		// Redaction can shrink a preview enough to expose its read-edge suffix.
		// Hide any incomplete active-secret suffix before the final truncation.
		if cut := secrets.partialEdge(text); cut >= 0 {
			text = text[:cut] + curlRedactedSentinel
		}
	}
	// Receive's defer performs the single scrub and final inline cap pass.
	out.Body = text
	return nil
}

func (p *curlPayload) receiveExtract(ctx context.Context, resp *http.Response, out *CurlResponse, scrub func(string) string, secrets *curlSecretSet) error {
	if resp.ContentLength > curlJSONCap {
		return errors.New("media JSON response exceeds the 140 MiB cap")
	}
	raw, err := io.ReadAll(io.LimitReader(curlContextReader{ctx, resp.Body}, curlJSONCap+1))
	if err != nil {
		return fmt.Errorf("read media JSON response: %w", err)
	}
	if len(raw) > curlJSONCap {
		return errors.New("media JSON response exceeds the 140 MiB cap")
	}
	if !utf8.Valid(raw) {
		return errors.New("media response must be valid UTF-8 JSON")
	}
	if err := curlMediaJSONComplexity(raw); err != nil {
		return err
	}
	var root any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&root) != nil {
		return errors.New("media response is not valid JSON")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("media response has invalid trailing JSON data")
	}
	value, err := curlExtractValue(root, p.req.ExtractBase64Path)
	if err != nil {
		return err
	}
	decoded, err := curlBase64Reader(value)
	if err != nil {
		return err
	}
	usage := curlResponseUsage(raw)
	// Redact decoded JSON keys and string values before serializing, then mask
	// the whole serialization before the cap (a form could span JSON syntax);
	// receive's defer runs the single final pass on the bounded preview.
	root = curlScrubJSON(root, scrub)
	metadata, err := curlMarshalJSONNoEscape(root)
	if err != nil {
		return errors.New("cannot encode extracted media metadata")
	}
	body, truncated := curlInlineText(secrets.mask(string(metadata)), false)
	files, err := p.checkOutput(nil)
	if err != nil {
		return err
	}
	n, err := files.WriteStream(ctx, p.output, func(w io.Writer) error {
		guard := &curlOutputWriter{out: w, limit: curlFileCap, scan: secrets.scanner()}
		if _, err := io.Copy(guard, curlContextReader{ctx, curlBase64ErrorReader{decoded}}); err != nil {
			return err
		}
		return guard.finish()
	}, p.admitOutput)
	if err != nil {
		return fmt.Errorf("decode and save media response: %w", err)
	}
	out.OutputPath, out.Bytes, out.Body, out.Truncated, out.Usage = p.output, n, body, truncated, usage
	return nil
}

func curlScrubJSON(v any, scrub func(string) string) any {
	switch value := v.(type) {
	case string:
		return scrub(value)
	case []any:
		for i := range value {
			value[i] = curlScrubJSON(value[i], scrub)
		}
	case map[string]any:
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		clean := make(map[string]any, len(value))
		for _, key := range keys {
			outKey := scrub(key)
			outVal := curlScrubJSON(value[key], scrub)
			if existing, exists := clean[outKey]; exists && !reflect.DeepEqual(existing, outVal) {
				clean[outKey] = curlRedactedSentinel
				continue
			}
			clean[outKey] = outVal
		}
		return clean
	}
	return v
}

func curlInlineText(text string, truncated bool) (string, bool) {
	if len(text) <= curlInlineCap {
		return text, truncated
	}
	text = text[:curlInlineCap]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text, true
}

func curlTrimIncompleteRune(raw []byte) []byte {
	// A capped read can split one valid rune. Do not repair malformed interior
	// bytes: those must still select the binary-response envelope.
	for cut := 1; cut < utf8.UTFMax && cut <= len(raw); cut++ {
		tail := raw[len(raw)-cut:]
		if utf8.RuneStart(tail[0]) && !utf8.FullRune(tail) {
			return raw[:len(raw)-cut]
		}
	}
	return raw
}

func curlBinary(contentType string, data []byte, partial bool) bool {
	if partial {
		data = curlTrimIncompleteRune(data)
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return true
	}
	for _, b := range data {
		if b < 32 && b != '\t' && b != '\n' && b != '\r' {
			return true
		}
	}
	kind, _, _ := mime.ParseMediaType(contentType)
	switch {
	case strings.HasPrefix(kind, "image/"), strings.HasPrefix(kind, "audio/"), strings.HasPrefix(kind, "video/"):
		return true
	case kind == "application/octet-stream", kind == "application/pdf", kind == "application/zip":
		return true
	}
	return false
}

// Keeps only a bounded raw preview while a media response streams to disk.
type curlPreviewWriter struct{ preview *bytes.Buffer }

func (w curlPreviewWriter) Write(p []byte) (int, error) {
	n := len(p)
	remaining := curlInlineCap - w.preview.Len()
	if remaining > len(p) {
		remaining = len(p)
	}
	if remaining > 0 {
		w.preview.Write(p[:remaining])
	}
	return n, nil
}

// Withhold only the stream suffix that could still begin a managed form, so a
// form spanning any chunk boundary is detected before publication. Raw and
// decoded file bytes are never redacted or otherwise transformed. Matching is
// incremental (KMP state per form), and held bytes live in one compacting
// buffer, so tiny writes against long secrets stay linear.
type curlOutputWriter struct {
	out     io.Writer
	limit   int64
	written int64
	scan    *curlSecretScanner // nil: no managed credential to refuse
	held    []byte
	heldAt  int // held[heldAt:] is the withheld suffix
}

func (w *curlOutputWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.limit-w.written {
		return 0, errors.New("HTTP output exceeds the 100 MiB cap")
	}
	size := len(p)
	if w.scan == nil {
		if err := w.emit(p); err != nil {
			return 0, err
		}
		w.written += int64(size)
		return size, nil
	}
	if w.scan.feed(p) {
		return 0, errors.New("refusing to save a response containing the managed credential")
	}
	// Every match state grows by at most one per byte, so keep never exceeds
	// the previously withheld bytes plus p.
	held := w.held[w.heldAt:]
	if flush := len(held) + len(p) - w.scan.pending(); flush > 0 {
		fromHeld := flush
		if fromHeld > len(held) {
			fromHeld = len(held)
		}
		if err := w.emit(held[:fromHeld]); err != nil {
			return 0, err
		}
		w.heldAt += fromHeld
		if err := w.emit(p[:flush-fromHeld]); err != nil {
			return 0, err
		}
		p = p[flush-fromHeld:]
	}
	if live := len(w.held) - w.heldAt; w.heldAt > 0 && w.heldAt >= live {
		// Copy at most as many bytes as were already released.
		w.held = w.held[:copy(w.held, w.held[w.heldAt:])]
		w.heldAt = 0
	}
	w.held = append(w.held, p...)
	w.written += int64(size)
	return size, nil
}

func (w *curlOutputWriter) emit(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	n, err := w.out.Write(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	return nil
}

func (w *curlOutputWriter) finish() error {
	err := w.emit(w.held[w.heldAt:])
	w.held, w.heldAt = nil, 0
	return err
}
