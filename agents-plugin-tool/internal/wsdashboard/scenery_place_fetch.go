package wsdashboard

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsnetguard"
)

const (
	placeMapService    = "map"
	placeHeightService = "height"

	placeTimeLayout = "2006-01-02T15:04:05.000Z"

	// placeEmptyLength is the length of an empty map tile: a gzip header, an
	// empty deflate block and the trailer, with nothing optional.
	placeEmptyLength = 20
)

// Failures of the service, as opposed to an ended context or a connection
// error. An ended context is reported as context.Canceled or DeadlineExceeded.
var (
	errPlaceFetchKey      = errors.New("the request names no known tile or map version")
	errPlaceFetchRefused  = errors.New("the service refused the request")
	errPlaceFetchTooLarge = errors.New("the reply is larger than allowed")
	errPlaceFetchBroken   = errors.New("the reply is damaged")
)

var (
	placeRevisionForm = regexp.MustCompile(`^[0-9]{8}_[0-9]{6}_pt$`)
	placeVersionForm  = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.[0-9]+)(?:[-+].*)?$`)
)

type placeFetcher struct {
	client  *http.Client
	agent   string
	timeout time.Duration
	now     func() time.Time
}

// newPlaceFetch returns the only way a place search reaches its services. The
// caller owns request counts, parallel slots and the byte budget of a search.
func newPlaceFetch(version string) placeFetch {
	return newPlaceFetcher(version, placeTransport(nil, wsnetguard.RefuseLocal)).fetch
}

func newPlaceFetcher(version string, transport http.RoundTripper) *placeFetcher {
	return &placeFetcher{
		client: &http.Client{
			Transport: transport,
			// A redirect stays an ordinary reply, and fetch refuses it.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		agent:   placeAgent(version),
		timeout: time.Duration(placeTable.Limits.RequestSeconds) * time.Second,
		now:     time.Now,
	}
}

// placeTransport connects directly, never through a proxy, and refuses local
// addresses after name resolution. HTTP/2 stays off: its receive window takes
// in megabytes that nobody has read, so an aborted reply could not be counted.
func placeTransport(config *tls.Config, refuse func(netip.Addr) bool) *http.Transport {
	transport := companionTransport(config, wsnetguard.Control(refuse))
	transport.ForceAttemptHTTP2 = false
	transport.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	transport.DisableCompression = true
	transport.MaxResponseHeaderBytes = 64 << 10
	transport.MaxIdleConns = placeTable.Limits.Parallel
	transport.MaxIdleConnsPerHost = placeTable.Limits.Parallel
	return transport
}

// placeAgent names the product and its numeric version and nothing else.
func placeAgent(version string) string {
	if parts := placeVersionForm.FindStringSubmatch(version); parts != nil {
		return "Werkschaft/" + parts[1]
	}
	return "Werkschaft/0.0.0"
}

// validPlaceTile reports whether the tile is one the service table offers.
func validPlaceTile(t placeTile) bool {
	var service placeService
	switch t.Service {
	case placeMapService:
		service = placeTable.Map
	case placeHeightService:
		service = placeTable.Height
	default:
		return false
	}
	if t.Z < service.MinZoom || t.Z > service.MaxZoom {
		return false
	}
	side := 1 << t.Z
	return t.X >= 0 && t.X < side && t.Y >= 0 && t.Y < side
}

// placeRevisionDate returns the day a map version was made, and false for
// anything that is not a map version.
func placeRevisionDate(revision string) (string, bool) {
	if !placeRevisionForm.MatchString(revision) {
		return "", false
	}
	made, err := time.Parse("20060102_150405", strings.TrimSuffix(revision, "_pt"))
	if err != nil {
		return "", false
	}
	return made.Format(time.DateOnly), true
}

// placeRequest turns a key into its fixed address, the most bytes its reply
// may have and the day of its data, which is empty if unknown.
func placeRequest(key placeKey) (address string, limit int, date string, err error) {
	if key.Metadata {
		if key != (placeKey{Metadata: true}) {
			return "", 0, "", errPlaceFetchKey
		}
		return placeTable.Map.Metadata, placeTable.Limits.MetadataBytes, "", nil
	}
	if !validPlaceTile(key.Tile) {
		return "", 0, "", errPlaceFetchKey
	}
	template := placeTable.Height.Template
	if key.Tile.Service == placeMapService {
		template = placeTable.Map.Template
		var ok bool
		if date, ok = placeRevisionDate(key.Revision); !ok {
			return "", 0, "", errPlaceFetchKey
		}
	} else if key.Revision != "" {
		return "", 0, "", errPlaceFetchKey
	}
	address = strings.NewReplacer("{revision}", key.Revision, "{z}", strconv.Itoa(key.Tile.Z),
		"{x}", strconv.Itoa(key.Tile.X), "{y}", strconv.Itoa(key.Tile.Y)).Replace(template)
	return address, placeTable.Limits.TileBytes, date, nil
}

// fetch is a placeFetch. It sends at most one request and reads at most
// maxWire body bytes. The count it returns holds on every path.
func (f *placeFetcher) fetch(ctx context.Context, key placeKey, maxWire int) (placePayload, int, error) {
	address, limit, date, err := placeRequest(key)
	if err != nil {
		return placePayload{}, 0, err
	}
	if limit = min(limit, maxWire); limit <= 0 {
		return placePayload{}, 0, errPlaceFetchTooLarge
	}
	ctx, cancel := context.WithTimeout(ctx, f.timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return placePayload{}, 0, err
	}
	request.Header.Set("User-Agent", f.agent)
	request.Header.Set("Accept-Encoding", "gzip")
	// An empty body that cannot be rewound sends nothing, but keeps net/http
	// from sending the request again, uncounted, when a reused connection dies.
	request.Body = io.NopCloser(strings.NewReader(""))
	response, err := f.client.Do(request)
	if err != nil {
		return placePayload{}, 0, placeFetchFailure(ctx, err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		// Nothing in this body is kept. Reading a short one frees the connection.
		body, _ := io.ReadAll(io.LimitReader(response.Body, int64(min(limit, placeTable.Limits.MetadataBytes))))
		if ctx.Err() != nil {
			return placePayload{}, len(body), ctx.Err()
		}
		if response.StatusCode != http.StatusNotFound || key.Metadata {
			return placePayload{}, len(body), fmt.Errorf("%w with status %d", errPlaceFetchRefused, response.StatusCode)
		}
		payload := f.payload(key.Tile, date, "", nil)
		payload.Record.Missing = true
		return payload, len(body), nil
	}

	encoding, err := placeEncoding(response.Header)
	if err != nil {
		return placePayload{}, 0, err
	}
	if encoding == "" && response.ContentLength < 0 && len(response.TransferEncoding) == 0 {
		return placePayload{}, 0, fmt.Errorf("%w: it does not say where it ends", errPlaceFetchBroken)
	}
	body, err := readPlaceBody(response, limit)
	if ctx.Err() != nil {
		// A connection closed by the ending context can look like a clean end.
		return placePayload{}, len(body), ctx.Err()
	}
	if err != nil {
		return placePayload{}, len(body), err
	}

	if key.Metadata {
		revision, err := readPlaceRevision(body, encoding)
		return placePayload{Revision: revision}, len(body), err
	}
	expanded := len(body)
	if encoding == "gzip" {
		if expanded, err = expandPlaceBody(io.Discard, body); err != nil {
			return placePayload{}, len(body), err
		}
	}
	empty := expanded == 0
	if empty && (key.Tile.Service != placeMapService || len(body) != placeEmptyLength) {
		return placePayload{}, len(body), fmt.Errorf("%w: it is empty", errPlaceFetchBroken)
	}
	payload := f.payload(key.Tile, date, encoding, body)
	payload.Record.Empty = empty
	return payload, len(body), nil
}

func (f *placeFetcher) payload(tile placeTile, date, encoding string, body []byte) placePayload {
	sum := sha256.Sum256(body)
	return placePayload{Bytes: body, Record: placeRecord{
		Tile: tile, Retrieved: f.now().UTC().Format(placeTimeLayout), Date: date,
		Encoding: encoding, Length: len(body), SHA256: hex.EncodeToString(sum[:]),
	}}
}

func placeEncoding(header http.Header) (string, error) {
	switch value := strings.ToLower(strings.Join(header.Values("Content-Encoding"), ",")); value {
	case "", "identity":
		return "", nil
	case "gzip":
		return value, nil
	}
	return "", fmt.Errorf("%w: unknown content encoding", errPlaceFetchBroken)
}

// readPlaceBody returns the bytes it read also with an error, and never reads
// more than limit.
func readPlaceBody(response *http.Response, limit int) ([]byte, error) {
	if response.ContentLength > int64(limit) {
		return nil, errPlaceFetchTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, int64(limit)))
	if err == nil && len(body) == limit {
		// Asking for no bytes finds out whether the reply ends here. A chunked
		// reply that goes on answers without an end.
		if _, err = response.Body.Read(nil); err == nil {
			return body, errPlaceFetchTooLarge
		} else if err == io.EOF {
			err = nil
		}
	}
	if err != nil {
		return body, fmt.Errorf("%w: it was cut short: %v", errPlaceFetchBroken, err)
	}
	// ReadAll leaves spare room that a cache would hold but not count.
	return bytes.Clone(body), nil
}

// expandPlaceBody writes the content of one whole gzip member, within the
// limit for expanded data, and returns its length.
func expandPlaceBody(to io.Writer, body []byte) (int, error) {
	from := bytes.NewReader(body)
	reader, err := gzip.NewReader(from)
	if err != nil {
		return 0, fmt.Errorf("%w: %v", errPlaceFetchBroken, err)
	}
	reader.Multistream(false)
	limit := int64(placeTable.Limits.ExpandedBytes)
	length, err := io.Copy(to, io.LimitReader(reader, limit+1))
	switch {
	case err != nil:
		return 0, fmt.Errorf("%w: %v", errPlaceFetchBroken, err)
	case length > limit:
		return 0, errPlaceFetchTooLarge
	case from.Len() != 0:
		return 0, fmt.Errorf("%w: data follows its end", errPlaceFetchBroken)
	}
	return int(length), nil
}

// readPlaceRevision takes the map version out of the metadata. The address in
// it must be the known one, so the reply cannot send a request elsewhere.
func readPlaceRevision(body []byte, encoding string) (string, error) {
	if encoding == "gzip" {
		var expanded bytes.Buffer
		if _, err := expandPlaceBody(&expanded, body); err != nil {
			return "", err
		}
		body = expanded.Bytes()
	}
	var metadata struct {
		Tiles []string `json:"tiles"`
	}
	if err := json.Unmarshal(body, &metadata); err != nil {
		return "", fmt.Errorf("%w: the map metadata is not readable", errPlaceFetchBroken)
	}
	if len(metadata.Tiles) == 1 {
		before, after, _ := strings.Cut(placeTable.Map.Template, "{revision}")
		revision, starts := strings.CutPrefix(metadata.Tiles[0], before)
		revision, ends := strings.CutSuffix(revision, after)
		if _, ok := placeRevisionDate(revision); ok && starts && ends {
			return revision, nil
		}
	}
	return "", fmt.Errorf("%w: the map metadata names an unexpected address", errPlaceFetchBroken)
}

// placeFetchFailure explains a request without a reply, and drops the address
// that net/http puts around the error.
func placeFetchFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	return fmt.Errorf("the service could not be reached: %w", err)
}
