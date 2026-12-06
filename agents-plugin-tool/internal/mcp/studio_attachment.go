package mcp

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

const studioImageMaxBytes = 10 << 20

// Attachments are type-5 blobs; this explicit viewing action reads one bounded
// blob, without adding file access to chat delivery or other interactive paths.
func decodeStudioImage(f *os.File, path string) (contentBlock, int, error) {
	fail := func(err error) (contentBlock, int, error) { return contentBlock{}, 0, err }
	opened, err := f.Stat()
	if err != nil {
		return fail(err)
	}
	if !opened.Mode().IsRegular() || opened.Size() > studioImageMaxBytes {
		return fail(fmt.Errorf("image must be a regular file of at most 10 MiB"))
	}
	data, err := io.ReadAll(io.LimitReader(f, studioImageMaxBytes+1))
	if err != nil {
		return fail(err)
	}
	if len(data) > studioImageMaxBytes {
		return fail(fmt.Errorf("image exceeds 10 MiB"))
	}
	mime := http.DetectContentType(data)
	expected := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif"}[strings.ToLower(filepath.Ext(path))]
	if expected == "" || mime != expected {
		return fail(fmt.Errorf("image extension and magic bytes must match PNG, JPEG, WebP or GIF"))
	}
	return contentBlock{Type: "image", Data: base64.StdEncoding.EncodeToString(data), MIMEType: mime}, len(data), nil
}

func confinedStudioAttachment(root, path string) (string, error) {
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return "", fmt.Errorf("attachment path cannot contain ..")
		}
	}
	if path == "" {
		return "", fmt.Errorf("attachment path is required")
	}
	if !filepath.IsAbs(path) {
		if filepath.Base(path) != path || strings.ContainsAny(path, "/\\") {
			return "", fmt.Errorf("use a bare filename or absolute attachment path")
		}
		path = filepath.Join(root, path)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(realRoot, realPath)
	if err != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("attachment must be inside this session's inbox/attachments")
	}
	return realPath, nil
}

// Pin the root before resolving paths. All opens after resolution are relative
// to that handle and refuse symlinks in every component, so a rename or swap
// cannot redirect a validated path outside it. beforeOpen is a deterministic
// race-test seam; production callers pass nil.
func readConfinedStudioImage(root, path string, beforeOpen func()) (contentBlock, int, string, error) {
	fail := func(err error) (contentBlock, int, string, error) { return contentBlock{}, 0, "", err }
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fail(err)
	}
	anchor, err := openStudioImageRoot(realRoot)
	if err != nil {
		return fail(err)
	}
	defer anchor.Close()
	resolved, err := confinedStudioAttachment(realRoot, path)
	if err != nil {
		return fail(err)
	}
	relative, err := filepath.Rel(realRoot, resolved)
	if err != nil || !filepath.IsLocal(relative) || relative == "." {
		return fail(os.ErrInvalid)
	}
	if beforeOpen != nil {
		beforeOpen()
	}
	f, err := openConfinedStudioFile(anchor, relative)
	if err != nil {
		return fail(err)
	}
	defer f.Close()
	image, size, err := decodeStudioImage(f, resolved)
	return image, size, resolved, err
}

func (s *Server) studioAttachmentImage(path string) (contentBlock, int, string, error) {
	inbox, err := s.sessionInboxDir(s.hostedSessionKey())
	if err != nil {
		return contentBlock{}, 0, "", err
	}
	return readConfinedStudioImage(wsinbox.AttachmentsDir(inbox), path, nil)
}

func (s *Server) viewStudioAttachment(id json.RawMessage, path string) response {
	image, size, resolved, err := s.studioAttachmentImage(path)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	return toolImageResponse(toolJSONResponse(id, map[string]any{"attachment_path": resolved, "mime_type": image.MIMEType, "size_bytes": size}, nil), image)
}
