package wsremote

import (
	"fmt"
	"strings"
)

// RenderQRSVG encodes the exact bytes of data as an ISO/IEC 18004 Model 2 QR
// symbol in byte mode, error correction level L. Versions 1–40 support up to
// 2953 bytes. The SVG includes a four-module quiet zone and no active content.
func RenderQRSVG(data string) (string, error) {
	if len(data) > 2953 {
		return "", fmt.Errorf("QR payload exceeds the 2953-byte capacity")
	}
	version := 1
	countBits := 8
	for ; version <= 40; version++ {
		if version >= 10 {
			countBits = 16
		}
		if 4+countBits+8*len(data) <= qrDataCapacity(version)*8 {
			break
		}
	}
	capacity := qrDataCapacity(version)
	var bits qrBits
	bits.append(4, 4) // Byte mode.
	bits.append(len(data), countBits)
	for i := 0; i < len(data); i++ {
		bits.append(int(data[i]), 8)
	}
	bits.append(0, min(4, capacity*8-len(bits)))
	bits.append(0, (8-len(bits)%8)%8)
	words := make([]byte, len(bits)/8, capacity)
	for i, bit := range bits {
		if bit {
			words[i/8] |= 1 << (7 - i%8)
		}
	}
	for pad := byte(0xec); len(words) < capacity; pad ^= 0xfd {
		words = append(words, pad)
	}

	q := newQRSymbol(version)
	q.place(qrInterleave(words, version))
	var best []bool
	bestScore := int(^uint(0) >> 1)
	original := append([]bool(nil), q.dark...)
	for mask := 0; mask < 8; mask++ {
		copy(q.dark, original)
		q.applyMask(mask)
		q.format(mask)
		if score := q.penalty(); score < bestScore {
			bestScore = score
			best = append(best[:0], q.dark...)
		}
	}

	var svg strings.Builder
	size := q.size + 8
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges"><rect width="%d" height="%d" fill="#e7e7e4"/><path fill="#141518" d="`, size, size, size, size)
	for y := 0; y < q.size; y++ {
		for x := 0; x < q.size; {
			if !best[y*q.size+x] {
				x++
				continue
			}
			start := x
			for x < q.size && best[y*q.size+x] {
				x++
			}
			fmt.Fprintf(&svg, "M%d %dh%dv1h-%dz", start+4, y+4, x-start, x-start)
		}
	}
	svg.WriteString(`"/></svg>`)
	return svg.String(), nil
}

type qrBits []bool

func (b *qrBits) append(value, width int) {
	for i := width - 1; i >= 0; i-- {
		*b = append(*b, value&(1<<i) != 0)
	}
}

// ISO/IEC 18004 level-L block parameters, indexed by symbol version.
var qrParity = [...]int{0, 7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24, 26, 30, 22, 24, 28, 30, 28, 28, 28, 28, 30, 30, 26, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30}
var qrBlocks = [...]int{0, 1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4, 4, 4, 6, 6, 6, 6, 7, 8, 8, 9, 9, 10, 12, 12, 12, 13, 14, 15, 16, 17, 18, 19, 19, 20, 21, 22, 24, 25}

func qrRawModules(version int) int {
	count := (16*version+128)*version + 64
	if version > 1 {
		align := version/7 + 2
		count -= (25*align-10)*align - 55
		if version >= 7 {
			count -= 36
		}
	}
	return count
}

func qrDataCapacity(version int) int {
	return qrRawModules(version)/8 - qrParity[version]*qrBlocks[version]
}

// qrMultiply uses GF(256) with primitive polynomial x^8+x^4+x^3+x^2+1.
func qrMultiply(a, b byte) byte {
	var result byte
	for b != 0 {
		if b&1 != 0 {
			result ^= a
		}
		b >>= 1
		high := a&0x80 != 0
		a <<= 1
		if high {
			a ^= 0x1d
		}
	}
	return result
}

func qrInterleave(data []byte, version int) []byte {
	blockCount, parity := qrBlocks[version], qrParity[version]
	// Build the monic generator as a product of (x + alpha^i), high term first.
	generator := []byte{1}
	root := byte(1)
	for i := 0; i < parity; i++ {
		next := make([]byte, len(generator)+1)
		for j, coefficient := range generator {
			next[j] ^= coefficient
			next[j+1] ^= qrMultiply(coefficient, root)
		}
		generator = next
		root = qrMultiply(root, 2)
	}
	blocks := make([][]byte, blockCount)
	checks := make([][]byte, blockCount)
	short := len(data) / blockCount
	shortCount := blockCount - len(data)%blockCount
	offset := 0
	for i := range blocks {
		n := short
		if i >= shortCount {
			n++
		}
		blocks[i] = data[offset : offset+n]
		offset += n
		division := make([]byte, n+parity)
		copy(division, blocks[i])
		for j := 0; j < n; j++ {
			factor := division[j]
			for k, coefficient := range generator {
				division[j+k] ^= qrMultiply(factor, coefficient)
			}
		}
		checks[i] = division[n:]
	}
	result := make([]byte, 0, qrRawModules(version)/8)
	for i := 0; i <= short; i++ {
		for _, block := range blocks {
			if i < len(block) {
				result = append(result, block[i])
			}
		}
	}
	for i := 0; i < parity; i++ {
		for _, check := range checks {
			result = append(result, check[i])
		}
	}
	return result
}

type qrSymbol struct {
	size     int
	dark     []bool
	function []bool
}

func (q *qrSymbol) set(x, y int, dark bool) {
	q.dark[y*q.size+x] = dark
	q.function[y*q.size+x] = true
}

func newQRSymbol(version int) *qrSymbol {
	n := version*4 + 17
	q := &qrSymbol{n, make([]bool, n*n), make([]bool, n*n)}
	for i := 0; i < n; i++ {
		q.set(6, i, i%2 == 0)
		q.set(i, 6, i%2 == 0)
	}
	for _, corner := range [][2]int{{0, 0}, {n - 7, 0}, {0, n - 7}} {
		for dy := -1; dy <= 7; dy++ {
			for dx := -1; dx <= 7; dx++ {
				x, y := corner[0]+dx, corner[1]+dy
				if x < 0 || y < 0 || x >= n || y >= n {
					continue
				}
				dark := dx >= 0 && dx <= 6 && dy >= 0 && dy <= 6 &&
					(dx == 0 || dx == 6 || dy == 0 || dy == 6 || dx >= 2 && dx <= 4 && dy >= 2 && dy <= 4)
				q.set(x, y, dark)
			}
		}
	}
	if version > 1 {
		count := version/7 + 2
		step := (version*8 + count*3 + 5) / (count*4 - 4) * 2
		positions := make([]int, count)
		positions[0] = 6
		for i := 1; i < count; i++ {
			positions[i] = n - 7 - (count-1-i)*step
		}
		for i, x := range positions {
			for j, y := range positions {
				if i == 0 && (j == 0 || j == count-1) || i == count-1 && j == 0 {
					continue
				}
				for dy := -2; dy <= 2; dy++ {
					for dx := -2; dx <= 2; dx++ {
						q.set(x+dx, y+dy, dx == -2 || dx == 2 || dy == -2 || dy == 2 || dx == 0 && dy == 0)
					}
				}
			}
		}
	}
	q.format(0) // Reserve both format copies before placing data.
	if version >= 7 {
		bits := qrBCH(version, 12, 0x1f25)
		for i := 0; i < 18; i++ {
			x, y := n-11+i%3, i/3
			q.set(x, y, bits&(1<<i) != 0)
			q.set(y, x, bits&(1<<i) != 0)
		}
	}
	return q
}

func qrBCH(value, shift, polynomial int) int {
	remainder := value << shift
	for bit := shift + 5; bit >= shift; bit-- {
		if remainder&(1<<bit) != 0 {
			remainder ^= polynomial << (bit - shift)
		}
	}
	return value<<shift | remainder
}

func (q *qrSymbol) format(mask int) {
	bits := qrBCH(8|mask, 10, 0x537) ^ 0x5412 // Level L has format bits 01.
	for i := 0; i < 15; i++ {
		var x, y int
		switch {
		case i < 6:
			x, y = 8, i
		case i < 8:
			x, y = 8, i+1
		case i == 8:
			x, y = 7, 8
		default:
			x, y = 14-i, 8
		}
		q.set(x, y, bits&(1<<i) != 0)
		if i < 8 {
			x, y = q.size-1-i, 8
		} else {
			x, y = 8, q.size-15+i
		}
		q.set(x, y, bits&(1<<i) != 0)
	}
	q.set(8, q.size-8, true)
}

func (q *qrSymbol) place(words []byte) {
	bit := 0
	up := true
	for right := q.size - 1; right > 0; right -= 2 {
		if right == 6 {
			right--
		}
		for row := 0; row < q.size; row++ {
			y := row
			if up {
				y = q.size - 1 - row
			}
			for x := right; x >= right-1; x-- {
				index := y*q.size + x
				if q.function[index] {
					continue
				}
				if bit < len(words)*8 {
					q.dark[index] = words[bit/8]&(1<<(7-bit%8)) != 0
				}
				bit++
			}
		}
		up = !up
	}
}

func (q *qrSymbol) applyMask(mask int) {
	for y := 0; y < q.size; y++ {
		for x := 0; x < q.size; x++ {
			var invert bool
			switch mask {
			case 0:
				invert = (x+y)%2 == 0
			case 1:
				invert = y%2 == 0
			case 2:
				invert = x%3 == 0
			case 3:
				invert = (x+y)%3 == 0
			case 4:
				invert = (x/3+y/2)%2 == 0
			case 5:
				invert = x*y%2+x*y%3 == 0
			case 6:
				invert = (x*y%2+x*y%3)%2 == 0
			case 7:
				invert = ((x+y)%2+x*y%3)%2 == 0
			}
			index := y*q.size + x
			if !q.function[index] && invert {
				q.dark[index] = !q.dark[index]
			}
		}
	}
}

func (q *qrSymbol) penalty() int {
	penalty, dark := 0, 0
	for y := 0; y < q.size; y++ {
		for x := 0; x < q.size; x++ {
			index := y*q.size + x
			if q.dark[index] {
				dark++
			}
			if x > 0 && y > 0 && q.dark[index] == q.dark[index-1] && q.dark[index] == q.dark[index-q.size] && q.dark[index] == q.dark[index-q.size-1] {
				penalty += 3
			}
		}
	}
	for axis := 0; axis < 2; axis++ {
		for line := 0; line < q.size; line++ {
			runs := []int{q.size} // The light quiet zone extends each end.
			color := false
			for i := 0; i < q.size; i++ {
				index := line*q.size + i
				if axis == 1 {
					index = i*q.size + line
				}
				if q.dark[index] != color {
					runs = append(runs, 0)
					color = !color
				}
				runs[len(runs)-1]++
			}
			if color {
				runs = append(runs, q.size)
			} else {
				runs[len(runs)-1] += q.size
			}
			for i, length := range runs {
				// Remove the synthetic light border for the run-length rule.
				actual := length
				if i == 0 || i == len(runs)-1 {
					actual -= q.size
				}
				if actual >= 5 {
					penalty += actual - 2
				}
				// Dark/light runs in the 1:1:3:1:1 finder ratio, flanked by
				// at least four light units on one side and one on the other.
				if i%2 == 1 && i+5 < len(runs) && runs[i+1] == length && runs[i+2] == 3*length && runs[i+3] == length && runs[i+4] == length {
					if runs[i-1] >= 4*length && runs[i+5] >= length {
						penalty += 40
					}
					if runs[i+5] >= 4*length && runs[i-1] >= length {
						penalty += 40
					}
				}
			}
		}
	}
	balance := dark*20 - q.size*q.size*10
	if balance < 0 {
		balance = -balance
	}
	penalty += balance / (q.size * q.size) * 10
	return penalty
}
