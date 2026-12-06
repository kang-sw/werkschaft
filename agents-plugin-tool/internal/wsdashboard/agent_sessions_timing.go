package wsdashboard

// ReadPageLangTiming preserves request-local instrumentation through the
// daemon's session adapter, including the inner source's memo decisions.
func (s agentSessions) ReadPageLangTiming(reg Registration, lang string, timing *ServerTiming) (PageContent, bool, error) {
	if reg.Agent {
		return PageContent{}, true, nil
	}
	if source, ok := s.inner.(interface {
		ReadPageLangTiming(Registration, string, *ServerTiming) (PageContent, bool, error)
	}); ok {
		return source.ReadPageLangTiming(reg, lang, timing)
	}
	started := timing.Start()
	defer func() { timing.End("board", started, "miss") }()
	return s.ReadPageLang(reg, lang)
}
