package wswhiteboard

import (
	"regexp"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

var attachmentReplyID = regexp.MustCompile(`^[a-z0-9]{1,64}$`)

// ParseAttachmentURL validates the exact dashboard route without touching storage.
// Encoded separators, suffixes and alternate URL spellings are deliberately refused.
func ParseAttachmentURL(raw string) (replyID, name string, ok bool) {
	parts := strings.Split(raw, "/")
	if len(parts) != 5 || parts[0] != "" || parts[1] != "s" ||
		parts[3] != "attachment" || !attachmentReplyID.MatchString(parts[2]) ||
		!(wsinbox.ValidAttachmentName(parts[4]) || wsinbox.ValidTextAttachmentName(parts[4])) {
		return "", "", false
	}
	return parts[2], parts[4], true
}
