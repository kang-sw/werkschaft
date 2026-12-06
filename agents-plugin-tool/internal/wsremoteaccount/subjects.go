package wsremoteaccount

import (
	"sort"
	"strings"
)

// Subject summarizes all certificates for one Ed25519 key. Certs are in log
// order, LatestSeq is the latest certificate sequence (including invalid ones).
// Metadata comes from the latest valid certificate, or the latest certificate
// when inactive. Inactive subjects retain their token hash for re-certification;
// revoked subjects expose an empty token hash. Only Active authorizes use.
type Subject struct {
	Kind       string   `json:"kind"`
	SubjectID  string   `json:"subject_id"`
	Label      string   `json:"label"`
	X25519Pub  string   `json:"x25519_pub"`
	Ed25519Pub string   `json:"ed25519_pub"`
	TokenHash  string   `json:"token_hash"`
	Approver   bool     `json:"approver"`
	Active     bool     `json:"active"`
	Revoked    bool     `json:"revoked"`
	Certs      []string `json:"certs"`
	LatestSeq  uint64   `json:"latest_seq"`
}

func (s Subject) clone() Subject { s.Certs = append([]string(nil), s.Certs...); return s }

type revBounds struct{ first, since uint64 }
type evaluation struct {
	certs    map[string]Entry
	chain    map[string]bool
	rev      map[string]revBounds
	subjects map[string]Subject
}

func (e *evaluation) revoked(key string) bool { _, ok := e.rev[key]; return ok }
func (e *evaluation) issuerOK(issuer string, seq uint64, rootRef string) bool {
	if strings.HasPrefix(issuer, "root:") {
		return issuer == rootRef
	}
	id := strings.TrimPrefix(issuer, "cert:")
	c, ok := e.certs[id]
	if !ok || c.Seq >= seq || !c.Cert.Approver || !e.chain[id] {
		return false
	}
	if rev, ok := e.rev[c.Cert.Ed25519Pub]; ok {
		return seq < rev.first && seq <= rev.since
	}
	return true
}
func (r *Roster) evaluate() *evaluation {
	ev := &evaluation{certs: map[string]Entry{}, chain: map[string]bool{}, rev: map[string]revBounds{}, subjects: map[string]Subject{}}
	// Accepted revocations stay permanent even if their signer is later revoked.
	for _, e := range r.entries {
		if e.Revocation == nil {
			continue
		}
		v := e.Revocation
		b, ok := ev.rev[v.SubjectEd25519Pub]
		if !ok {
			b = revBounds{first: e.Seq, since: maxInteger}
		}
		if e.Seq < b.first {
			b.first = e.Seq
		}
		if v.Mode == "compromised" && v.SinceLogSeq < b.since {
			b.since = v.SinceLogSeq
		}
		ev.rev[v.SubjectEd25519Pub] = b
	}
	// Issuers always precede children. This topological pass memoizes chain_ok
	// once per certificate; it never substitutes a newer cert for an issuer ID.
	validLatest := map[string]uint64{}
	for _, entry := range r.entries {
		if entry.Cert == nil {
			continue
		}
		c := entry.Cert
		id, _ := RecordID(entry.Record)
		chain := ev.issuerOK(c.Issuer, entry.Seq, r.rootRef)
		ev.chain[id] = chain
		ev.certs[id] = entry
		s := ev.subjects[c.Ed25519Pub]
		s.Certs = append(s.Certs, id)
		s.LatestSeq = entry.Seq
		valid := chain && !ev.revoked(c.Ed25519Pub)
		if valid || validLatest[c.Ed25519Pub] == 0 {
			s.Kind = c.Kind
			s.SubjectID = c.SubjectID
			s.Label = c.Label
			s.X25519Pub = c.X25519Pub
			s.Ed25519Pub = c.Ed25519Pub
			s.TokenHash = c.TokenHash
		}
		if valid {
			s.Active = true
			s.Approver = s.Approver || c.Approver
			validLatest[c.Ed25519Pub] = entry.Seq
		}
		s.Revoked = ev.revoked(c.Ed25519Pub)
		if s.Revoked {
			s.TokenHash = ""
		}
		ev.subjects[c.Ed25519Pub] = s
	}
	return ev
}

// Subjects returns copies sorted by Ed25519 public-key wire encoding.
func (r *Roster) Subjects() []Subject {
	ev := r.eval()
	result := make([]Subject, 0, len(ev.subjects))
	for _, s := range ev.subjects {
		result = append(result, s.clone())
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Ed25519Pub < result[j].Ed25519Pub })
	return result
}
func (r *Roster) Subject(edPub string) (Subject, bool) {
	s, ok := r.eval().subjects[edPub]
	return s.clone(), ok
}

// HostByID prefers an unrevoked owner when a retired host ID has been reused;
// otherwise it returns the most recently certified owner, including inactive.
func (r *Roster) HostByID(hostID string) (Subject, bool) {
	var found Subject
	ok := false
	for _, s := range r.eval().subjects {
		if s.Kind != "host" || s.SubjectID != hostID {
			continue
		}
		if !ok || (found.Revoked && !s.Revoked) || (found.Revoked == s.Revoked && s.LatestSeq > found.LatestSeq) {
			found = s
			ok = true
		}
	}
	return found.clone(), ok
}

// Affected previews currently active subjects that would become inactive from
// this revocation. It does not append, sign or mutate a log. Invalid modes,
// unknown keys or a future sinceLogSeq return an empty result.
func (r *Roster) Affected(key, mode string, sinceLogSeq uint64) []Subject {
	v := &Revocation{AccountID: r.accountID, SubjectEd25519Pub: key, Mode: mode, SinceLogSeq: sinceLogSeq, SinceHash: r.hashAt(sinceLogSeq), Issuer: r.rootRef}
	rec := Record{Revocation: v}
	if _, err := Canonical(rec); err != nil {
		return nil
	}
	if _, ok := r.Subject(key); !ok || sinceLogSeq > r.Head().Seq {
		return nil
	}
	before := r.Subjects()
	next := *r
	next.entries = append(append([]Entry(nil), r.entries...), Entry{Seq: r.Head().Seq + 1, SignedRecord: SignedRecord{Record: rec}})
	next.evaluation = nil
	result := make([]Subject, 0)
	for _, s := range before {
		after, _ := next.Subject(s.Ed25519Pub)
		if s.Active && !after.Active {
			result = append(result, s)
		}
	}
	return result
}

// SubjectChange carries copied before/after evaluations. Nil denotes absence.
type SubjectChange struct {
	Before *Subject
	After  *Subject
}

// ActiveDiff reports subjects whose presence, active/revoked, token or approver
// state changed, sorted by Ed25519 key. Inactive hosts are included so the relay
// can close sockets and drop slots as well as stop token authorization.
func ActiveDiff(before, after []Subject) []SubjectChange {
	b := map[string]Subject{}
	a := map[string]Subject{}
	keys := map[string]bool{}
	for _, s := range before {
		b[s.Ed25519Pub] = s
		keys[s.Ed25519Pub] = true
	}
	for _, s := range after {
		a[s.Ed25519Pub] = s
		keys[s.Ed25519Pub] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	result := make([]SubjectChange, 0)
	for _, k := range sorted {
		old, hasOld := b[k]
		now, hasNow := a[k]
		if hasOld && hasNow && old.Active == now.Active && old.Revoked == now.Revoked && old.TokenHash == now.TokenHash && old.Approver == now.Approver {
			continue
		}
		change := SubjectChange{}
		if hasOld {
			s := old.clone()
			change.Before = &s
		}
		if hasNow {
			s := now.clone()
			change.After = &s
		}
		result = append(result, change)
	}
	return result
}
