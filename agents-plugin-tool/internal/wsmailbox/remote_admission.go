package wsmailbox

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const remoteAdmissionPrefix = "!remote-admission:"

var remoteAdmissionKey = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)

var childAdmissionKey = regexp.MustCompile(`^child-[0-9a-f]{64}$`)

func remoteAdmissionMarker(key string) (string, error) {
	if !remoteAdmissionKey.MatchString(key) {
		return "", fmt.Errorf("wsmailbox: invalid remote admission key")
	}
	return remoteAdmissionPrefix + key, nil
}

// AdmitRemote atomically enqueues a prepared remote envelope and a recovery
// witness in the existing Type 1 mailbox ring. The caller persists the stable
// key and envelope before this call and owns the hard wake when fresh is true.
// No reply entry, session key, history entry or new serialized field is made.
// The witness queue is unreachable through ParseAddress and survives claims.
func (s Store) AdmitRemote(key, target string, envelope Envelope) (fresh bool, err error) {
	return s.AdmitOnce(key, target, envelope, nil)
}

// AdmitOnce atomically enqueues an envelope with its live hold and the existing
// recovery witness. Replays, including after claim, never enqueue or notify the
// hold again. The caller owns waking on fresh admission and must retain the
// witness until its intent is durably checkpointed, then call FinalizeRemote.
func (s Store) AdmitOnce(key, target string, envelope Envelope, hold QueueHold) (fresh bool, err error) {
	marker, err := remoteAdmissionMarker(key)
	if err != nil {
		return false, err
	}
	if !IsValidReplyID(target) {
		return false, fmt.Errorf("wsmailbox: remote admission target must be a local reply ID")
	}
	err = s.updateReplyQueues("remote-admission", func(tx *Tx, next map[string][]Envelope) error {
		live := tx.in.st.Reply.Queues
		if len(live[marker]) != 0 {
			return nil
		}
		// Force enqueue's append onto private storage even with spare capacity.
		next[target] = slices.Clip(live[target])
		// A Move can protect a prefix even after its live guard is gone.
		// Stage it with the suffix so admission and the witness commit together.
		prefix := migrationPrefix + target
		if len(live[prefix]) != 0 {
			next[prefix] = slices.Clip(live[prefix])
		}
		if err := tx.enqueue(queueSlot{name: target}, &next, envelope, hold); err != nil {
			return err
		}
		if len(live[prefix]) != 0 && len(next[prefix]) == 0 {
			next[prefix] = nil // restorePrefix removed it from the staged map.
		}
		next[marker] = []Envelope{{Content: key}}
		fresh = true
		return nil
	})
	return fresh && err == nil, err
}

// HasAdmission checks for an unfinalized AdmitOnce witness, even after the
// recipient claimed the envelope. It never claims mail or observes queue holds.
func (s Store) HasAdmission(key string) (bool, error) {
	marker, err := remoteAdmissionMarker(key)
	if err != nil {
		return false, err
	}
	var found bool
	err = s.read(func(in *instance) error {
		found = remoteAdmissionWitness(in.st.Reply.Queues[marker], key)
		return nil
	})
	return found, err
}

func remoteAdmissionWitness(queue []Envelope, key string) bool {
	return len(queue) == 1 && queue[0] == (Envelope{Content: key})
}

// ChildAdmissions lists exact child witness keys for startup reconciliation.
// It scans the queue names once, without copying the registry or queue bodies.
func (s Store) ChildAdmissions() ([]string, error) {
	var keys []string
	err := s.read(func(in *instance) error {
		for marker, queue := range in.st.Reply.Queues {
			key, ok := strings.CutPrefix(marker, remoteAdmissionPrefix)
			if ok && childAdmissionKey.MatchString(key) && remoteAdmissionWitness(queue, key) {
				keys = append(keys, key)
			}
		}
		return nil
	})
	return keys, err
}

// FinalizeRemote removes exactly this admission's senderless witness after
// the sidecar commits delivered + receipt. It is idempotent and never wakes.
func (s Store) FinalizeRemote(key string) error {
	return s.FinalizeAdmissions([]string{key})
}

// FinalizeAdmissions retires checkpointed witnesses in one atomic delta.
// Invalid keys reject the batch. Missing and mismatched witnesses are left
// alone. Like admission, cleanup never sends a hard wake.
func (s Store) FinalizeAdmissions(keys []string) error {
	if len(keys) == 0 {
		return s.err
	}
	markers := make([]string, len(keys))
	for i, key := range keys {
		marker, err := remoteAdmissionMarker(key)
		if err != nil {
			return err
		}
		markers[i] = marker
	}
	return s.updateReplyQueues("remote-finalize", func(tx *Tx, next map[string][]Envelope) error {
		for i, marker := range markers {
			if remoteAdmissionWitness(tx.in.st.Reply.Queues[marker], keys[i]) {
				next[marker] = nil
			}
		}
		return nil
	})
}
