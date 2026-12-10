package wsdashboard

import (
	"strings"
	"testing"
)

// TestGalleryShipsWithCards pins that the card framework's script carries
// the gallery model ahead of cards.js, so window.WsGallery exists when
// WsCards mounts.
func TestGalleryShipsWithCards(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	js := string(a.data.CardsScript)
	g, c := strings.Index(js, "window.WsGallery = G"), strings.Index(js, "window.WsCards = {")
	if g < 0 || c < 0 || g > c {
		t.Fatalf("CardsScript must carry gallery.js before cards.js (gallery at %d, cards at %d)", g, c)
	}
}
