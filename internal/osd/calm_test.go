package osd

import (
	"image"
	"image/color"
	"testing"
	"time"
)

// ReduceMotion leaves a plain panel: no colour drift, no instrumental wash,
// and no continuous repainting just for a pulse.
func TestReduceMotionSilencesTheDecorativeEffects(t *testing.T) {
	w := newTestPanel()
	w.win = &lyricsWin{w: 430, h: 540}
	w.opts.ReduceMotion = true
	w.accent = color.RGBA{R: 10, G: 20, B: 30, A: 255}
	w.lastArt = &artwork{accent: w.accent, accents: []color.RGBA{
		{R: 200, A: 255}, {B: 200, A: 255},
	}}
	w.track = LyricsTrack{
		URI: "u", Duration: time.Minute, Position: 2 * time.Second,
		PositionAt: time.Now(), Playing: true,
	}
	w.doc = &LyricDoc{Synced: true, Lines: []LyricLine{
		{At: 30 * time.Second, Text: "a"}, {At: 31 * time.Second, Text: "b"},
		{At: 32 * time.Second, Text: "c"}, {At: 33 * time.Second, Text: "d"},
	}}
	w.docKey = "u"
	w.state = docReady
	w.pulsePeriod = pulsePeriodFor(w.doc.Lines)

	if got := w.liveAccent(time.Now()); got != w.accent {
		t.Fatalf("want the static accent while calm, got %v", got)
	}

	// 2s into a 30s intro is a long gap; calm must keep the wash down.
	now := time.Now()
	for i := 0; i < 50; i++ {
		now = now.Add(20 * time.Millisecond)
		w.advance(now)
	}
	if w.restLevel != 0 {
		t.Fatalf("want no instrumental wash while calm, got restLevel %v", w.restLevel)
	}

	// Once everything has settled - including the ordinary scroll, which
	// eases into place whether or not the panel is calm - nothing
	// decorative should keep asking for frames.
	w.scroll = w.scrollTo
	w.dirty = false
	w.lastPulseTick = time.Time{}
	w.advance(now.Add(20 * time.Millisecond))
	if w.dirty {
		t.Fatal("want no repaint requested for the pulse while calm")
	}
}

func TestCalmFollowsReduceMotion(t *testing.T) {
	w := newTestPanel()
	if w.calm() {
		t.Fatal("the zero value must keep the effects on")
	}
	w.opts.ReduceMotion = true
	if !w.calm() {
		t.Fatal("ReduceMotion should calm the panel")
	}
}

// A synced song's first line has to be able to reach the reading anchor -
// with a floor of zero it sat in the top edge's fade, dimmed even while it
// was the line being sung. Plain-text lyrics keep starting flush at the top.
func TestFirstLineCanReachTheReadingAnchor(t *testing.T) {
	w := newTestPanel()
	w.win = &lyricsWin{w: 430, h: 540}
	w.doc = &LyricDoc{Synced: true, Lines: []LyricLine{
		{At: 10 * time.Second, Text: "first"}, {At: 14 * time.Second, Text: "second"},
	}}
	w.docKey = "u"
	w.layout()

	want := w.anchorFor(0)
	if want >= 0 {
		t.Fatalf("test setup: the first line's anchor should be above zero scroll, got %v", want)
	}
	if got := w.clampScroll(want); got != want {
		t.Fatalf("synced: want the first line's anchor %v kept, got %v", want, got)
	}
	if got := w.anchorFor(-1); got != want {
		t.Fatalf("before the first line, want it already waiting at the anchor (%v), got %v", want, got)
	}

	w.doc.Synced = false
	if got := w.clampScroll(want); got != 0 {
		t.Fatalf("plain text: want the floor at zero, got %v", got)
	}
}

// A new song's words appear already in place instead of sliding there.
func TestNewLyricsLandInPlace(t *testing.T) {
	w := newTestPanel()
	w.win = &lyricsWin{w: 430, h: 540}
	w.track = LyricsTrack{URI: "u", Duration: time.Minute, Position: 15 * time.Second, PositionAt: time.Now()}
	w.apply(nil, lyricsCmd{kind: lcDoc, key: "u", state: docReady, doc: &LyricDoc{Synced: true, Lines: []LyricLine{
		{At: 0, Text: "a"}, {At: 5 * time.Second, Text: "b"}, {At: 10 * time.Second, Text: "c"},
		{At: 14 * time.Second, Text: "d"},
	}}})
	w.advance(time.Now())
	if w.scroll != w.scrollTo {
		t.Fatalf("want the scroll snapped to its target, got scroll=%v scrollTo=%v", w.scroll, w.scrollTo)
	}
}

func TestSmoothstep(t *testing.T) {
	if smoothstep(0.2, 0.6, 0.1) != 0 || smoothstep(0.2, 0.6, 0.9) != 1 {
		t.Fatal("want 0 below and 1 above the edges")
	}
	if m := smoothstep(0.2, 0.6, 0.4); m < 0.49 || m > 0.51 {
		t.Fatalf("want 0.5 halfway, got %v", m)
	}
}

// A white strip of a cover has no colour of its own; it must take the whole
// cover's accent, not drift the journey to the generic fallback green.
func TestAccentJourneyColourlessStripsUseTheWholeCover(t *testing.T) {
	const w, h = 240, 60
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	blue := color.RGBA{R: 40, G: 60, B: 220, A: 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{R: 250, G: 250, B: 250, A: 255}
			if x >= w*5/6 {
				c = blue
			}
			src.SetRGBA(x, y, c)
		}
	}
	stops := accentJourney(src)
	whole := accentFrom(src)
	if whole == colAccentFallback {
		t.Fatal("test setup: the cover as a whole should have a real accent")
	}
	if stops[0] != whole {
		t.Fatalf("want the white strip to take the cover's accent %v, got %v", whole, stops[0])
	}
}

// The scaler that bakes the wash in: a fully transparent source must leave
// the background untouched, and an opaque one must cover it.
func TestUpscaleOver(t *testing.T) {
	dst := image.NewRGBA(image.Rect(0, 0, 40, 40))
	for i := range dst.Pix {
		dst.Pix[i] = 100
	}
	before := append([]byte(nil), dst.Pix...)
	upscaleOver(dst, image.NewRGBA(image.Rect(0, 0, 7, 7)), 8)
	if string(before) != string(dst.Pix) {
		t.Fatal("a transparent source must not change the destination")
	}

	src := image.NewRGBA(image.Rect(0, 0, 7, 7))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = 255, 0, 0, 255
	}
	upscaleOver(dst, src, 8)
	if c := dst.RGBAAt(20, 20); c.R < 250 || c.G > 5 || c.A < 250 {
		t.Fatalf("an opaque source should cover the destination, got %v", c)
	}
}

// The wash is rebuilt at most once per washStep, and not at all while it is
// down.
func TestBackdropCachesTheWash(t *testing.T) {
	w := panelForBench()
	w.track.Playing = false
	bg := w.cardBackground(400, 500)

	w.restLevel = 0
	if got := w.backdrop(400, 500, w.accent); got != bg {
		t.Fatal("with no wash up, want the plain background itself")
	}
	w.restLevel = 1
	a := w.backdrop(400, 500, w.accent)
	if a == bg {
		t.Fatal("with the wash up, want a separate image, not the background")
	}
	b := w.backdrop(400, 500, w.accent)
	if !rgbaEqual(a, b) || w.lc.washImg != b {
		t.Fatal("same moment, same level: want the cached wash reused")
	}
}
