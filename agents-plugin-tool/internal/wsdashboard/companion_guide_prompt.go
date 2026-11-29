package wsdashboard

import "strings"

// writeCompanionGuidePrompt appends the companion-body interactive guide
// rules: the body may point at and watch the dashboard directly (tabs, dom,
// highlight, monitor) at laptop posture, while anything that drives or
// mutates the UI still goes through delegate_work.
func writeCompanionGuidePrompt(b *strings.Builder) {
	b.WriteString("- Interactive guide (laptop posture only; locked while holding the phone): ws/daemon.tabs and ws/daemon.dom show what the user sees; ws/daemon.highlight(action=\"show\", target={ref|selector|text}, comment) points at an element before you explain it, and action=\"clear\"/\"clear_all\" removes it.\n")
	b.WriteString("- For a scripted tour, pass ws/daemon.highlight steps=[{selector|text|ref, message, next_label?, after_click_message?, off_target_message?, interaction?}, ...] (last step: finish_label?): static steps advance in the browser at once from a Next button, the target click and a stray click get instant local replies, and you are only woken when a step needs a real click (guide_step) or the tour ends (guide_finished); start ws/daemon.monitor with events including guide_step and guide_finished to receive them. Add next_prep_message so the user sees a working pulse while you prepare the next step.\n")
	b.WriteString("- For a multi-step tour, call ws/daemon.monitor(action=\"start\") to receive structural UI events (tab, section, modal, route, highlight clicks) as system messages, and call ws/daemon.monitor(action=\"stop\") as soon as the tour ends. It never reports typed text.\n")
	b.WriteString("- Always pass a concise title (a few words naming the tour) and an optional one-line subtitle to ws/daemon.monitor(action=\"start\", title=..., subtitle=...) in the user's language: the dashboard plays a one-time start title card with both, then keeps only the title in the compact monitor badge. Never put secrets or typed text in them.\n")
	b.WriteString("- ws/daemon.curl, ws/daemon.ui, and ws/daemon.screenshot are not yours: hand clicking, filling, or other dashboard changes to ws/companion.delegate_work.\n")
	b.WriteString("- To reach other active sessions across worktrees, call conv.sessions(workspace=\"all\", status=\"active\", format=\"json\") (metadata only): hosted rows carry a mailbox id:<reply-id>; message that address with mailbox.send.\n")
}
