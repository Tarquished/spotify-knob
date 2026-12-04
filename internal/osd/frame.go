package osd

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"golang.org/x/image/font"
)

// Kind selects which card is drawn.
type Kind int

const (
	KindVolume Kind = iota
	KindTrack
	KindPeek
	// KindNotice says one short thing about the track - "no lyrics for this
	// one" - and leaves. It borrows the track card's shape so a message and a
	// skip look like the same object.
	KindNotice
)

// Direction labels a track change.
type Direction int

const (
	Forward Direction = iota
	Backward
)

func (d Direction) label() string {
	if d == Backward {
		return "PREVIOUS"
	}
	return "NEXT"
}

// frameState is the card's content. It deliberately holds nothing about the
// entry animation: the card is always composed at rest, and the slide and
// fade are applied when the frame is handed to Windows. That keeps the
// expensive part cacheable across every frame where only the animation moves.
type frameState struct {
	kind     Kind
	dir      Direction
	volume   int     // 0-100, the number shown
	bar      float64 // 0-1, animated separately so it glides
	title    string
	artist   string
	label    string // KindNotice: the chip above the message
	art      *artwork
	accent   color.RGBA
	artFade  float64 // 0-1 fade for artwork that arrived late
	pending  bool    // track details still loading
	progress float64 // 0-1 through the current track
	elapsed  time.Duration
	total    time.Duration

	queue     []Track    // upcoming tracks, for the peek card
	queueArt  []*artwork // resolved covers, same length as queue
	selected  int        // highlighted row in the peek card
	artLoaded int        // how many row covers have arrived, for the frame cache

	// The meter's direction cue: segments [flashFrom, flashTo) just lit up
	// (flashTo > flashFrom) or segments [flashTo, flashFrom) just went out
	// (flashTo < flashFrom), with flash fading 1 -> 0 after the knob click.
	flash     float64
	flashFrom int
	flashTo   int

	// The percentage's roll: rollFrom is the reading it is rolling away
	// from, roll runs 0 -> 1 over the roll and is 1 when nothing is rolling.
	rollFrom int
	roll     float64

	// The track card's cover hand-over: slideFrom is the outgoing cover,
	// slide runs 0 -> 1, slideDir says which way the covers travel.
	slideFrom *image.RGBA
	slide     float64
	slideDir  Direction

	// The peek card's shimmer over covers that have not arrived, 0..1, and
	// the first queue row on screen.
	shimmer  float64
	peekFrom int
}

// contentKey identifies a rendered card, so an unchanged one is not redrawn.
type contentKey struct {
	kind      Kind
	dir       Direction
	volume    int
	bar       int // quantised: sub-pixel bar changes are invisible
	title     string
	artist    string
	label     string
	art       *artwork
	accent    color.RGBA
	artFade   int
	pending   bool
	progress  int
	elapsed   int // whole seconds; the clock cannot show more
	total     int
	queueRev  int
	selected  int
	artLoaded int
	flash     int
	flashFrom int
	flashTo   int
	rollFrom  int
	roll      int
	slideFrom *image.RGBA
	slide     int
	slideDir  Direction
	shimmer   int
	peekFrom  int
}

func (st frameState) key(barPx, cardPx float64, rev int) contentKey {
	return contentKey{
		kind:    st.kind,
		dir:     st.dir,
		volume:  st.volume,
		bar:     int(st.bar * barPx * 2), // half-pixel steps along the bar
		title:   st.title,
		artist:  st.artist,
		label:   st.label,
		art:     st.art,
		accent:  st.accent,
		artFade: int(st.artFade * 64),
		pending: st.pending,
		// Quantised to pixels along the card: a three-minute track only
		// crosses a pixel about twice a second, so the frame cache holds.
		progress:  int(st.progress * cardPx),
		elapsed:   int(st.elapsed / time.Second),
		total:     int(st.total / time.Second),
		queueRev:  rev,
		selected:  st.selected,
		artLoaded: st.artLoaded,
		flash:     int(st.flash * 48),
		flashFrom: st.flashFrom,
		flashTo:   st.flashTo,
		rollFrom:  st.rollFrom,
		roll:      int(st.roll * 64),
		slideFrom: st.slideFrom,
		slide:     int(st.slide * 96),
		slideDir:  st.slideDir,
		shimmer:   int(st.shimmer * 40),
		peekFrom:  st.peekFrom,
	}
}

// renderFrame composes the card at rest.
func (o *OSD) renderFrame(st frameState) {
	l := o.layout
	p := o.paint
	p.clear()

	accent := st.accent
	if accent.A == 0 {
		accent = colAccentFallback
	}

	cw, rad := l.cardW, l.radius
	ch := l.cardH
	if st.kind == KindPeek {
		ch = l.peekH
	}
	cx := l.cardX
	cy := l.cardTop(ch)

	// Shadow first, so everything else sits on top of it. It is cached: the
	// geometry never moves now that the slide happens at present time.
	p.blitMask(o.shadowMask(cx, cy+l.shadowOff, cw, ch, rad), colShadow)

	// Card body: a vertical graphite gradient, not flat black, so the surface
	// reads as a physical panel. The graphite carries a trace of the cover's
	// colour - a few percent, enough that a red record makes a faintly warm
	// card and a blue one a faintly cool one, the way the lyrics panel takes
	// on its cover, without the card ever reading as coloured.
	p.begin(cx, cy, cw, ch)
	p.roundRect(cx, cy, cw, ch, rad)
	p.linear(cx, cy, cx, cy+ch, cardTint(colCardTop, accent, 0.035), cardTint(colCardBottom, accent, 0.022))

	// Accent halo bleeding out of the artwork, clipped to the card by
	// painting it through the same rounded path.
	haloX, haloY, haloR := l.artX+l.artSize/2, cy+l.px(baseInset)+l.artSize/2, l.glowRadius
	if st.kind == KindPeek {
		// No single cover to anchor on, so the glow just warms the top-left
		// corner behind the header.
		haloX, haloY, haloR = cx+cw*0.22, cy+l.px(20), l.glowRadius*1.5
	}
	p.begin(cx, cy, cw, ch)
	p.roundRect(cx, cy, cw, ch, rad)
	halo := 0.24
	if st.kind == KindVolume && st.volume == 0 {
		halo = 0.10 // muted: the card goes quiet with the sound
	}
	p.radial(haloX, haloY, haloR, scaleAlpha(premul(accent), halo))

	// Hairline border separates the card from bright backgrounds.
	p.begin(cx, cy, cw, ch)
	p.roundRect(cx, cy, cw, ch, rad)
	p.roundRectRev(cx+1, cy+1, cw-2, ch-2, rad-1)
	p.flat(colBorder)

	// A brighter sliver along the top edge only. It is the detail that makes
	// the panel read as a lit surface rather than a flat swatch.
	edge := l.px(1.2)
	p.begin(cx, cy, cw, edge*2)
	p.roundRect(cx, cy, cw, ch, rad)
	p.roundRectRev(cx, cy+edge, cw, ch-edge, rad-edge)
	p.flat(colTopEdge)

	if st.kind != KindPeek {
		o.drawArtwork(st, accent, l.artX, cy+l.px(baseInset))
	}

	switch st.kind {
	case KindVolume:
		o.drawVolume(st, accent, cy)
		o.drawProgress(st, accent, cx, cy, cw, ch, false)
	case KindTrack:
		o.drawTrack(st, accent, cy)
		o.drawProgress(st, accent, cx, cy, cw, ch, true)
	case KindNotice:
		o.drawNotice(st, accent, cy)
		o.drawProgress(st, accent, cx, cy, cw, ch, true)
	case KindPeek:
		o.drawPeek(st, accent, cx, cy, cw)
	}
}

// drawProgress is the footer status row: where the playhead sits in the
// current track, with the elapsed and total time either side of it.
//
// It used to be a two-pixel hairline hugging the card's bottom curve. That was
// accurate but nearly invisible, so this is a proper row instead - a thicker
// rail with a bright cap at the playhead, on its own line under the content.
// It still cannot be confused with the volume meter above it: that one is
// segmented, sits in the text column, and has no cap.
//
// lead says whether the row is the card's subject. On the track card it is:
// the song just changed, so where it is matters. On the volume card it is
// not, and two accent-coloured bars stacked on top of each other made the
// eye ask which one was the volume. There the row steps back - neutral white
// instead of the accent, no glow, quieter clocks - and the meter is the only
// accent-coloured thing in the text column.
func (o *OSD) drawProgress(st frameState, accent color.RGBA, cx, cy, cw, ch float64, lead bool) {
	l := o.layout
	p := o.paint
	face := o.fonts.face(regular, l.px(10.5))
	midY := cy + ch - l.progressUp

	if st.total <= 0 {
		// Spotify has not said how long this is. An empty rail between two
		// missing clocks looked like something had failed to load; a faint
		// hairline across the row reads as the card's footer instead, and
		// still keeps the row from being a gap.
		hx := cx + l.progressPad
		hw := cw - 2*l.progressPad
		hh := math.Max(1, l.px(1))
		p.begin(hx, midY-hh/2, hw, hh)
		p.roundRect(hx, midY-hh/2, hw, hh, hh/2)
		p.flat(rgba(255, 255, 255, 0.07))
		return
	}

	clockCol := colTextMuted
	if !lead {
		clockCol = rgba(255, 255, 255, 0.36)
	}

	// The clock column is at least as wide as a four-character time, so the
	// rail's ends never move, and the clocks use tabular digits so the
	// elapsed time does not shuffle sideways as it ticks.
	elapsed, total := formatClock(st.elapsed), formatClock(st.total)
	totalW := measureTabular(face, total)
	colW := math.Max(measureTabular(face, "0:00"), math.Max(measureTabular(face, elapsed), totalW))

	baseline := midY + l.px(3.8)
	drawTabular(p.dst, face, clockCol, cx+l.progressPad, baseline, elapsed)
	drawTabular(p.dst, face, clockCol, cx+cw-l.progressPad-totalW, baseline, total)

	h := l.progressH
	rad := h / 2
	x := cx + l.progressPad + colW + l.progressGap
	w := cx + cw - l.progressPad - colW - l.progressGap - x
	y := midY - h/2
	if w <= h {
		return
	}

	p.begin(x, y, w, h)
	p.roundRect(x, y, w, h, rad)
	p.flat(colProgress)

	// The fill never gets shorter than its own end caps, so a track that has
	// just started still reads as a dot at the left rather than a sliver.
	fw := math.Max(w*clamp01(st.progress), h)
	capR := l.progressCap
	capX := math.Min(math.Max(x+fw, x+capR), x+w-capR)

	if !lead {
		p.begin(x, y, fw, h)
		p.roundRect(x, y, fw, h, rad)
		p.flat(rgba(255, 255, 255, 0.26))

		r := capR * 0.8
		p.begin(capX-r, midY-r, r*2, r*2)
		p.circle(capX, midY, r)
		p.flat(rgba(255, 255, 255, 0.62))
		return
	}

	p.begin(x, y, fw, h)
	p.roundRect(x, y, fw, h, rad)
	p.linear(x, 0, x+w, 0, scaleAlpha(premul(accent), 0.7), premul(lighten(accent, 0.25)))

	// The cap is what makes this read as a playhead. A soft accent glow under
	// a small white disc: the only pure white on the card, so the eye finds
	// the position before it reads either clock.
	glowR := capR * 2.8
	p.begin(capX-glowR, midY-glowR, glowR*2, glowR*2)
	p.circle(capX, midY, glowR)
	p.radial(capX, midY, glowR, scaleAlpha(premul(accent), 0.55))

	p.begin(capX-capR, midY-capR, capR*2, capR*2)
	p.circle(capX, midY, capR)
	p.flat(colText)
}

// formatClock renders a playhead position the way a player does.
func formatClock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := int(d.Round(time.Second) / time.Second)
	if h := sec / 3600; h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, sec/60%60, sec%60)
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

// drawPeek is the queue browser: the tracks coming up, with the selected one
// highlighted. Turning the knob moves the highlight; pressing it plays.
//
// The list scrolls once the selection passes the third row (peekWindow), and
// a counter in the header says where in the queue the highlight is, so a
// long queue is browsable rather than ending at the fourth row.
func (o *OSD) drawPeek(st frameState, accent color.RGBA, cx, cy, cw float64) {
	l := o.layout
	p := o.paint
	fs := o.fonts

	headFace := fs.face(bold, l.px(9.5))
	countFace := fs.face(semibold, l.px(10.5))
	titleFace := fs.face(semibold, l.px(13))
	artistFace := fs.face(regular, l.px(11))

	drawTracked(p.dst, headFace, premul(accent), cx+l.px(22), cy+l.px(30), "UP NEXT", l.px(1.1))

	if len(st.queue) == 0 {
		drawText(p.dst, titleFace, colTextMuted, cx+l.px(22), cy+l.px(70), "Queue is empty")
		return
	}

	// "3 / 14": the position bright, the total quiet, tabular so the
	// counter does not shuffle as it counts.
	pos := fmt.Sprintf("%d", st.selected+1)
	of := fmt.Sprintf(" / %d", len(st.queue))
	ofW := measureTabular(countFace, of)
	posW := measureTabular(countFace, pos)
	right := cx + cw - l.px(22)
	drawTabular(p.dst, countFace, colTextMuted, right-ofW, cy+l.px(30), of)
	drawTabular(p.dst, countFace, colText, right-ofW-posW, cy+l.px(30), pos)

	textX := cx + l.px(22) + l.peekThumb + l.px(14)
	textMax := cx + cw - l.px(22) - textX

	from := st.peekFrom
	end := min(from+peekRows, len(st.queue))
	for row, i := 0, from; i < end; row, i = row+1, i+1 {
		t := st.queue[i]
		ry := cy + l.peekTop + float64(row)*l.peekRowH
		selected := i == st.selected

		// Rows at a scrolled edge fade a little, a hint that the list goes
		// on past them.
		fade := 1.0
		if (row == 0 && from > 0) || (row == peekRows-1 && end < len(st.queue)) {
			fade = 0.55
		}
		if selected {
			fade = 1
			p.begin(cx+l.px(12), ry+l.px(2), cw-l.px(24), l.peekRowH-l.px(4))
			p.roundRect(cx+l.px(12), ry+l.px(2), cw-l.px(24), l.peekRowH-l.px(4), l.peekRowRad)
			p.flat(scaleAlpha(premul(accent), 0.18))
		}

		var art *artwork
		if i < len(st.queueArt) {
			art = st.queueArt[i]
		}
		o.drawThumb(art, accent, cx+l.px(22), ry+(l.peekRowH-l.peekThumb)/2, st.shimmer, row, fade)

		title := colText
		if !selected {
			title = rgba(255, 255, 255, 0.78)
		}
		drawText(p.dst, titleFace, scaleAlpha(title, fade), textX, ry+l.px(21),
			truncate(titleFace, t.Title, textMax))
		drawText(p.dst, artistFace, scaleAlpha(colTextMuted, fade), textX, ry+l.px(36),
			truncate(artistFace, t.Artist, textMax))
	}
}

// drawThumb is the small square cover used in the queue rows. A cover that
// has not arrived yet is a quiet plate with a glint sweeping across it - the
// row says "loading" rather than showing a flat block of colour that looks
// like a cover of its own. Each row's glint runs a little behind the one
// above, so the column shimmers as a wave rather than blinking in unison.
func (o *OSD) drawThumb(art *artwork, accent color.RGBA, x, y, shimmer float64, row int, fade float64) {
	l := o.layout
	p := o.paint
	size := l.peekThumb
	rad := l.peekThumbRad

	clip := func() {
		p.begin(x, y, size, size)
		p.roundRect(x, y, size, size, rad)
	}

	if art != nil && art.thumb != nil {
		clip()
		p.picture(art.thumb, x, y, fade)
	} else {
		clip()
		p.linear(x, y, x+size, y+size,
			scaleAlpha(premul(accent), 0.16*fade), scaleAlpha(rgba(255, 255, 255, 0.05), fade))
		ph := math.Mod(shimmer+1-float64(row)*0.14, 1)
		gx := x - size*0.6 + ph*size*2.2
		clip()
		p.radial(gx, y+size*0.35, size*0.75, rgba(255, 255, 255, 0.13*fade))
	}

	coverEdge(p, x, y, size, rad)
}

// coverEdge is the outline every cover gets, here and in the lyrics panel: a
// light hairline on the outside and a dark one just inside it. Whichever the
// cover's own edge is - a black sleeve, a white one - one of the two
// contrasts with it, so the cover always reads as a picture with an edge
// rather than dissolving into the card or punching a hole in it.
func coverEdge(p *painter, x, y, size, rad float64) {
	p.begin(x, y, size, size)
	p.roundRect(x, y, size, size, rad)
	p.roundRectRev(x+1, y+1, size-2, size-2, rad-1)
	p.flat(colArtEdge)

	p.begin(x, y, size, size)
	p.roundRect(x+1, y+1, size-2, size-2, rad-1)
	p.roundRectRev(x+2, y+2, size-4, size-4, rad-2)
	p.flat(rgba(0, 0, 0, 0.18))
}

// drawArtwork paints the cover, or a record-shaped placeholder in its accent
// colour while the image is still on the way.
func (o *OSD) drawArtwork(st frameState, accent color.RGBA, x, y float64) {
	l := o.layout
	p := o.paint
	size := l.artSize

	clip := func() {
		p.begin(x, y, size, size)
		p.roundRect(x, y, size, size, l.artRadius)
	}

	// A soft shadow just under the cover lifts it off the card, so it sits
	// there as an object rather than a printed square.
	p.blitMask(o.artShadowMask(x, y+l.px(3), size, l.artRadius), rgba(0, 0, 0, 0.42))

	if st.slide < 1 && st.slideFrom != nil {
		o.drawCoverSlide(st, accent, x, y)
		return
	}

	if st.art != nil && st.art.img != nil && st.artFade > 0 {
		// Base plate first: while the cover fades in, it fades in over
		// something, not over the card gradient.
		clip()
		p.linear(x, y, x+size, y+size,
			scaleAlpha(premul(accent), 0.30), scaleAlpha(premul(accent), 0.12))
		clip()
		p.picture(st.art.img, x, y, st.artFade)
		o.artEdge(x, y, size)
		return
	}

	// Placeholder: accent plate with a vinyl motif.
	clip()
	p.picture(o.coverImage(nil, accent), x, y, 1)
	if st.pending {
		// Loading: the same glint as the skeleton rows, a beat ahead of them.
		ph := math.Mod(st.shimmer+0.12, 1)
		clip()
		p.radial(x-size*0.5+ph*size*2, y+size*0.4, size*0.8, rgba(255, 255, 255, 0.12))
	}
	o.artEdge(x, y, size)
}

// drawCoverSlide is the track card's cover hand-over, played inside the
// cover's own rounded frame like a sleeve being swapped in a slot. The new
// cover slides across in the direction of the skip and over the old one,
// which drifts a short way the other direction and sinks into shadow - a
// card dealt on top of another, not two tiles sliding in lockstep. A soft
// shadow rides the new cover's leading edge, which is what sells the layering.
func (o *OSD) drawCoverSlide(st frameState, accent color.RGBA, x, y float64) {
	l := o.layout
	p := o.paint
	size := l.artSize
	clip := func() {
		p.begin(x, y, size, size)
		p.roundRect(x, y, size, size, l.artRadius)
	}

	t := clamp01(st.slide)
	u := 1 - t
	e := 1 - u*u*u*u // quart out: a firm push that settles gently

	sign := 1.0 // next: the new cover arrives from the right
	if st.slideDir == Backward {
		sign = -1 // previous: the earlier cover comes back from the left
	}

	clip()
	p.flat(rgba(12, 12, 15, 1)) // what the old cover sinks into

	clip()
	p.picture(st.slideFrom, x-sign*size*0.34*e, y, 1-0.6*e)

	newX := x + sign*size*u
	edge := newX // leading edge of the new cover
	if sign < 0 {
		edge = newX + size
	}
	if u > 0.002 {
		clip()
		p.linear(edge, 0, edge-sign*l.px(18), 0, rgba(0, 0, 0, 0.5), color.RGBA{})
	}

	clip()
	p.picture(o.coverImage(nil, accent), newX, y, 1)
	if st.art != nil && st.art.img != nil {
		clip()
		p.picture(st.art.img, newX, y, st.artFade)
	}
	o.artEdge(x, y, size)
}

// artEdge outlines the cover so it neither dissolves into the card nor
// punches a hole in it.
func (o *OSD) artEdge(x, y, size float64) {
	coverEdge(o.paint, x, y, size, o.layout.artRadius)
}

func (o *OSD) drawVolume(st frameState, accent color.RGBA, cy float64) {
	l := o.layout
	p := o.paint
	fs := o.fonts

	pctFace := fs.face(semibold, l.px(21))
	titleFace := fs.face(semibold, l.px(14.5))
	artistFace := fs.face(regular, l.px(12))
	baseline := cy + l.px(43)
	muted := st.volume <= 0

	// The reading is the anchor: right-aligned, sharing a baseline with the
	// track title so the row reads as one line. Tabular digits, so turning
	// the knob changes the digits and nothing else - "45%" and "50%" end in
	// the same place and start in the same place. At zero it is a muted
	// speaker instead of "0%", which looked like any other low volume.
	var readW float64
	if muted {
		s := l.px(19)
		readW = s * speakerAspect
		speakerMuted(p, l.contentR-readW, baseline-s*0.9, s)
		p.flat(colTextMuted)
	} else {
		readW = o.drawReading(st, pctFace, l.contentR, baseline)
	}

	title := st.title
	if title == "" {
		title = "Spotify"
	}
	titleMax := l.contentW - readW - l.px(14)
	drawText(p.dst, titleFace, colText, l.textX, baseline, truncate(titleFace, title, titleMax))

	if st.artist != "" {
		drawText(p.dst, artistFace, colTextMuted, l.textX, cy+l.px(63),
			truncate(artistFace, st.artist, l.contentW))
	}

	barY := cy + l.px(77)
	barW := l.contentW

	// A segmented meter, not another bar. One segment per knob click, which
	// both ties the reading to the physical control and makes it impossible
	// to confuse with the progress row under it.
	n := l.barSegments
	segW := (barW - l.barGap*float64(n-1)) / float64(n)
	segRad := l.px(1.5)
	lit := int(clamp01(st.bar)*float64(n) + 0.5)
	if st.volume > 0 && lit == 0 {
		lit = 1 // never let a non-zero volume read as empty
	}

	// One soft bloom under the lit run, rather than per segment.
	if lit > 0 {
		litW := float64(lit)*(segW+l.barGap) - l.barGap
		p.blitMask(o.barGlowMask(l.textX, barY, litW, l.barH, l.barH/2),
			scaleAlpha(premul(accent), 0.4))
	}

	track := colBarTrack
	if muted {
		track = rgba(255, 255, 255, 0.07) // the whole meter steps back
	}

	// The direction cue. Turning up, the segments that click just lit carry
	// a white sheen that fades; turning down, the ones that just went out
	// keep a ghost of the accent that fades. Either way the eye lands on the
	// end of the meter that moved, and which way it moved.
	up := st.flashTo > st.flashFrom
	lo, hi := min(st.flashFrom, st.flashTo), max(st.flashFrom, st.flashTo)

	for i := 0; i < n; i++ {
		x := l.textX + float64(i)*(segW+l.barGap)
		flashing := st.flash > 0 && i >= lo && i < hi
		p.begin(x, barY, segW, l.barH)
		p.roundRect(x, barY, segW, l.barH, segRad)
		heat := l.segmentHeat(i)
		switch {
		case i < lit:
			// Gradient across the whole run, so the meter reads as one object.
			p.linear(l.textX, 0, l.textX+barW, 0,
				premul(accent), premul(lighten(accent, 0.3)))
			if heat > 0 {
				// The top of the dial warms toward amber, segment by segment.
				p.begin(x, barY, segW, l.barH)
				p.roundRect(x, barY, segW, l.barH, segRad)
				p.flat(scaleAlpha(colHot, 0.25+0.6*heat))
			}
			if flashing && up {
				p.begin(x, barY, segW, l.barH)
				p.roundRect(x, barY, segW, l.barH, segRad)
				p.flat(rgba(255, 255, 255, 0.6*st.flash))
			}
		case flashing && !up:
			p.flat(lerpColor(track, scaleAlpha(premul(accent), 0.55), st.flash))
		default:
			p.flat(track)
			if heat > 0 && !muted {
				// Unlit, the warm zone is only a hint of a tint, so where the
				// dial gets loud is visible before it is reached.
				p.begin(x, barY, segW, l.barH)
				p.roundRect(x, barY, segW, l.barH, segRad)
				p.flat(scaleAlpha(colHot, 0.05+0.05*heat))
			}
		}
	}
}

// drawReading draws the percentage right-aligned at right and returns its
// width. While a click's roll is running, each digit that changed rolls like
// an odometer wheel - the old digit leaving and the new one arriving in the
// direction the knob turned, up for louder - and digits that stayed the same
// hold still. It is what makes the number feel attached to the dial rather
// than reprinted.
func (o *OSD) drawReading(st frameState, face font.Face, right, baseline float64) float64 {
	return drawRollingReading(o.paint.dst, face, colText, right, baseline, st.rollFrom, st.volume, st.roll)
}

// drawRollingReading draws "<to>%" right-aligned at right, rolling each
// changed digit over from "<from>%" while roll runs 0 -> 1 (see drawReading).
// Shared by the volume card and the lyrics panel's volume line.
func drawRollingReading(dst *image.RGBA, face font.Face, col color.RGBA, right, baseline float64, from, to int, roll float64) float64 {
	cur := fmt.Sprintf("%d%%", to)
	if roll >= 1 || from <= 0 || to <= 0 || from == to {
		w := measureTabular(face, cur)
		drawTabular(dst, face, col, right-w, baseline, cur)
		return w
	}

	old := fmt.Sprintf("%d%%", from)
	// Right-align the two readings slot for slot; a missing leading digit is
	// an empty slot, so 95 -> 100 rolls the "1" in from nothing.
	n := max(len(old), len(cur))
	pad := func(s string) string {
		for len(s) < n {
			s = " " + s
		}
		return s
	}
	old, cur = pad(old), pad(cur)

	cell := digitCell(face)
	slotW := func(c byte) float64 {
		if c == '%' {
			return measure(face, "%")
		}
		return cell
	}
	total := 0.0
	for i := 0; i < n; i++ {
		total += slotW(cur[i])
	}

	// The wheel's window is exactly the digits' height, so a digit is only
	// visible while it is in the window - leaving, it is cut off at the top
	// edge like a number turning out of sight, not left hanging above.
	b, _ := font.BoundString(face, "0")
	digitH := float64(-b.Min.Y) / 64
	top := baseline - digitH - 1
	band := digitH + 2
	travel := digitH + 3

	e := easeOutCubic(roll)
	dir := 1.0 // louder: digits rise
	if to < from {
		dir = -1
	}

	x := right - total
	for i := 0; i < n; i++ {
		w := slotW(cur[i])
		draw := func(c byte, dy, a float64) {
			if c == ' ' || a <= 0.01 {
				return
			}
			g := string(c)
			gx := x
			if c != '%' {
				gx += (cell - measure(face, g)) / 2
			}
			if clip := clipTo(dst, x-1, top, w+2, band); clip != nil {
				drawText(clip, face, scaleAlpha(col, a), gx, baseline+dy, g)
			}
		}
		if old[i] == cur[i] {
			draw(cur[i], 0, 1)
		} else {
			draw(old[i], -dir*travel*e, 1-e)
			draw(cur[i], dir*travel*(1-e), e)
		}
		x += w
	}
	return total
}

// speakerAspect is the muted speaker glyph's width as a multiple of its
// height.
const speakerAspect = 1.3

// speakerMuted adds a speaker with a cross beside it to the painter's path,
// s tall with its top-left corner at (x, y): the universal "muted" mark.
func speakerMuted(p *painter, x, y, s float64) {
	p.begin(x, y, s*speakerAspect, s)
	speakerBody(p, x, y, s)
	speakerCross(p, x, y, s)
}

// speakerBody adds the speaker itself - a small box with a flared cone -
// to the current path, s tall with its top-left corner at (x, y). It is
// about 0.56*s wide.
func speakerBody(p *painter, x, y, s float64) {
	p.polygon(
		x, y+s*0.34,
		x+s*0.24, y+s*0.34,
		x+s*0.56, y+s*0.06,
		x+s*0.56, y+s*0.94,
		x+s*0.24, y+s*0.66,
		x, y+s*0.66,
	)
}

// speakerCross adds the "muted" cross to the right of a speakerBody.
func speakerCross(p *painter, x, y, s float64) {
	// The cross, two bars at 45 degrees, centred to the speaker's right.
	cx, cy := x+s*1.04, y+s*0.5
	arm := s * 0.19
	t := s * 0.055 // half the stroke width
	bar := func(dx, dy float64) {
		// A quad from (cx-dx, cy-dy) to (cx+dx, cy+dy), t either side.
		nx, ny := -dy, dx
		ln := math.Hypot(nx, ny)
		nx, ny = nx/ln*t, ny/ln*t
		p.polygon(
			cx-dx+nx, cy-dy+ny,
			cx+dx+nx, cy+dy+ny,
			cx+dx-nx, cy+dy-ny,
			cx-dx-nx, cy-dy-ny,
		)
	}
	bar(arm, arm)
	bar(arm, -arm)
}

func (o *OSD) drawTrack(st frameState, accent color.RGBA, cy float64) {
	l := o.layout
	p := o.paint
	fs := o.fonts

	chipFace := fs.face(bold, l.px(9.5))
	titleFace := fs.face(semibold, l.px(15))
	artistFace := fs.face(regular, l.px(12.5))

	// Direction chip: icon plus a tracked-out label, both in the accent.
	iconY := cy + l.px(25.5)
	iconW := l.iconSize * iconAspect
	p.begin(l.textX, iconY, iconW, l.iconSize)
	skipIcon(p, l.textX, iconY, l.iconSize, st.dir == Backward)
	p.flat(premul(accent))

	labelX := l.textX + iconW + l.chipSpacing
	drawTracked(p.dst, chipFace, premul(accent), labelX, cy+l.px(34), st.dir.label(), l.px(1.1))

	if st.pending {
		// Skeleton rows while the new track is still being read back.
		o.skeleton(l.textX, cy+l.px(46), l.contentW*0.72, l.px(13), st.shimmer, 0)
		o.skeleton(l.textX, cy+l.px(66), l.contentW*0.45, l.px(11), st.shimmer, 1)
		return
	}

	title := st.title
	if title == "" {
		title = "Unknown track"
	}
	drawText(p.dst, titleFace, colText, l.textX, cy+l.px(58),
		truncate(titleFace, title, l.contentW))

	if st.artist != "" {
		drawText(p.dst, artistFace, colTextMuted, l.textX, cy+l.px(78),
			truncate(artistFace, st.artist, l.contentW))
	}
}

// drawNotice is the track card with a worded chip instead of a skip glyph.
func (o *OSD) drawNotice(st frameState, accent color.RGBA, cy float64) {
	l := o.layout
	p := o.paint
	fs := o.fonts

	chipFace := fs.face(bold, l.px(9.5))
	titleFace := fs.face(semibold, l.px(14))
	artistFace := fs.face(regular, l.px(12.5))

	drawTracked(p.dst, chipFace, premul(accent), l.textX, cy+l.px(34), st.label, l.px(1.1))

	drawText(p.dst, titleFace, colText, l.textX, cy+l.px(58),
		truncate(titleFace, st.title, l.contentW))
	if st.artist != "" {
		drawText(p.dst, artistFace, colTextMuted, l.textX, cy+l.px(78),
			truncate(artistFace, st.artist, l.contentW))
	}
}

// skeleton is a placeholder text row while a track's details load: a quiet
// pill with a soft glint travelling along it. The rows run a beat apart, so
// the glint reads as one sweep down the card rather than two blinks.
func (o *OSD) skeleton(x, y, w, h, shimmer float64, row int) {
	p := o.paint
	p.begin(x, y, w, h)
	p.roundRect(x, y, w, h, h/2)
	p.flat(rgba(255, 255, 255, 0.08))

	ph := math.Mod(shimmer+1-float64(row)*0.12, 1)
	span := o.layout.contentW // the same travel for both rows, so they line up
	gx := x - span*0.35 + ph*span*1.7
	r := o.layout.px(46)
	p.begin(x, y, w, h)
	p.roundRect(x, y, w, h, h/2)
	p.radial(gx, y+h/2, r, rgba(255, 255, 255, 0.13))
}

// peekRows is how many queue entries fit on the card.
const peekRows = 4

// iconAspect is the skip glyph's width as a multiple of its height.
const iconAspect = 1.19

// skipIcon draws the double-triangle skip glyph, mirrored for "previous".
// The two triangles are kept apart rather than overlapping, which is what
// stops them merging into a blob at the size this renders (10px).
func skipIcon(p *painter, x, y, s float64, back bool) {
	w := s * iconAspect
	mx := func(v float64) float64 {
		if back {
			return x + w - (v - x)
		}
		return v
	}
	tri := func(x0 float64) {
		p.polygon(
			mx(x0), y,
			mx(x0+s*0.44), y+s/2,
			mx(x0), y+s,
		)
	}
	tri(x)
	tri(x + s*0.50)

	bw := s * 0.17
	barX := x + s*1.02
	if back {
		barX = mx(barX + bw)
	}
	p.roundRect(barX, y, bw, s, bw*0.35)
}

// unusedShadowRect is the area the blurred shadow can reach.
func (l layout) shadowRect() image.Rectangle {
	spread := l.shadowBlur*3 + 2
	return image.Rect(
		int(l.cardX)-spread,
		int(l.cardY+l.shadowOff)-spread,
		int(l.cardX+l.cardW)+spread,
		int(l.cardY+l.shadowOff+l.cardH)+spread,
	)
}

// cardTint mixes a fraction f of accent's colour into a premultiplied card
// colour, keeping the card's own opacity.
func cardTint(base, accent color.RGBA, f float64) color.RGBA {
	a := float64(base.A) / 255
	mix := func(b, c uint8) uint8 {
		return uint8(float64(b) + (float64(c)*a-float64(b))*f)
	}
	return color.RGBA{R: mix(base.R, accent.R), G: mix(base.G, accent.G), B: mix(base.B, accent.B), A: base.A}
}

// colHot is the warm tint the meter's top segments take on, the way the top
// of a mixer's level meter goes amber: not a warning, just a sense of how far
// up the dial is.
var colHot = color.RGBA{R: 255, G: 172, B: 58, A: 255}

// hotFrom is the first meter segment in the warm zone - the one 85% lights.
func (l layout) hotFrom() int { return l.litSegments(85) - 1 }

// segmentHeat is how warm segment i is: 0 below the zone, rising to 1 at
// the top segment.
func (l layout) segmentHeat(i int) float64 {
	h := l.hotFrom()
	if i < h {
		return 0
	}
	return float64(i-h+1) / float64(l.barSegments-h)
}

// easeOutCubic decelerates into place.
func easeOutCubic(t float64) float64 {
	t = clamp01(t)
	u := 1 - t
	return 1 - u*u*u
}

// speakerWaves adds n of three sound-wave arcs to the right of a
// speakerBody at (x, y), s tall: the louder, the more waves.
func speakerWaves(p *painter, x, y, s float64, from, to int) {
	cx, cy := x+s*0.38, y+s*0.5
	for i := from; i < to && i < 3; i++ {
		r := s * (0.42 + 0.22*float64(i))
		arcBand(p, cx, cy, r, s*0.062, 46)
	}
}

// arcBand adds a short arc of the given thickness, centred on the +x axis
// and spanning +-deg degrees, as one polygon.
func arcBand(p *painter, cx, cy, r, th, deg float64) {
	const n = 10
	pts := make([]float64, 0, (n+1)*4)
	a := deg * math.Pi / 180
	for k := 0; k <= n; k++ {
		t := -a + 2*a*float64(k)/n
		pts = append(pts, cx+(r+th)*math.Cos(t), cy+(r+th)*math.Sin(t))
	}
	for k := n; k >= 0; k-- {
		t := -a + 2*a*float64(k)/n
		pts = append(pts, cx+(r-th)*math.Cos(t), cy+(r-th)*math.Sin(t))
	}
	p.polygon(pts...)
}

// segHeat is how warm segment i of an n-segment volume meter is: 0 below
// the segment 85% lights, rising to 1 at the top. The general form of
// layout.segmentHeat, for meters of any length.
func segHeat(i, n int) float64 {
	h := int(0.85*float64(n)+0.5) - 1
	if i < h || n-h <= 0 {
		return 0
	}
	return float64(i-h+1) / float64(n-h)
}
