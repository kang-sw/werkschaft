package wscomputeruse

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestCapturePruningAndConversationConfinement(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 25; i++ {
		if _, err := newCaptureDir(root, "lead"); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(root, "computer-use", "lead"))
	if err != nil || len(entries) != 20 {
		t.Fatalf("retained=%d %v", len(entries), err)
	}
	for _, id := range []string{"", "..", ".", "../outside", "x/y", "x\\y", "C:drive"} {
		if _, err := newCaptureDir(root, id); err == nil {
			t.Fatalf("accepted ID %q", id)
		}
	}
	outside := t.TempDir()
	if err = os.Symlink(outside, filepath.Join(root, "computer-use", "linked")); err == nil {
		if _, err = newCaptureDir(root, "linked"); err == nil {
			t.Fatal("symlink conversation accepted")
		}
	}
}
func TestImagesBoundAndMIME(t *testing.T) {
	dir := t.TempDir()
	png := []byte("\x89PNG\r\n\x1a\nvalid signature")
	if err := os.WriteFile(filepath.Join(dir, "001-good.png"), png, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "002-text.png"), []byte("not a png"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, "003-large.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(imageLimit + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	outside := filepath.Join(t.TempDir(), "external.png")
	if err = os.WriteFile(outside, png, 0600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outside, filepath.Join(dir, "004-symlink.png"))
	if err = os.Mkdir(filepath.Join(dir, "005-dir.png"), 0700); err != nil {
		t.Fatal(err)
	}
	images := readImages(dir)
	if len(images) != 1 || images[0].MIME != "image/png" {
		t.Fatalf("images: %v", images)
	}
	for i := 6; i < 12; i++ {
		if err = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d-cap.png", i)), png, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := readImages(dir); len(got) != 4 {
		t.Fatalf("attached %d images", len(got))
	}
}
