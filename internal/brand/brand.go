// Package brand draws the TapSift logo: a DOS-style setup dialog in which log
// pieces fall into place to spell TAPSIFT while noise drains through a sieve.
//
// Everything here is pure and deterministic. Frame n always renders the same
// lines, so the splash, help banner and README share one source of truth.
package brand

import (
	"fmt"
	"strings"
	"time"
)

// Tagline is the line shown under the logo once the word has landed.
const Tagline = "Mobile logs, sifted."

// Frames is the length of the logo animation. Frame clamps later frames to the last one.
const Frames = 40

// FrameInterval is the intended time between animation frames.
const FrameInterval = 50 * time.Millisecond

// Kind tells a renderer how to style a span.
type Kind uint8

const (
	Plain  Kind = iota // status text and empty space
	Border             // dialog frame
	Shadow             // dialog drop shadow
	Signal             // wordmark pixels
	Dust               // noise draining through the sieve
	Floor              // the sieve
	Bar                // filled part of the progress bar
	Track              // empty part of the progress bar
)

// Span is a run of single-width cells that share one Kind.
type Span struct {
	Text string
	Kind Kind
}

// Line is one terminal row of the logo.
type Line []Span

// String returns the line without styling.
func (l Line) String() string {
	var b strings.Builder
	for _, s := range l {
		b.WriteString(s.Text)
	}
	return b.String()
}

// Width is the line width in terminal cells. Every rune used here is single width.
func (l Line) Width() int { return len([]rune(l.String())) }

func (l *Line) add(text string, kind Kind) {
	if text == "" {
		return
	}
	if n := len(*l); n > 0 && (*l)[n-1].Kind == kind {
		(*l)[n-1].Text += text
		return
	}
	*l = append(*l, Span{text, kind})
}

// Playfield geometry in pixels. Each terminal cell stacks two pixels (half blocks).
const (
	fieldW   = 33
	fieldH   = 12
	restY    = 4 // even, so the landed word is cell-aligned
	floorY   = fieldH - 1
	letters  = "TAPSIFT"
	barWidth = 26
	inner    = fieldW + 2 // dialog interior width
)

// DialogWidth and DialogHeight are the size of every Dialog result, shadow included.
const (
	DialogWidth  = inner + 4
	DialogHeight = fieldH/2 + 6
)

var glyphs = map[byte][5]string{
	'T': {"###", ".#.", ".#.", ".#.", ".#."},
	'A': {"###", "#.#", "###", "#.#", "#.#"},
	'P': {"###", "#.#", "###", "#..", "#.."},
	'S': {"###", "#..", "###", "..#", "###"},
	'I': {"###", ".#.", ".#.", ".#.", "###"},
	'F': {"###", "#..", "##.", "#..", "#.."},
}

// Wordmark is the TAPSIFT wordmark in half blocks, 27 cells wide.
var Wordmark = wordmark()

func wordmark() [3]string {
	var out [3]string
	for row := range out {
		var b strings.Builder
		for i := 0; i < len(letters); i++ {
			if i > 0 {
				b.WriteByte(' ')
			}
			g := glyphs[letters[i]]
			for c := 0; c < 3; c++ {
				top := g[2*row][c] == '#'
				bottom := 2*row+1 < 5 && g[2*row+1][c] == '#'
				b.WriteRune(halfBlock(top, bottom))
			}
		}
		out[row] = b.String()
	}
	return out
}

func halfBlock(top, bottom bool) rune {
	switch {
	case top && bottom:
		return '█'
	case top:
		return '▀'
	case bottom:
		return '▄'
	}
	return ' '
}

// Banner is the wordmark and tagline as plain text, for help output.
func Banner() string {
	return strings.Join(Wordmark[:], "\n") + "\n" + Tagline + "\n"
}

// ---------------------------------------------------------------- simulation

var (
	bottomOrder = [...]int{3, 0, 5, 1, 6, 2, 4}
	topOrder    = [...]int{1, 4, 0, 6, 2, 5, 3}
	sideOffsets = [...]int{-4, 3, -2, 4, 0, -3, 2}
)

type piece struct {
	letter, r0, r1 int // glyph rows r0..r1
	x, tx, y, ty   int // current and target left column / top row
	spawn          int
	landed         bool
}

type grain struct{ x, y int }

type state struct {
	pieces []piece
	dust   []grain
	frame  int
	doneAt int // first frame with every piece landed, or -1
	rng    uint32
}

func newState() *state {
	s := &state{doneAt: -1, rng: 0x7a95f1}
	add := func(order [7]int, r0, r1, first int) {
		for k, li := range order {
			tx := 3 + li*4
			s.pieces = append(s.pieces, piece{
				letter: li, r0: r0, r1: r1,
				x: min(max(tx+sideOffsets[k], 0), fieldW-3), tx: tx,
				y: -(r1 - r0 + 1), ty: restY + r0,
				spawn: first + 2*k,
			})
		}
	}
	add(bottomOrder, 2, 4, 1)
	add(topOrder, 0, 1, 15)
	return s
}

func (s *state) rand(n int) int {
	s.rng = s.rng*1664525 + 1013904223
	return int(s.rng>>16) % n
}

func (s *state) step() {
	f := s.frame
	landed := 0
	for i := range s.pieces {
		p := &s.pieces[i]
		if p.landed {
			landed++
			continue
		}
		if f < p.spawn {
			continue
		}
		if p.x != p.tx { // drift into its column while falling
			p.x += min(max(p.tx-p.x, -1), 1)
		}
		if p.y < p.ty {
			p.y++
		}
		if p.y == p.ty && p.x == p.tx {
			p.landed = true
			landed++
		}
	}
	if landed == len(s.pieces) && s.doneAt < 0 {
		s.doneAt = f + 1
	}
	kept := s.dust[:0]
	for _, d := range s.dust { // noise falls twice as fast and drains away
		if d.y += 2; d.y < fieldH {
			kept = append(kept, d)
		}
	}
	s.dust = kept
	if f >= 3 && s.doneAt < 0 {
		for range 2 {
			s.dust = append(s.dust, grain{s.rand(fieldW), -s.rand(2)})
		}
	}
	s.frame++
}

func run(n int) *state {
	s := newState()
	for s.frame < min(max(n, 0), Frames) {
		s.step()
	}
	return s
}

func (s *state) done() bool { return s.doneAt >= 0 && s.frame >= s.doneAt }

func (s *state) progress() int {
	n := 0
	for _, p := range s.pieces {
		if p.landed {
			n++
		}
	}
	return n * 100 / len(s.pieces)
}

func (s *state) signal(x, y int) bool {
	if s.done() && s.frame-s.doneAt < 4 && (s.frame-s.doneAt)%2 == 0 {
		return false // blink twice on landing
	}
	for _, p := range s.pieces {
		if s.frame <= p.spawn {
			continue
		}
		r, c := p.r0+y-p.y, x-p.x
		if r >= p.r0 && r <= p.r1 && c >= 0 && c < 3 && glyphs[letters[p.letter]][r][c] == '#' {
			return true
		}
	}
	return false
}

func (s *state) dusty(x, y int) bool {
	for _, d := range s.dust {
		if d.x == x && (d.y == y || d.y+1 == y) {
			return true
		}
	}
	return false
}

func (s *state) field() [fieldH / 2]Line {
	var rows [fieldH / 2]Line
	for cy := range rows {
		top, bottom := 2*cy, 2*cy+1
		for x := 0; x < fieldW; x++ {
			st, sb := s.signal(x, top), s.signal(x, bottom)
			switch {
			case st || sb:
				rows[cy].add(string(halfBlock(st, sb)), Signal)
			case bottom == floorY && x%2 == 0:
				rows[cy].add("▄", Floor)
			case s.dusty(x, top) || s.dusty(x, bottom):
				rows[cy].add("░", Dust)
			default:
				rows[cy].add(" ", Plain)
			}
		}
	}
	return rows
}

func (s *state) status() string {
	if s.done() {
		return Tagline
	}
	return "Sifting logs" + strings.Repeat(".", s.frame/4%4)
}

// ---------------------------------------------------------------- dialog

// Dialog renders animation frame n as the full setup dialog with its shadow.
// Every line is DialogWidth cells wide and there are DialogHeight lines.
func Dialog(n int) []Line {
	s := run(n)
	field := s.field()
	rows := make([]Line, 0, DialogHeight)
	rows = append(rows, s.top())
	rows = append(rows, boxed(Line{{pad(s.status(), fieldW), Plain}}), boxed(Line{{pad("", fieldW), Plain}}))
	for _, row := range field {
		rows = append(rows, boxed(row))
	}
	rows = append(rows, boxed(s.bar()))
	return append(rows, s.bottom()...)
}

// Static is the resting logo: the final dialog without the empty fall space.
func Static() []Line {
	all := Dialog(Frames)
	out := make([]Line, 0, len(all))
	for i, line := range all {
		if i >= 3 && i < 3+fieldH/2 && strings.TrimSpace(line.String()[len("║ "):]) == "║▒▒" {
			continue // a playfield row with nothing in it
		}
		out = append(out, line)
	}
	return out
}

// PlainText renders lines without styling, one per row, trailing spaces trimmed.
func PlainText(lines []Line) string {
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(strings.TrimRight(line.String(), " "))
		b.WriteByte('\n')
	}
	return b.String()
}

func (s *state) top() Line {
	return Line{{"╔" + strings.Repeat("═", inner) + "╗", Border}, {"  ", Plain}}
}

func (s *state) bottom() []Line {
	return []Line{
		{{"╚" + strings.Repeat("═", inner) + "╝", Border}, {"▒▒", Shadow}},
		{{"  ", Plain}, {strings.Repeat("▒", inner+2), Shadow}},
	}
}

func (s *state) bar() Line {
	p := s.progress()
	if s.done() {
		p = 100
	}
	fill := p * barWidth / 100
	var l Line
	l.add(strings.Repeat("█", fill), Bar)
	l.add(strings.Repeat("░", barWidth-fill), Track)
	l.add(pad(fmt.Sprintf(" %3d%%", p), fieldW-barWidth), Plain)
	return l
}

func boxed(content Line) Line {
	l := Line{{"║", Border}, {" ", Plain}}
	for _, s := range content {
		l.add(s.Text, s.Kind)
	}
	l.add(" ", Plain)
	l.add("║", Border)
	l.add("▒▒", Shadow)
	return l
}

func pad(s string, width int) string {
	return s + strings.Repeat(" ", max(0, width-len([]rune(s))))
}
