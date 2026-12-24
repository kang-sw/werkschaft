package wsagent

// supersededHolderHost is optionally implemented by the session holder host
// (holderhub.Hub). HolderSuperseded reports whether holder id sits on a
// superseded Core generation (drain-only, or a binary hash other than the
// expected one) that a conversation should leave at its next safe turn
// boundary. It is an O(1) in-memory lookup and never performs file I/O after
// the first identity resolution. A host without it leaves the superseded-Core
// recycle inert; unknown ids report false.
type supersededHolderHost interface {
	HolderSuperseded(id string) bool
}
