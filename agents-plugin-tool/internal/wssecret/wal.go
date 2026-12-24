package wssecret

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
)

// The SQLite database header and WAL layout, as documented in
// https://www.sqlite.org/fileformat2.html ("The Database Header" and "The
// Write-Ahead Log"). Only these documented fields are read; no driver is
// loaded, so the probe works while another process owns the database.
const (
	sqliteHeaderSize        = 100
	sqliteUserVersionOffset = 60

	walHeaderSize      = 32
	walFrameHeaderSize = 24
	// walMagic's low bit selects the checksum word order: 0 little-endian,
	// 1 big-endian. Every stored header field is big-endian either way.
	walMagic         = 0x377f0682
	walFormatVersion = 3007000
	walMinPageSize   = 512
	walMaxPageSize   = 65536
)

var sqliteMagic = []byte("SQLite format 3\x00")

// errUnparseable marks a file whose layout does not follow the documented
// format. The registry treats it as possibly sealed (fail closed).
var errUnparseable = errors.New("unparseable")

func unparseable(reason string) error {
	return fmt.Errorf("%w: %s", errUnparseable, reason)
}

// openRegular opens path for reading, refusing anything but a regular file so
// a planted FIFO or device cannot block or feed the probe. A missing file
// returns (nil, nil).
func openRegular(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, unparseable("not a regular file")
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return f, err
}

// mainUserVersion reads user_version from the database header of the main
// file at path. present is false for a missing or 0-byte file, which holds no
// database yet.
func mainUserVersion(path string) (version uint32, present bool, err error) {
	f, err := openRegular(path)
	if err != nil || f == nil {
		return 0, false, err
	}
	defer f.Close()
	version, present, err = readMainUserVersion(f)
	return version, present, err
}

func readMainUserVersion(r io.Reader) (uint32, bool, error) {
	var hdr [sqliteHeaderSize]byte
	n, err := io.ReadFull(r, hdr[:])
	switch {
	case n == 0 && errors.Is(err, io.EOF):
		return 0, false, nil
	case errors.Is(err, io.ErrUnexpectedEOF):
		return 0, false, unparseable("truncated database header")
	case err != nil:
		return 0, false, err
	}
	if !bytes.Equal(hdr[:len(sqliteMagic)], sqliteMagic) {
		return 0, false, unparseable("not a SQLite database header")
	}
	return binary.BigEndian.Uint32(hdr[sqliteUserVersionOffset:]), true, nil
}

// walUserVersion reports user_version from the newest committed page-1 frame
// of the WAL at path. found is false when the WAL is missing, empty, or holds
// no committed page-1 frame; the main file header is then authoritative.
func walUserVersion(path string) (version uint32, found bool, err error) {
	f, err := openRegular(path)
	if err != nil || f == nil {
		return 0, false, err
	}
	defer f.Close()
	version, found, err = readWALUserVersion(f)
	return version, found, err
}

// readWALUserVersion streams the WAL once with one page-sized buffer, the way
// SQLite's own recovery validates it:
//   - a valid frame carries the header's salts, a nonzero page number, and the
//     cumulative checksum over every earlier frame; the first invalid or
//     partial frame ends the log, so a stale tail left beyond a WAL restart
//     (older salts) is ignored;
//   - only frames at or before the last commit frame (nonzero database size)
//     count, so an unfinished transaction is ignored.
//
// A malformed WAL header is reported as errUnparseable rather than ignored as
// SQLite would, because the caller must fail closed on it.
func readWALUserVersion(r io.Reader) (uint32, bool, error) {
	br := bufio.NewReaderSize(r, walMaxPageSize+walFrameHeaderSize)
	var hdr [walHeaderSize]byte
	n, err := io.ReadFull(br, hdr[:])
	switch {
	case n == 0 && errors.Is(err, io.EOF):
		return 0, false, nil
	case errors.Is(err, io.ErrUnexpectedEOF):
		return 0, false, unparseable("truncated WAL header")
	case err != nil:
		return 0, false, err
	}
	magic := binary.BigEndian.Uint32(hdr[0:])
	if magic&^1 != walMagic {
		return 0, false, unparseable("bad WAL magic")
	}
	var order binary.ByteOrder = binary.LittleEndian
	if magic&1 == 1 {
		order = binary.BigEndian
	}
	if binary.BigEndian.Uint32(hdr[4:]) != walFormatVersion {
		return 0, false, unparseable("unsupported WAL format version")
	}
	pageSize := binary.BigEndian.Uint32(hdr[8:])
	if pageSize < walMinPageSize || pageSize > walMaxPageSize || pageSize&(pageSize-1) != 0 {
		return 0, false, unparseable("invalid WAL page size")
	}
	s0, s1 := walChecksum(order, hdr[:24], 0, 0)
	if s0 != binary.BigEndian.Uint32(hdr[24:]) || s1 != binary.BigEndian.Uint32(hdr[28:]) {
		return 0, false, unparseable("WAL header checksum mismatch")
	}
	salts := hdr[16:24]

	frame := make([]byte, walFrameHeaderSize+int(pageSize))
	var (
		committed, pending       uint32
		haveCommitted, havePage1 bool
		committedBad, pendingBad bool
	)
	for {
		if _, err := io.ReadFull(br, frame); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break // end of log or a torn final frame
			}
			return 0, false, err
		}
		if !bytes.Equal(frame[8:16], salts) {
			break // stale frame from before a WAL restart
		}
		pgno := binary.BigEndian.Uint32(frame[0:])
		if pgno == 0 {
			break
		}
		c0, c1 := walChecksum(order, frame[:8], s0, s1)
		c0, c1 = walChecksum(order, frame[walFrameHeaderSize:], c0, c1)
		if c0 != binary.BigEndian.Uint32(frame[16:]) || c1 != binary.BigEndian.Uint32(frame[20:]) {
			break
		}
		s0, s1 = c0, c1
		if pgno == 1 {
			page := frame[walFrameHeaderSize:]
			pendingBad = !bytes.Equal(page[:len(sqliteMagic)], sqliteMagic)
			pending = binary.BigEndian.Uint32(page[sqliteUserVersionOffset:])
			havePage1 = true
		}
		if binary.BigEndian.Uint32(frame[4:]) != 0 && havePage1 {
			committed, committedBad, haveCommitted = pending, pendingBad, true
			havePage1 = false
		}
	}
	if committedBad {
		return 0, false, unparseable("committed WAL page 1 lacks the database header")
	}
	return committed, haveCommitted, nil
}

// walChecksum continues the WAL's cumulative checksum over data, whose length
// is a multiple of 8, reading 32-bit words in order.
func walChecksum(order binary.ByteOrder, data []byte, s0, s1 uint32) (uint32, uint32) {
	for i := 0; i+8 <= len(data); i += 8 {
		s0 += order.Uint32(data[i:]) + s1
		s1 += order.Uint32(data[i+4:]) + s0
	}
	return s0, s1
}
