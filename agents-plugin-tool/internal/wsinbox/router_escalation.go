package wsinbox

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// SendRouterEscalation publishes one ordinary Lead message under the
// deterministic public name of delivery id (a sidecar card ID). The message is
// one normalized Part carrying text with no flags, so an old reader sees plain
// text. It is committed once through the durable temp+atomic-commit path with
// no hidden staging, journal or recovery hook.
//
// created reports a new durable publication. An already-present name (the
// escalation is queued or was published earlier) returns false, false, nil and
// is never replaced. retryable is true only when the failure is proven to have
// written nothing, so the caller may attempt the same id again.
//
// The caller owns exclusion with the Lead drain and the one-shot card CAS, and
// must never resend after success: once Lead drains the entry the name is
// free again and a repeat call would publish a second copy. Normalization
// trims text's outer whitespace; interior whitespace is kept verbatim.
func SendRouterEscalation(dir, id, text string, now time.Time) (created bool, retryable bool, err error) {
	name, ok := routerForwardName(id)
	if !ok {
		return false, false, fmt.Errorf("%w: invalid router escalation ID", ErrInvalid)
	}
	entry, err := Normalize(Entry{SentAt: now.UnixMilli(), Parts: []string{text}})
	if err != nil {
		return false, false, err
	}
	unlock := lockRouterForward(id)
	defer unlock()
	path := filepath.Join(dir, name)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode().IsRegular() {
			return false, false, nil
		}
		return false, false, fmt.Errorf("router escalation %s: existing path is not a regular file", name)
	} else if !absent(err) {
		return false, false, err
	}
	err = prepareInboxDir(dir, true)
	if err == nil {
		// hidden=true selects the durable commit; the name itself is public.
		_, err = storeRecord(dir, Record{Name: name, Entry: entry}, true, nil)
		InvalidateNames(dir)
	}
	if err != nil {
		// Under the id lock, an absent public name after a failure proves
		// nothing was committed. Anything else is ambiguous: do not retry.
		_, statErr := os.Lstat(path)
		return false, absent(statErr), err
	}
	return true, false, nil
}

// absent reports that a Lstat error proves the name does not exist; a parent
// that is not a directory cannot contain it either.
func absent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
