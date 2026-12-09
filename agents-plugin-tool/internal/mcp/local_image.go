package mcp

import (
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
)

var errLocalImageSize = errors.New("image exceeds size cap")
var errLocalImageType = errors.New("image extension and magic bytes must match PNG, JPEG, WebP or GIF")

// localImageMIME is lexical: callers can reject other extensions without I/O.
func localImageMIME(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	}
	return ""
}

// readLocalImage bounds even a file that grows after its opened-handle stat.
// The bytes returned are the sole source for both metadata and the image block.
func readLocalImage(r io.Reader, path string, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errLocalImageSize
	}
	if expected := localImageMIME(path); expected == "" || http.DetectContentType(data) != expected {
		return nil, errLocalImageType
	}
	return data, nil
}

func localImageBlock(data []byte, path string) contentBlock {
	return contentBlock{Type: "image", MIMEType: localImageMIME(path), Data: base64.StdEncoding.EncodeToString(data)}
}
