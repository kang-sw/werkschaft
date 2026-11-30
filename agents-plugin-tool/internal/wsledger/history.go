package wsledger

import (
	"context"
	"sort"
)

func (l *Ledger) loadRef(ctx context.Context, st *refState, oid string) error {
	from := ""
	if st.tip != "" && l.git.isAncestor(ctx, st.tip, oid) {
		from = st.tip
	} else {
		*st = refState{owner: st.owner}
	}
	raws, err := l.git.logCommits(ctx, oid, from, 0)
	if err != nil {
		return err
	}
	for _, raw := range raws {
		st.absorb(raw)
	}
	st.tip = oid
	return nil
}

// refCommitList returns every parsed member ref, sorted by owner stream.
func (l *Ledger) refCommitList() []refCommits {
	var out []refCommits
	for _, st := range l.refs {
		out = append(out, refCommits{Owner: st.owner, Commits: st.commits})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Owner < out[j].Owner })
	return out
}
