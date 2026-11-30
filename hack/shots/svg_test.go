package main

import (
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestParseANSIBasic(t *testing.T) {
	g := parseANSI("\x1b[31mab\x1b[0mc", 4, 1)
	if len(g) != 1 || len(g[0]) != 4 {
		t.Fatalf("grid is %dx%d", len(g), len(g[0]))
	}
	red := ansi16[1]
	for i, want := range []struct {
		r  rune
		fg string
	}{{'a', red}, {'b', red}, {'c', ""}, {' ', ""}} {
		if c := g[0][i]; c.Rune != want.r || c.FG != want.fg {
			t.Errorf("cell %d = %+v, want %q fg %q", i, c, want.r, want.fg)
		}
	}
}

func TestParseANSIAttributes(t *testing.T) {
	g := parseANSI("\x1b[1;2;7;44mx\x1b[22;27;49my\x1b[?25l\x1b]0;t\x07z", 3, 1)
	x, y, z := g[0][0], g[0][1], g[0][2]
	if !x.Bold || !x.Dim || !x.Reverse || x.BG != ansi16[4] {
		t.Errorf("x = %+v", x)
	}
	if y.Bold || y.Dim || y.Reverse || y.BG != "" {
		t.Errorf("y = %+v", y)
	}
	if z.Rune != 'z' {
		t.Errorf("unknown sequences not skipped: %+v", z)
	}
}

func TestParseANSI256AndTrueColour(t *testing.T) {
	g := parseANSI("\x1b[38;5;214ma\x1b[48;5;51mb\x1b[38;2;1;2;3mc\x1b[48;2;255;0;16md\x1b[38;5;3me\x1b[38;5;240mf", 6, 1)
	cases := []struct{ fg, bg string }{
		{"#ffaf00", ""},
		{"#ffaf00", "#00ffff"},
		{"#010203", "#00ffff"},
		{"#010203", "#ff0010"},
		{ansi16[3], "#ff0010"},
		{"#585858", "#ff0010"},
	}
	for i, c := range cases {
		if got := g[0][i]; got.FG != c.fg || got.BG != c.bg {
			t.Errorf("cell %d fg %q bg %q, want %q %q", i, got.FG, got.BG, c.fg, c.bg)
		}
	}
	if g := parseANSI("\x1b[38:2::9:8:7mq", 1, 1); g[0][0].FG != "#090807" {
		t.Errorf("colon form: %+v", g[0][0])
	}
}

func TestParseANSIWideRune(t *testing.T) {
	g := parseANSI("日x", 4, 1)
	if g[0][0].Rune != '日' || !g[0][0].Wide {
		t.Errorf("cell 0 = %+v", g[0][0])
	}
	if g[0][1].Rune != 0 {
		t.Errorf("cell 1 should be the wide glyph's second half: %+v", g[0][1])
	}
	if g[0][2].Rune != 'x' {
		t.Errorf("x not in column 2: %+v", g[0][2])
	}
}

func TestParseANSIClipsAndPads(t *testing.T) {
	g := parseANSI("abcdef\nxy\nextra", 3, 4)
	if len(g) != 4 {
		t.Fatalf("%d rows", len(g))
	}
	if string([]rune{g[0][0].Rune, g[0][2].Rune}) != "ac" || g[1][2].Rune != ' ' || g[3][0].Rune != ' ' {
		t.Errorf("grid not clipped and padded: %+v", g)
	}
}

func TestRenderSVGEscapes(t *testing.T) {
	svg := renderSVG(parseANSI("<&>\"'", 5, 1), "a < b & c")
	if !strings.Contains(svg, "&lt;&amp;&gt;") {
		t.Errorf("text not escaped:\n%s", svg)
	}
	if !strings.Contains(svg, "a &lt; b &amp; c") {
		t.Errorf("title not escaped:\n%s", svg)
	}
}

var xAttr = regexp.MustCompile(`<text[^>]* x="([0-9.]+)"`)

func TestRenderSVGGrid(t *testing.T) {
	svg := renderSVG(parseANSI("ab \x1b[31mcd\x1b[0m 日本 ef", 20, 2), "t")
	ms := xAttr.FindAllStringSubmatch(svg, -1)
	if len(ms) < 3 {
		t.Fatalf("only %d text runs:\n%s", len(ms), svg)
	}
	for _, m := range ms {
		x, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			t.Fatal(err)
		}
		col := (x - padX) / cellW
		if col != float64(int(col)) || col < 0 {
			t.Errorf("x=%s is not on the %v-wide grid", m[1], cellW)
		}
	}
}

func TestRenderSVGWellFormed(t *testing.T) {
	frame := "\x1b[1;38;5;51m┌─ title ─┐\x1b[m\n│\x1b[7m sel \x1b[m<&>│\n└─────────┘"
	svg := renderSVG(parseANSI(frame, 11, 3), "kates — floor")
	checkXML(t, svg)
	for _, want := range []string{"viewBox=", "ui-monospace", "kates — floor", "<circle"} {
		if !strings.Contains(svg, want) {
			t.Errorf("svg lacks %q", want)
		}
	}
}

func checkXML(t *testing.T, s string) {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(s))
	for {
		_, err := d.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("not well-formed XML: %v", err)
		}
	}
}

func TestShotsByteIdentical(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	const doctor = "✔ kube context       demo\n"
	if _, err := writeShots(a, doctor); err != nil {
		t.Fatal(err)
	}
	names, err := writeShots(b, doctor)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != len(shots())+1 {
		t.Errorf("%d files written, want %d", len(names), len(shots())+1)
	}
	for _, n := range names {
		x, err := os.ReadFile(filepath.Join(a, n))
		if err != nil {
			t.Fatal(err)
		}
		y, err := os.ReadFile(filepath.Join(b, n))
		if err != nil {
			t.Fatal(err)
		}
		if string(x) != string(y) {
			t.Errorf("%s differs between runs", n)
		}
		checkXML(t, string(x))
	}
}
