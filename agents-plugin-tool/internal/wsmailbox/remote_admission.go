package wsmailbox

import (
	"fmt"
	"regexp"
)

const remoteAdmissionPrefix = "!remote-admission:"

var remoteAdmissionKey = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)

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
	err = s.Update("remote-admission", func(tx *Tx) error {
		reply := tx.Reply()
		if len(reply.Queues[marker]) != 0 {
			return nil
		}
		if err := tx.Enqueue("", target, envelope, hold); err != nil {
			return err
		}
		reply.Queues[marker] = []Envelope{{Content: key}}
		fresh = true
		return nil
	})
	// Update has unlocked, and an unsuccessful transaction did not enqueue.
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
		witness := in.st.Reply.Queues[marker]
		found = len(witness) == 1 && witness[0] == (Envelope{Content: key})
		return nil
	})
	return found, err
}

// FinalizeRemote removes exactly this admission's senderless witness after
// the sidecar commits delivered + receipt. It is idempotent and never wakes.
func (s Store) FinalizeRemote(key string) error {
	marker, err := remoteAdmissionMarker(key)
	if err != nil {
		return err
	}
	return s.Update("remote-finalize", func(tx *Tx) error {
		reply := tx.Reply()
		witness := reply.Queues[marker]
		if len(witness) == 1 && witness[0] == (Envelope{Content: key}) {
			delete(reply.Queues, marker)
		}
		return nil
	})
}
