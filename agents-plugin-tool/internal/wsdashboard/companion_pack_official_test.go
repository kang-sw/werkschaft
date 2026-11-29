package wsdashboard

import (
	"strings"
	"testing"
)

// TestCompanionOfficialMarketplaceEmbedded checks the shipped official
// marketplace.json against the real parser: schema, entry rules, the Hana and
// Suho VRM packs, HTTPS URLs and lowercase SHA-256 digests.
func TestCompanionOfficialMarketplaceEmbedded(t *testing.T) {
	market, err := parseCompanionMarketplace(companionOfficialMarketplace)
	if err != nil {
		t.Fatalf("embedded official marketplace.json: %v", err)
	}
	if market.Owner == nil || market.Owner.Name != "Werkschaft" {
		t.Fatalf("owner = %+v, want Werkschaft", market.Owner)
	}
	const base = "https://github.com/kang-sw/werkschaft/releases/download/companion-assets-v1/"
	byID := map[string]companionMarketplaceEntry{}
	for _, e := range market.Packs {
		if e.Err != nil {
			t.Fatalf("pack %q: %v", e.ID, e.Err)
		}
		if e.Path != "" || e.Format != companionPackRendererVRM || e.Version == "" {
			t.Fatalf("pack %q: path=%q format=%q version=%q", e.ID, e.Path, e.Format, e.Version)
		}
		if err := companionHTTPSURL(e.URL); err != nil || !strings.HasPrefix(e.URL, base) {
			t.Fatalf("pack %q url %q: %v", e.ID, e.URL, err)
		}
		if !companionSHA256.MatchString(e.SHA256) {
			t.Fatalf("pack %q sha256 %q is not 64 lowercase hex", e.ID, e.SHA256)
		}
		byID[e.ID] = e
	}
	for _, id := range []string{"hana", "suho"} {
		e, ok := byID[id]
		if !ok {
			t.Fatalf("official marketplace lacks %s", id)
		}
		if e.URL != base+id+".zip" {
			t.Fatalf("%s url = %q", id, e.URL)
		}
	}
	if len(byID) != 2 {
		t.Fatalf("official marketplace lists %d packs, want 2", len(byID))
	}
	if byID["hana"].SHA256 == byID["suho"].SHA256 {
		t.Fatal("hana and suho share a sha256")
	}
}
