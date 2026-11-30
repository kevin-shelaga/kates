package ui

import "testing"

func TestSparkline(t *testing.T) {
	ramp := []float64{0, 1, 2, 3, 4, 5, 6, 7}
	cases := []struct {
		name    string
		samples []float64
		width   int
		floor   float64
		want    string
	}{
		{"empty", nil, 10, 1, ""},
		{"all zero", []float64{0, 0, 0}, 10, 1, "▁▁▁"},
		{"flat non-zero", []float64{5, 5, 5}, 10, 1, "███"},
		{"flat under the floor", []float64{1, 1}, 10, 7, "▂▂"},
		{"single sample", []float64{3}, 10, 1, "█"},
		{"ramp", ramp, 10, 1, "▁▂▃▄▅▆▇█"},
		{"narrower than the samples keeps the newest", ramp, 3, 1, "▆▇█"},
		{"floor scales a small series", []float64{10, 20}, 10, 50, "▂▄"},
		{"a tiny value is not drawn as zero", []float64{0, 1, 100}, 10, 1, "▁▂█"},
		{"zero width", ramp, 0, 1, ""},
		{"negative is zero", []float64{-3, 2}, 10, 1, "▁█"},
	}
	for _, c := range cases {
		if got := Sparkline(c.samples, c.width, c.floor); got != c.want {
			t.Errorf("%s: Sparkline(%v, %d, %v) = %q, want %q", c.name, c.samples, c.width, c.floor, got, c.want)
		}
	}
}

func TestEighthBar(t *testing.T) {
	cases := []struct {
		value, top float64
		cells      int
		want       string
	}{
		{1, 2, 4, "██  "},
		{10, 10, 3, "███"},
		{0, 10, 3, "   "},
		{1, 100, 4, "▏   "}, // any value shows
		{11, 21, 4, "██▏ "},
		{21, 21, 4, "████"},
		{50, 10, 2, "██"}, // capped
		{3, 0, 2, "  "},   // no scale
		{1, 2, 0, ""},
		{5, 8, 1, "▋"},
	}
	for _, c := range cases {
		if got := EighthBar(c.value, c.top, c.cells); got != c.want {
			t.Errorf("EighthBar(%v, %v, %d) = %q, want %q", c.value, c.top, c.cells, got, c.want)
		}
	}
}
