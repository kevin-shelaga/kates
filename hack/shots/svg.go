package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// cell is one terminal cell. FG and BG are "#rrggbb", or "" for the default.
// A wide glyph sets Wide on its first cell; its second cell has Rune 0.
type cell struct {
	Rune               rune
	FG, BG             string
	Bold, Dim, Reverse bool
	Wide               bool
	Underline          bool
}

// Geometry of the rendered terminal, in SVG user units.
const (
	cellW    = 9.0  // advance of one cell
	cellH    = 19.0 // height of one row
	fontSize = 15.0 // monospace fonts advance 0.6em: 9 units at 15
	padX     = 20.0 // left edge of the grid
	padY     = 14.0 // space between the title bar and the grid, and below it
	titleH   = 36.0 // height of the window's title bar
	baseline = 14.5 // text baseline below the top of its row
)

// Window and terminal colours.
const (
	defaultFG   = "#c9d1d9"
	defaultBG   = "#0b0e14"
	chromeBG    = "#141923"
	chromeLine  = "#232a36"
	titleColour = "#8b949e"
	fontStack   = "ui-monospace, 'SF Mono', Menlo, Consolas, 'DejaVu Sans Mono', monospace"
)

// ansi16 is the palette for the 16 basic colours: 0-7 normal, 8-15 bright.
var ansi16 = [16]string{
	"#1c2128", "#f2545b", "#5fd38d", "#e5c07b", "#4f9bff", "#c678dd", "#56c2d6", "#c9d1d9",
	"#6e7681", "#ff7b72", "#7ee2a8", "#f5d58a", "#79b8ff", "#e19ef5", "#7fe3f0", "#ffffff",
}

// colour256 is the colour of xterm palette index n.
func colour256(n int) string {
	switch {
	case n < 0 || n > 255:
		return ""
	case n < 16:
		return ansi16[n]
	case n < 232:
		levels := [6]int{0, 95, 135, 175, 215, 255}
		n -= 16
		return rgb(levels[n/36], levels[n/6%6], levels[n%6])
	}
	g := 8 + 10*(n-232)
	return rgb(g, g, g)
}

func rgb(r, g, b int) string {
	clamp := func(v int) int { return min(max(v, 0), 255) }
	return fmt.Sprintf("#%02x%02x%02x", clamp(r), clamp(g), clamp(b))
}

// parseANSI lays frame out on a width×height grid of cells. It applies SGR
// colours (16, 256 and truecolour), bold, dim, underline and reverse video;
// other escape sequences and control characters are ignored. Text past the
// grid is dropped and missing cells are blank.
func parseANSI(frame string, width, height int) [][]cell {
	grid := make([][]cell, height)
	for y := range grid {
		grid[y] = make([]cell, width)
		for x := range grid[y] {
			grid[y][x] = cell{Rune: ' '}
		}
	}
	var pen cell
	x, y := 0, 0
	rs := []rune(frame)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == 0x1b:
			i = skipEscape(rs, i, &pen)
			continue
		case r == '\n':
			x, y = 0, y+1
			continue
		case r == '\r':
			x = 0
			continue
		case r < 0x20 || r == 0x7f:
			continue
		}
		w := ansi.StringWidth(string(r))
		if w == 0 {
			continue
		}
		if y >= height || x+w > width {
			x += w
			continue
		}
		c := pen
		c.Rune, c.Wide = r, w == 2
		grid[y][x] = c
		if w == 2 {
			cont := pen
			cont.Rune = 0
			grid[y][x+1] = cont
		}
		x += w
	}
	return grid
}

// skipEscape consumes the escape sequence starting at rs[i], applying it to
// pen when it is SGR, and returns the index of its last rune.
func skipEscape(rs []rune, i int, pen *cell) int {
	if i+1 >= len(rs) {
		return i
	}
	switch rs[i+1] {
	case '[': // CSI: parameters, intermediates, one final byte
		j := i + 2
		for j < len(rs) && (rs[j] < 0x40 || rs[j] > 0x7e) {
			j++
		}
		if j >= len(rs) {
			return len(rs) - 1
		}
		if rs[j] == 'm' {
			params := string(rs[i+2 : j])
			if !strings.ContainsAny(params, "<=>?") {
				applySGR(pen, params)
			}
		}
		return j
	case ']', 'P', '_', '^': // string sequences end with BEL or ST
		for j := i + 2; j < len(rs); j++ {
			if rs[j] == 0x07 {
				return j
			}
			if rs[j] == 0x1b && j+1 < len(rs) && rs[j+1] == '\\' {
				return j + 1
			}
		}
		return len(rs) - 1
	}
	return i + 1
}

// applySGR applies one SGR parameter string such as "1;38;5;214" to pen.
func applySGR(pen *cell, params string) {
	if params == "" {
		*pen = cell{}
		return
	}
	ps := strings.Split(params, ";")
	num := func(s string) int {
		n, err := strconv.Atoi(s)
		if err != nil {
			return 0
		}
		return n
	}
	for k := 0; k < len(ps); k++ {
		p := ps[k]
		if strings.Contains(p, ":") { // colon form: 38:5:n, 38:2::r:g:b, 38:2:r:g:b, 4:3
			sub := strings.Split(p, ":")
			switch num(sub[0]) {
			case 38, 48, 58:
				var col string
				switch {
				case len(sub) >= 3 && num(sub[1]) == 5:
					col = colour256(num(sub[2]))
				case len(sub) >= 6 && num(sub[1]) == 2:
					col = rgb(num(sub[3]), num(sub[4]), num(sub[5]))
				case len(sub) == 5 && num(sub[1]) == 2:
					col = rgb(num(sub[2]), num(sub[3]), num(sub[4]))
				}
				setColour(pen, num(sub[0]), col)
			case 4:
				pen.Underline = len(sub) < 2 || num(sub[1]) != 0
			}
			continue
		}
		switch n := num(p); {
		case n == 0:
			*pen = cell{}
		case n == 1:
			pen.Bold = true
		case n == 2:
			pen.Dim = true
		case n == 4:
			pen.Underline = true
		case n == 7:
			pen.Reverse = true
		case n == 22:
			pen.Bold, pen.Dim = false, false
		case n == 24:
			pen.Underline = false
		case n == 27:
			pen.Reverse = false
		case n >= 30 && n <= 37:
			pen.FG = ansi16[n-30]
		case n == 39:
			pen.FG = ""
		case n >= 40 && n <= 47:
			pen.BG = ansi16[n-40]
		case n == 49:
			pen.BG = ""
		case n >= 90 && n <= 97:
			pen.FG = ansi16[n-90+8]
		case n >= 100 && n <= 107:
			pen.BG = ansi16[n-100+8]
		case n == 38 || n == 48 || n == 58:
			if k+2 < len(ps) && num(ps[k+1]) == 5 {
				setColour(pen, n, colour256(num(ps[k+2])))
				k += 2
			} else if k+4 < len(ps) && num(ps[k+1]) == 2 {
				setColour(pen, n, rgb(num(ps[k+2]), num(ps[k+3]), num(ps[k+4])))
				k += 4
			} else {
				k = len(ps) // malformed: ignore the rest
			}
		}
	}
}

func setColour(pen *cell, which int, col string) {
	switch which {
	case 38:
		pen.FG = col
	case 48:
		pen.BG = col
	}
}

// colours is what a cell is drawn with once reverse video is applied.
func colours(c cell) (fg, bg string) {
	fg, bg = c.FG, c.BG
	if fg == "" {
		fg = defaultFG
	}
	if c.Reverse {
		fg, bg = bg, fg
		if fg == "" {
			fg = defaultBG
		}
	}
	return fg, bg
}

var xmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

func esc(s string) string { return xmlEscaper.Replace(s) }

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// renderSVG draws grid as a terminal window titled title. Every cell sits on
// a fixed grid (x = padX + col × cellW): backgrounds are rectangles, box-drawing
// and block characters are drawn as shapes so lines always join, and the rest
// is text, one <text> per run of same-styled characters between spaces.
func renderSVG(grid [][]cell, title string) string {
	rows := len(grid)
	cols := 0
	if rows > 0 {
		cols = len(grid[0])
	}
	gridW, gridH := float64(cols)*cellW, float64(rows)*cellH
	w := gridW + 2*padX
	h := titleH + 2*padY + gridH
	top := titleH + padY

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="0 0 %s %s">`+"\n", num(w), num(h), num(w), num(h))
	fmt.Fprintf(&b, `<rect x="0.5" y="0.5" width="%s" height="%s" rx="10" fill="%s" stroke="%s"/>`+"\n", num(w-1), num(h-1), defaultBG, chromeLine)
	fmt.Fprintf(&b, `<path d="M0.5 %s V10.5 A10 10 0 0 1 10.5 0.5 H%s A10 10 0 0 1 %s 10.5 V%s Z" fill="%s"/>`+"\n",
		num(titleH), num(w-10.5), num(w-0.5), num(titleH), chromeBG)
	fmt.Fprintf(&b, `<line x1="0.5" y1="%s" x2="%s" y2="%s" stroke="%s"/>`+"\n", num(titleH), num(w-0.5), num(titleH), chromeLine)
	for i, c := range []string{"#ff5f57", "#febc2e", "#28c840"} {
		fmt.Fprintf(&b, `<circle cx="%s" cy="%s" r="6" fill="%s"/>`+"\n", num(20+float64(i)*20), num(titleH/2), c)
	}
	fmt.Fprintf(&b, `<text x="%s" y="%s" text-anchor="middle" font-family="%s" font-size="13" fill="%s">%s</text>`+"\n",
		num(w/2), num(titleH/2+4.5), fontStack, titleColour, esc(title))

	// Backgrounds: one rectangle per run of cells with the same colour.
	b.WriteString("<g shape-rendering=\"crispEdges\">\n")
	for y, row := range grid {
		for x := 0; x < len(row); {
			_, bg := colours(row[x])
			end := x + 1
			for end < len(row) {
				if _, b2 := colours(row[end]); b2 != bg {
					break
				}
				end++
			}
			if bg != "" {
				fmt.Fprintf(&b, `<rect x="%s" y="%s" width="%s" height="%s" fill="%s"/>`+"\n",
					num(padX+float64(x)*cellW), num(top+float64(y)*cellH), num(float64(end-x)*cellW), num(cellH), bg)
			}
			x = end
		}
	}
	b.WriteString("</g>\n")

	// Box-drawing and block characters.
	b.WriteString(drawShapes(grid, top))

	// Text runs.
	fmt.Fprintf(&b, `<g font-family="%s" font-size="%s">`+"\n", fontStack, num(fontSize))
	for y, row := range grid {
		for x := 0; x < len(row); {
			c := row[x]
			if !isText(c.Rune) {
				x++
				continue
			}
			end := x + 1
			if !c.Wide {
				for end < len(row) && isText(row[end].Rune) && !row[end].Wide && sameStyle(row[end], c) {
					end++
				}
			}
			var run strings.Builder
			for _, rc := range row[x:end] {
				run.WriteRune(rc.Rune)
			}
			fg, _ := colours(c)
			attrs := fmt.Sprintf(` fill="%s"`, fg)
			if c.Bold {
				attrs += ` font-weight="700"`
			}
			if c.Dim {
				attrs += ` fill-opacity="0.55"`
			}
			if c.Underline {
				attrs += ` text-decoration="underline"`
			}
			fmt.Fprintf(&b, `<text x="%s" y="%s"%s>%s</text>`+"\n",
				num(padX+float64(x)*cellW), num(top+float64(y)*cellH+baseline), attrs, esc(run.String()))
			x = end
			if c.Wide {
				x++
			}
		}
	}
	b.WriteString("</g>\n</svg>\n")
	return b.String()
}

// isText reports whether r is drawn as a glyph: not a space, not the second
// half of a wide glyph, and not a character drawn as a shape.
func isText(r rune) bool {
	if r == 0 || r == ' ' {
		return false
	}
	if _, ok := boxArms[r]; ok {
		return false
	}
	_, ok := blocks[r]
	return !ok
}

func sameStyle(a, b cell) bool {
	return a.FG == b.FG && a.BG == b.BG && a.Bold == b.Bold && a.Dim == b.Dim && a.Reverse == b.Reverse && a.Underline == b.Underline
}

// Arms of a box-drawing character.
const (
	armL = 1 << iota
	armR
	armU
	armD
	rounded // the corner is an arc
)

var boxArms = map[rune]int{
	'─': armL | armR, '━': armL | armR, '│': armU | armD, '┃': armU | armD,
	'┌': armR | armD, '┐': armL | armD, '└': armR | armU, '┘': armL | armU,
	'├': armU | armD | armR, '┤': armU | armD | armL, '┬': armL | armR | armD, '┴': armL | armR | armU,
	'┼': armL | armR | armU | armD,
	'╭': armR | armD | rounded, '╮': armL | armD | rounded, '╰': armR | armU | rounded, '╯': armL | armU | rounded,
	'╴': armL, '╶': armR, '╵': armU, '╷': armD,
}

// block is a block element: the part of the cell it fills, in eighths, and
// its opacity.
type block struct {
	x0, y0, x1, y1 float64
	opacity        float64
}

var blocks = map[rune]block{
	'█': {0, 0, 8, 8, 1}, '▇': {0, 1, 8, 8, 1}, '▆': {0, 2, 8, 8, 1}, '▅': {0, 3, 8, 8, 1},
	'▄': {0, 4, 8, 8, 1}, '▃': {0, 5, 8, 8, 1}, '▂': {0, 6, 8, 8, 1}, '▁': {0, 7, 8, 8, 1},
	'▀': {0, 0, 8, 4, 1}, '▌': {0, 0, 4, 8, 1}, '▐': {4, 0, 8, 8, 1}, '▏': {0, 0, 1, 8, 1},
	'░': {0, 0, 8, 8, 0.25}, '▒': {0, 0, 8, 8, 0.5}, '▓': {0, 0, 8, 8, 0.75},
}

// drawShapes draws the grid's box-drawing characters as strokes through the
// cell centres, merged into one path per colour, and its block elements as
// rectangles.
func drawShapes(grid [][]cell, top float64) string {
	type key struct {
		colour string
		dim    bool
	}
	paths := map[key]*strings.Builder{}
	var order []key
	pathFor := func(k key) *strings.Builder {
		if p, ok := paths[k]; ok {
			return p
		}
		p := &strings.Builder{}
		paths[k] = p
		order = append(order, k)
		return p
	}
	var rects strings.Builder
	for y, row := range grid {
		y0 := top + float64(y)*cellH
		cy := y0 + cellH/2
		for x := 0; x < len(row); x++ {
			c := row[x]
			fg, _ := colours(c)
			x0 := padX + float64(x)*cellW
			cx := x0 + cellW/2
			if bl, ok := blocks[c.Rune]; ok {
				op := bl.opacity
				if c.Dim {
					op *= 0.55
				}
				attr := ""
				if op != 1 {
					attr = fmt.Sprintf(` fill-opacity="%s"`, num(op))
				}
				fmt.Fprintf(&rects, `<rect x="%s" y="%s" width="%s" height="%s" fill="%s"%s/>`+"\n",
					num(x0+bl.x0*cellW/8), num(y0+bl.y0*cellH/8), num((bl.x1-bl.x0)*cellW/8), num((bl.y1-bl.y0)*cellH/8), fg, attr)
				continue
			}
			arms, ok := boxArms[c.Rune]
			if !ok {
				continue
			}
			p := pathFor(key{fg, c.Dim})
			if arms&rounded != 0 {
				const r = 5.0
				hx := x0 // horizontal arm's far end
				if arms&armR != 0 {
					hx = x0 + cellW
				}
				vy := y0 // vertical arm's far end
				if arms&armD != 0 {
					vy = y0 + cellH
				}
				sx, sy := 1.0, 1.0
				if hx < cx {
					sx = -1
				}
				if vy < cy {
					sy = -1
				}
				fmt.Fprintf(p, "M%s %sH%sQ%s %s %s %sV%s",
					num(hx), num(cy), num(cx+sx*r), num(cx), num(cy), num(cx), num(cy+sy*r), num(vy))
				continue
			}
			if arms&(armL|armR) != 0 {
				start := cx
				if arms&armL != 0 {
					start = x0
				}
				end := cx
				if arms&armR != 0 {
					end = x0 + cellW
				}
				fmt.Fprintf(p, "M%s %sH%s", num(start), num(cy), num(end))
			}
			if arms&(armU|armD) != 0 {
				start := cy
				if arms&armU != 0 {
					start = y0
				}
				end := cy
				if arms&armD != 0 {
					end = y0 + cellH
				}
				fmt.Fprintf(p, "M%s %sV%s", num(cx), num(start), num(end))
			}
		}
	}
	var b strings.Builder
	b.WriteString(rects.String())
	for _, k := range order {
		op := ""
		if k.dim {
			op = ` stroke-opacity="0.55"`
		}
		fmt.Fprintf(&b, `<path d="%s" fill="none" stroke="%s" stroke-width="1.3" stroke-linecap="square"%s/>`+"\n",
			paths[k].String(), k.colour, op)
	}
	return b.String()
}
