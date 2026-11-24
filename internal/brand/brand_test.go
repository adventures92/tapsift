package brand

import (
	"os"
	"strings"
	"testing"
)

func TestWordmarkSpellsTapsift(t *testing.T) {
	want := [3]string{
		"▀█▀ █▀█ █▀█ █▀▀ ▀█▀ █▀▀ ▀█▀",
		" █  █▀█ █▀▀ ▀▀█  █  █▀   █ ",
		" ▀  ▀ ▀ ▀   ▀▀▀ ▀▀▀ ▀    ▀ ",
	}
	if Wordmark != want {
		t.Fatalf("wordmark changed:\n%s", strings.Join(Wordmark[:], "\n"))
	}
	if !strings.HasPrefix(Banner(), want[0]) || !strings.HasSuffix(Banner(), Tagline+"\n") {
		t.Fatalf("banner = %q", Banner())
	}
}

func TestDialogKeepsItsShapeOnEveryFrame(t *testing.T) {
	for n := -2; n <= Frames+5; n++ {
		lines := Dialog(n)
		if len(lines) != DialogHeight {
			t.Fatalf("frame %d has %d lines, want %d", n, len(lines), DialogHeight)
		}
		for i, line := range lines {
			if line.Width() != DialogWidth {
				t.Fatalf("frame %d line %d is %d cells wide, want %d: %q", n, i, line.Width(), DialogWidth, line.String())
			}
		}
	}
}

func TestAnimationIsDeterministicAndFinishes(t *testing.T) {
	if PlainText(Dialog(17)) != PlainText(Dialog(17)) {
		t.Fatal("the same frame rendered differently")
	}
	last := -1
	for n := 0; n <= Frames; n++ {
		s := run(n)
		if p := s.progress(); p < last {
			t.Fatalf("progress went backwards at frame %d: %d < %d", n, p, last)
		} else {
			last = p
		}
	}
	s := run(Frames)
	if !s.done() || s.progress() != 100 || len(s.dust) != 0 && s.frame-s.doneAt > 6 {
		t.Fatalf("animation did not settle: done=%v progress=%d dust=%d", s.done(), s.progress(), len(s.dust))
	}
	if PlainText(Dialog(Frames)) != PlainText(Dialog(Frames+100)) {
		t.Fatal("frames past the end must hold the final frame")
	}
	if strings.Contains(PlainText(Dialog(0)), "▀█▀") {
		t.Fatal("the first frame should start with an empty playfield")
	}
	if !strings.Contains(PlainText(Dialog(10)), "░") {
		t.Fatal("noise should be draining while pieces fall")
	}
}

func TestFinalFrameShowsTheWordmarkOnTheSieve(t *testing.T) {
	text := PlainText(Dialog(Frames))
	for _, row := range Wordmark {
		if !strings.Contains(text, strings.TrimRight(row, " ")) {
			t.Fatalf("final frame lacks wordmark row %q:\n%s", row, text)
		}
	}
	if !strings.Contains(text, Tagline) || !strings.Contains(text, "100%") || !strings.Contains(text, "▄ ▄ ▄") {
		t.Fatalf("final frame lacks tagline, full bar or sieve:\n%s", text)
	}
}

func TestStaticDropsTheEmptyFallSpace(t *testing.T) {
	static := Static()
	if len(static) != DialogHeight-2 {
		t.Fatalf("static logo has %d lines, want %d:\n%s", len(static), DialogHeight-2, PlainText(static))
	}
	for _, line := range static {
		if line.Width() != DialogWidth {
			t.Fatalf("static line is %d wide: %q", line.Width(), line.String())
		}
	}
}

// The README shows the static logo. Keep it in sync with the renderer.
func TestReadmeShowsTheCurrentLogo(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Skip("README not available:", err)
	}
	if !strings.Contains(string(readme), PlainText(Static())) {
		t.Fatalf("README logo is out of date; replace it with:\n%s", PlainText(Static()))
	}
}
