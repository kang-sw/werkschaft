package wswhiteboard

import (
	"strings"
	"testing"
)

func TestDashboardAttachmentURL(t *testing.T) {
	good := "/s/abc123/attachment/0123456789abcdef-1.png"
	for _, raw := range []string{good, strings.Replace(good, ".png", ".txt", 1)} {
		if _, _, ok := ParseAttachmentURL(raw); !ok {
			t.Fatal(raw)
		}
		targets := TextTargets{FileText: func(string) string { t.Fatal("file resolver called"); return "" }, FileActions: func(string) FileAction { t.Fatal("file action called"); return FileAction{} }, OutsideImage: func(string) FileAction { t.Fatal("outside called"); return FileAction{} }}
		out := string(RenderText("[download]("+raw+") ![]("+raw+") "+raw, targets))
		wantAll(t, out, `href="`+raw+`"`, `data-wl="attachment"`, `src="`+raw+`"`)
		if strings.Contains(out, `data-abs`) {
			t.Fatal(out)
		}
	}
	for _, raw := range []string{good + "?x=1", good + "#x", good + "/x", strings.Replace(good, "abc123", "..", 1), strings.Replace(good, "-1.png", "-0.png", 1), strings.Replace(good, "attachment/", "attachment/%2e%2e/", 1), good + "\x00", good + "\n", strings.Replace(good, "abc123", "ABC", 1)} {
		if _, _, ok := ParseAttachmentURL(raw); ok {
			t.Errorf("accepted %q", raw)
		}
	}
}
