package osd

import (
	"image"
	"testing"
	"time"
)

// Folding goes to strip height and back to exactly the height it had; while
// folded, the height worth saving is still the full one.
func TestStripFoldsAndUnfolds(t *testing.T) {
	w := panelForBench()
	w.win.h = 500
	now := time.Now()

	w.toggleStrip(now)
	if !w.strip || w.fullH != 500 {
		t.Fatalf("want folding toward strip from 500, got strip=%v fullH=%d", w.strip, w.fullH)
	}
	w.stepMorph(now.Add(lyrMorphDur / 2))
	if w.win.h >= 500 || w.win.h <= w.stripWinH() {
		t.Fatalf("want a height part way there mid-fold, got %d", w.win.h)
	}
	w.stepMorph(now.Add(lyrMorphDur + time.Millisecond))
	if w.win.h != w.stripWinH() || !w.morphAt.IsZero() {
		t.Fatalf("want strip height %d once folded, got %d", w.stripWinH(), w.win.h)
	}
	if w.savedH() != 500 {
		t.Fatalf("want the full height saved while folded, got %d", w.savedH())
	}

	now = now.Add(time.Second)
	w.toggleStrip(now)
	w.stepMorph(now.Add(lyrMorphDur + time.Millisecond))
	if w.strip || w.win.h != 500 {
		t.Fatalf("want unfolded back to 500, got strip=%v h=%d", w.strip, w.win.h)
	}
}

func TestStripFoldIsInstantWhenCalm(t *testing.T) {
	w := panelForBench()
	w.opts.ReduceMotion = true
	w.toggleStrip(time.Now())
	if w.win.h != w.stripWinH() || !w.morphAt.IsZero() {
		t.Fatal("want an instant fold with motion off")
	}
}

// The fold shows the outgoing layout fading out, then nothing, then the
// incoming layout fading in.
func TestFoldContentPhases(t *testing.T) {
	w := panelForBench()
	now := time.Now()
	w.toggleStrip(now)
	at := func(f float64) (bool, float64) {
		return w.contentPhase(now.Add(time.Duration(f * float64(lyrMorphDur))))
	}
	if s, a := at(0.05); s || a <= 0 || a >= 1 {
		t.Fatalf("early: want the full layout fading out, got strip=%v a=%v", s, a)
	}
	if _, a := at(0.5); a != 0 {
		t.Fatalf("middle: want no content while the card resizes, got %v", a)
	}
	if s, a := at(0.9); !s || a <= 0 || a >= 1 {
		t.Fatalf("late: want the strip fading in, got strip=%v a=%v", s, a)
	}
}

// Folded, the strip is all handle except its close button.
func TestStripHitZones(t *testing.T) {
	w := panelForBench()
	w.strip = true
	w.win.h = w.stripWinH()
	x, y, _ := w.stripClose()
	if z := w.hitZone(int(x), int(y)); z != zoneClose {
		t.Fatalf("want close at the strip's close button, got %v", z)
	}
	if z := w.hitZone(150, int(y)); z != zoneHeader {
		t.Fatalf("want the strip's body to drag, got %v", z)
	}
	if z := w.hitZone(w.win.w-3, w.win.h-3); z != zoneHeader {
		t.Fatalf("want no resize grip on the strip, got %v", z)
	}
}

// The strip renders in every state it can be in without panicking.
func TestStripRenders(t *testing.T) {
	for _, pos := range []time.Duration{10 * time.Second, 90 * time.Second, 97 * time.Second, 200 * time.Second} {
		w := panelForBench()
		w.strip = true
		w.win.h = w.stripWinH()
		w.track.Position, w.track.PositionAt = pos, time.Now()
		w.advance(time.Now())
		w.render()
		w.volValue, w.volLevel = 40, 1
		w.render()
	}
	w := panelForBench()
	w.strip = true
	w.win.h = w.stripWinH()
	w.doc, w.state = nil, docLoading
	w.render()
}

// Paused, the panel eases into its paused look; playing again, back out.
func TestPauseLevelFollowsPlayback(t *testing.T) {
	w := panelForBench()
	w.track.URI = "u"
	w.track.Playing = false
	now := time.Now()
	for i := 0; i < 40; i++ {
		now = now.Add(20 * time.Millisecond)
		w.advance(now)
	}
	if w.pauseLevel < 0.95 {
		t.Fatalf("want the paused look, got %v", w.pauseLevel)
	}
	w.track.Playing = true
	w.track.PositionAt = now
	for i := 0; i < 40; i++ {
		now = now.Add(20 * time.Millisecond)
		w.advance(now)
	}
	if w.pauseLevel > 0.05 {
		t.Fatalf("want the paused look gone, got %v", w.pauseLevel)
	}
	w.render()
}

func TestLineProgress(t *testing.T) {
	w := panelForBench() // lines every 4s from 80s
	if got := w.lineProgress(2, 90*time.Second); got < 0.45 || got > 0.55 {
		t.Fatalf("want about half way through a 4s line 2s in, got %v", got)
	}
	if got := w.lineProgress(2, 70*time.Second); got != 0 {
		t.Fatalf("want 0 before the line, got %v", got)
	}
	if got := w.lineProgress(-1, 90*time.Second); got != 0 {
		t.Fatalf("want 0 for no line, got %v", got)
	}
}

func TestNextWords(t *testing.T) {
	lines := []LyricLine{{Text: "a"}, {Text: " "}, {Text: ""}, {Text: "b"}}
	if got := nextWords(lines, 1); got != "b" {
		t.Fatalf("want the next sung line, got %q", got)
	}
	if got := nextWords(lines, 4); got != "" {
		t.Fatalf("want nothing past the end, got %q", got)
	}
}

// A pending track card runs the loading shimmer; a settled one does not.
func TestPendingTrackShimmers(t *testing.T) {
	o := testOSD()
	o.apply(event{typ: evTrack, kind: KindTrack, pending: true}, nil)
	st, _, _ := o.advance(o.phaseStart.Add(enterDur + 300*time.Millisecond))
	first := st.shimmer
	st, _, _ = o.advance(o.phaseStart.Add(enterDur + 700*time.Millisecond))
	if first == st.shimmer {
		t.Fatal("want the shimmer moving while the track is pending")
	}
	o.content.pending = false
	st, _, _ = o.advance(o.phaseStart.Add(enterDur + 900*time.Millisecond))
	if st.shimmer != 0 {
		t.Fatalf("want no shimmer once the track is known, got %v", st.shimmer)
	}
}

// Two quick presses on the header fold the panel; a press that dragged does
// not count toward a double-click.
func TestHeaderDoubleClickFolds(t *testing.T) {
	w := newTestPanel()
	w.win = &lyricsWin{w: 430, h: 540, visible: true}
	w.track = LyricsTrack{Title: "T", Artist: "A"}
	hx, hy := 200, int(w.px(lyrMargin)+w.px(60))
	if z := w.hitZone(hx, hy); z != zoneHeader {
		t.Fatalf("setup: want the header at (%d,%d), got %v", hx, hy, z)
	}

	w.onMouseDown(hx, hy)
	w.onMouseUp()
	w.onMouseDown(hx, hy)
	if !w.strip {
		t.Fatal("want a double-click on the header to fold the panel")
	}

	w2 := newTestPanel()
	w2.win = &lyricsWin{w: 430, h: 540, visible: true}
	w2.onMouseDown(hx, hy)
	w2.headerDownAt = time.Time{} // what a drag between the presses does
	w2.onMouseUp()
	w2.onMouseDown(hx, hy)
	if w2.strip {
		t.Fatal("want no fold when the first press turned into a drag")
	}
}

// The strip's record is the cover cut round: corners clear, centre solid,
// and turning it moves the picture.
func TestDiscImage(t *testing.T) {
	w := panelForBench()
	src := image.NewRGBA(image.Rect(0, 0, 40, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			i := y*src.Stride + x*4
			src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = uint8(x*6), uint8(y*6), 90, 255
		}
	}
	w.lastArt.img = src
	d := w.discImage(20, 0, w.accent)
	if d.Pix[3] != 0 {
		t.Fatal("want the record's corner clear")
	}
	c := d.PixOffset(20, 20)
	if d.Pix[c+3] != 255 {
		t.Fatal("want the record solid at its centre")
	}
	a := append([]uint8(nil), d.Pix...)
	w.discImage(20, 1, w.accent)
	if string(a) == string(w.discLayer.Pix) {
		t.Fatal("want turning the record to move the picture")
	}
	w.lastArt.img = nil
	if n := w.discImage(20, 0, w.accent); n.Pix[n.PixOffset(30, 20)+3] != 255 {
		t.Fatal("want a placeholder record with no cover")
	}
}

// Folded and playing, the strip keeps repainting so the record turns.
func TestStripKeepsTurning(t *testing.T) {
	w := panelForBench()
	w.strip = true
	w.win.h = w.stripWinH()
	w.pulsePeriod = 0
	now := time.Now()
	w.advance(now)
	w.dirty = false
	w.advance(now.Add(100 * time.Millisecond))
	if !w.dirty {
		t.Fatal("want the strip repainting while it plays")
	}
}
