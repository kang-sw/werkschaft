package wsremoteaccount

import "strings"

// LastAppendedSeq reports the newest log entry signed by key, including entries
// whose issuer chain was subsequently invalidated. It is the default compromise
// boundary, not the sequence of the certificate that certified this subject.
func (r *Roster) LastAppendedSeq(key string) uint64 {
	ev := r.eval()
	for i := len(r.entries) - 1; i >= 0; i-- {
		e := r.entries[i]
		issuer := e.issuer()
		if issuer == "root:"+key && issuer == r.rootRef {
			return e.Seq
		}
		if strings.HasPrefix(issuer, "cert:") {
			if cert, ok := ev.certs[strings.TrimPrefix(issuer, "cert:")]; ok && cert.Cert.Ed25519Pub == key {
				return e.Seq
			}
		}
	}
	return 0
}
