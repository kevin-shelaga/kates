package ui

import (
	"math"
	"strings"
)

// sparkBlocks are the sparkline levels, lowest first.
var sparkBlocks = []rune("▁▂▃▄▅▆▇█")

// Sparkline draws the newest width samples, one cell each, newest on the
// right. The series is scaled to its own maximum, or to floor when that is
// larger, so small values are not magnified. Zero (or less) is the baseline
// ▁; any value above zero is at least ▂, so a flat non-zero series never
// looks empty.
func Sparkline(samples []float64, width int, floor float64) string {
	if width <= 0 || len(samples) == 0 {
		return ""
	}
	samples = samples[max(len(samples)-width, 0):]
	top := floor
	for _, v := range samples {
		top = max(top, v)
	}
	highest := len(sparkBlocks) - 1
	var sb strings.Builder
	for _, v := range samples {
		level := 0
		if v > 0 && top > 0 {
			level = min(max(int(math.Round(v/top*float64(highest))), 1), highest)
		}
		sb.WriteRune(sparkBlocks[level])
	}
	return sb.String()
}

// eighths are the partial cells of a bar, one to seven eighths.
var eighths = []string{"", "▏", "▎", "▍", "▌", "▋", "▊", "▉"}

// EighthBar draws value out of top as a bar exactly cells wide, padded with
// spaces, to an eighth of a cell. Any value above zero shows at least ▏.
func EighthBar(value, top float64, cells int) string {
	if cells <= 0 {
		return ""
	}
	n := 0
	if top > 0 && value > 0 {
		n = min(max(int(math.Round(value/top*float64(cells*8))), 1), cells*8)
	}
	bar := strings.Repeat("█", n/8) + eighths[n%8]
	used := n / 8
	if n%8 > 0 {
		used++
	}
	return bar + strings.Repeat(" ", cells-used)
}
