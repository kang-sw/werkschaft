package wsdashboard

import "testing"

// Read the assembled stylesheet so split ownership does not hide hover styles.
func TestSessionHoverTranslatedLabelsWrap(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	// Translated labels wrap in the metric strip; titles, model IDs, and the
	// branch ellipsize rather than widen the card.
	contains(t, "translated hover labels", css, `.rhc-metrics { display: flex; flex-wrap: wrap;`, `.rhc-title { flex: 1 1 auto; min-width: 0;`, `text-overflow: ellipsis; white-space: nowrap; }`, `.rhc-mid { min-width: 0; overflow: hidden; text-overflow: ellipsis; }`, `.rhc-ref code { min-width: 0; overflow: hidden; text-overflow: ellipsis;`)
}
