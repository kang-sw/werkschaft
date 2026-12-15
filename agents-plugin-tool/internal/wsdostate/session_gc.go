package wsdostate

// LocalSessionAge is one local scope from a bounded maintenance page.
// Use the newest row for eligibility and recheck it in the delete transaction.
type LocalSessionAge struct {
	Key       string
	UpdatedMS int64
}
