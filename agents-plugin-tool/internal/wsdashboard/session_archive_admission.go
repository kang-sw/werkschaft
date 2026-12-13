package wsdashboard

import "time"

const archiveAdmissionCooldown = 24 * time.Hour

// recentAdmission is RAM-only. Archive's final recheck and Promote both hold mu,
// so a writer either prevents the move or is admitted after promotion back hot.
func (a *sessionArchive) recentAdmission(id string) bool {
	at, ok := a.admissions.Load(id)
	return ok && a.now().Sub(at.(time.Time)) < archiveAdmissionCooldown
}

func (a *sessionArchive) pruneAdmissions() {
	now := a.now()
	a.admissions.Range(func(id, value any) bool {
		if now.Sub(value.(time.Time)) >= archiveAdmissionCooldown {
			a.admissions.CompareAndDelete(id, value)
		}
		return true
	})
	a.detachRefused.Range(func(id, value any) bool {
		if !now.Before(value.(time.Time)) {
			a.detachRefused.CompareAndDelete(id, value)
		}
		return true
	})
	a.coldReads.prune(now)
}
