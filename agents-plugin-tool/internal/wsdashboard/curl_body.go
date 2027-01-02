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
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/regexcache"
)

type curlPayload struct {
	body        io.Reader
	contentType string
	boundary    bool // contentType carries the boundary of the form built here
	size        int64
	fileBytes   int64 // bytes read from input files, before encoding
	session     CurlSession
	req         CurlRequest
	root        string
	rootInfo    os.FileInfo
	output      string // Actual authorized location, retained across the transfer.
}

func (p *curlPayload) close() { p.body = nil }

// setContentType adds the payload's type. Only a form built here overrides the
// caller's type, because its boundary is new; a raw file's type never does, even
// when it is multipart/*.
func (p *curlPayload) setContentType(header http.Header) {
	if p.contentType != "" && (p.boundary || header.Get("Content-Type") == "") {
		header.Set("Content-Type", p.contentType)
	}
}

func prepareCurlPayload(ctx context.Context, session CurlSession, req CurlRequest) (*curlPayload, error) {
	return buildCurlPayload(ctx, session, req, nil)
}

// buildCurlPayload is prepareCurlPayload that also feeds digest, when present,
// with what determines the payload: the encoded body before substitution and,
// in order, each file's descriptor, resolved path, media type, raw byte range
// and the bytes read. The multipart boundary is random and stays out.
func buildCurlPayload(ctx context.Context, session CurlSession, req CurlRequest, digest *curlDigest) (*curlPayload, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	files, err := curlSessionFiles(session, false, nil)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(files.Root)
	if err != nil {
		return nil, errors.New("HTTP session boundary cannot be inspected")
	}
	p := &curlPayload{session: session, req: req, root: files.Root, rootInfo: info}
	if req.ExtractBase64Path != "" {
		if req.OutputPath == "" {
			return nil, errors.New("extract_base64_path requires output_path")
		}
		if _, err := curlExtractSteps(req.ExtractBase64Path); err != nil {
			return nil, err
		}
	}
	if req.OutputPath != "" {
		outputFiles, err := curlSessionFiles(session, true, nil)
		if err != nil {
			return nil, err
		}
		p.output, err = curlResolveFile(outputFiles, req.OutputPath)
		if err != nil {
			return nil, err
		}
		// Inspect actual existing output handles before any outbound request.
		existing, err := outputFiles.OpenRead(p.output)
		if err == nil {
			existing.Close()
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}

	multipartMode, rawMode := false, false
	placeholders := make(map[string]bool)
	for _, file := range req.Files {
		switch file.As {
		case "multipart":
			multipartMode = true
			if !curlHeaderText(file.Field) || file.Field == "" {
				return nil, errors.New("multipart files require a field without control characters")
			}
		case "base64", "data_url":
			if file.Placeholder == "" || !utf8.ValidString(file.Placeholder) {
				return nil, errors.New("encoded files require a UTF-8 placeholder")
			}
			if placeholders[file.Placeholder] {
				return nil, errors.New("file placeholders must be unique")
			}
			placeholders[file.Placeholder] = true
		case "raw":
			rawMode = true
			if len(req.Files) != 1 || req.Body != nil || file.Field != "" || file.Placeholder != "" {
				return nil, errors.New("a raw file must be the only file, without body, field or placeholder")
			}
			if file.Offset != nil && *file.Offset < 0 || file.Length != nil && *file.Length < 0 {
				return nil, errors.New("raw file offset and length must not be negative")
			}
		default:
			return nil, errors.New("file encoding must be multipart, data_url, base64 or raw")
		}
		if file.As != "raw" && (file.Offset != nil || file.Length != nil) {
			return nil, errors.New("file offset and length require raw encoding")
		}
		if file.MIME != "" {
			if _, err := curlMediaType(file.MIME); err != nil {
				return nil, err
			}
		}
	}
	if multipartMode && len(placeholders) != 0 {
		return nil, errors.New("multipart and encoded placeholder files cannot be mixed")
	}
	if multipartMode {
		if req.Body != nil {
			if _, ok := req.Body.(map[string]any); !ok {
				return nil, errors.New("multipart body must be an object")
			}
		}
	}
	body, contentType, err := curlBodyJSON(req.Body)
	if err != nil {
		return nil, err
	}
	for token := range placeholders {
		token = curlSerializedToken(token, contentType)
		if !bytes.Contains(body, []byte(token)) {
			return nil, errors.New("declared file placeholder is absent from body")
		}
	}
	digest.text(p.output)
	digest.flags(req.Body != nil)
	digest.text(contentType)
	digest.data(body)
	digest.numbers(uint64(len(req.Files)))
	var result curlBoundedBuffer
	result.limit = curlPayloadCap
	var form *multipart.Writer
	if multipartMode {
		form = multipart.NewWriter(&result)
		contentType = form.FormDataContentType()
		fields, _ := req.Body.(map[string]any)
		keys := make([]string, 0, len(fields))
		for key := range fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if !curlHeaderText(key) || key == "" {
				return nil, errors.New("multipart field names must not contain control characters")
			}
			var value string
			if text, ok := fields[key].(string); ok {
				value = text
			} else {
				raw, err := json.Marshal(fields[key])
				if err != nil {
					return nil, errors.New("multipart field must contain JSON values")
				}
				value = string(raw)
			}
			if err := form.WriteField(key, value); err != nil {
				return nil, err
			}
		}
	}
	var rawTotal int64
	replacements := make([]string, 0, len(req.Files)*2)
	for _, entry := range req.Files {
		target, err := curlResolveFile(files, entry.Path)
		if err != nil {
			return nil, err
		}
		input, err := files.OpenRead(target)
		if err != nil {
			return nil, fmt.Errorf("open HTTP input file: %w", err)
		}
		before, statErr := input.Stat()
		if statErr != nil || !rawMode && before.Size() > curlFileCap-rawTotal {
			input.Close()
			return nil, errors.New("HTTP input files exceed the 100 MiB raw cap or cannot be inspected")
		}
		var data []byte
		var readErr error
		var offset, length int64
		if rawMode {
			if offset, length, err = curlRawRange(entry, before.Size()); err != nil {
				input.Close()
				return nil, err
			}
			data, readErr = curlReadRange(ctx, input, offset, length)
		} else {
			data, readErr = io.ReadAll(io.LimitReader(curlContextReader{ctx, input}, curlFileCap-rawTotal+1))
		}
		after, verifyErr := input.Stat()
		if verifyErr == nil && (!os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime())) {
			verifyErr = errors.New("HTTP input file changed during preparation")
		}
		if verifyErr == nil {
			verifyErr = files.Protection().CheckOpened(input, after)
		}
		closeErr := input.Close()
		if verifyErr != nil {
			return nil, verifyErr
		}
		if readErr != nil {
			return nil, fmt.Errorf("read HTTP input file: %w", readErr)
		}
		if closeErr != nil {
			return nil, closeErr
		}
		rawTotal += int64(len(data))
		if rawTotal > curlFileCap {
			return nil, errors.New("HTTP input files exceed the 100 MiB raw cap")
		}
		mediaType := entry.MIME
		if mediaType == "" {
			mediaType = mime.TypeByExtension(strings.ToLower(filepath.Ext(target)))
			if mediaType == "" && rawMode {
				mediaType = "application/octet-stream" // a slice's first bytes say nothing about the file
			} else if mediaType == "" {
				mediaType = http.DetectContentType(data)
			}
		}
		mediaType, err = curlMediaType(mediaType)
		if err != nil {
			return nil, err
		}
		digest.text(entry.As, entry.Field, entry.MIME, entry.Placeholder, entry.Path, target, mediaType)
		if rawMode {
			digest.numbers(uint64(offset), uint64(length))
		}
		digest.data(data)
		if rawMode {
			// The one file is the whole body; send its bytes without a copy.
			p.body, p.size, contentType = bytes.NewReader(data), length, mediaType
		} else if multipartMode {
			name := filepath.Base(target)
			if !curlHeaderText(name) {
				return nil, errors.New("multipart filename contains control characters")
			}
			header := make(textproto.MIMEHeader)
			header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": entry.Field, "filename": name}))
			header.Set("Content-Type", mediaType)
			part, err := form.CreatePart(header)
			if err != nil {
				return nil, err
			}
			if _, err := part.Write(data); err != nil {
				return nil, err
			}
		} else {
			var encoded strings.Builder
			encoded.Grow(base64.StdEncoding.EncodedLen(len(data)) + len(mediaType) + 32)
			if entry.As == "data_url" {
				prefix := "data:" + mediaType + ";base64,"
				if contentType == "application/json" {
					escaped, _ := json.Marshal(prefix)
					prefix = string(escaped[1 : len(escaped)-1])
				}
				encoded.WriteString(prefix)
			}
			encoder := base64.NewEncoder(base64.StdEncoding, &encoded)
			if _, err := encoder.Write(data); err != nil {
				return nil, err
			}
			if err := encoder.Close(); err != nil {
				return nil, err
			}
			replacements = append(replacements, curlSerializedToken(entry.Placeholder, contentType), encoded.String())
		}
	}
	if form != nil {
		if err := form.Close(); err != nil {
			return nil, err
		}
	} else if len(replacements) != 0 {
		if err := curlReplaceTokens(&result, body, replacements); err != nil {
			return nil, err
		}
		if contentType == "application/json" && !json.Valid(result.Bytes()) {
			return nil, errors.New("file placeholder substitution would produce invalid JSON")
		}
	} else if body != nil {
		if _, err := result.Write(body); err != nil {
			return nil, err
		}
	}
	if !rawMode && (req.Body != nil || len(req.Files) != 0) {
		p.body = bytes.NewReader(result.Bytes())
		p.size = int64(result.Len())
	}
	p.contentType, p.boundary, p.fileBytes = contentType, form != nil, rawTotal
	return p, nil
}

// curlRawRange returns the bytes of a size-byte file that a raw upload sends.
// The caller has refused negative values. A range past the end is refused, not
// shortened: the caller's Content-Range header may already declare it.
func curlRawRange(file CurlFile, size int64) (offset, length int64, err error) {
	if file.Offset != nil {
		offset = *file.Offset
	}
	if offset > size {
		return 0, 0, errors.New("raw file offset is past the end of the file")
	}
	length = size - offset
	if file.Length != nil {
		if *file.Length > length {
			return 0, 0, errors.New("raw file offset and length reach past the end of the file")
		}
		length = *file.Length
	}
	if length > curlFileCap {
		return 0, 0, errors.New("raw file range exceeds the 100 MiB cap; send a smaller length")
	}
	return offset, length, nil
}

// curlReadRange reads exactly length bytes from offset. The caller has bounded
// length and compares the file's state before and after.
func curlReadRange(ctx context.Context, input io.ReadSeeker, offset, length int64) ([]byte, error) {
	if _, err := input.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	data := make([]byte, length)
	_, err := io.ReadFull(io.LimitReader(curlContextReader{ctx, input}, length), data)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, errors.New("HTTP input file changed during preparation")
	}
	return data, err
}

func curlHeaderText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}

func curlMediaType(s string) (string, error) {
	kind, params, err := mime.ParseMediaType(s)
	if err != nil || !curlHeaderText(s) || !strings.Contains(kind, "/") {
		return "", errors.New("file mime must be a valid media type without control characters")
	}
	return mime.FormatMediaType(kind, params), nil
}

func curlBodyJSON(body any) ([]byte, string, error) {
	if body == nil {
		return nil, "", nil
	}
	if text, ok := body.(string); ok {
		if !utf8.ValidString(text) || len(text) > curlPayloadCap {
			return nil, "", errors.New("HTTP body must be UTF-8 and at most 140 MiB")
		}
		return []byte(text), "text/plain; charset=utf-8", nil
	}
	switch body.(type) {
	case map[string]any, []any:
	default:
		return nil, "", errors.New("HTTP body must be a string, object or array")
	}
	budget := int64(curlPayloadCap)
	if err := curlJSONBudget(body, &budget, 0); err != nil {
		return nil, "", err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, "", errors.New("HTTP body must contain valid JSON values")
	}
	if len(raw) > curlPayloadCap {
		return nil, "", errors.New("encoded HTTP payload exceeds the 140 MiB cap")
	}
	return raw, "application/json", nil
}

// Bound source traversal before json.Marshal allocates. Count string escaping
// without allocating; per-node overhead bounds scalars and punctuation.
// Depth bounds cyclic/nested values.
func curlJSONBudget(v any, budget *int64, depth int) error {
	*budget -= 32
	if *budget < 0 || depth > 100 {
		return errors.New("HTTP JSON body exceeds its size or nesting limit")
	}
	text := func(s string) error {
		if !utf8.ValidString(s) || int64(len(s)) > *budget {
			return errors.New("HTTP JSON body exceeds its size limit or contains invalid UTF-8")
		}
		for _, r := range s {
			switch r {
			case '\\', '"', '\n', '\r', '\t', '\b', '\f':
				*budget -= 2
			case '<', '>', '&', '\u2028', '\u2029':
				*budget -= 6
			default:
				if r < 32 {
					*budget -= 6
				} else {
					*budget -= int64(utf8.RuneLen(r))
				}
			}
			if *budget < 0 {
				return errors.New("HTTP JSON body exceeds its size limit")
			}
		}
		return nil
	}
	switch value := v.(type) {
	case string:
		return text(value)
	case map[string]any:
		for key, child := range value {
			if err := text(key); err != nil {
				return err
			}
			if err := curlJSONBudget(child, budget, depth+1); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range value {
			if err := curlJSONBudget(child, budget, depth+1); err != nil {
				return err
			}
		}
	case json.Number:
		return text(string(value))
	case nil, bool, float64, float32, int, int64, int32, uint, uint32, uint64:
	default:
		return errors.New("HTTP body must contain JSON values")
	}
	return nil
}

type curlBoundedBuffer struct {
	bytes.Buffer
	limit int64
}

func (w *curlBoundedBuffer) Write(p []byte) (int, error) {
	if int64(len(p)) > w.limit-int64(w.Len()) {
		return 0, errors.New("encoded HTTP payload exceeds the 140 MiB cap")
	}
	return w.Buffer.Write(p)
}

func (w *curlBoundedBuffer) WriteString(s string) (int, error) {
	if int64(len(s)) > w.limit-int64(w.Len()) {
		return 0, errors.New("encoded HTTP payload exceeds the 140 MiB cap")
	}
	return w.Buffer.WriteString(s)
}

func curlSerializedToken(token, contentType string) string {
	if contentType != "application/json" {
		return token
	}
	escaped, _ := json.Marshal(token)
	return string(escaped[1 : len(escaped)-1])
}

// Match the original body once, account for every declared token and never
// interpret generated bytes as placeholders. RE2 bounds adversarial matching.
func curlReplaceTokens(out io.Writer, body []byte, replacements []string) error {
	patterns := make([]string, 0, len(replacements)/2)
	values := make(map[string]string, len(replacements)/2)
	used := make(map[string]bool, len(replacements)/2)
	var patternBytes int
	for i := 0; i < len(replacements); i += 2 {
		token := replacements[i]
		patternBytes += len(token)
		if patternBytes > 64<<10 {
			return errors.New("file placeholder tokens exceed the 64 KiB combined limit")
		}
		patterns = append(patterns, regexp.QuoteMeta(token))
		values[token] = replacements[i+1]
	}
	matcher, err := regexcache.Compile(strings.Join(patterns, "|"))
	if err != nil {
		return errors.New("file placeholder pattern is too complex")
	}
	for len(body) != 0 {
		match := matcher.FindIndex(body)
		if match == nil {
			_, err = out.Write(body)
			break
		}
		if _, err = out.Write(body[:match[0]]); err != nil {
			return err
		}
		token := string(body[match[0]:match[1]])
		if _, err = io.WriteString(out, values[token]); err != nil {
			return err
		}
		used[token] = true
		body = body[match[1]:]
	}
	if err != nil {
		return err
	}
	for token := range values {
		if !used[token] {
			return errors.New("declared file placeholder is absent or shadowed by an overlapping token")
		}
	}
	return nil
}
