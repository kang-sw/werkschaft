package werk

// ContextErrorCode exposes the provider code without converting a typed model
// failure to display text. Consumers decide which codes denote input overflow.
func (e *HTTPError) ContextErrorCode() string   { return e.Code }
func (e *FailedError) ContextErrorCode() string { return e.Code }
