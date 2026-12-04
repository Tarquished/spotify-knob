package osd

import (
	"image"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font"
)

// A line just too long for one row must split into two rows of similar
// length, not a full row and a lone word.
func TestWrapWordsBalancesRows(t *testing.T) {
	w := newTestPanel()
	face := w.fonts.face(semibold, 16)
	spaceW := measure(face, " ")
	text := strings.Fields("In the deepest ocean, the bottom of the sea")
	full := measure(face, strings.Join(text, " "))

	words := timeWords(text, 0, 5*time.Second)
	maxW := full - measure(face, "sea") // greedy would leave "sea" alone
	greedy := greedyRows(words, measureAll(face, words), maxW, spaceW)
	rows := wrapWords(face, words, maxW, spaceW)

	if len(rows) != len(greedy) {
		t.Fatalf("want the greedy row count %d, got %d", len(greedy), len(rows))
	}
	if len(rows) != 2 {
		t.Fatalf("want 2 rows, got %d", len(rows))
	}
	if n := len(rows[1].words); n < 3 {
		t.Fatalf("want a balanced second row, got %d word(s)", n)
	}
	for _, r := range rows {
		last := r.words[len(r.words)-1]
		if last.x+last.w > maxW+0.01 {
			t.Fatalf("row wider than maxW: %v > %v", last.x+last.w, maxW)
		}
	}
}

func measureAll(face font.Face, words []wordSpan) []float64 {
	out := make([]float64, len(words))
	for i, ws := range words {
		out[i] = measure(face, ws.text)
	}
	return out
}

// Header controls appear on hover, linger briefly after the pointer leaves,
// then fade; calm mode snaps instead of easing.
func TestChromeFollowsHover(t *testing.T) {
	w := newTestPanel()
	w.win = &lyricsWin{w: 430, h: 540}
	now := time.Now()

	w.hovering = true
	for i := 0; i < 30; i++ {
		now = now.Add(20 * time.Millisecond)
		w.advance(now)
	}
	if w.chromeLevel < 0.95 {
		t.Fatalf("want controls shown while hovering, got %v", w.chromeLevel)
	}

	w.hovering = false
	w.advance(now.Add(lyrChromeLinger / 2))
	if w.chromeLevel < 0.95 {
		t.Fatalf("want controls to linger after the pointer leaves, got %v", w.chromeLevel)
	}
	now = now.Add(lyrChromeLinger)
	for i := 0; i < 40; i++ {
		now = now.Add(20 * time.Millisecond)
		w.advance(now)
	}
	if w.chromeLevel > 0.05 {
		t.Fatalf("want controls hidden after the linger, got %v", w.chromeLevel)
	}

	w.opts.ReduceMotion = true
	w.hovering = true
	w.advance(now.Add(time.Millisecond))
	if w.chromeLevel != 1 {
		t.Fatalf("want an instant snap while calm, got %v", w.chromeLevel)
	}
}

// Intro dots show through a long intro, fade over its last second, and are
// absent for a short intro or once singing has started.
func TestIntroDots(t *testing.T) {
	w := newTestPanel()
	now := time.Now()
	w.track = LyricsTrack{URI: "u", Position: 2 * time.Second, PositionAt: now}
	w.doc = &LyricDoc{Synced: true, Lines: []LyricLine{{At: 10 * time.Second, Text: "a"}}}

	if got := w.introDots(now); got != 1 {
		t.Fatalf("want full dots early in the intro, got %v", got)
	}
	w.track.Position = 9500 * time.Millisecond
	if got := w.introDots(now); got < 0.4 || got > 0.6 {
		t.Fatalf("want half-faded dots 0.5s before the first line, got %v", got)
	}
	w.track.Position = 11 * time.Second
	if got := w.introDots(now); got != 0 {
		t.Fatalf("want no dots once singing started, got %v", got)
	}
	w.track.Position = 0
	w.doc.Lines[0].At = time.Second
	if got := w.introDots(now); got != 0 {
		t.Fatalf("want no dots for a 1s intro, got %v", got)
	}
}

// A bright cover becomes a dark ambient backdrop, so white text stays legible.
func TestAmbientBackdropIsDarkForBrightCovers(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = 245, 240, 230, 255
	}
	bg := buildAmbientBackground(src, 40, 40)
	var sum float64
	for i := 0; i < len(bg.Pix); i += 4 {
		sum += luma(bg.Pix[i], bg.Pix[i+1], bg.Pix[i+2])
	}
	if avg := sum / float64(len(bg.Pix)/4); avg > ambientLuma+0.03 {
		t.Fatalf("want a dark backdrop for a white cover, got average luma %v", avg)
	}
}
