package wsdashboard

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestSysOpenAttachmentURL(t *testing.T) {
	o, _, _ := attachmentFixture(t)
	dashboard, err := Dir("")
	if err != nil {
		t.Fatal(err)
	}
	// The fixture daemon normally uses a private dashboard directory.
	o.d.dir = dashboard
	rec := &openRecorder{}
	o.d.openSystem = rec.open
	url := "/s/livesession/attachment/" + testAttachmentName
	path := filepath.Join(dashboard, "sessions/livesession/inbox/attachments", testAttachmentName)
	request := func(target string) int {
		return openRequestAs(o.d, http.MethodPost, o.local.peer, o.local.host, "http://"+o.local.host, "", openBody(target)).Code
	}
	if code := request(url); code != 204 {
		t.Fatalf("open=%d", code)
	}
	got := rec.take()
	if len(got) != 1 || got[0] != path {
		t.Fatalf("host=%q", got)
	}
	if code := request(url + "?x=1"); code != 400 {
		t.Fatalf("query=%d", code)
	}

	for _, viewer := range []struct {
		peer, origin string
		code         int
	}{
		{o.lan.peer, "http://" + o.local.host, 401},
		{o.local.peer, "http://evil.example", 403},
		{o.local.peer, "", 403},
	} {
		if r := openRequestAs(o.d, http.MethodPost, viewer.peer, o.local.host, viewer.origin, o.lan.cookie, openBody(url)); r.Code != viewer.code {
			t.Fatalf("guard=%d want %d", r.Code, viewer.code)
		}
	}
	textName := "0123456789abcdef-2.txt"
	textPath := o.write(t, filepath.Dir(path), textName, "text")
	if code := request("/s/livesession/attachment/" + textName); code != 204 {
		t.Fatalf("text=%d", code)
	}
	if got := rec.take(); len(got) != 1 || got[0] != textPath {
		t.Fatalf("text host=%q", got)
	}
	hardName := "0123456789abcdef-3.png"
	hardPath := filepath.Join(filepath.Dir(path), hardName)
	if err := os.Link(path, hardPath); err != nil {
		t.Fatal(err)
	}
	if code := request(url); code != 404 {
		t.Fatalf("hardlink=%d", code)
	}
	if err := os.Remove(hardPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if code := request(url); code != 404 {
		t.Fatalf("missing=%d", code)
	}
	if err := os.Symlink(textPath, path); err == nil {
		if code := request(url); code != 404 {
			t.Fatalf("symlink=%d", code)
		}
	}
	if got := rec.take(); len(got) != 0 {
		t.Fatalf("refused reached host %q", got)
	}
}
