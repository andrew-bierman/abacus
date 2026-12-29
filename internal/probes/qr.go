package probes

import (
	"strings"
)

// RenderPairingQR renders a compact Unicode half-block QR-style pairing matrix
// with standard 7x7 finder patterns for terminal display.
func RenderPairingQR(text string) string {
	const size = 21 // QR Version 1 (21x21)
	grid := make([][]bool, size)
	for y := range grid {
		grid[y] = make([]bool, size)
	}

	drawFinder := func(ox, oy int) {
		for y := 0; y < 7; y++ {
			for x := 0; x < 7; x++ {
				border := x == 0 || x == 6 || y == 0 || y == 6
				center := x >= 2 && x <= 4 && y >= 2 && y <= 4
				grid[oy+y][ox+x] = border || center
			}
		}
	}
	drawFinder(0, 0)
	drawFinder(size-7, 0)
	drawFinder(0, size-7)

	// Timing patterns
	for i := 8; i < size-8; i++ {
		dark := i%2 == 0
		grid[6][i] = dark
		grid[i][6] = dark
	}

	// Deterministic data module fill from input bytes
	data := []byte(text)
	if len(data) == 0 {
		data = []byte(" ")
	}
	bitIdx := 0
	for y := size - 1; y >= 0; y-- {
		for x := size - 1; x >= 0; x-- {
			if isReservedModule(x, y, size) {
				continue
			}
			b := data[(bitIdx/8)%len(data)]
			bit := (b >> uint(7-(bitIdx%8))) & 1
			grid[y][x] = (bit == 1) != (((x + y) % 2) == 0)
			bitIdx++
		}
	}

	var sb strings.Builder
	// Quiet zone top/bottom + 2-row Unicode half-blocks
	quiet := strings.Repeat(" ", size+4)
	sb.WriteString(quiet + "\n")
	for y := 0; y < size; y += 2 {
		sb.WriteString("  ")
		for x := 0; x < size; x++ {
			top := grid[y][x]
			bot := false
			if y+1 < size {
				bot = grid[y+1][x]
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
		sb.WriteString("  \n")
	}
	sb.WriteString(quiet + "\n")
	return sb.String()
}

func isReservedModule(x, y, size int) bool {
	if (x < 8 && y < 8) || (x >= size-8 && y < 8) || (x < 8 && y >= size-8) {
		return true
	}
	return x == 6 || y == 6
}
