package wsdashboard

import "testing"

// Read the assembled stylesheet so split ownership does not hide hover styles.
func TestSessionHoverTranslatedLabelsWrap(t *testing.T) {
	css := mustAsset(t, "dashboard.css")
	// Translated labels wrap in the metric strip; titles, model IDs, and the
	// branch ellipsize rather than widen the card.
	contains(t, "translated hover labels", css, `.rhc-metrics { display: flex; flex-wrap: wrap;`, `.rhc-title { flex: 1 1 auto; min-width: 0;`, `text-overflow: ellipsis; white-space: nowrap; }`, `.rhc-mid { min-width: 0; overflow: hidden; text-overflow: ellipsis; }`, `.rhc-ref code { min-width: 0; overflow: hidden; text-overflow: ellipsis;`)
	contains(t, "model history trigger", css, `.modelhistory-trigger { width: 24px;`, `.modelhistory-trigger:hover, .modelhistory-trigger[aria-expanded="true"]`)
	contains(t, "model history popover", css, `.modelhistory-popover { width: 360px; }`, `.modelhistory { display: grid; gap: 9px;`)
}
