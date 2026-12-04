package osd

import (
	"context"
	"image"
	"testing"
	"time"
)

// A click while the volume card is up flags the segment it changed and which
// way; the cue fades out on its own.
func TestVolumeFlashMarksTheChangedSegment(t *testing.T) {
	o := testOSD()
	ctx := context.Background()

	o.apply(event{typ: evVolume, kind: KindVolume, volume: 45}, ctx)
	if !o.flashAt.IsZero() {
		t.Fatal("want no direction cue on the card's first appearance")
	}
	o.advance(o.phaseStart.Add(enterDur + time.Millisecond))

	o.apply(event{typ: evVolume, kind: KindVolume, volume: 50}, ctx)
	st, _, _ := o.advance(o.flashAt.Add(10 * time.Millisecond))
	if st.flash <= 0.5 {
		t.Fatalf("want a fresh flash right after the click, got %v", st.flash)
	}
	if st.flashFrom != 9 || st.flashTo != 10 {
		t.Fatalf("want segments 9 -> 10 for 45%% -> 50%%, got %d -> %d", st.flashFrom, st.flashTo)
	}

	o.apply(event{typ: evVolume, kind: KindVolume, volume: 40}, ctx)
	st, _, _ = o.advance(o.flashAt.Add(10 * time.Millisecond))
	if st.flashFrom != 10 || st.flashTo != 8 {
		t.Fatalf("want segments 10 -> 8 turning down, got %d -> %d", st.flashFrom, st.flashTo)
	}

	st, _, _ = o.advance(o.flashAt.Add(flashDur + time.Millisecond))
	if st.flash != 0 || !o.flashAt.IsZero() {
		t.Fatalf("want the cue gone after flashDur, got %v", st.flash)
	}
}

// The same volume again is not a change and must not flash.
func TestVolumeFlashIgnoresRepeats(t *testing.T) {
	o := testOSD()
	ctx := context.Background()
	o.apply(event{typ: evVolume, kind: KindVolume, volume: 45}, ctx)
	o.advance(o.phaseStart.Add(enterDur + time.Millisecond))
	o.apply(event{typ: evVolume, kind: KindVolume, volume: 45}, ctx)
	if !o.flashAt.IsZero() {
		t.Fatal("want no cue for an unchanged volume")
	}
}

func TestLitSegments(t *testing.T) {
	l := newLayout(1, "")
	for _, c := range []struct{ vol, want int }{
		{0, 0}, {1, 1}, {2, 1}, {45, 9}, {50, 10}, {100, 20}, {150, 20},
	} {
		if got := l.litSegments(c.vol); got != c.want {
			t.Errorf("litSegments(%d) = %d, want %d", c.vol, got, c.want)
		}
	}
}

// Tabular digits: every two-digit reading takes exactly the same width, so
// the right-aligned percentage never shifts as the knob turns.
func TestTabularDigitsKeepWidth(t *testing.T) {
	face := newFontSet().face(semibold, 21)
	want := measureTabular(face, "11%")
	for _, s := range []string{"45%", "50%", "88%", "10%"} {
		if got := measureTabular(face, s); got != want {
			t.Fatalf("%q is %v wide, want %v like every two-digit reading", s, got, want)
		}
	}

	// And what is drawn matches what was measured.
	dst := image.NewRGBA(image.Rect(0, 0, 200, 40))
	drawTabular(dst, face, colText, 10, 30, "45%")
	right := 0
	for x := 0; x < 200; x++ {
		for y := 0; y < 40; y++ {
			if dst.RGBAAt(x, y).A > 0 {
				right = x
			}
		}
	}
	if float64(right) > 10+want+1 {
		t.Fatalf("drawn text reaches x=%d, past its measured end %v", right, 10+want)
	}
}

// The muted card draws, and differs from a 1% card: it is not just "0%".
func TestMutedCardRenders(t *testing.T) {
	o := testOSD()
	art := testArtwork(t, o, colAccentFallback)
	base := frameState{kind: KindVolume, title: "x", art: art, accent: art.accent, artFade: 1,
		total: time.Minute, elapsed: 10 * time.Second, progress: 0.16}

	muted := base
	o.renderFrame(muted)
	a := append([]uint8(nil), o.paint.dst.Pix...)

	one := base
	one.volume, one.bar = 1, 0.01
	o.renderFrame(one)
	if string(a) == string(o.paint.dst.Pix) {
		t.Fatal("want the muted card to look different from a 1% card")
	}
}

// A click while the card is up rolls the reading from the old value; the
// roll finishes on its own.
func TestVolumeRoll(t *testing.T) {
	o := testOSD()
	ctx := context.Background()
	o.apply(event{typ: evVolume, kind: KindVolume, volume: 45}, ctx)
	st, _, _ := o.advance(o.phaseStart.Add(enterDur + time.Millisecond))
	if st.roll != 1 {
		t.Fatalf("want no roll on first appearance, got %v", st.roll)
	}
	o.apply(event{typ: evVolume, kind: KindVolume, volume: 50}, ctx)
	st, _, _ = o.advance(o.rollAt.Add(rollDur / 2))
	if st.roll <= 0 || st.roll >= 1 || st.rollFrom != 45 {
		t.Fatalf("want a half-done roll from 45, got roll %v from %d", st.roll, st.rollFrom)
	}
	st, _, _ = o.advance(o.rollAt.Add(rollDur + time.Millisecond))
	if st.roll != 1 {
		t.Fatalf("want the roll finished, got %v", st.roll)
	}
}

// The rolling reading renders, and differs from the settled one mid-roll.
func TestRollingReadingRenders(t *testing.T) {
	o := testOSD()
	base := frameState{kind: KindVolume, volume: 50, bar: 0.5, title: "x", accent: colAccentFallback, roll: 1}
	o.renderFrame(base)
	settled := append([]uint8(nil), o.paint.dst.Pix...)
	rolling := base
	rolling.rollFrom, rolling.roll = 45, 0.4
	o.renderFrame(rolling)
	if string(settled) == string(o.paint.dst.Pix) {
		t.Fatal("want the reading to look different mid-roll")
	}
}

// A skip while the card is up slides the old cover out; one with nothing to
// hand over from does not.
func TestTrackCoverSlide(t *testing.T) {
	o := testOSD()
	ctx := context.Background()
	old := testArtwork(t, o, colAccentFallback)

	o.apply(event{typ: evTrack, kind: KindTrack, track: Track{Title: "a"}}, ctx)
	if !o.slideAt.IsZero() {
		t.Fatal("want no slide when there was no cover before either")
	}
	o.content.art = old
	o.apply(event{typ: evTrack, kind: KindTrack, dir: Backward, track: Track{Title: "b"}}, ctx)
	st, _, _ := o.advance(o.slideAt.Add(slideDur / 3))
	if st.slideFrom != old.img || st.slide <= 0 || st.slide >= 1 || st.slideDir != Backward {
		t.Fatalf("want a backward slide from the old cover, got %v %v", st.slide, st.slideDir)
	}
	o.renderFrame(st) // must not panic mid-slide
	st, _, _ = o.advance(o.slideAt.Add(slideDur + time.Millisecond))
	if st.slide != 1 || st.slideFrom != nil {
		t.Fatalf("want the slide finished, got %v", st.slide)
	}
}

func TestSongStillPlaying(t *testing.T) {
	o := testOSD()
	now := time.Now()
	o.setTiming(Track{Duration: time.Minute, Position: 50 * time.Second, PositionAt: now, Playing: true})
	if !o.songStillPlaying(now.Add(5 * time.Second)) {
		t.Fatal("want the song still playing 5s later")
	}
	if o.songStillPlaying(now.Add(20 * time.Second)) {
		t.Fatal("want the song over once its length has run out")
	}
	o.setTiming(Track{})
	if o.songStillPlaying(now) {
		t.Fatal("want no claim about a song of unknown length")
	}
}

func TestPeekWindowScrolls(t *testing.T) {
	for _, c := range []struct{ sel, n, want int }{
		{0, 3, 0}, {3, 4, 0}, {0, 14, 0}, {2, 14, 0}, {3, 14, 1}, {6, 14, 4}, {13, 14, 10},
	} {
		if got := peekWindow(c.sel, c.n); got != c.want {
			t.Errorf("peekWindow(%d, %d) = %d, want %d", c.sel, c.n, got, c.want)
		}
	}
}

func TestHotZone(t *testing.T) {
	l := newLayout(1, "")
	if l.segmentHeat(l.hotFrom()-1) != 0 {
		t.Fatal("want no heat below the warm zone")
	}
	if l.segmentHeat(l.hotFrom()) <= 0 || l.segmentHeat(l.barSegments-1) != 1 {
		t.Fatal("want heat rising to 1 at the top segment")
	}
	if l.litSegments(85)-1 != l.hotFrom() {
		t.Fatal("want 85% to light the first warm segment")
	}
}

// The lyrics panel's volume pill shows on a click, holds, then goes; while
// it is up a click on it cannot reach the hidden close button.
func TestLyricsVolumePill(t *testing.T) {
	w := newTestPanel()
	w.win = &lyricsWin{w: 430, h: 540}
	now := time.Now()
	w.setVolume(now, 40)
	for i := 0; i < 20; i++ {
		now = now.Add(20 * time.Millisecond)
		w.advance(now)
	}
	if w.volLevel < 0.95 {
		t.Fatalf("want the pill up after a click, got %v", w.volLevel)
	}
	if !w.volChangedAt.IsZero() {
		t.Fatal("want no direction cue for the pill's first value")
	}
	w.setVolume(now, 45)
	if w.volFrom != 40 || w.volChangedAt.IsZero() {
		t.Fatal("want a cue from 40 for a click while the pill is up")
	}

	closeX, closeY, _, _, _, _, _ := w.headerMetrics()
	if z := w.hitZone(int(closeX), int(closeY)); z != zoneHeader {
		t.Fatalf("a click on the pill over the close button hit zone %v, want plain header", z)
	}

	now = now.Add(lyrVolHold)
	for i := 0; i < 40; i++ {
		now = now.Add(20 * time.Millisecond)
		w.advance(now)
	}
	if w.volLevel > 0.01 {
		t.Fatalf("want the pill gone after the hold, got %v", w.volLevel)
	}
}

func TestVolBarsLit(t *testing.T) {
	for _, c := range []struct{ v, want int }{{0, 0}, {1, 1}, {50, 6}, {100, lyrVolBars}} {
		if got := volBarsLit(c.v); got != c.want {
			t.Errorf("volBarsLit(%d) = %d, want %d", c.v, got, c.want)
		}
	}
}
