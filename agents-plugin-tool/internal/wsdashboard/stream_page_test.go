package wsdashboard

import (
	"strings"
	"testing"
)

// TestShellAndIndexTemplatesIncludeDashBanner pins that both shell and index
// templates render #dash-banner so top-level daemon-swap banners never no-op.
func TestShellAndIndexTemplatesIncludeDashBanner(t *testing.T) {
	shellHTML, err := renderShellPage(shellPageData{Lang: "en", Src: "/?frame=1", Title: "Shell"}, nil)
	if err != nil {
		t.Fatalf("renderShellPage: %v", err)
	}
	if !strings.Contains(shellHTML, `id="dash-banner"`) {
		t.Errorf("shell template output lacks #dash-banner")
	}
	indexHTML, err := renderIndexPage(IndexView{Lang: "en"}, regionSet{}, nil, true, false)
	if err != nil {
		t.Fatalf("renderIndexPage: %v", err)
	}
	if !strings.Contains(indexHTML, `id="dash-banner"`) {
		t.Errorf("index template output lacks #dash-banner")
	}
}
