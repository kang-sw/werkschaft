package mcp

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsbufio"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Anthropic limits an image to 5 MiB of base64 data. A multiple of three
// avoids padding taking the encoded payload over that limit.
const fsAnthropicImageMaxBytes = wsagent.AnthropicImageMaxBytes

type fsImageMetadata struct {
	Path     string `json:"path"`
	MIMEType string `json:"mime_type"`
	Bytes    int    `json:"bytes"`
	SHA256   string `json:"sha256"`
}

// Retained name check: retired Pi bridge client identity keeps the Anthropic image cap
// (TestFSImageCaps); it has no built-in backend registration. Both filesystem
// and board-scoped image reads share this provider boundary.
func (s *Server) localImageCapBytes() int64 {
	maxBytes := int64(studioImageMaxBytes)
	harness := strings.ToLower(strings.TrimSpace(s.currentHarness()))
	providerMax := s.connectionOf(harness).ImageMaxBytes
	if harness == wsagent.BackendPi {
		providerMax = fsAnthropicImageMaxBytes
	}
	if providerMax > 0 && providerMax < maxBytes {
		maxBytes = providerMax
	}
	return maxBytes
}

func (s *Server) readFSImage(id json.RawMessage, path string, args map[string]any) (response, bool) {
	expected := localImageMIME(path)
	if expected == "" {
		return response{}, false
	}
	fail := func(err error) (response, bool) { return toolTextResponse(id, "", err), true }
	protection := wsdashboard.NewProviderCredentialProtection()
	if err := protection.CheckPath(path); err != nil {
		return fail(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return fail(err)
	}
	if info.IsDir() {
		return fail(fmt.Errorf("%s is a directory; use fs.list", path))
	}
	if !info.Mode().IsRegular() {
		return fail(fmt.Errorf("%s is not a regular file", path))
	}
	f, err := os.Open(path)
	if err != nil {
		return fail(err)
	}
	defer f.Close()
	info, err = fsCheckOpened(f, protection)
	if err != nil {
		return fail(err)
	}
	reader := wsbufio.GetReader(f)
	defer wsbufio.PutReader(reader)
	head, _ := reader.Peek(512)
	if http.DetectContentType(head) != expected {
		return response{}, false
	}
	maxBytes := s.localImageCapBytes()
	limit := "10 MiB image size cap"
	if maxBytes < int64(studioImageMaxBytes) {
		harness := strings.ToLower(strings.TrimSpace(s.currentHarness()))
		limit = fmt.Sprintf("Anthropic provider limit for %s: 5 MiB base64 (%d raw bytes)", harness, maxBytes)
	}
	sizeError := func() error { return fmt.Errorf("image exceeds %s", limit) }
	if info.Size() > maxBytes {
		return fail(sizeError())
	}
	data, err := readLocalImage(reader, path, maxBytes)
	if errors.Is(err, errLocalImageSize) {
		return fail(sizeError())
	}
	if err != nil {
		return fail(err)
	}
	metadata := fsImageMetadata{Path: path, MIMEType: expected, Bytes: len(data), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	var resp response
	if args["format"] == "json" {
		resp = toolJSONResponse(id, metadata, nil)
	} else {
		resp = toolTextResponse(id, fmt.Sprintf("path: %s\nmime_type: %s\nbytes: %d\nsha256: %s", metadata.Path, metadata.MIMEType, metadata.Bytes, metadata.SHA256), nil)
	}
	return toolImageResponse(resp, localImageBlock(data, path)), true
}
