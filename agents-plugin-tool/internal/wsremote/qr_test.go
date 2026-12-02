package wsremote

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math/bits"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestRenderQRSVGPairURI(t *testing.T) {
	values := url.Values{
		"relay": {"wss://ws-remote-relay-9a8b7c6d.enterprise-research.workers.dev"},
		"host":  {"host-018f47b0-8d02-7c3a-aea0-0123456789ab"},
		"pk":    {"l9On8b6eF4QcLkF_CJDYpXtOTWmYF5XjMrR2m2MUVSg"},
		"code":  {"86c94f70843f1d0981d6ba193dd7ee74ac01f52ce5a4c9035d123e45cba79810"},
		"name":  {"서울 연구개발 워크스테이션 · 엔지니어링 데스크 · Windows 11 Enterprise / Lab 42 / Secure remote pairing"},
	}
	uri := "ws-pair://v1?" + values.Encode()
	if len(uri) < 500 {
		t.Fatalf("pairing fixture must exercise long URIs: %d bytes", len(uri))
	}
	svg, err := RenderQRSVG(uri)
	if err != nil {
		t.Fatal(err)
	}
	again, err := RenderQRSVG(uri)
	if err != nil || svg != again {
		t.Fatal("identical input must produce identical SVG bytes")
	}
	matrix := qrTestSVG(t, svg)
	if got := qrTestDecode(t, matrix); got != uri {
		t.Fatalf("decoded pairing URI differs: got %q, want %q", got, uri)
	}
}

func TestRenderQRSVGBytePayloads(t *testing.T) {
	allBytes := make([]byte, 256)
	for i := range allBytes {
		allBytes[i] = byte(i)
	}
	for _, payload := range []string{"", "hello", "0123456789", "서울 🛰", string(allBytes), `<script>alert("x")</script><image href="https://invalid/"/>`} {
		t.Run(fmt.Sprintf("bytes-%d", len(payload)), func(t *testing.T) {
			svg, err := RenderQRSVG(payload)
			if err != nil {
				t.Fatal(err)
			}
			if got := qrTestDecode(t, qrTestSVG(t, svg)); got != payload {
				t.Fatalf("byte payload mismatch: got %x, want %x", got, payload)
			}
		})
	}
}

// These are the standard's byte-mode level-L limits and alignment centers,
// independent of the encoder's capacity formula and alignment calculation.
var qrTestSpecs = []struct {
	limit, blocks, parity int
	align                 []int
}{
	{},
	{17, 1, 7, nil},
	{32, 1, 10, []int{6, 18}},
	{53, 1, 15, []int{6, 22}},
	{78, 1, 20, []int{6, 26}},
	{106, 1, 26, []int{6, 30}},
	{134, 2, 18, []int{6, 34}},
	{154, 2, 20, []int{6, 22, 38}},
	{192, 2, 24, []int{6, 24, 42}},
	{230, 2, 30, []int{6, 26, 46}},
	{271, 4, 18, []int{6, 28, 50}},
	{321, 4, 20, []int{6, 30, 54}},
	{367, 4, 24, []int{6, 32, 58}},
	{425, 4, 26, []int{6, 34, 62}},
	{458, 4, 30, []int{6, 26, 46, 66}},
	{520, 6, 22, []int{6, 26, 48, 70}},
	{586, 6, 24, []int{6, 26, 50, 74}},
	{644, 6, 28, []int{6, 30, 54, 78}},
	{718, 6, 30, []int{6, 30, 56, 82}},
	{792, 7, 28, []int{6, 30, 58, 86}},
	{858, 8, 28, []int{6, 34, 62, 90}},
	{929, 8, 28, []int{6, 28, 50, 72, 94}},
	{1003, 9, 28, []int{6, 26, 50, 74, 98}},
	{1091, 9, 30, []int{6, 30, 54, 78, 102}},
	{1171, 10, 30, []int{6, 28, 54, 80, 106}},
	{1273, 12, 26, []int{6, 32, 58, 84, 110}},
	{1367, 12, 28, []int{6, 30, 58, 86, 114}},
	{1465, 12, 30, []int{6, 34, 62, 90, 118}},
	{1528, 13, 30, []int{6, 26, 50, 74, 98, 122}},
	{1628, 14, 30, []int{6, 30, 54, 78, 102, 126}},
	{1732, 15, 30, []int{6, 26, 52, 78, 104, 130}},
	{1840, 16, 30, []int{6, 30, 56, 82, 108, 134}},
	{1952, 17, 30, []int{6, 34, 60, 86, 112, 138}},
	{2068, 18, 30, []int{6, 30, 58, 86, 114, 142}},
	{2188, 19, 30, []int{6, 34, 62, 90, 118, 146}},
	{2303, 19, 30, []int{6, 30, 54, 78, 102, 126, 150}},
	{2431, 20, 30, []int{6, 24, 50, 76, 102, 128, 154}},
	{2563, 21, 30, []int{6, 28, 54, 80, 106, 132, 158}},
	{2699, 22, 30, []int{6, 32, 58, 84, 110, 136, 162}},
	{2809, 24, 30, []int{6, 26, 54, 82, 110, 138, 166}},
	{2953, 25, 30, []int{6, 30, 58, 86, 114, 142, 170}},
}

func TestRenderQRSVGVersionBoundaries(t *testing.T) {
	for version := 1; version <= 40; version++ {
		for _, length := range []int{qrTestSpecs[version-1].limit + 1, qrTestSpecs[version].limit} {
			t.Run(fmt.Sprintf("v%d-bytes%d", version, length), func(t *testing.T) {
				payload := make([]byte, length)
				for i := range payload {
					payload[i] = byte(i*149 + i/7)
				}
				svg, err := RenderQRSVG(string(payload))
				if err != nil {
					t.Fatal(err)
				}
				matrix := qrTestSVG(t, svg)
				if got := (len(matrix) - 17) / 4; got != version {
					t.Fatalf("version = %d, want smallest fitting version %d", got, version)
				}
				if got := qrTestDecode(t, matrix); got != string(payload) {
					t.Fatal("boundary payload did not round-trip")
				}
			})
		}
	}
}

func TestRenderQRSVGOversize(t *testing.T) {
	for _, payload := range []string{strings.Repeat("x", 2954), strings.Repeat("界", 985)} {
		svg, err := RenderQRSVG(payload)
		if err == nil || svg != "" {
			t.Fatalf("oversized payload: SVG bytes=%d, error=%v", len(svg), err)
		}
		if strings.Contains(err.Error(), payload) {
			t.Fatal("capacity errors must not disclose the pairing payload")
		}
	}
}

// qrTestSVG accepts only this inert SVG vocabulary and rasterizes its paths.
// The decoder below never calls encoder helpers or reads its internal matrix.
func qrTestSVG(t *testing.T, svg string) [][]bool {
	t.Helper()
	decoder := xml.NewDecoder(strings.NewReader(svg))
	var size int
	var path string
	var elements []string
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("invalid SVG XML: %v", err)
		}
		switch token := token.(type) {
		case xml.StartElement:
			if token.Name.Space != "http://www.w3.org/2000/svg" {
				t.Fatalf("SVG namespace = %q", token.Name.Space)
			}
			elements = append(elements, token.Name.Local)
			attributes := make(map[string]string)
			for _, attr := range token.Attr {
				if attr.Name.Space != "" {
					t.Fatalf("unexpected namespaced SVG attribute: %v", attr)
				}
				attributes[attr.Name.Local] = attr.Value
			}
			var expected map[string]string
			switch token.Name.Local {
			case "svg":
				var x, y, height int
				if _, err := fmt.Sscanf(attributes["viewBox"], "%d %d %d %d", &x, &y, &size, &height); err != nil || x != 0 || y != 0 || size != height || size < 29 || size > 185 || (size-25)%4 != 0 {
					t.Fatalf("invalid QR viewBox: %q", attributes["viewBox"])
				}
				expected = map[string]string{"xmlns": "http://www.w3.org/2000/svg", "viewBox": fmt.Sprintf("0 0 %d %d", size, size), "shape-rendering": "crispEdges"}
			case "rect":
				expected = map[string]string{"width": strconv.Itoa(size), "height": strconv.Itoa(size), "fill": "#e7e7e4"}
			case "path":
				path = attributes["d"]
				expected = map[string]string{"fill": "#141518", "d": path}
			default:
				t.Fatalf("unexpected SVG element %q", token.Name.Local)
			}
			if len(expected) != len(attributes) {
				t.Fatalf("unexpected SVG attributes: %v", attributes)
			}
			for name, value := range expected {
				if attributes[name] != value {
					t.Fatalf("SVG %s attribute %s = %q, want %q", token.Name.Local, name, attributes[name], value)
				}
			}
		case xml.CharData:
			if len(bytes.TrimSpace(token)) != 0 {
				t.Fatal("unexpected text in SVG")
			}
		case xml.EndElement:
		default:
			t.Fatalf("unexpected XML token %T", token)
		}
	}
	if strings.Join(elements, ",") != "svg,rect,path" || path == "" {
		t.Fatalf("unexpected SVG structure: %v", elements)
	}
	matrix := make([][]bool, size-8)
	for y := range matrix {
		matrix[y] = make([]bool, size-8)
	}
	commands := regexp.MustCompile(`M([0-9]+) ([0-9]+)h([0-9]+)v1h-([0-9]+)z`)
	matches := commands.FindAllStringSubmatch(path, -1)
	var rebuilt strings.Builder
	for _, match := range matches {
		rebuilt.WriteString(match[0])
		x, _ := strconv.Atoi(match[1])
		y, _ := strconv.Atoi(match[2])
		width, _ := strconv.Atoi(match[3])
		back, _ := strconv.Atoi(match[4])
		if x < 4 || y < 4 || x+width > size-4 || y >= size-4 || width < 1 || back != width {
			t.Fatalf("path invades four-module quiet zone or has invalid geometry: %s", match[0])
		}
		for col := x; col < x+width; col++ {
			if matrix[y-4][col-4] {
				t.Fatal("overlapping SVG modules")
			}
			matrix[y-4][col-4] = true
		}
	}
	if rebuilt.String() != path {
		t.Fatal("unexpected SVG path instruction")
	}
	return matrix
}

func qrTestDecode(t *testing.T, matrix [][]bool) string {
	t.Helper()
	n := len(matrix)
	version := (n - 17) / 4
	spec := qrTestSpecs[version]
	reserved := make([][]bool, n)
	for y := range reserved {
		reserved[y] = make([]bool, n)
	}
	check := func(x, y int, want bool) {
		t.Helper()
		reserved[y][x] = true
		if matrix[y][x] != want {
			t.Fatalf("function module (%d,%d) = %t, want %t", x, y, matrix[y][x], want)
		}
	}
	finder := []string{"1111111", "1000001", "1011101", "1011101", "1011101", "1000001", "1111111"}
	for _, origin := range [][2]int{{0, 0}, {n - 7, 0}, {0, n - 7}} {
		for y := -1; y <= 7; y++ {
			for x := -1; x <= 7; x++ {
				col, row := origin[0]+x, origin[1]+y
				if col >= 0 && col < n && row >= 0 && row < n {
					want := x >= 0 && x < 7 && y >= 0 && y < 7 && finder[y][x] == '1'
					check(col, row, want)
				}
			}
		}
	}
	for i := 8; i < n-8; i++ {
		check(i, 6, i%2 == 0)
		check(6, i, i%2 == 0)
	}
	alignment := []string{"11111", "10001", "10101", "10001", "11111"}
	for _, y := range spec.align {
		for _, x := range spec.align {
			if x == 6 && (y == 6 || y == n-7) || y == 6 && x == n-7 {
				continue
			}
			for row := 0; row < 5; row++ {
				for col := 0; col < 5; col++ {
					check(x+col-2, y+row-2, alignment[row][col] == '1')
				}
			}
		}
	}
	readLocations := func(locations [][2]int) int {
		value := 0
		for _, location := range locations {
			x, y := location[0], location[1]
			reserved[y][x] = true
			value <<= 1
			if matrix[y][x] {
				value++
			}
		}
		return value
	}
	formatLocations := [][2]int{{0, 8}, {1, 8}, {2, 8}, {3, 8}, {4, 8}, {5, 8}, {7, 8}, {8, 8}, {8, 7}, {8, 5}, {8, 4}, {8, 3}, {8, 2}, {8, 1}, {8, 0}}
	var otherFormat [][2]int
	for y := n - 1; y >= n-7; y-- {
		otherFormat = append(otherFormat, [2]int{8, y})
	}
	for x := n - 8; x < n; x++ {
		otherFormat = append(otherFormat, [2]int{x, 8})
	}
	format := readLocations(formatLocations)
	if other := readLocations(otherFormat); other != format {
		t.Fatalf("format copies differ: %04x / %04x", format, other)
	}
	format ^= 0x5412
	if qrTestRemainder(format, 0x537) != 0 || format>>13 != 1 {
		t.Fatalf("invalid level-L BCH format information: %04x", format)
	}
	mask := (format >> 10) & 7
	check(8, n-8, true)
	if version >= 7 {
		var a, b [][2]int
		for y := 5; y >= 0; y-- {
			for x := n - 9; x >= n-11; x-- {
				a = append(a, [2]int{x, y})
				b = append(b, [2]int{y, x})
			}
		}
		v := readLocations(a)
		if v != readLocations(b) || v>>12 != version || qrTestRemainder(v, 0x1f25) != 0 {
			t.Fatalf("invalid version BCH information: %05x", v)
		}
	}
	masks := []func(int, int) bool{
		func(r, c int) bool { return (r+c)%2 == 0 },
		func(r, c int) bool { return r%2 == 0 },
		func(r, c int) bool { return c%3 == 0 },
		func(r, c int) bool { return (r+c)%3 == 0 },
		func(r, c int) bool { return (r/2+c/3)%2 == 0 },
		func(r, c int) bool { return r*c%2+r*c%3 == 0 },
		func(r, c int) bool { return (r*c%2+r*c%3)%2 == 0 },
		func(r, c int) bool { return ((r+c)%2+r*c%3)%2 == 0 },
	}
	var stream []bool
	start, step := n-1, -1
	for col := n - 1; col > 0; col -= 2 {
		if col == 6 {
			col = 5
		}
		for row := start; row >= 0 && row < n; row += step {
			for _, x := range []int{col, col - 1} {
				if !reserved[row][x] {
					stream = append(stream, matrix[row][x] != masks[mask](row, x))
				}
			}
		}
		start = n - 1 - start
		step = -step
	}
	words := make([]byte, len(stream)/8)
	for i, bit := range stream {
		if i >= len(words)*8 {
			if bit {
				t.Fatal("nonzero remainder module")
			}
		} else if bit {
			words[i/8] |= 0x80 >> (i % 8)
		}
	}
	headerBytes := 2
	if version >= 10 {
		headerBytes = 3
	}
	dataCount := spec.limit + headerBytes
	if len(words) != dataCount+spec.blocks*spec.parity {
		t.Fatalf("symbol contains %d codewords, want %d", len(words), dataCount+spec.blocks*spec.parity)
	}
	blocks := make([][]byte, spec.blocks)
	lengths := make([]int, spec.blocks)
	for i := range blocks {
		lengths[i] = dataCount / spec.blocks
		if i >= spec.blocks-dataCount%spec.blocks {
			lengths[i]++
		}
		blocks[i] = make([]byte, lengths[i]+spec.parity)
	}
	offset := 0
	for column := 0; column <= dataCount/spec.blocks; column++ {
		for i := range blocks {
			if column < lengths[i] {
				blocks[i][column] = words[offset]
				offset++
			}
		}
	}
	for column := 0; column < spec.parity; column++ {
		for i := range blocks {
			blocks[i][lengths[i]+column] = words[offset]
			offset++
		}
	}
	var data []byte
	for i, block := range blocks {
		qrTestCheckSyndromes(t, block, spec.parity)
		data = append(data, block[:lengths[i]]...)
	}
	position := 0
	read := func(width int) int {
		t.Helper()
		if position+width > len(data)*8 {
			t.Fatal("truncated byte-mode payload")
		}
		value := 0
		for i := 0; i < width; i++ {
			value = value<<1 | int(data[position/8]>>(7-position%8)&1)
			position++
		}
		return value
	}
	if mode := read(4); mode != 4 {
		t.Fatalf("segment mode = %d, want byte mode", mode)
	}
	countWidth := 8
	if version >= 10 {
		countWidth = 16
	}
	count := read(countWidth)
	payload := make([]byte, count)
	for i := range payload {
		payload[i] = byte(read(8))
	}
	if read(min(4, len(data)*8-position)) != 0 || read((8-position%8)%8) != 0 {
		t.Fatal("nonzero terminator or byte-alignment bits")
	}
	pad := 0
	for position < len(data)*8 {
		want := []int{0xec, 0x11}[pad%2]
		if got := read(8); got != want {
			t.Fatalf("pad byte = %02x, want %02x", got, want)
		}
		pad++
	}
	return string(payload)
}

func qrTestRemainder(value, polynomial int) int {
	for value != 0 && bits.Len(uint(value)) >= bits.Len(uint(polynomial)) {
		value ^= polynomial << (bits.Len(uint(value)) - bits.Len(uint(polynomial)))
	}
	return value
}

// Check every RS root with log/antilog field arithmetic, independently of the
// encoder's polynomial division and shift-and-XOR field multiplication.
func qrTestCheckSyndromes(t *testing.T, block []byte, parity int) {
	t.Helper()
	var exponent [510]byte
	var logarithm [256]int
	value := 1
	for i := 0; i < 255; i++ {
		exponent[i], exponent[i+255] = byte(value), byte(value)
		logarithm[value] = i
		value <<= 1
		if value >= 256 {
			value ^= 0x11d
		}
	}
	for root := 0; root < parity; root++ {
		var syndrome byte
		for _, coefficient := range block {
			if syndrome != 0 {
				syndrome = exponent[logarithm[syndrome]+root]
			}
			syndrome ^= coefficient
		}
		if syndrome != 0 {
			t.Fatalf("invalid Reed–Solomon parity at root %d: syndrome=%02x", root, syndrome)
		}
	}
}
