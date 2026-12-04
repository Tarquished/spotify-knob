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
