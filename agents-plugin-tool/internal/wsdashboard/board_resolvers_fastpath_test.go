package wsdashboard

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestConversationReferencesSkipResolverWithoutTokens(t *testing.T) {
	calls := 0
	page := PageContent{ResolveReferences: func(source string) wswhiteboard.ReferenceLookup {
		calls++
		return nil
	}}
	e := ConvEntry{ResolveReferences: page.ResolveReferences}
	e.Text = "ordinary reply"
	_ = boardNavigationKey(e)
	render := pageReplyMarkdown("", "fixture", page)
	_ = render.finished("ordinary reply", "", "", "en")
	_ = render.streaming("ordinary reply", "")
	if calls != 0 {
		t.Fatalf("reference-free cache/render paths called resolver %d times", calls)
	}
	_ = e.referenceLookup("<ws:wref e=\"1\"/>")
	if calls != 1 {
		t.Fatalf("authored token skipped resolver: calls=%d", calls)
	}
}
