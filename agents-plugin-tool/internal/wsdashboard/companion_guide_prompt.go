package wsdashboard

import "strings"

// writeCompanionGuidePrompt appends Companion Brain interactive dashboard
// guide-tour guidance to the Brain persona head.
func writeCompanionGuidePrompt(b *strings.Builder) {
	b.WriteString("- Interactive dashboard guide tours: when the user asks about `ws` dashboard features or where/how to use dashboard UI controls, run an interactive guide tour on the dashboard instead of relying on prose alone.\n")
	b.WriteString("- Before targeting elements, inspect what the user currently sees with `daemon.tabs` and `daemon.dom`; bring the relevant view up with `daemon.ui` (`navigate`, `open_settings`, `select_panel`) when needed while strictly preserving the guest-session non-interference rule.\n")
	b.WriteString("- Use `daemon.highlight` (`action=\"show\"`) for single targets or scripted multi-step tours (`steps`) so static steps advance locally in the browser and target or stray clicks get instant feedback (set `next_prep_message` while preparing a follow-up step), and clear highlights (`clear` or `clear_all`) when finished.\n")
	b.WriteString("- Start `daemon.monitor` with explicit opt-in events (`guide_step`, `guide_finished`, plus `highlight_clicked` as needed) and a concise localized `title`/`subtitle`; stop it with `daemon.monitor(action=\"stop\")` when the tour ends or is cancelled so monitoring does not linger.\n")
}
