package wsinbox

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStagedAttachmentNamesAndSweep(t *testing.T) {
	for _, name := range []string{"0123456789abcdef-r1.png", "0123456789abcdef-r99.txt", "0123456789abcdef-r2.abc12345"} {
		if !StagedAttachmentName(name) || ValidAttachmentName(name) || ValidTextAttachmentName(name) {
			t.Fatalf("staged grammar %q", name)
		}
	}
	for _, name := range []string{"0123456789abcdef-1.png", "0123456789abcdef-r0.png", "0123456789abcdef-r100.png", "0123456789abcdeF-r1.png", "0123456789abcdef-r1.PNG", "../0123456789abcdef-r1.png", "0123456789abcdef-r1.abcdefghi"} {
		if StagedAttachmentName(name) {
			t.Fatalf("accepted %q", name)
		}
	}
	inbox := t.TempDir()
	dir := AttachmentsDir(inbox)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1800000000, 0)
	old := now.Add(-StagedAttachmentMaxAge - time.Second)
	names := []string{"0123456789abcdef-r1.png", "0123456789abcdef-r2.txt", "0123456789abcdef-r3.zip", "0123456789abcdef-r4.png", "0123456789abcdef-1.jpg", "0123456789abcdef-2.txt", "unrelated"}
	for i, name := range names {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
		stamp := old
		if i == 3 {
			stamp = now
		}
		if err := os.Chtimes(p, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	// No inbox record references these files. Dashboard GC still skips every
	// remote extension, while collecting its own old, unreferenced uploads.
	SweepAttachments(inbox, now, 24*time.Hour)
	for i, name := range names {
		_, err := os.Stat(filepath.Join(dir, name))
		if (i == 4 || i == 5) != os.IsNotExist(err) {
			t.Fatalf("dashboard GC %s: %v", name, err)
		}
	}
	SweepStagedAttachments(inbox, now, StagedAttachmentMaxAge)
	for i, name := range names {
		_, err := os.Stat(filepath.Join(dir, name))
		wantGone := i < 3 || i == 4 || i == 5
		if wantGone != os.IsNotExist(err) {
			t.Fatalf("staged GC %s: %v", name, err)
		}
	}
	// A matching directory is never a staged blob.
	p := filepath.Join(dir, "0123456789abcdef-r5.bin")
	if err := os.Mkdir(p, 0700); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(p, old, old)
	SweepStagedAttachments(inbox, now, StagedAttachmentMaxAge)
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
}
