package wsdashboard

// A different canonical image cannot be assigned a version without executing
// it. Pending starter ownership is therefore the arbitration signal: restoring
// is safe only after that owner releases the handoff.
func holderLaunchDecision(current, own string, starterFree func() (bool, error)) (restore, deferLaunch bool, err error) {
	if current == own && own != "" {
		return false, false, nil
	}
	free, err := starterFree()
	return free, !free, err
}
