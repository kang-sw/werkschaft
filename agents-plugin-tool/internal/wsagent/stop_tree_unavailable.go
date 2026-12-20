package wsagent

import (
	"encoding/json"
	"errors"
)

// errTreeExecOriginUnknown reports a tree stop over a daemon whose
// hosted exec jobs did not open (BindExecJobs(nil) after
// ExpectExecJobs): a predecessor's exec holder for the owner may still
// run, but its holder session records only kind and owner — never
// whether the job was agent- or user-origin — so tree stop must not
// stop it (that could kill user-origin work) and must not claim the
// owner's jobs stopped.
var errTreeExecOriginUnknown = errors.New("hosted exec jobs did not open, and an exec holder whose origin (agent or user) cannot be classified is still running, so it was not stopped")

// degradedTreeExecUnknown reads the holder snapshot once for a tree
// stop and counts, per owner in ids, the exec holders a predecessor
// left running when this daemon's hosted exec jobs did not open.
// It is the tree-stop counterpart of stopExecHolders' scan guards,
// without stopping anything: a holder session names kind and owner
// only, so a matched holder's origin is unknown here.
//
// The three nil-source shapes stay distinct:
//   - a runner that never expected hosted jobs (!deferred) has no
//     source because there are none to restore: no scan, no holders.
//   - a healthy bound source (execJobs() != nil) classifies origins
//     itself through the agent fence: no scan.
//   - only the degraded bound-nil case (deferred, bound, no source)
//     scans, exactly once per call, and callers invoke it once per
//     operation after fence/settle — never on a projection path.
//
// A degraded runner with no holder manager has no holders to name.
// A scan that has not run yet, or whose listing is incomplete, fails
// closed with errExecUnscanned: an unlisted holder of an owner in ids
// may still run, so neither a 409 judgement nor per-owner failures
// could be honest.
func (r *Runner) degradedTreeExecUnknown(ids []string) (map[string]int, error) {
	if r == nil || !r.exec.deferred.Load() || r.execJobs() != nil {
		return nil, nil
	}
	if !r.exec.bound.Load() {
		return nil, errExecUnscanned
	}
	if r.opts.Holders == nil {
		return nil, nil
	}
	select {
	case <-r.scanned:
	default:
		return nil, errExecUnscanned
	}
	listing := r.opts.Holders.List()
	if listing.Incomplete {
		return nil, errExecUnscanned
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	unknown := map[string]int{}
	for _, info := range listing.Holders {
		var s execHolderSession
		if json.Unmarshal(info.Session, &s) != nil || s.Kind != "exec" || !want[s.Owner] {
			continue
		}
		unknown[s.Owner]++
	}
	return unknown, nil
}
