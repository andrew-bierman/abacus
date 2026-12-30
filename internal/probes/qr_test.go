package probes

import (
	"errors"
	"strings"
	"testing"
)

// Reference ISO/IEC 18004 Annex C format strings for ECC Level L (01), masks 0..7.
var expectedFormatBitsL = [8]int{
	0x77C4, 0x72F3, 0x7DAA, 0x789D, 0x662F, 0x6318, 0x6C41, 0x6976,
}

// Reference ISO/IEC 18004 Annex D version strings for versions 7..10.
var expectedVersionBits = map[int]int{
	7:  0x07C94,
	8:  0x085BC,
	9:  0x09A99,
	10: 0x0A4D3,
}

func TestQRFormatAndVersionBCHReferenceTables(t *testing.T) {
	for mask, want := range expectedFormatBitsL {
		if got := qrFormatBits(mask); got != want {
			t.Fatalf("qrFormatBits(%d) = 0x%04X, want 0x%04X", mask, got, want)
		}
	}
	for v, want := range expectedVersionBits {
		if got := qrVersionBits(v); got != want {
			t.Fatalf("qrVersionBits(%d) = 0x%05X, want 0x%05X", v, got, want)
		}
	}
}

func TestQRReedSolomonKnownVector(t *testing.T) {
	// ISO/IEC 18004 Annex I / Version 1-M known polynomial check for degree 10:
	// Data: 32, 91, 11, 120, 209, 114, 220, 77, 67, 64, 236, 17, 236, 17, 236, 17
	// Expected 10 EC bytes: 196, 35, 39, 119, 235, 215, 231, 226, 93, 23
	data := []byte{32, 91, 11, 120, 209, 114, 220, 77, 67, 64, 236, 17, 236, 17, 236, 17}
	want := []byte{196, 35, 39, 119, 235, 215, 231, 226, 93, 23}
	got := rsRemainder(data, rsGeneratorPoly(10))
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("rsRemainder[%d] = %d, want %d (full=%v)", i, got[i], want[i], got)
		}
	}
}

// decodeQRMatrixForTest reads back a Level-L Byte-mode QR matrix, verifies both format copies,
// unmasks, de-interleaves, verifies EVERY Reed-Solomon syndrome is zero, and recovers the payload.
func decodeQRMatrixForTest(t *testing.T, grid [][]bool) (string, int) {
	t.Helper()
	size := len(grid)
	if (size-17)%4 != 0 {
		t.Fatalf("invalid QR matrix size %d", size)
	}
	version := (size - 17) / 4
	spec := qrVersionsL[version-1]

	// Read both copies of the 15-bit format string and verify they match.
	readBit := func(x, y int) int {
		if grid[y][x] {
			return 1
		}
		return 0
	}
	fmt1 := 0
	for i := 0; i <= 5; i++ {
		fmt1 = (fmt1 << 1) | readBit(i, 8)
	}
	fmt1 = (fmt1 << 1) | readBit(7, 8)
	fmt1 = (fmt1 << 1) | readBit(8, 8)
	fmt1 = (fmt1 << 1) | readBit(8, 7)
	for i := 5; i >= 0; i-- {
		fmt1 = (fmt1 << 1) | readBit(8, i)
	}

	fmt2 := 0
	for i := 0; i < 7; i++ {
		fmt2 = (fmt2 << 1) | readBit(8, size-1-i)
	}
	for i := 0; i < 8; i++ {
		fmt2 = (fmt2 << 1) | readBit(size-8+i, 8)
	}
	if fmt1 != fmt2 {
		t.Fatalf("format copies mismatch: copy1=0x%04X copy2=0x%04X", fmt1, fmt2)
	}
	unmaskedFmt := fmt1 ^ 0x5412
	ecLevel := (unmaskedFmt >> 13) & 0b11
	mask := (unmaskedFmt >> 10) & 0b111
	if ecLevel != 0b01 {
		t.Fatalf("expected ECC level L (01), got %02b", ecLevel)
	}
	if fmt1 != expectedFormatBitsL[mask] {
		t.Fatalf("format bits 0x%04X != reference 0x%04X for mask %d", fmt1, expectedFormatBitsL[mask], mask)
	}

	// Verify dark module.
	if !grid[size-8][8] {
		t.Fatalf("missing mandatory dark module at (8, %d)", size-8)
	}

	// Verify version info copies for V7+.
	if version >= 7 {
		v1, v2 := 0, 0
		for i := 0; i < 18; i++ {
			a := size - 11 + i%3
			b := i / 3
			v1 |= readBit(b, a) << uint(i)
			v2 |= readBit(a, b) << uint(i)
		}
		if v1 != expectedVersionBits[version] || v2 != expectedVersionBits[version] {
			t.Fatalf("version %d info mismatch: v1=0x%05X v2=0x%05X want=0x%05X", version, v1, v2, expectedVersionBits[version])
		}
	}

	// Build function mask to extract unmasked codewords in exact zigzag order.
	fn := makeBoolGrid(size)
	dummy := makeBoolGrid(size)
	placeFunctionPatterns(dummy, fn, spec)

	cw := make([]byte, spec.totalBytes)
	bitIdx := 0
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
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
				if bitIdx < len(cw)*8 {
					val := grid[y][x] != qrMaskBit(mask, x, y)
					if val {
						cw[bitIdx>>3] |= 1 << uint(7-(bitIdx&7))
					}
				}
				bitIdx++
			}
		}
	}

	// De-interleave data and EC blocks and verify every block's Reed-Solomon syndrome is 0.
	numBlocks := spec.g1Blocks + spec.g2Blocks
	blockLens := make([]int, 0, numBlocks)
	for i := 0; i < spec.g1Blocks; i++ {
		blockLens = append(blockLens, spec.g1DataBytes)
	}
	for i := 0; i < spec.g2Blocks; i++ {
		blockLens = append(blockLens, spec.g2DataBytes)
	}
	dataBlocks := make([][]byte, numBlocks)
	for i, n := range blockLens {
		dataBlocks[i] = make([]byte, 0, n)
	}
	maxDataLen := spec.g1DataBytes
	if spec.g2DataBytes > maxDataLen {
		maxDataLen = spec.g2DataBytes
	}
	pos := 0
	for col := 0; col < maxDataLen; col++ {
		for bi := 0; bi < numBlocks; bi++ {
			if col < blockLens[bi] {
				dataBlocks[bi] = append(dataBlocks[bi], cw[pos])
				pos++
			}
		}
	}
	ecBlocks := make([][]byte, numBlocks)
	for bi := 0; bi < numBlocks; bi++ {
		ecBlocks[bi] = make([]byte, 0, spec.ecPerBlock)
	}
	for col := 0; col < spec.ecPerBlock; col++ {
		for bi := 0; bi < numBlocks; bi++ {
			ecBlocks[bi] = append(ecBlocks[bi], cw[pos])
			pos++
		}
	}

	gen := rsGeneratorPoly(spec.ecPerBlock)
	var stream []byte
	for bi := 0; bi < numBlocks; bi++ {
		// Verify RS remainder of data matches received EC bytes (equivalent to 0 syndrome).
		gotEC := rsRemainder(dataBlocks[bi], gen)
		for i := range gotEC {
			if gotEC[i] != ecBlocks[bi][i] {
				t.Fatalf("version %d block %d RS mismatch at %d: got %d want %d", version, bi, i, gotEC[i], ecBlocks[bi][i])
			}
		}
		stream = append(stream, dataBlocks[bi]...)
	}

	// Read Byte-mode bitstream: 4-bit mode (0100) + countBitWidth length + payload bytes.
	readBits := func(off, width int) int {
		v := 0
		for i := 0; i < width; i++ {
			bIdx := off + i
			v = (v << 1) | int((stream[bIdx>>3]>>uint(7-(bIdx&7)))&1)
		}
		return v
	}
	if mode := readBits(0, 4); mode != 0b0100 {
		t.Fatalf("mode = %04b, want 0100 (Byte)", mode)
	}
	n := readBits(4, spec.countBitWidth)
	out := make([]byte, n)
	bitOff := 4 + spec.countBitWidth
	for i := 0; i < n; i++ {
		out[i] = byte(readBits(bitOff+i*8, 8))
	}
	return string(out), version
}

func TestEncodeQRMatrix_RoundTripAcrossVersions1To10(t *testing.T) {
	cases := []struct {
		name        string
		payload     string
		wantVersion int
	}{
		{"empty", "", 1},
		{"short-v1", "http://100.64.1.2", 1},
		{"tailscale-v2", "http://100.64.1.2:8443", 2},
		{"pairing-url-v3", "https://macmini.tailnet.ts.net:8443?host=macmini", 3},
		{"pairing-full-v4", "https://macmini.tailnet.ts.net:8443?host=macmini&token_env=ABACUS_HOST_TOKEN", 4},
		{"multi-block-v6", strings.Repeat("a", 120), 6},
		{"version-info-v7", strings.Repeat("b", 150), 7},
		{"two-group-v10", strings.Repeat("z", 260), 10},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			grid, err := EncodeQRMatrix(tc.payload)
			if err != nil {
				t.Fatalf("EncodeQRMatrix failed: %v", err)
			}
			got, ver := decodeQRMatrixForTest(t, grid)
			if ver != tc.wantVersion {
				t.Fatalf("version = %d, want %d", ver, tc.wantVersion)
			}
			if got != tc.payload {
				t.Fatalf("decoded payload = %q, want %q", got, tc.payload)
			}
		})
	}
}

func TestEncodeQRMatrix_RejectsOversizedPayloadAndRenderPairingQR(t *testing.T) {
	_, err := EncodeQRMatrix(strings.Repeat("x", 272))
	if !errors.Is(err, ErrQRPayloadTooLong) {
		t.Fatalf("expected ErrQRPayloadTooLong, got %v", err)
	}

	rendered := RenderPairingQR("http://100.64.1.5:8443?host=nucbox&token_env=ABACUS_HOST_TOKEN")
	lines := strings.Split(strings.TrimSuffix(rendered, "\n"), "\n")
	if len(lines) < 12 {
		t.Fatalf("unexpected short rendered QR (%d lines):\n%s", len(lines), rendered)
	}
	w := len([]rune(lines[0]))
	for i, ln := range lines {
		if !strings.HasPrefix(ln, "\x1b[38;5;16;48;5;231m") || !strings.HasSuffix(ln, "\x1b[0m") {
			t.Fatalf("QR line %d must force black on white: %q", i, ln)
		}
		if rw := len([]rune(ln)); rw != w {
			t.Fatalf("non-rectangular QR line %d: width %d != %d", i, rw, w)
		}
	}
	if !strings.ContainsAny(rendered, "█▀▄") {
		t.Fatalf("expected Unicode half-block QR modules in:\n%s", rendered)
	}
	if got := RenderPairingQR(strings.Repeat("x", 272)); got != "" {
		t.Fatalf("oversized payload must not render a truncated QR:\n%s", got)
	}
}
