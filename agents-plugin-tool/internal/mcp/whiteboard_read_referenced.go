package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

var boardReferenceSuffix = regexp.MustCompile(`(?:#L[0-9]+(?:C[0-9]+)?(?:-L?[0-9]+(?:C[0-9]+)?)?|:[0-9]+(?::[0-9]+)?)$`)
var boardMockupSource = regexp.MustCompile("^Interactive HTML mockup snapshot from `([^`]+)`")

func normalizeBoardReference(path string) string {
	return boardReferenceSuffix.ReplaceAllString(strings.ReplaceAll(path, `\`, "/"), "")
}

func boardPathTokens(text string) []string {
	return strings.FieldsFunc(strings.ReplaceAll(text, `\`, "/"), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("`\"'()[]<>,;", r)
	})
}

// Walk decoded string leaves, including future board fields and nested replies.
func boardStringLeaves(value any, visit func(string)) {
	switch v := value.(type) {
	case string:
		visit(v)
	case []any:
		for _, child := range v {
			boardStringLeaves(child, visit)
		}
	case map[string]any:
		for _, child := range v {
			boardStringLeaves(child, visit)
		}
	}
}

func boardPathInside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

// References authorize names, never filesystem discovery or a glob expansion.
func boardReferencesPath(state *wswhiteboard.State, root, path string, env []string) bool {
	if state == nil {
		return false
	}
	relative, err := filepath.Rel(root, path)
	if err != nil {
		relative = ""
	}
	relative = filepath.ToSlash(relative)
	absolute := filepath.ToSlash(path)
	admitted := false
	raw, _ := json.Marshal(state)
	var decoded any
	if json.Unmarshal(raw, &decoded) != nil {
		return false
	}
	boardStringLeaves(decoded, func(text string) {
		for _, token := range boardPathTokens(text) {
			token = normalizeBoardReference(token)
			if token == absolute || relative != "" && token == relative {
				admitted = true
			}
		}
	})
	if admitted {
		return true
	}
	for _, topic := range state.Topics {
		for _, stem := range topic.Tickets {
			ticket, _, _, err := wsdoc.FindTicketPathEnv(root, stem, env)
			if err == nil && ticket != "" && filepath.ToSlash(ticket) == relative {
				return true
			}
		}
		for _, entry := range topic.Entries {
			if entry.Mockup == nil || entry.Kind != wswhiteboard.EntryPanel {
				continue
			}
			match := boardMockupSource.FindStringSubmatch(entry.Text)
			if len(match) != 2 {
				continue
			}
			source := normalizeBoardReference(match[1])
			if filepath.Base(source) != "index.html" {
				continue
			}
			if !filepath.IsAbs(source) {
				source = filepath.Join(root, filepath.FromSlash(source))
			}
			// The recorded src, rather than Mockup.Root (only index.html), retains
			// the authoring directory; siblings must also remain under the lead root.
			if boardPathInside(root, source) && boardPathInside(filepath.Dir(source), path) {
				return true
			}
		}
	}
	return false
}

func (s *Server) handleExplorerQuery(id json.RawMessage, args map[string]any, board *subleadBoard) response {
	rec, err := s.sessions.peekWhiteboard(board.boardKey)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	payload, explicit := args["payload"]
	if !explicit {
		flat := map[string]any{}
		for _, field := range []string{"topic", "text", "body", "closed", "entries", "since", "last", "kind", "panel", "entry", "id", "ids", "status", "depth", "fields", "offset", "limit", "max_bytes"} {
			if value, present := args[field]; present {
				flat[field] = value
			}
		}
		if len(flat) > 0 {
			payload = flat
		}
	}
	result, problems := wswhiteboard.Query(rec.Whiteboard, payload)
	if len(problems) > 0 {
		return toolErrorTextResponse(id, s.whiteboardRefusal("whiteboard.query", problems))
	}
	return toolTextResponse(id, wswhiteboard.FormatQuery(result), nil)
}

// Pin before canonicalizing, then open relative to the pinned root with the
// same symlink-refusing component walk used by studio attachments.
func openBoardReferencedFile(roots []string, path string) (*os.File, string, error) {
	protection := wsdashboard.NewProviderCredentialProtection()
	for _, root := range roots {
		if !boardPathInside(root, path) {
			continue
		}
		if wsdashboard.IsSecretPathName(root, path) {
			return nil, "", errors.New("credential or secret files cannot be read")
		}
		if err := protection.CheckPath(path); err != nil {
			return nil, "", err
		}
		realRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			return nil, "", err
		}
		anchor, err := openStudioImageRoot(realRoot)
		if err != nil {
			return nil, "", err
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			anchor.Close()
			return nil, "", err
		}
		if !boardPathInside(realRoot, resolved) || wsdashboard.IsSecretPathName(realRoot, resolved) {
			anchor.Close()
			return nil, "", errors.New("path escapes the allowed root or names a secret")
		}
		if err := protection.CheckPath(resolved); err != nil {
			anchor.Close()
			return nil, "", err
		}
		rel, _ := filepath.Rel(realRoot, resolved)
		file, err := openConfinedStudioFile(anchor, rel)
		anchor.Close()
		if err != nil {
			return nil, "", err
		}
		info, err := fsCheckOpened(file, protection)
		if err == nil && !info.Mode().IsRegular() {
			err = errors.New("referenced path must be a regular file")
		}
		if err != nil {
			file.Close()
			return nil, "", err
		}
		return file, resolved, nil
	}
	return nil, "", errors.New("referenced path must be inside the lead worktree or inbox attachments")
}

func referencedInteger(args map[string]any, name string, fallback int) (int, error) {
	n, err := exactIntegerArgument(args, name, fallback)
	if err != nil {
		return 0, err
	}
	if n < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer", name)
	}
	return n, nil
}

func (s *Server) handleWhiteboardReadReferenced(id json.RawMessage, args map[string]any, board *subleadBoard) response {
	fail := func(err error) response { return toolTextResponse(id, "", err) }
	if board == nil || !board.explorer {
		return fail(errors.New("whiteboard.read_referenced requires a board explorer session"))
	}
	path, _ := args["path"].(string)
	path = normalizeBoardReference(path)
	if path == "" {
		return fail(errors.New("path is required"))
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return fail(errors.New("path cannot contain .."))
		}
	}
	offset, err := referencedInteger(args, "offset", 0)
	if err != nil {
		return fail(err)
	}
	byteOffset, err := referencedInteger(args, "byte_offset", 0)
	if err != nil {
		return fail(err)
	}
	maxBytes, err := referencedInteger(args, "max_bytes", 16384)
	if err != nil {
		return fail(err)
	}
	if maxBytes < 1 || maxBytes > 65536 {
		return fail(errors.New("max_bytes must be in 1..65536"))
	}
	if format, _ := args["format"].(string); format != "" && format != "text" && format != "json" {
		return fail(errors.New("format must be text or json"))
	}
	rec, err := s.sessions.peekWhiteboard(board.boardKey)
	if err != nil {
		return fail(err)
	}
	path = filepath.FromSlash(path)
	if !filepath.IsAbs(path) {
		path = filepath.Join(rec.Root, path)
	}
	path = filepath.Clean(path)
	if !boardReferencesPath(rec.Whiteboard, rec.Root, path, s.environ()) {
		return fail(fmt.Errorf("%s is not referenced by this board", path))
	}
	roots := []string{rec.Root}
	if inbox, err := s.sessionInboxDir(board.boardKey); err == nil {
		roots = append(roots, wsinbox.AttachmentsDir(inbox))
	}
	file, resolved, err := openBoardReferencedFile(roots, path)
	if err != nil {
		return fail(err)
	}
	defer file.Close()
	if mime := localImageMIME(path); mime != "" {
		capBytes := int64(studioImageMaxBytes)
		harness := strings.ToLower(strings.TrimSpace(s.currentHarness()))
		providerMax := s.connectionOf(harness).ImageMaxBytes
		if harness == wsagent.BackendPi {
			providerMax = fsAnthropicImageMaxBytes
		}
		if providerMax > 0 && providerMax < capBytes {
			capBytes = providerMax
		}
		info, err := file.Stat()
		if err != nil {
			return fail(err)
		}
		if info.Size() > capBytes {
			return fail(errLocalImageSize)
		}
		data, err := readLocalImage(file, path, capBytes)
		if err != nil {
			return fail(err)
		}
		metadata := map[string]any{"path": resolved, "mime_type": mime, "bytes": len(data)}
		resp := toolTextResponse(id, fmt.Sprintf("path: %s\nmime_type: %s\nbytes: %d", resolved, mime, len(data)), nil)
		if args["format"] == "json" {
			resp = toolJSONResponse(id, metadata, nil)
		}
		return toolImageResponse(resp, localImageBlock(data, path))
	}
	result, err := readBoardReferencedText(file, resolved, offset, byteOffset, maxBytes)
	if err != nil {
		return fail(err)
	}
	if args["format"] == "json" {
		return toolJSONResponse(id, result, nil)
	}
	text := result.Content
	if result.Truncated {
		text += fmt.Sprintf("\n[truncated; resume with offset=%d", *result.NextOffset)
		if result.NextByteOffset != nil {
			text += fmt.Sprintf(" byte_offset=%d", *result.NextByteOffset)
		}
		text += "]"
	}
	return toolTextResponse(id, text, nil)
}

type boardReferencedText struct {
	Path           string `json:"path"`
	Content        string `json:"content"`
	Offset         int    `json:"offset"`
	ByteOffset     int    `json:"byte_offset"`
	LinesReturned  int    `json:"lines_returned"`
	Truncated      bool   `json:"truncated"`
	NextOffset     *int   `json:"next_offset,omitempty"`
	NextByteOffset *int   `json:"next_byte_offset,omitempty"`
}

// One bounded streaming pass validates the full file while retaining only one
// capped line candidate. The cursor counts raw bytes, preserving CRLF too.
func readBoardReferencedText(file io.Reader, path string, offset, byteOffset, maxBytes int) (boardReferencedText, error) {
	result := boardReferencedText{Path: path, Offset: offset, ByteOffset: byteOffset}
	bounded := &io.LimitedReader{R: file, N: fsReadScanBytes + 1}
	reader := bufio.NewReader(bounded)
	var out strings.Builder
	var candidate, pending []byte
	line, lineBytes := 0, 0
	stop := func(line int, resume *int) {
		result.Truncated = true
		result.NextOffset = &line
		result.NextByteOffset = resume
	}
	binaryError := func() (boardReferencedText, error) {
		return result, fmt.Errorf("%s is binary; referenced text must be valid UTF-8 without NUL bytes", path)
	}
	for {
		part, readErr := reader.ReadSlice('\n')
		if bounded.N == 0 {
			return result, fmt.Errorf("%s exceeds the text scan cap", path)
		}
		if bytes.IndexByte(part, 0) >= 0 {
			return binaryError()
		}
		// A UTF-8 rune may straddle buffered fragments.
		pending = append(pending, part...)
		at := 0
		for at < len(pending) && utf8.FullRune(pending[at:]) {
			r, n := utf8.DecodeRune(pending[at:])
			if r == utf8.RuneError && n == 1 {
				return binaryError()
			}
			at += n
		}
		pending = append(pending[:0], pending[at:]...)
		start := 0
		if line == offset {
			start = byteOffset
		}
		if line >= offset && !result.Truncated && len(candidate) < maxBytes+1 {
			skip := max(0, start-lineBytes)
			if skip < len(part) {
				n := min(len(part)-skip, maxBytes+1-len(candidate))
				candidate = append(candidate, part[skip:skip+n]...)
			}
		}
		lineBytes += len(part)
		if errors.Is(readErr, bufio.ErrBufferFull) {
			continue
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return result, readErr
		}
		if lineBytes > 0 {
			if line == offset {
				if byteOffset >= lineBytes {
					return result, errors.New("byte_offset is outside the requested line")
				}
				if len(candidate) > 0 && !utf8.RuneStart(candidate[0]) {
					return result, errors.New("byte_offset must be on a UTF-8 rune boundary")
				}
			}
			if line >= offset && !result.Truncated {
				segmentBytes := lineBytes - start
				switch {
				case result.LinesReturned >= 2000:
					stop(line, nil)
				case segmentBytes > maxBytes-out.Len():
					if result.LinesReturned > 0 {
						stop(line, nil)
						break
					}
					cut := maxBytes
					for cut > 0 && !utf8.RuneStart(candidate[cut]) {
						cut--
					}
					if cut == 0 {
						return result, errors.New("max_bytes is too small for the next UTF-8 rune")
					}
					out.Write(candidate[:cut])
					result.LinesReturned++
					resume := start + cut
					stop(line, &resume)
				default:
					out.Write(candidate[:segmentBytes])
					result.LinesReturned++
				}
			}
			line++
		}
		lineBytes = 0
		candidate = candidate[:0]
		if readErr != nil {
			break
		}
	}
	if len(pending) != 0 {
		return binaryError()
	}
	if offset >= line && byteOffset != 0 {
		return result, errors.New("byte_offset must be 0 at EOF")
	}
	result.Content = out.String()
	return result, nil
}
