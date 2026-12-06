package wsremoterelay

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// accountDirectory is protected by Server.mu, including request nonce admission.
type accountDirectory struct {
	roster      *account.Roster
	enrollments map[string]PendingEnrollment
	grants      map[HostSlot]SlotGrant
	nonces      map[HostSlot]RequestNonce
}

func (s *Server) loadAccount() error {
	state, err := s.store.Directory()
	if err != nil {
		return err
	}
	a := &accountDirectory{
		enrollments: map[string]PendingEnrollment{}, grants: map[HostSlot]SlotGrant{}, nonces: map[HostSlot]RequestNonce{},
	}
	if state.RootPub != "" {
		pub, err := base64.RawURLEncoding.Strict().DecodeString(state.RootPub)
		if err != nil {
			return err
		}
		a.roster, err = account.NewRoster(pub)
		if err != nil {
			return err
		}
		if err = a.roster.Extend(state.Entries); err != nil {
			return fmt.Errorf("relay directory: %w", err)
		}
	} else if len(state.Entries) > 0 {
		return errors.New("roster without root pin")
	}
	for _, e := range state.Enrollments {
		a.enrollments[e.EnrollmentID] = e
	}
	for _, g := range state.Grants {
		a.grants[HostSlot{g.HostID, g.DeviceID}] = g
	}
	for _, n := range state.Nonces {
		a.nonces[HostSlot{n.DeviceID, n.Nonce}] = n
	}
	s.account = a
	return nil
}
func (a *accountDirectory) claimed() bool { return a.roster != nil }
func (s *Server) commitAccount(d DirectoryChange) error {
	if err := s.store.CommitDirectory(d); err != nil {
		return err
	}
	a := s.account
	for _, e := range d.Enrollments {
		a.enrollments[e.EnrollmentID] = e
	}
	for _, id := range d.DeleteEnrollments {
		delete(a.enrollments, id)
	}
	for _, g := range d.Grants {
		a.grants[HostSlot{g.HostID, g.DeviceID}] = g
	}
	for _, k := range d.DeleteGrants {
		delete(a.grants, k)
	}
	for _, n := range d.Nonces {
		a.nonces[HostSlot{n.DeviceID, n.Nonce}] = n
	}
	for _, k := range d.DeleteNonces {
		delete(a.nonces, k)
	}
	return nil
}
func (s *Server) accountEffects(before, after []account.Subject) DirectoryChange {
	d := DirectoryChange{}
	diff := account.ActiveDiff(before, after)
	for _, change := range diff {
		sub := change.After
		if sub == nil || sub.Active {
			continue
		}
		if sub.Kind == "host" {
			d.RevokeHosts = append(d.RevokeHosts, sub.SubjectID)
		} else {
			pub, _ := base64.RawURLEncoding.DecodeString(sub.Ed25519Pub)
			d.RevokeSlotIDs = append(d.RevokeSlotIDs, account.AccountSlotID(pub))
		}
	}
	for key, g := range s.account.grants {
		for _, change := range diff {
			sub := change.After
			if sub != nil && !sub.Active && ((sub.Kind == "host" && g.HostID == sub.SubjectID) || (sub.Kind == "device" && g.DeviceID == sub.SubjectID)) {
				d.DeleteGrants = append(d.DeleteGrants, key)
				break
			}
		}
	}
	return d
}
func (s *Server) closeAccountSockets(d DirectoryChange) {
	s.closeMeshHosts(d.RevokeHosts)
	for _, host := range d.RevokeHosts {
		if p := s.hosts[host]; p != nil {
			delete(s.hosts, host)
			p.shutdown(4001)
		}
		for key, p := range s.devices {
			if key.host == host {
				s.detach(p)
				p.shutdown(4001)
			}
		}
		for k := range s.buckets {
			if strings.HasPrefix(k, "send/"+host+"/") {
				delete(s.buckets, k)
			}
		}
	}
	for _, id := range d.RevokeSlotIDs {
		for key, p := range s.devices {
			if key.slot == id {
				s.detach(p)
				p.shutdown(4001)
			}
		}
		for k := range s.buckets {
			if strings.Contains(k, "/"+id+"/") {
				delete(s.buckets, k)
			}
		}
	}
	for _, slot := range d.RevokeSlots {
		if p := s.devices[deviceKey{slot.Host, slot.Slot}]; p != nil {
			s.detach(p)
			p.shutdown(4001)
		}
		delete(s.buckets, "send/"+slot.Host+"/"+slot.Slot+"/"+string(ToHost))
		delete(s.buckets, "send/"+slot.Host+"/"+slot.Slot+"/"+string(ToDevice))
	}
}

func accountErrorCode(err error) string {
	var protocol *account.Error
	if errors.As(err, &protocol) {
		return protocol.Code
	}
	return "store_error"
}
