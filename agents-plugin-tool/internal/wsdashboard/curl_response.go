package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"
)

func (p *curlPayload) receive(ctx context.Context, resp *http.Response, out *CurlResponse, redact func(string) string, secret string) (err error) {
	out.Body, out.Hint, out.OutputPath = "", "", ""
	out.Truncated, out.Binary, out.Bytes, out.Usage = false, false, 0, nil
	scrub := func(s string) string {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[REDACTED]")
		}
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
		headers := make(map[string]string, len(out.Headers))
		for key, value := range out.Headers {
			headers[scrub(key)] = scrub(value)
		}
		out.Headers = headers
		if err != nil {
			err = errors.New(scrub(err.Error()))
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
		return curlReceiveInline(ctx, resp, out, scrub, secret)
	}
	if p.req.ExtractBase64Path != "" {
		return p.receiveExtract(ctx, resp, out, scrub, secret)
	}
	files, err := p.checkOutput(nil)
	if err != nil {
		return err
	}
	var preview bytes.Buffer
	n, err := files.WriteStream(ctx, p.output, func(w io.Writer) error {
		guard := &curlOutputWriter{out: w, limit: curlFileCap, secret: []byte(secret)}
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

func curlReceiveInline(ctx context.Context, resp *http.Response, out *CurlResponse, scrub func(string) string, secret string) error {
	lookahead := len(secret)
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
	if out.Truncated && secret != "" {
		// Redaction can shrink a preview enough to expose its read-edge suffix.
		// Hide any incomplete active-secret suffix before the final truncation.
		start := len(text) - len(secret) + 1
		if start < 0 {
			start = 0
		}
		for i := start; i < len(text); i++ {
			if strings.HasPrefix(secret, text[i:]) {
				text = text[:i] + "[REDACTED]"
				break
			}
		}
	}
	out.Body, out.Truncated = curlInlineText(scrub(text), out.Truncated)
	return nil
}

func (p *curlPayload) receiveExtract(ctx context.Context, resp *http.Response, out *CurlResponse, scrub func(string) string, secret string) error {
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
	// Redact both decoded JSON strings and the serialized representation.
	// This also catches escaped credentials in metadata.
	root = curlScrubJSON(root, scrub)
	metadata, err := json.Marshal(root)
	if err != nil {
		return errors.New("cannot encode extracted media metadata")
	}
	body, truncated := curlInlineText(scrub(string(metadata)), false)
	files, err := p.checkOutput(nil)
	if err != nil {
		return err
	}
	n, err := files.WriteStream(ctx, p.output, func(w io.Writer) error {
		guard := &curlOutputWriter{out: w, limit: curlFileCap, secret: []byte(secret)}
		if _, err := io.Copy(guard, curlContextReader{ctx, decoded}); err != nil {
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
		clean := make(map[string]any, len(value))
		for key, child := range value {
			clean[scrub(key)] = curlScrubJSON(child, scrub)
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

// Hold the last len(secret)-1 bytes so an active secret spanning any chunk
// boundary is detected before publication. Raw/decoded file bytes are never
// redacted or otherwise transformed.
type curlOutputWriter struct {
	out     io.Writer
	limit   int64
	written int64
	secret  []byte
	tail    []byte
}

func (w *curlOutputWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.limit-w.written {
		return 0, errors.New("HTTP output exceeds the 100 MiB cap")
	}
	data := p
	if len(w.secret) != 0 {
		data = make([]byte, len(w.tail)+len(p))
		copy(data, w.tail)
		copy(data[len(w.tail):], p)
		if bytes.Contains(data, w.secret) {
			return 0, errors.New("refusing to save a response containing the managed credential")
		}
		keep := len(w.secret) - 1
		if keep > len(data) {
			keep = len(data)
		}
		w.tail = append(w.tail[:0], data[len(data)-keep:]...)
		data = data[:len(data)-keep]
	}
	n, err := w.out.Write(data)
	if err != nil {
		return 0, err
	}
	if n != len(data) {
		return 0, io.ErrShortWrite
	}
	w.written += int64(len(p))
	return len(p), nil
}

func (w *curlOutputWriter) finish() error {
	n, err := w.out.Write(w.tail)
	if err == nil && n != len(w.tail) {
		err = io.ErrShortWrite
	}
	w.tail = nil
	return err
}
