package wslock

// KnownCapacity keeps legacy declarations numeric-compatible while explicit
// evidence from newer workers can reject synthesized or invalid capacities.
func (d DeclaredLane) KnownCapacity() bool {
	return d.Capacity > 0 && d.Capacity <= MaxLaneSlots &&
		d.BaseCapacity >= 0 && d.BaseCapacity <= d.Capacity &&
		(d.CapacityKnown == nil || *d.CapacityKnown)
}

// DeclaredCapacityKnown reports whether every current declaration is verified.
func DeclaredCapacityKnown(lanes map[string]DeclaredLane) bool {
	if len(lanes) == 0 {
		return false
	}
	for _, d := range lanes {
		if !d.KnownCapacity() {
			return false
		}
	}
	return true
}

// ValidatedDeclaredLanes annotates the unchanged numeric declaration table using
// the profile already read by the controller, including synthesized defaults.
func (p Profile) ValidatedDeclaredLanes(loadNotice string) map[string]DeclaredLane {
	lanes := p.DeclaredLanes()
	for name, d := range lanes {
		known := loadNotice == "" && p.ValidatedLaneCapacity(name)
		d.CapacityKnown = &known
		lanes[name] = d
	}
	return lanes
}

// CloneDeclaredLanes gives a caller ownership of the map and optional evidence.
func CloneDeclaredLanes(lanes map[string]DeclaredLane) map[string]DeclaredLane {
	if lanes == nil {
		return nil
	}
	result := make(map[string]DeclaredLane, len(lanes))
	for name, d := range lanes {
		if d.CapacityKnown != nil {
			known := *d.CapacityKnown
			d.CapacityKnown = &known
		}
		result[name] = d
	}
	return result
}
