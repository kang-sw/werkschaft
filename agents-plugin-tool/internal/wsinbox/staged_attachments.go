package wsinbox

import (
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const StagedAttachmentMaxAge = 7 * 24 * time.Hour

var stagedAttachmentPattern = regexp.MustCompile(`^[0-9a-f]{16}-r[1-9][0-9]?\.[a-z0-9]{1,8}$`)

// StagedAttachmentName is disjoint from dashboard image and text upload names.
func StagedAttachmentName(name string) bool { return stagedAttachmentPattern.MatchString(name) }

// SweepStagedAttachments expires remote blobs independently of inbox entries.
// The staging worker calls it off the dashboard send path, once per inbox.
func SweepStagedAttachments(inboxDir string, now time.Time, maxAge time.Duration) {
	dir := AttachmentsDir(inboxDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !StagedAttachmentName(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err == nil && now.Sub(info.ModTime()) > maxAge {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}
