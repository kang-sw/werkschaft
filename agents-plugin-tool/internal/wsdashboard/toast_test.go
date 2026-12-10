package wsdashboard

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// TestPagesCarryTheToastStackAndTitleHost pins the shared toast stack on
// every dashboard page (the framed session pages, the index, and the shell
// around a session page), after the string table and ahead of the tracker and
// page scripts that use it, and on the pages that run the board, the html
// marker that makes the board's open-question pill leave the title to the
// page.
func TestPagesCarryTheToastStackAndTitleHost(t *testing.T) {
	f := startPageFixture(t)
	for name, path := range map[string]string{"live": "/s/livesession?frame=1", "board-first": "/s/boardsession?frame=1", "index": "/?frame=1"} {
		code, page := get(t, f.base+path)
		if code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, code)
		}
		page = frameDependencies(t, page)
		i18n, toast, tracker := strings.Index(page, "window.wsT = function"), strings.Index(page, "window.WsToast = { show: show }"), strings.Index(page, "window.WsTracker = {")
		if i18n < 0 || toast < i18n || tracker < toast {
			t.Errorf("%s page: the toast stack is missing or not between the string table and the tracker script", name)
		}
		if strings.Count(page, "window.WsTracker = {") != 1 {
			t.Errorf("%s page must carry exactly one tracker export", name)
		}
		if strings.Count(page, "window.WsToast = { show: show }") != 1 {
			t.Errorf("%s page carries the toast stack more than once", name)
		}
		if !regexp.MustCompile(`<html [^>]*data-wb-titlehost`).MatchString(page) {
			t.Errorf("%s page lacks the data-wb-titlehost marker", name)
		}
		scriptAt, script := dashboardPageScript(t, f.base, page, name != "index")
		if scriptAt < tracker {
			t.Errorf("%s page: the page script precedes the tracker", name)
		}
		// The render callback may seed spinner phases before forwarding unread counts.
		if !regexp.MustCompile(`onRender:\s*(?:tlTracker\b|function\s*\(unreads\)\s*\{[^}]*\btlTracker\(unreads\);)`).MatchString(script) {
			t.Errorf("%s page script lacks the tracker title hook", name)
		}
		for _, hook := range []string{".wstoasts {", ".wstoast.notice::before", "if (O.onRender) O.onRender(UNREADS);", "openNotify: openNotify", `"js.toast.newnotes.other"`} {
			if !strings.Contains(page, hook) {
				t.Errorf("%s page lacks the toast/title hook %q", name, hook)
			}
		}
		if strings.Contains(page, "ltoast") {
			t.Errorf("%s page still carries the old link toast", name)
		}
	}
	// The shell keeps no board or tracker of its own: only the stack, once,
	// after the string table and ahead of the page script.
	_, shell := get(t, f.base+"/s/livesession")
	i18n, toast, script := strings.Index(shell, "window.wsT = function"), strings.Index(shell, "window.WsToast = { show: show }"), strings.Index(shell, "The dashboard page script, shared")
	if i18n < 0 || toast < i18n || script < toast || strings.Count(shell, "window.WsToast = { show: show }") != 1 {
		t.Errorf("shell: the toast stack is missing, repeated, or not between the string table and the page script")
	}
	if !strings.Contains(shell, ".wstoasts {") {
		t.Errorf("shell lacks the toast stack's stylesheet")
	}
}
