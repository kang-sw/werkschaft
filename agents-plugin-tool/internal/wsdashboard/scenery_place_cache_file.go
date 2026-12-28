package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"time"
)

// A saved place is the frame that placeHeader describes, followed by the
// SHA-256 of its length field and header. The bodies have theirs in the header.
const (
	placePrefixBytes = 4
	placeHeaderBytes = 64 << 10
)

var errPlaceDamaged = errors.New("the saved data is damaged")

var placeHashForm = regexp.MustCompile(`^[0-9a-f]{64}$`)

// encodePlaceHeader returns the length field and the header of a frame.
func encodePlaceHeader(header placeHeader) ([]byte, error) {
	data, err := json.Marshal(header)
	if err != nil {
		return nil, err
	}
	if len(data) > placeHeaderBytes {
		return nil, fmt.Errorf("the place header is larger than %d bytes", placeHeaderBytes)
	}
	return append(binary.LittleEndian.AppendUint32(nil, uint32(len(data))), data...), nil
}

func placeFileSize(frame int, records []placeRecord) int64 {
	size := int64(frame) + sha256.Size
	for _, record := range records {
		size += int64(record.Length)
	}
	return size
}

func placeMicrodegrees(degrees float64) int64 { return int64(math.Round(degrees * 1e6)) }

// placeSameness identifies what a place holds, whenever and by whichever move
// of a search it was completed.
func placeSameness(header placeHeader) [sha256.Size]byte {
	entry, look := *header.Entry, *header.Look
	entry.Completed, look.Generation = "", 0
	header.Entry, header.Look = &entry, &look
	data, _ := json.Marshal(header) // a checked header always encodes
	return sha256.Sum256(data)
}

func writePlaceFile(ctx context.Context, file *os.File, frame []byte, records []placeRecord, read func(i int) ([]byte, error)) error {
	if _, err := file.Write(frame); err != nil {
		return err
	}
	for i, record := range records {
		if err := ctx.Err(); err != nil {
			return err
		}
		if record.Length == 0 {
			continue
		}
		body, err := read(i)
		if err != nil {
			return err
		}
		if !record.matches(body) {
			return fmt.Errorf("%w: input %d differs from its record", errPlaceDamaged, i)
		}
		if _, err := file.Write(body); err != nil {
			return err
		}
	}
	sum := sha256.Sum256(frame)
	if _, err := file.Write(sum[:]); err != nil {
		return err
	}
	// The rename must not reach the disk before the bytes: it replaces a good
	// place of the same eye.
	return file.Sync()
}

// openPlace opens a saved place and checks its header and length, but not its
// bodies. It also returns where they start.
func (d *placeDisk) openPlace(id string) (*os.File, placeHeader, int64, error) {
	file, size, err := d.openFile(placeFileName(id, "place"))
	if err != nil {
		return nil, placeHeader{}, 0, err
	}
	header, start, err := readPlaceHeader(file, size)
	if err == nil && header.Entry.ID != id {
		err = fmt.Errorf("%w: it belongs to another eye", errPlaceDamaged)
	}
	if err != nil {
		file.Close()
		return nil, placeHeader{}, 0, err
	}
	return file, header, start, nil
}

// openFile opens a regular file of the cache for reading, and never a link.
func (d *placeDisk) openFile(name string) (*os.File, int64, error) {
	opened, err := openCompanionPackEntry(d.dir, name, false)
	if err != nil {
		return nil, 0, err
	}
	file := opened.(*os.File)
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%w: it is no regular file", errPlaceDamaged)
	}
	if err != nil {
		file.Close()
		return nil, 0, err
	}
	return file, info.Size(), nil
}

func readPlaceHeader(file io.ReaderAt, size int64) (header placeHeader, start int64, err error) {
	defer func() {
		if err != nil && !errors.Is(err, errPlaceDamaged) {
			err = fmt.Errorf("%w: %w", errPlaceDamaged, err)
		}
	}()
	var prefix [placePrefixBytes]byte
	if _, err := file.ReadAt(prefix[:], 0); err != nil {
		return header, 0, err
	}
	length := binary.LittleEndian.Uint32(prefix[:])
	start = placePrefixBytes + int64(length)
	if length > placeHeaderBytes || start+sha256.Size > size {
		return header, 0, errPlaceDamaged
	}
	frame := make([]byte, start+sha256.Size)
	if _, err := file.ReadAt(frame[:start], 0); err != nil {
		return header, 0, err
	}
	if _, err := file.ReadAt(frame[start:], size-sha256.Size); err != nil && err != io.EOF {
		return header, 0, err
	}
	if sha256.Sum256(frame[:start]) != [sha256.Size]byte(frame[start:]) {
		return header, 0, errPlaceDamaged
	}
	if err := json.Unmarshal(frame[placePrefixBytes:start], &header); err != nil {
		return header, 0, err
	}
	if err := checkPlaceHeader(header); err != nil {
		return header, 0, err
	}
	if placeFileSize(int(start), header.Records) != size {
		return header, 0, fmt.Errorf("%w: its length is wrong", errPlaceDamaged)
	}
	return header, start, nil
}

// checkPlaceBodies compares each body with its record, and returns where the
// last one ends.
func checkPlaceBodies(file io.ReaderAt, records []placeRecord, at int64) (int64, error) {
	buffer := make([]byte, 64<<10)
	for i, record := range records {
		sum := sha256.New()
		if _, err := io.CopyBuffer(sum, io.NewSectionReader(file, at, int64(record.Length)), buffer); err != nil {
			return 0, fmt.Errorf("%w: %w", errPlaceDamaged, err)
		}
		if hex.EncodeToString(sum.Sum(nil)) != record.SHA256 {
			return 0, fmt.Errorf("%w: input %d differs from its record", errPlaceDamaged, i)
		}
		at += int64(record.Length)
	}
	return at, nil
}

func (r placeRecord) matches(body []byte) bool {
	sum := sha256.Sum256(body)
	return len(body) == r.Length && hex.EncodeToString(sum[:]) == r.SHA256
}

// valid reports whether the fetcher could have made the record. A tile the
// service does not have, an empty tile and a tile with content stay apart.
func (r placeRecord) valid() bool {
	if !validPlaceTile(r.Tile) || !validPlaceTime(placeTimeLayout, r.Retrieved) ||
		r.Date != "" && !validPlaceTime(time.DateOnly, r.Date) ||
		r.Encoding != "" && r.Encoding != "gzip" || !placeHashForm.MatchString(r.SHA256) {
		return false
	}
	switch {
	case r.Missing:
		return !r.Empty && r.Encoding == "" && r.matches(nil)
	case r.Empty:
		return r.Tile.Service == placeMapService && r.Encoding == "gzip" && r.Length == placeEmptyLength
	}
	return r.Length > 0 && r.Length <= placeTable.Limits.TileBytes
}

func validPlaceTime(layout, value string) bool {
	at, err := time.Parse(layout, value)
	return err == nil && at.Format(layout) == value
}

// checkPlaceHeader accepts only the header of a complete place. Numbers that
// are not finite fail to encode.
func checkPlaceHeader(header placeHeader) error {
	entry, look := header.Entry, header.Look
	switch {
	case header.Version != placeTable.Version:
		return errors.New("the place has an unknown version")
	case entry == nil || look == nil || len(header.Records) == 0:
		return errors.New("the place is incomplete")
	case len(header.Credits) != 2 || header.Credits[0] == "" || header.Credits[1] == "":
		return errors.New("the place lacks its credits")
	case !validPlacePoint(look.Point) || !validPlacePoint(entry.Point) || !validPlaceView(entry.View) ||
		look.View != nil && !validPlaceView(*look.View):
		return errors.New("the place has an invalid point or view")
	case entry.ID != placeID(entry.View.Eye):
		return errors.New("the place has the ID of another eye")
	case !validPlaceTime(placeTimeLayout, entry.Completed):
		return errors.New("the place has an invalid completion time")
	case entry.Settlement != "present" && entry.Settlement != "unknown":
		return errors.New("the place has an unknown settlement mark")
	}
	seen := make(map[placeTile]bool, len(header.Records))
	for i, record := range header.Records {
		if !record.valid() || seen[record.Tile] {
			return fmt.Errorf("the place has an invalid record %d", i)
		}
		seen[record.Tile] = true
	}
	return nil
}

func validPlacePoint(point placePoint) bool {
	return math.Abs(point.Lat) <= 90 && math.Abs(point.Lon) <= 360
}

func validPlaceView(view placeView) bool {
	return validPlacePoint(view.Eye) && view.HalfAngle >= 0 && view.HalfAngle <= 180 &&
		view.Near >= 0 && view.Far >= 0 && view.NearRound >= 0 && view.FarRound >= 0
}
