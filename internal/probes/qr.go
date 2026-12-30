package probes

import (
	"errors"
	"fmt"
	"strings"
)

// ErrQRPayloadTooLong is returned when input exceeds Version 10-L Byte-mode capacity (271 bytes).
var ErrQRPayloadTooLong = errors.New("qr payload exceeds maximum supported length (271 bytes)")

type qrVersionSpec struct {
	version       int
	totalBytes    int
	dataBytes     int
	ecPerBlock    int
	g1Blocks      int
	g1DataBytes   int
	g2Blocks      int
	g2DataBytes   int
	alignmentPos  []int
	byteCapacity  int
	countBitWidth int
}

// ISO/IEC 18004 Table 9 & Annex E parameters for Versions 1–10 at Error Correction Level L.
var qrVersionsL = []qrVersionSpec{
	{version: 1, totalBytes: 26, dataBytes: 19, ecPerBlock: 7, g1Blocks: 1, g1DataBytes: 19, alignmentPos: nil, byteCapacity: 17, countBitWidth: 8},
	{version: 2, totalBytes: 44, dataBytes: 34, ecPerBlock: 10, g1Blocks: 1, g1DataBytes: 34, alignmentPos: []int{6, 18}, byteCapacity: 32, countBitWidth: 8},
	{version: 3, totalBytes: 70, dataBytes: 55, ecPerBlock: 15, g1Blocks: 1, g1DataBytes: 55, alignmentPos: []int{6, 22}, byteCapacity: 53, countBitWidth: 8},
	{version: 4, totalBytes: 100, dataBytes: 80, ecPerBlock: 20, g1Blocks: 1, g1DataBytes: 80, alignmentPos: []int{6, 26}, byteCapacity: 78, countBitWidth: 8},
	{version: 5, totalBytes: 134, dataBytes: 108, ecPerBlock: 26, g1Blocks: 1, g1DataBytes: 108, alignmentPos: []int{6, 30}, byteCapacity: 106, countBitWidth: 8},
	{version: 6, totalBytes: 172, dataBytes: 136, ecPerBlock: 18, g1Blocks: 2, g1DataBytes: 68, alignmentPos: []int{6, 34}, byteCapacity: 134, countBitWidth: 8},
	{version: 7, totalBytes: 196, dataBytes: 156, ecPerBlock: 20, g1Blocks: 2, g1DataBytes: 78, alignmentPos: []int{6, 22, 38}, byteCapacity: 154, countBitWidth: 8},
	{version: 8, totalBytes: 242, dataBytes: 194, ecPerBlock: 24, g1Blocks: 2, g1DataBytes: 97, alignmentPos: []int{6, 24, 42}, byteCapacity: 192, countBitWidth: 8},
	{version: 9, totalBytes: 292, dataBytes: 232, ecPerBlock: 30, g1Blocks: 2, g1DataBytes: 116, alignmentPos: []int{6, 26, 46}, byteCapacity: 230, countBitWidth: 8},
	{version: 10, totalBytes: 346, dataBytes: 274, ecPerBlock: 18, g1Blocks: 2, g1DataBytes: 68, g2Blocks: 2, g2DataBytes: 69, alignmentPos: []int{6, 28, 50}, byteCapacity: 271, countBitWidth: 16},
}

// RenderPairingQR renders a scannable ISO/IEC 18004 QR Code (Byte mode, ECC Level L,
// Versions 1–10) as Unicode half-blocks with a quiet zone, forced black-on-white so
// it is not inverted on dark terminals. It returns "" if text exceeds 271 bytes: a
// truncated payload would scan as a different URL.
func RenderPairingQR(text string) string {
	grid, err := EncodeQRMatrix(text)
	if err != nil {
		return ""
	}
	return formatHalfBlockQR(grid)
}

// EncodeQRMatrix encodes text into a spec-compliant ISO/IEC 18004 QR Code boolean module
// matrix (true = dark module, false = light module) at Error Correction Level L.
func EncodeQRMatrix(text string) ([][]bool, error) {
	payload := []byte(text)
	spec, ok := selectQRVersion(len(payload))
	if !ok {
		return nil, fmt.Errorf("%w: got %d bytes", ErrQRPayloadTooLong, len(payload))
	}

	dataCW := buildQRDataCodewords(payload, spec)
	codewords := interleaveQRCodewords(dataCW, spec)

	size := 17 + 4*spec.version
	base := makeBoolGrid(size)
	fn := makeBoolGrid(size)

	placeFunctionPatterns(base, fn, spec)
	placeDataBits(base, fn, codewords)

	// Evaluate all 8 ISO/IEC 18004 mask patterns and pick the lowest penalty score.
	bestScore := -1
	var bestGrid [][]bool
	for mask := 0; mask < 8; mask++ {
		cand := applyMask(base, fn, mask)
		placeFormatBits(cand, mask)
		if spec.version >= 7 {
			placeVersionBits(cand, spec.version)
		}
		score := qrPenaltyScore(cand)
		if bestScore < 0 || score < bestScore {
			bestScore = score
			bestGrid = cand
		}
	}
	return bestGrid, nil
}

func selectQRVersion(n int) (qrVersionSpec, bool) {
	for _, spec := range qrVersionsL {
		if n <= spec.byteCapacity {
			return spec, true
		}
	}
	return qrVersionSpec{}, false
}

func buildQRDataCodewords(payload []byte, spec qrVersionSpec) []byte {
	totalBits := spec.dataBytes * 8
	bits := make([]byte, 0, totalBits)
	appendBits := func(val, width int) {
		for i := width - 1; i >= 0; i-- {
			bits = append(bits, byte((val>>uint(i))&1))
		}
	}

	// Mode indicator: Byte mode = 0100.
	appendBits(0b0100, 4)
	// Character count indicator (8 bits for V1-9, 16 bits for V10).
	appendBits(len(payload), spec.countBitWidth)
	for _, b := range payload {
		appendBits(int(b), 8)
	}
	// Up to 4 zero terminator bits.
	term := min(4, totalBits-len(bits))
	appendBits(0, term)
	// Pad to byte boundary with zero bits.
	if rem := len(bits) % 8; rem != 0 {
		appendBits(0, 8-rem)
	}

	out := make([]byte, 0, spec.dataBytes)
	for i := 0; i+8 <= len(bits); i += 8 {
		var v byte
		for j := 0; j < 8; j++ {
			v = (v << 1) | bits[i+j]
		}
		out = append(out, v)
	}
	// Alternating pad bytes 0xEC, 0x11 per ISO/IEC 18004 Section 7.4.9.
	pad := [2]byte{0xEC, 0x11}
	for i := 0; len(out) < spec.dataBytes; i++ {
		out = append(out, pad[i&1])
	}
	return out
}

func interleaveQRCodewords(dataCW []byte, spec qrVersionSpec) []byte {
	numBlocks := spec.g1Blocks + spec.g2Blocks
	dataBlocks := make([][]byte, 0, numBlocks)
	ecBlocks := make([][]byte, 0, numBlocks)
	gen := rsGeneratorPoly(spec.ecPerBlock)

	offset := 0
	for i := 0; i < spec.g1Blocks; i++ {
		blk := dataCW[offset : offset+spec.g1DataBytes]
		offset += spec.g1DataBytes
		dataBlocks = append(dataBlocks, blk)
		ecBlocks = append(ecBlocks, rsRemainder(blk, gen))
	}
	for i := 0; i < spec.g2Blocks; i++ {
		blk := dataCW[offset : offset+spec.g2DataBytes]
		offset += spec.g2DataBytes
		dataBlocks = append(dataBlocks, blk)
		ecBlocks = append(ecBlocks, rsRemainder(blk, gen))
	}

	out := make([]byte, 0, spec.totalBytes)
	maxDataLen := spec.g1DataBytes
	if spec.g2DataBytes > maxDataLen {
		maxDataLen = spec.g2DataBytes
	}
	for col := 0; col < maxDataLen; col++ {
		for _, blk := range dataBlocks {
			if col < len(blk) {
				out = append(out, blk[col])
			}
		}
	}
	for col := 0; col < spec.ecPerBlock; col++ {
		for _, ec := range ecBlocks {
			out = append(out, ec[col])
		}
	}
	return out
}

// gfMul multiplies two elements in GF(256) modulo primitive polynomial x^8+x^4+x^3+x^2+1 (0x11D).
func gfMul(x, y byte) byte {
	var z byte
	for i := 7; i >= 0; i-- {
		z = (z << 1) ^ ((z >> 7) * 0x1D)
		if (y>>uint(i))&1 != 0 {
			z ^= x
		}
	}
	return z
}

// rsGeneratorPoly returns the Reed-Solomon generator polynomial of degree deg
// in descending degree order, omitting the implicit leading 1 coefficient.
func rsGeneratorPoly(deg int) []byte {
	res := make([]byte, deg)
	res[deg-1] = 1
	root := byte(1)
	for i := 0; i < deg; i++ {
		for j := 0; j < deg; j++ {
			res[j] = gfMul(res[j], root)
			if j+1 < deg {
				res[j] ^= res[j+1]
			}
		}
		root = gfMul(root, 0x02)
	}
	return res
}

// rsRemainder computes the Reed-Solomon remainder of data divided by gen.
func rsRemainder(data, gen []byte) []byte {
	rem := make([]byte, len(gen))
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[len(rem)-1] = 0
		for i, g := range gen {
			rem[i] ^= gfMul(g, factor)
		}
	}
	return rem
}

func makeBoolGrid(size int) [][]bool {
	g := make([][]bool, size)
	for y := range g {
		g[y] = make([]bool, size)
	}
	return g
}

func placeFunctionPatterns(grid, fn [][]bool, spec qrVersionSpec) {
	size := len(grid)
	setFn := func(x, y int, dark bool) {
		if x >= 0 && x < size && y >= 0 && y < size {
			grid[y][x] = dark
			fn[y][x] = true
		}
	}

	// Timing patterns.
	for i := 0; i < size; i++ {
		dark := i%2 == 0
		setFn(6, i, dark)
		setFn(i, 6, dark)
	}

	// 3 Finder patterns + 1-module light separators.
	drawFinder := func(cx, cy int) {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				dist := max(absInt(dx), absInt(dy))
				dark := dist != 2 && dist != 4
				setFn(cx+dx, cy+dy, dark)
			}
		}
	}
	drawFinder(3, 3)
	drawFinder(size-4, 3)
	drawFinder(3, size-4)

	// Alignment patterns (Versions 2+).
	pos := spec.alignmentPos
	for i, cy := range pos {
		for j, cx := range pos {
			if (i == 0 && j == 0) || (i == 0 && j == len(pos)-1) || (i == len(pos)-1 && j == 0) {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					dist := max(absInt(dx), absInt(dy))
					setFn(cx+dx, cy+dy, dist != 1)
				}
			}
		}
	}

	// Reserve format info slots and dark module.
	for i := 0; i <= 8; i++ {
		if i != 6 {
			setFn(8, i, false)
			setFn(i, 8, false)
		}
	}
	for i := 0; i < 8; i++ {
		setFn(size-1-i, 8, false)
	}
	for i := 0; i < 7; i++ {
		setFn(8, size-1-i, false)
	}
	setFn(8, size-8, true) // Mandatory dark module at (8, 4*v + 9).

	// Reserve version info slots (Versions 7+).
	if spec.version >= 7 {
		for i := 0; i < 18; i++ {
			a := size - 11 + i%3
			b := i / 3
			setFn(b, a, false)
			setFn(a, b, false)
		}
	}
}

func placeDataBits(grid, fn [][]bool, codewords []byte) {
	size := len(grid)
	bitIdx := 0
	totalBits := len(codewords) * 8

	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5 // Skip vertical timing column.
		}
		upward := ((right + 1) & 2) == 0
		for vert := 0; vert < size; vert++ {
			y := vert
			if upward {
				y = size - 1 - vert
			}
			for j := 0; j < 2; j++ {
				x := right - j
				if fn[y][x] {
					continue
				}
				dark := false
				if bitIdx < totalBits {
					dark = ((codewords[bitIdx>>3] >> uint(7-(bitIdx&7))) & 1) != 0
				}
				grid[y][x] = dark
				bitIdx++
			}
		}
	}
}

func qrMaskBit(mask, x, y int) bool {
	switch mask {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (x/3+y/2)%2 == 0
	case 5:
		return (x*y)%2+(x*y)%3 == 0
	case 6:
		return ((x*y)%2+(x*y)%3)%2 == 0
	case 7:
		return ((x+y)%2+(x*y)%3)%2 == 0
	default:
		return false
	}
}

func applyMask(base, fn [][]bool, mask int) [][]bool {
	size := len(base)
	out := makeBoolGrid(size)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if fn[y][x] {
				out[y][x] = base[y][x]
			} else {
				out[y][x] = base[y][x] != qrMaskBit(mask, x, y)
			}
		}
	}
	return out
}

// qrFormatBits computes the 15-bit BCH(15,5) format value for ECC Level L (01) and mask 0..7.
func qrFormatBits(mask int) int {
	data := (0b01 << 3) | (mask & 0b111)
	rem := data
	for i := 0; i < 10; i++ {
		rem = (rem << 1) ^ ((rem >> 9) * 0x537)
	}
	return ((data << 10) | rem) ^ 0x5412
}

func placeFormatBits(grid [][]bool, mask int) {
	size := len(grid)
	bits := qrFormatBits(mask)
	bit := func(i int) bool { return ((bits >> uint(i)) & 1) != 0 }

	// First copy around top-left finder (bit 14 -> bit 0).
	for i := 0; i <= 5; i++ {
		grid[8][i] = bit(14 - i)
	}
	grid[8][7] = bit(8)
	grid[8][8] = bit(7)
	grid[7][8] = bit(6)
	for i := 0; i <= 5; i++ {
		grid[5-i][8] = bit(5 - i)
	}

	// Second copy split across bottom-left and top-right finders.
	for i := 0; i < 7; i++ {
		grid[size-1-i][8] = bit(14 - i)
	}
	for i := 0; i < 8; i++ {
		grid[8][size-8+i] = bit(7 - i)
	}
	grid[size-8][8] = true
}

// qrVersionBits computes the 18-bit BCH(18,6) version value for versions 7..40.
func qrVersionBits(version int) int {
	rem := version
	for i := 0; i < 12; i++ {
		rem = (rem << 1) ^ ((rem >> 11) * 0x1F25)
	}
	return (version << 12) | rem
}

func placeVersionBits(grid [][]bool, version int) {
	size := len(grid)
	bits := qrVersionBits(version)
	for i := 0; i < 18; i++ {
		dark := ((bits >> uint(i)) & 1) != 0
		a := size - 11 + i%3
		b := i / 3
		grid[a][b] = dark
		grid[b][a] = dark
	}
}

func qrPenaltyScore(grid [][]bool) int {
	size := len(grid)
	score := 0

	// Rule 1: adjacent runs of 5+ same-colored modules in rows and columns.
	for y := 0; y < size; y++ {
		runColor := grid[y][0]
		runLen := 1
		for x := 1; x < size; x++ {
			if grid[y][x] == runColor {
				runLen++
				if runLen == 5 {
					score += 3
				} else if runLen > 5 {
					score++
				}
			} else {
				runColor = grid[y][x]
				runLen = 1
			}
		}
	}
	for x := 0; x < size; x++ {
		runColor := grid[0][x]
		runLen := 1
		for y := 1; y < size; y++ {
			if grid[y][x] == runColor {
				runLen++
				if runLen == 5 {
					score += 3
				} else if runLen > 5 {
					score++
				}
			} else {
				runColor = grid[y][x]
				runLen = 1
			}
		}
	}

	// Rule 2: 2x2 blocks of same color.
	for y := 0; y < size-1; y++ {
		for x := 0; x < size-1; x++ {
			c := grid[y][x]
			if c == grid[y][x+1] && c == grid[y+1][x] && c == grid[y+1][x+1] {
				score += 3
			}
		}
	}

	// Rule 3: finder-like 1:1:3:1:1 patterns with 4 light modules on either side.
	checkFinderPattern := func(get func(int) bool) int {
		hits := 0
		for i := 0; i <= size-11; i++ {
			if (get(i) && !get(i+1) && get(i+2) && get(i+3) && get(i+4) && !get(i+5) && get(i+6) && !get(i+7) && !get(i+8) && !get(i+9) && !get(i+10)) ||
				(!get(i) && !get(i+1) && !get(i+2) && !get(i+3) && get(i+4) && !get(i+5) && get(i+6) && get(i+7) && get(i+8) && !get(i+9) && get(i+10)) {
				hits += 40
			}
		}
		return hits
	}
	for y := 0; y < size; y++ {
		row := grid[y]
		score += checkFinderPattern(func(i int) bool { return row[i] })
	}
	for x := 0; x < size; x++ {
		col := x
		score += checkFinderPattern(func(i int) bool { return grid[i][col] })
	}

	// Rule 4: balance of dark vs light modules.
	dark := 0
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if grid[y][x] {
				dark++
			}
		}
	}
	total := size * size
	k := absInt(dark*20-total*10) / total
	score += k * 10
	return score
}

func formatHalfBlockQR(grid [][]bool) string {
	size := len(grid)
	const quiet = 4 // Minimum light border required by ISO/IEC 18004.
	// 256-colour black on white: unlike the 8 basic colours, themes do not remap these.
	const colorOn, colorOff = "\x1b[38;5;16;48;5;231m", "\x1b[0m"
	fullW := size + quiet*2
	fullH := size + quiet*2
	isDark := func(x, y int) bool {
		gx, gy := x-quiet, y-quiet
		if gx < 0 || gx >= size || gy < 0 || gy >= size {
			return false
		}
		return grid[gy][gx]
	}

	var sb strings.Builder
	for y := 0; y < fullH; y += 2 {
		sb.WriteString(colorOn)
		for x := 0; x < fullW; x++ {
			top := isDark(x, y)
			bot := false
			if y+1 < fullH {
				bot = isDark(x, y+1)
			}
			switch {
			case top && bot:
				sb.WriteRune('█')
			case top && !bot:
				sb.WriteRune('▀')
			case !top && bot:
				sb.WriteRune('▄')
			default:
				sb.WriteRune(' ')
			}
		}
		sb.WriteString(colorOff + "\n")
	}
	return sb.String()
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
