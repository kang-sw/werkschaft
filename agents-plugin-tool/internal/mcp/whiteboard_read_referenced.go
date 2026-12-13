package mcp

import (
	"bufio"
	"bytes"
	"context"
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

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wsdoc"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

var boardReferenceSuffix = regexp.MustCompile(`(?:#L[0-9]+(?:C[0-9]+)?(?:-L?[0-9]+(?:C[0-9]+)?)?|:[0-9]+(?::[0-9]+)?)$`)
var boardMockupSource = regexp.MustCompile("^Interactive HTML mockup snapshot from `([^`]+)`")

func normalizeBoardReference(path string) string {
	return boardReferenceSuffix.ReplaceAllString(strings.ReplaceAll(path, `\`, "/"), "")
}

// Delimiters apply only around a complete candidate: spaces and punctuation
// inside a filename are part of that filename. A slash is never a boundary.
func boardReferenceBoundary(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("`\"'()[]<>,;", r)
}

var boardReferenceTail = regexp.MustCompile(`^(?:#L[0-9]+(?:C[0-9]+)?(?:-L?[0-9]+(?:C[0-9]+)?)?|:[0-9]+(?::[0-9]+)?)`)

func boardContainsReference(text string, candidates []string) bool {
	text = strings.ReplaceAll(text, `\`, "/")
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		for from := 0; from < len(text); {
			at := strings.Index(text[from:], candidate)
			if at < 0 {
				break
			}
			at += from
			from = at + 1
			if at > 0 {
				before, _ := utf8.DecodeLastRuneInString(text[:at])
				if !boardReferenceBoundary(before) {
					continue
				}
			}
			tail := text[at+len(candidate):]
			if tail == "" {
				return true
			}
			after, _ := utf8.DecodeRuneInString(tail)
			if boardReferenceBoundary(after) {
				return true
			}
			if suffix := boardReferenceTail.FindStringIndex(tail); suffix != nil {
				tail = tail[suffix[1]:]
				if tail == "" {
					return true
				}
				after, _ = utf8.DecodeRuneInString(tail)
				if boardReferenceBoundary(after) {
					return true
				}
			}
		}
	}
	return false
}

func boardPathInside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

var boardFindTicketPath = wsdoc.FindTicketPathEnv

func boardTicketStatus(status string) bool {
	for _, candidate := range wsdoc.TicketStatusDirs {
		if candidate == status {
			return true
		}
	}
	return false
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
	candidates := []string{relative, absolute, "./" + relative}
	if state.AnyString(func(text string) bool { return boardContainsReference(text, candidates) }) {
		return true
	}
	for _, topic := range state.Topics {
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
			sourceDir, dirErr := filepath.Rel(root, filepath.Dir(source))
			prefix := filepath.ToSlash(sourceDir) + "/"
			if boardPathInside(root, source) && boardPathInside(root, path) && dirErr == nil && (sourceDir == "." || strings.HasPrefix(relative, prefix)) {
				return true
			}
		}
	}
	// Only a linked stem whose requested name has the ticket-file shape can
	// need resolution. Helpers and other non-ticket reads perform no lookup.
	if status, stem, ok := wsdoc.ParseTicketPath(relative); ok && boardTicketStatus(status) {
		for _, topic := range state.Topics {
			for _, linked := range topic.Tickets {
				if linked != stem {
					continue
				}
				ticket, _, _, err := boardFindTicketPath(root, stem, env)
				return err == nil && filepath.ToSlash(ticket) == relative
			}
		}
	}
	return false
}

func (s *Server) handleExplorerQuery(ctx context.Context, id json.RawMessage, args map[string]any, board *subleadBoard) response {
	rec, err := s.sessions.peekWhiteboard(board.boardKey)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	return s.whiteboardQueryResponse(ctx, id, args, rec, board.boardKey, board)
}

// Pin before canonicalizing, then open relative to the pinned root with the
// same symlink-refusing component walk used by studio attachments.
func openBoardReferencedFile(roots []string, path string) (*os.File, string, error) {
	protection := wsdashboard.NewFileCredentialProtection()
	if err := protection.CheckPath(path); err != nil {
		return nil, "", err
	}
	for _, root := range roots {
		realRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			if boardPathInside(root, path) {
				return nil, "", err
			}
			continue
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
		if !boardPathInside(realRoot, resolved) {
			anchor.Close()
			continue
		}
		if wsdashboard.IsSecretPathName(root, path) || wsdashboard.IsSecretPathName(realRoot, resolved) {
			anchor.Close()
			return nil, "", errors.New("credential or secret files cannot be read")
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

// Inside ws/do an explicit max_bytes (clamped to the call budget's ceiling)
// still authorizes a truncated slice; an omitted one reads the selected window
// losslessly, without the 2000-line page cap, and fails closed past the
// ceiling.
func (s *Server) handleWhiteboardReadReferenced(ctx context.Context, id json.RawMessage, args map[string]any, board *subleadBoard) response {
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
	maxLines := boardReferencedMaxLines
	budget, inDo := wsdo.CallBudgetFrom(ctx)
	_, explicitMax := args["max_bytes"]
	switch {
	case !inDo:
		if maxBytes < 1 || maxBytes > 65536 {
			return fail(errors.New("max_bytes must be in 1..65536"))
		}
	case explicitMax && maxBytes < 1:
		return fail(errors.New("max_bytes must be at least 1"))
	default:
		maxLines = 0
		maxBytes = budget.Max()
		if explicitMax {
			maxBytes = budget.Clamp(maxBytes)
		}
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
		capBytes := s.localImageCapBytes()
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
	result, err := readBoardReferencedText(file, resolved, offset, byteOffset, maxBytes, maxLines)
	if err != nil {
		return fail(err)
	}
	if inDo && !explicitMax && result.Truncated {
		return fail(budget.Exceeded(whiteboardReadReferencedTool, -1, "offset/byte_offset, or max_bytes for a truncated slice"))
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

// boardReferencedMaxLines is the direct-call line cap of one text page.
const boardReferencedMaxLines = 2000

// Each page scans only its skipped prefix and consumed text, plus a fixed
// 4 KiB buffer/sniff and at most one page-sized line candidate. No validation
// or scan of the rest of the file is needed to issue a continuation cursor.
// maxLines <= 0 lifts the line cap, leaving maxBytes as the only bound.
func readBoardReferencedText(file io.Reader, path string, offset, byteOffset, maxBytes, maxLines int) (boardReferencedText, error) {
	result := boardReferencedText{Path: path, Offset: offset, ByteOffset: byteOffset}
	reader := bufio.NewReaderSize(file, 4096)
	binaryError := func() (boardReferencedText, error) {
		return result, fmt.Errorf("%s is binary; referenced text must be valid UTF-8 without NUL bytes", path)
	}
	sniff, err := reader.Peek(4096)
	if err != nil && !errors.Is(err, io.EOF) {
		return result, err
	}
	if bytes.IndexByte(sniff, 0) >= 0 {
		return binaryError()
	}
	// Seeking a line offset still requires scanning its prefix, but retains
	// no prefix data and stops as soon as the requested line is reached.
	for line := 0; line < offset; {
		part, err := reader.ReadSlice('\n')
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF):
			if byteOffset != 0 {
				return result, errors.New("byte_offset must be 0 at EOF")
			}
			return result, nil
		case err != nil:
			return result, err
		case len(part) > 0:
			line++
		}
	}
	// Skip within the selected line without consuming a newline or keeping
	// an oversized line resident.
	for skipped := 0; skipped < byteOffset; {
		part, err := reader.Peek(min(4096, byteOffset-skipped))
		if err != nil && !errors.Is(err, io.EOF) {
			return result, err
		}
		if len(part) == 0 || bytes.IndexByte(part, '\n') >= 0 {
			return result, errors.New("byte_offset is outside the requested line")
		}
		_, _ = reader.Discard(len(part))
		skipped += len(part)
	}
	first, err := reader.Peek(1)
	if err != nil && !errors.Is(err, io.EOF) {
		return result, err
	}
	if byteOffset != 0 {
		if len(first) == 0 {
			return result, errors.New("byte_offset is outside the requested line")
		}
		if !utf8.RuneStart(first[0]) {
			return result, errors.New("byte_offset must be on a UTF-8 rune boundary")
		}
	}
	var out strings.Builder
	line, start := offset, byteOffset
	stop := func(resume int) (boardReferencedText, error) {
		result.Content = out.String()
		result.Truncated = true
		result.NextOffset = &line
		if resume != 0 {
			result.NextByteOffset = &resume
		}
		return result, nil
	}
	for out.Len() < maxBytes && (maxLines <= 0 || result.LinesReturned < maxLines) {
		remaining := maxBytes - out.Len()
		candidate, err := readBoardTextLine(reader, remaining)
		if err != nil && !errors.Is(err, io.EOF) {
			return result, err
		}
		if len(candidate) == 0 {
			break
		}
		if len(candidate) > remaining {
			if result.LinesReturned > 0 {
				return stop(0)
			}
			cut := remaining
			for cut > 0 && !utf8.RuneStart(candidate[cut]) {
				cut--
			}
			if cut == 0 {
				if utf8.FullRune(candidate) {
					r, n := utf8.DecodeRune(candidate)
					if r == utf8.RuneError && n == 1 {
						return binaryError()
					}
				}
				return result, errors.New("max_bytes is too small for the next UTF-8 rune")
			}
			candidate = candidate[:cut]
			if !utf8.Valid(candidate) || bytes.IndexByte(candidate, 0) >= 0 {
				return binaryError()
			}
			out.Write(candidate)
			result.LinesReturned++
			return stop(start + cut)
		}
		if !utf8.Valid(candidate) || bytes.IndexByte(candidate, 0) >= 0 {
			return binaryError()
		}
		out.Write(candidate)
		result.LinesReturned++
		line++
		start = 0
		if errors.Is(err, io.EOF) {
			break
		}
	}
	result.Content = out.String()
	if _, err := reader.Peek(1); err == nil {
		return stop(0)
	} else if !errors.Is(err, io.EOF) {
		return result, err
	}
	return result, nil
}

// Keep at most budget+1 bytes, stopping at the first newline. One extra byte
// distinguishes a complete segment from an oversized line and locates its
// last UTF-8 rune boundary; bufio's fixed buffer bounds underlying lookahead.
func readBoardTextLine(reader *bufio.Reader, budget int) ([]byte, error) {
	var candidate []byte
	for len(candidate) <= budget {
		if _, err := reader.Peek(1); err != nil {
			return candidate, err
		}
		part, _ := reader.Peek(min(reader.Buffered(), budget+1-len(candidate)))
		complete := false
		if newline := bytes.IndexByte(part, '\n'); newline >= 0 {
			part = part[:newline+1]
			complete = true
		}
		candidate = append(candidate, part...)
		_, _ = reader.Discard(len(part))
		if complete {
			break
		}
	}
	return candidate, nil
}
