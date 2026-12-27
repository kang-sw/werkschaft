package wsdashboard

// The limits of a view repeat those of the page (check.ts and plan.ts), so that
// a value the page would refuse never causes a request.
const (
	placeMaxGeneration = 1<<53 - 1
	placeMercatorLat   = 85.05112877980659
	placeLowest        = -12_000
	placeHighest       = 100_000
	placeFarthest      = 200_000
)

// validPlaceCommand checks all values of a command that need no search.
func (m *placeManager) validPlaceCommand(cmd placeCommand) bool {
	if cmd.Op != "open" && !placeSearchForm.MatchString(cmd.Search) {
		return false
	}
	switch cmd.Op {
	case "open", "abort", "close":
		return true
	case "look":
		// One request of a sketch goes to the metadata of the map.
		return cmd.Look != nil && validPlaceLook(*cmd.Look) && validPlaceTiles(cmd.Keep, m.limits.SketchRequests-1)
	}
	if !validPlaceGeneration(cmd.Generation) {
		return false
	}
	switch cmd.Op {
	case "batch":
		if cmd.SketchDone {
			return len(cmd.Tiles) == 0
		}
		return len(cmd.Tiles) > 0 && validPlaceTiles(cmd.Tiles, m.limits.BatchTiles)
	case "settle":
		return true
	case "confirm":
		return cmd.View != nil && validPlaceLookView(*cmd.View) && cmd.Version == placeTable.Version &&
			(cmd.Settlement == "present" || cmd.Settlement == "unknown")
	}
	return false
}

func validPlaceGeneration(generation int64) bool {
	return generation >= 1 && generation <= placeMaxGeneration
}

// validPlaceTiles accepts each known tile once.
func validPlaceTiles(tiles []placeTile, most int) bool {
	if len(tiles) > most {
		return false
	}
	seen := make(map[placeTile]bool, len(tiles))
	for _, tile := range tiles {
		if !validPlaceTile(tile) || seen[tile] {
			return false
		}
		seen[tile] = true
	}
	return true
}

// validPlaceLook accepts any point on earth, but an eye only on the map. The
// eye is the point unless a view gives another one.
func validPlaceLook(look placeLook) bool {
	if !validPlaceGeneration(look.Generation) || !placeWithin(look.Point.Lat, -90, 90) || !placeWithin(look.Point.Lon, -180, 180) {
		return false
	}
	if look.View != nil {
		return validPlaceLookView(*look.View)
	}
	return validPlaceEye(look.Point)
}

func validPlaceEye(eye placePoint) bool {
	return placeWithin(eye.Lat, -placeMercatorLat, placeMercatorLat) && placeWithin(eye.Lon, -180, 180)
}

func validPlaceLookView(view placeView) bool {
	return validPlaceEye(view.Eye) &&
		placeWithin(view.Altitude, placeLowest, placeHighest) &&
		placeWithin(view.Bearing, 0, 360) && view.Bearing < 360 &&
		placeWithin(view.Pitch, -90, 90) &&
		placeWithin(view.HalfAngle, 0, 180) && view.HalfAngle > 0 &&
		placeWithin(view.Far, 0, placeFarthest) &&
		placeWithin(view.Near, 0, view.Far) && view.Near > 0 &&
		placeWithin(view.FarRound, 0, view.Far) &&
		placeWithin(view.NearRound, 0, min(view.Near, view.FarRound))
}

// placeWithin is false for a value that is no number.
func placeWithin(value, low, high float64) bool { return value >= low && value <= high }
