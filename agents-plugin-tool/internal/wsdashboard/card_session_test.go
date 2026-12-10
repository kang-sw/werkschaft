//go:build browser

package wsdashboard

import (
	"encoding/json"
	"os"
	"testing"
)

func TestCardSessionRebind(t *testing.T) {
	cards, _ := json.Marshal(mustAsset(t, "cards.js"))
	script, err := os.ReadFile("testdata/cards-session.fixture.cjs")
	if err != nil {
		t.Fatal(err)
	}
	runNode(t, "card session rebind", "var CARDS = "+string(cards)+";\n"+cardsDOM+string(script))
}
