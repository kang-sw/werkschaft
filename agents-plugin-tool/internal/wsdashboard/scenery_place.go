package wsdashboard

import (
	"context"
	_ "embed"
	"encoding/json"
)

const sceneryPlaceRoute = "/api/scenery/place"

// The worker and the offline tool import this same table. It is part of the
// binary, never a caller setting or a file read from a saved place.
//
//go:embed scenery_place_services.json
var placeServicesJSON []byte

type placeService struct {
	Metadata, Template, Credit string
	MinZoom, MaxZoom           int
}

type placeLimits struct {
	Searches, Requests, WireBytes, Parallel            int
	LookRequests, SketchRequests, BatchTiles           int
	BodyBytes, MetadataBytes, TileBytes, ExpandedBytes int
	RequestSeconds, LookSeconds, IdleSeconds           int
	HotBytes, HotEntries, DiskBytes, DiskEntries       int
}

type placeRules struct {
	Version     int
	Map, Height placeService
	Limits      placeLimits
}

var placeTable = func() placeRules {
	var table placeRules
	if err := json.Unmarshal(placeServicesJSON, &table); err != nil {
		panic(err)
	}
	return table
}()

type placePoint struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

type placeView struct {
	Eye       placePoint `json:"eye"`
	Altitude  float64    `json:"altitude"`
	Bearing   float64    `json:"bearing"`
	Pitch     float64    `json:"pitch"`
	HalfAngle float64    `json:"halfAngle"`
	Near      float64    `json:"near"`
	Far       float64    `json:"far"`
	NearRound float64    `json:"nearRound"`
	FarRound  float64    `json:"farRound"`
}

type placeLook struct {
	Generation int64      `json:"generation"`
	Point      placePoint `json:"point"`
	View       *placeView `json:"view,omitempty"`
}

type placeTile struct {
	Service string `json:"service"`
	Z       int    `json:"z"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
}

// Each search pins its first map revision. The metadata request uses a
// separate key, so a known miss cannot stand for missing metadata.
type placeKey struct {
	Tile     placeTile
	Revision string
	Metadata bool
}

// Bytes are immutable, still compressed when Encoding is gzip. The fetcher
// checks the expanded length before retaining them. Times are UTC to milliseconds.
type placeRecord struct {
	Tile      placeTile `json:"tile"`
	Retrieved string    `json:"retrieved"`
	Date      string    `json:"date,omitempty"`
	Missing   bool      `json:"missing,omitempty"`
	Empty     bool      `json:"empty,omitempty"`
	Encoding  string    `json:"encoding,omitempty"`
	Length    int       `json:"length"`
	SHA256    string    `json:"sha256"`
}

type placePayload struct {
	Record   placeRecord
	Bytes    []byte
	Revision string // for metadata only
}

// Return the body bytes charged to the search even on error or cancellation.
type placeFetch func(ctx context.Context, key placeKey, maxWire int) (placePayload, int, error)

type placeEntry struct {
	ID         string     `json:"id"`
	Point      placePoint `json:"point"`
	View       placeView  `json:"view"`
	Completed  string     `json:"completed"`
	Settlement string     `json:"settlement"`
}

// Both batch replies and offline reads carry a little-endian uint32 header
// length, this JSON header, then each recorded body in order. A saved place
// includes both the input look (for a deterministic replay) and the final view.
type placeHeader struct {
	Version int           `json:"version"`
	Records []placeRecord `json:"records"`
	Look    *placeLook    `json:"look,omitempty"`
	Entry   *placeEntry   `json:"entry,omitempty"`
	Credits []string      `json:"credits,omitempty"`
}
