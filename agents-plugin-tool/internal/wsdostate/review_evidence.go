package wsdostate

// ReviewReceipt identifies one authenticated review of a ticket on a branch.
// Repeating the same (stem, branch, head, reviewer) replaces its verdict.
type ReviewReceipt struct {
	TicketStem       string
	Branch           string
	ReviewedHead     string
	ReviewerReplyID  string
	ReviewerPlaybook string
	ReviewerTier     string
	Authority        string
	ReviewedBase     string
	Verdict          string
	FindingsPath     string
	CreatedAt        string
}

// ReviewGateOverride records a single lead decision. It is never close evidence.
type ReviewGateOverride struct {
	TicketStem   string
	Branch       string
	Head         string
	ActorReplyID string
	ActorScope   string
	Reason       string
	CreatedAt    string
}
