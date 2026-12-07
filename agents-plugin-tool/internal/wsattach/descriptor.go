package wsattach

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image/jpeg"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsblob"
)

const (
	MaxAttachments = wsblob.MaxAttachments
	MaxPlaintext   = wsblob.MaxPlaintext
)

func SanitizeName(raw string) string {
	if i := strings.LastIndexAny(raw, `/\`); i >= 0 {
		raw = raw[i+1:]
	}
	raw = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 || r == 0x200e || r == 0x200f || r == 0x061c {
			return -1
		}
		return r
	}, raw)
	raw = strings.TrimSpace(raw)
	if len(raw) > 255 {
		raw = raw[:255]
		for !utf8.ValidString(raw) {
			raw = raw[:len(raw)-1]
		}
		raw = strings.TrimSpace(raw)
	}
	if raw == "" {
		return "attachment"
	}
	return raw
}

type Descriptor struct {
	AttachID string `json:"attach_id"`
	BlobID   string `json:"blob_id"`
	CEK      string `json:"cek"`
	Nonce    string `json:"nonce"`
	SHA256   string `json:"sha256"`
	Mime     string `json:"mime"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Kind     string `json:"kind"`
	ThumbB64 string `json:"thumb_b64,omitempty"`
}

var mimePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.+-]{0,63}/[a-z0-9][a-z0-9.+-]{0,63}$`)

func lowerHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func NewAttachID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (d Descriptor) Validate() error {
	bad := func() error { return errors.New("invalid attachment descriptor") }
	if !lowerHex(d.AttachID, 16) || !lowerHex(d.BlobID, 32) || !lowerHex(d.SHA256, 64) || !mimePattern.MatchString(d.Mime) {
		return bad()
	}
	if _, err := wsblob.DecodeCEK(d.CEK); err != nil {
		return bad()
	}
	if _, err := wsblob.DecodeNonce(d.Nonce); err != nil {
		return bad()
	}
	if !utf8.ValidString(d.Name) || d.Name != SanitizeName(d.Name) || len(d.Name) > 255 || d.Name == "" || d.Size < 0 || d.Size > MaxPlaintext || d.Kind != Kind(d.Mime) {
		return bad()
	}
	if d.ThumbB64 != "" {
		if d.Kind != "image" || len(d.ThumbB64) > base64.StdEncoding.EncodedLen(3072) {
			return bad()
		}
		b, err := base64.StdEncoding.Strict().DecodeString(d.ThumbB64)
		if err != nil || len(b) > 3072 || base64.StdEncoding.EncodeToString(b) != d.ThumbB64 {
			return bad()
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(b))
		if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 160 || cfg.Height > 160 {
			return bad()
		}
		if _, err := jpeg.Decode(bytes.NewReader(b)); err != nil {
			return bad()
		}
	}
	return nil
}

func ValidateList(list []Descriptor) error {
	if err := ValidateCount(len(list)); err != nil {
		return err
	}
	if len(list) == 0 {
		return errors.New("attachment list is empty")
	}
	ids, blobs := map[string]bool{}, map[string]bool{}
	for _, d := range list {
		if err := d.Validate(); err != nil {
			return err
		}
		if ids[d.AttachID] || blobs[d.BlobID] {
			return errors.New("duplicate attachment identifier")
		}
		ids[d.AttachID] = true
		blobs[d.BlobID] = true
	}
	return nil
}

// Error deliberately retains no source path or wrapped filesystem error.
type Error struct {
	Code   string
	Detail string
}

func (e *Error) Error() string { return e.Code + ": " + e.Detail }
func rejected(name, reason string) error {
	return &Error{Code: "attachment_rejected", Detail: SanitizeName(name) + ": " + reason}
}
func ValidateCount(n int) error {
	if n > MaxAttachments {
		return rejected("attachment", "too many attachments (max 8)")
	}
	return nil
}
