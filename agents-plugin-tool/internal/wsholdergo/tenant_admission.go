package wsholdergo

import "strings"

type tenantAdmission struct {
	boot    string
	key     ShardKey
	drained bool
}

func (s *Service) tenantBootLocked(boot string) (*tenantBoot, error) {
	if b := s.tenantBoots[boot]; b != nil {
		return b, nil
	}
	if len(s.tenantBoots) >= maxTenantBoots {
		return nil, refusal("capacity", "tenant boot metadata capacity reached")
	}
	b := &tenantBoot{floors: make(map[tenantSlotKey]uint64)}
	s.tenantBoots[strings.Clone(boot)] = b
	return b, nil
}

func (s *Service) spendTenantCandidateLocked(boot string, incarnation uint64) error {
	b, err := s.tenantBootLocked(boot)
	if err != nil {
		return err
	}
	if incarnation > b.maxSequence {
		delta := incarnation - b.maxSequence
		if delta >= tenantReplayWindow {
			b.spent = [tenantReplayWindow / 64]uint64{}
		} else {
			// Clear reused bitmap positions, with at most window-1 steps.
			// Count steps instead of incrementing incarnation past MaxUint64.
			for i := uint64(1); i <= delta; i++ {
				position := (b.maxSequence + i) % tenantReplayWindow
				b.spent[position/64] &^= uint64(1) << (position % 64)
			}
		}
		b.maxSequence = incarnation
	} else if b.maxSequence-incarnation >= tenantReplayWindow {
		return refusal("id_conflict", "candidate instance id is outside the replay window")
	}
	position := incarnation % tenantReplayWindow
	bit := uint64(1) << (position % 64)
	if b.spent[position/64]&bit != 0 {
		return refusal("id_conflict", "candidate instance id was already spent")
	}
	b.spent[position/64] |= bit
	return nil
}

func tenantDrainMatches(boot string, key ShardKey, o ShardDrainOptions, floor uint64) bool {
	return boot == o.DaemonBootNonce && key.Harness == o.Harness && key.Slot == o.Slot &&
		(o.Profile == nil || key.Profile == *o.Profile) &&
		(o.CredGen == 0 || key.CredGen < floor)
}
