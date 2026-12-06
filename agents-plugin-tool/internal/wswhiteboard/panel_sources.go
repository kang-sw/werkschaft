package wswhiteboard

// PanelSources returns parsed panel source attributes so callers can prepare
// external source authority before taking their board mutation lock. Literal
// markup inside command bodies is handled by the same parser as Apply.
func PanelSources(commands string) []string {
	var p problems
	var sources []string
	for _, cmd := range parseCommands(&p, commands) {
		if cmd.Tag == "wb:panel" {
			if src, ok := cmd.Attr("src"); ok {
				sources = append(sources, src)
			}
		}
	}
	return sources
}
