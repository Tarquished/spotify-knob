package osd

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"time"

	"golang.org/x/image/font"
)

// Painting and input for the lyrics panel.
//
// The visual language is deliberately the overlay card's: same graphite
// gradient, same hairline border, same accent taken from the album cover,
// same progress rail. The panel should read as the same product seen from
// closer up, not as a second app.

var (
	colLyrPast   = rgba(255, 255, 255, 0.26)
	colLyrNext   = rgba(255, 255, 255, 0.50)
	colLyrActive = rgba(255, 255, 255, 0.97)
	colLyrPlain  = rgba(255, 255, 255, 0.74)
	colLyrDivide = rgba(255, 255, 255, 0.07)
	colLyrGrip   = rgba(255, 255, 255, 0.22)
	colLyrClose  = rgba(255, 255, 255, 0.45)
)

func (w *LyricsWindow) render() {
	p := w.paint
	p.clearRect(w.win.w, w.win.h)

	W, H := float64(w.win.w), float64(w.win.h)
	m := w.px(lyrMargin)
	cx, cy, cw, ch := m, m, W-2*m, H-2*m
	rad := w.px(lyrRadius)

	now := time.Now()
	accent := w.liveAccent(now)
	stripShown, shown := w.contentPhase(now)

	// A soft ring instead of a blurred shadow. The panel is resizable, and a
	// real drop shadow would mean re-blurring a 900x1100 mask on every frame
	// of a corner drag; three nested strokes cost nothing to draw and read as
	// depth against both bright and dark backgrounds - and cost nothing to
	// redraw either, since the ring shapes are cached (see lyricscache.go).
	for i := 3; i >= 1; i-- {
		f := float64(i)
		p.blitMask(w.shadowRingMask(f, cx, cy, cw, ch, rad), rgba(0, 0, 0, 0.34/f))
	}

	bg := w.backdrop(int(math.Ceil(cw)), int(math.Ceil(ch)), accent)
	p.begin(cx, cy, cw, ch)
	p.roundRect(cx, cy, cw, ch, rad)
	if bg != nil {
		p.picture(bg, cx, cy, 1)
	} else {
		p.linear(cx, cy, cx, cy+ch, colCardTop, colCardBottom)
	}

	// Accent bloom behind the header, anchored on the cover. It breathes
	// gently with the song's own pace when there is a pace worth echoing
	// (see pulsePeriodFor); otherwise it just sits at its base brightness,
	// same as before this existed.
	bloomAlpha := 0.20
	if w.pulsePeriod > 0 && !w.calm() {
		bloomAlpha = 0.16 + 0.09*pulseBreath(w.position(now), w.pulsePeriod)
	}
	// Paused, the glow stops breathing and settles a little lower: the song
	// is holding its breath.
	bloomAlpha += (0.14 - bloomAlpha) * w.pauseLevel
	bloom := w.bloomMask(cx+w.px(48), cy+w.px(30), w.px(240), cx, cy, cw, ch, rad)
	p.blitMask(bloom, scaleAlpha(premul(accent), bloomAlpha))

	p.blitMask(w.borderRingMask(cx, cy, cw, ch, rad), colBorder)

	edge := w.px(1.2)
	p.begin(cx, cy, cw, edge*2)
	p.roundRect(cx, cy, cw, ch, rad)
	p.roundRectRev(cx, cy+edge, cw, ch-edge, rad-edge)
	p.flat(colTopEdge)

	if shown > 0 {
		if stripShown {
			w.drawStrip(cx, cy, cw, ch, accent)
		} else {
			w.drawHeader(cx, cy, cw, accent)
			w.drawBody(accent)
			w.drawFooter(cx, cy+ch, cw, accent)
			w.drawGrip(cx+cw, cy+ch)
		}
	}
	if shown < 1 {
		// Mid-fold: lay the card's own surface back over the content in
		// proportion, which fades the content into the card without every
		// drawing routine needing an alpha of its own.
		p.begin(cx, cy, cw, ch)
		p.roundRect(cx, cy, cw, ch, rad)
		if bg != nil {
			p.picture(bg, cx, cy, 1-shown)
		} else {
			p.linear(cx, cy, cx, cy+ch, scaleAlpha(colCardTop, 1-shown), scaleAlpha(colCardBottom, 1-shown))
		}
		p.blitMask(bloom, scaleAlpha(premul(accent), bloomAlpha*(1-shown)))
		p.blitMask(w.borderRingMask(cx, cy, cw, ch, rad), scaleAlpha(colBorder, 1-shown))
	}
}

// headerMetrics places the header's two controls. Like footerMetrics, it is
// shared by the painter and the hit test so what is drawn and what is
// clickable can never drift apart.
func (w *LyricsWindow) headerMetrics() (closeX, closeY, closeR, openX, sliderX, sliderW, sliderY float64) {
	m := w.px(lyrMargin)
	cx, cw := m, float64(w.win.w)-2*m
	inset := w.px(18)

	closeR = w.px(11)
	closeX = cx + cw - inset - closeR
	closeY = m + w.px(19) + closeR

	// The "open in Spotify" icon sits on the close button's own row, the
	// same size and the same hover treatment - one small icon toolbar,
	// rather than a second control competing with the title underneath it.
	openX = closeX - closeR*2 - w.px(6)

	sliderW = w.px(lyrSliderW)
	sliderX = cx + cw - inset - sliderW
	sliderY = m + w.px(58)
	return closeX, closeY, closeR, openX, sliderX, sliderW, sliderY
}

// coverRect places the header's cover art. Shared by the painter and the hit
// test - the same discipline headerMetrics and footerMetrics already use -
// so the art you see is exactly the art you can click to toggle ambient mode.
func (w *LyricsWindow) coverRect() (x, y, size float64) {
	m := w.px(lyrMargin)
	return m + w.px(18), m + w.px(13), w.px(lyrThumb)
}

func (w *LyricsWindow) drawHeader(cx, cy, cw float64, accent color.RGBA) {
	p := w.paint
	fs := w.fonts
	inset := w.px(18)
	thumb := w.px(lyrThumb)

	artX, artY, artSize := w.coverRect()
	w.drawCover(artX, artY, artSize, accent)

	titleFace := fs.face(semibold, w.px(14.5))
	artistFace := fs.face(regular, w.px(12))
	badgeFace := fs.face(bold, w.px(8))

	textX := cx + inset + thumb + w.px(14)
	closeX, closeY, closeR, openX, sliderX, sliderW, sliderY := w.headerMetrics()
	showOpen := w.track.URI != ""

	// The badge normally names where the words came from. It gives way to the
	// opacity readout while the slider drags, and to a hint of what the icon
	// beside it does while that icon is hovered - the same slot doing three
	// jobs rather than three separate labels competing for room.
	label, labelCol := w.sourceLabel(), rgba(255, 255, 255, 0.30)
	switch {
	case w.sliding || time.Now().Before(w.sliderShow):
		label = fmt.Sprintf("%d%%", int(w.opacity()*100+0.5))
		labelCol = premul(accent)
	case w.openHot && showOpen:
		label = "OPEN IN SPOTIFY"
		labelCol = premul(accent)
	}

	// Everything in this row reads right-to-left off the icon toolbar: the
	// open icon (when there is a track to open) sits left of close, and the
	// badge sits left of whichever of those is leftmost.
	rightEdge := closeX - closeR
	if showOpen {
		rightEdge = openX - closeR
	}
	badgeW := 0.0
	// The controls on the right of the header - badge, icons, slider - only
	// show while the pointer is over the panel (see chromeLevel), so at rest
	// the header is just the cover, the title and the artist. The title's
	// room is still measured as if they were showing, so hovering never
	// re-truncates it.
	// The volume pill, while it is up, takes the controls' place.
	ca := w.chromeLevel * (1 - w.volLevel)
	if label != "" {
		badgeW = measureTracked(badgeFace, label, w.px(0.9)) + w.px(14)
		drawTracked(p.dst, badgeFace, scaleAlpha(labelCol, ca),
			rightEdge-badgeW, cy+w.px(34), label, w.px(0.9))
	}

	textMax := rightEdge - badgeW - w.px(12) - textX
	title := w.track.Title
	if title == "" {
		title = "Nothing playing"
	}
	drawText(p.dst, titleFace, colText, textX, cy+w.px(29),
		truncate(titleFace, title, textMax))
	if w.track.Artist != "" && w.volLevel < 0.996 {
		drawText(p.dst, artistFace, scaleAlpha(colTextMuted, 1-w.volLevel), textX, cy+w.px(48),
			truncate(artistFace, w.track.Artist, textMax))
	}

	if ca > 0.004 {
		w.drawClose(closeX, closeY, closeR, ca)
		if showOpen {
			w.drawOpenIcon(openX, closeY, closeR, accent, ca)
		}
		w.drawOpacitySlider(sliderX, sliderY, sliderW, accent, ca)
	}
	if w.volLevel > 0.004 {
		// The volume takes the artist line's place, under the title, in the
		// same text column - part of the header rather than a chip on it.
		w.drawVolumeLine(textX, cy+w.px(44), cx+cw-inset, accent)
	}

	div := cy + w.px(lyrHeaderH) - w.px(1)
	p.begin(cx+inset, div, cw-2*inset, 1)
	p.roundRect(cx+inset, div, cw-2*inset, 1, 0.5)
	p.flat(colLyrDivide)
}

// drawOpenIcon is the "open in Spotify" control: a small icon button on the
// close button's own row, same size and same hover-fills-the-circle
// treatment. The first version of this was a labelled pill under the artist
// name; it was the one thing in the panel that looked like a UI control
// bolted on rather than belonging to it, so it is an icon now, the way close
// and the opacity slider already are.
func (w *LyricsWindow) drawOpenIcon(cx, cy, r float64, accent color.RGBA, a float64) {
	p := w.paint
	col := colLyrClose
	if w.openHot {
		p.begin(cx-r, cy-r, r*2, r*2)
		p.circle(cx, cy, r)
		p.flat(scaleAlpha(rgba(255, 255, 255, 0.12), a))
		col = premul(accent)
	}
	drawArrowGlyph(p, cx, cy, r*0.62, scaleAlpha(col, a))
}

// drawArrowGlyph draws a small diagonal arrow, built from two vector strokes
// rather than a font glyph. The first attempt at this icon used a Unicode
// arrow character as text; it rendered as a tofu box, because nothing
// guarantees the loaded face carries that codepoint. A shape built from the
// same polygon primitives the rest of the panel already uses has no such
// failure mode.
//
// The arrow is built pointing along +x in its own local space, tip at the
// origin, then rotated -45 degrees into place - simpler to get symmetric
// than reasoning about the diagonal directly.
func drawArrowGlyph(p *painter, cx, cy, r float64, col color.RGBA) {
	const c45 = 0.70710678
	rot := func(x, y float64) (float64, float64) {
		return cx + c45*(x+y), cy + c45*(y-x)
	}

	shaftLen := r * 0.95
	headLen := r * 0.66
	headHalf := r * 0.5
	half := math.Max(r*0.16, 1)

	p.begin(cx-r, cy-r, r*2, r*2)
	x0, y0 := rot(-shaftLen, -half)
	x1, y1 := rot(-shaftLen, half)
	x2, y2 := rot(shaftLen-headLen, half)
	x3, y3 := rot(shaftLen-headLen, -half)
	p.polygon(x0, y0, x1, y1, x2, y2, x3, y3)
	p.flat(col)

	p.begin(cx-r, cy-r, r*2, r*2)
	tx, ty := rot(shaftLen, 0)
	bx1, by1 := rot(shaftLen-headLen, headHalf)
	bx2, by2 := rot(shaftLen-headLen, -headHalf)
	p.polygon(tx, ty, bx1, by1, bx2, by2)
	p.flat(col)
}

// drawOpacitySlider is the transparency control: a half-filled disc for a
// label, then a track whose filled part is how solid the panel is.
//
// It is drawn at the panel's own opacity like everything else, which is the
// point - the control shows you the setting by being subject to it.
func (w *LyricsWindow) drawOpacitySlider(x, midY, ww float64, accent color.RGBA, a float64) {
	p := w.paint
	icon := w.px(4.6)
	iconX := x - w.px(9)

	// The glyph: a ring, with its left half filled. Nothing in the font set
	// draws this, and at 9px an icon reads faster than a word.
	p.begin(iconX-icon, midY-icon, icon*2, icon*2)
	p.circle(iconX, midY, icon)
	p.circleRev(iconX, midY, icon-math.Max(w.px(1), 1))
	p.flat(scaleAlpha(rgba(255, 255, 255, 0.34), a))

	p.begin(iconX-icon, midY-icon, icon, icon*2)
	p.circle(iconX, midY, icon-math.Max(w.px(1), 1))
	p.flat(scaleAlpha(rgba(255, 255, 255, 0.34), a))

	h := w.px(lyrSliderH)
	if w.sliderHot || w.sliding {
		h = w.px(4.5)
	}
	y := midY - h/2
	p.begin(x, y, ww, h)
	p.roundRect(x, y, ww, h, h/2)
	p.flat(scaleAlpha(colProgress, a))

	f := opacityFraction(w.opts.Opacity)
	fw := math.Max(ww*f, h)
	p.begin(x, y, fw, h)
	p.roundRect(x, y, fw, h, h/2)
	p.flat(scaleAlpha(premul(accent), 0.85*a))

	knob := w.px(lyrSliderKnob)
	if w.sliderHot || w.sliding {
		knob = w.px(6.5)
	}
	kx := math.Min(math.Max(x+ww*f, x+knob), x+ww-knob)
	p.begin(kx-knob, midY-knob, knob*2, knob*2)
	p.circle(kx, midY, knob)
	p.flat(scaleAlpha(colText, a))
}

// sourceLabel names the provider and whether the timing is real.
func (w *LyricsWindow) sourceLabel() string {
	if w.doc == nil || w.state != docReady {
		return ""
	}
	if w.doc.Instrumental {
		return w.doc.Source
	}
	if w.doc.Synced {
		return w.doc.Source + " · SYNCED"
	}
	return w.doc.Source + " · TEXT"
}

func (w *LyricsWindow) drawCover(x, y, size float64, accent color.RGBA) {
	p := w.paint
	rad := size * 0.22

	clip := func() {
		p.begin(x, y, size, size)
		p.roundRect(x, y, size, size, rad)
	}

	// A soft drop shadow, a few stacked translucent rounds that grow and
	// sink slightly, so the cover sits on the card as an object. A light
	// cover otherwise reads as a white hole cut in the panel.
	for i := 3; i >= 1; i-- {
		g := w.px(float64(i) * 1.2)
		off := w.px(float64(i) * 0.6)
		p.begin(x-g, y-g+off, size+2*g, size+2*g)
		p.roundRect(x-g, y-g+off, size+2*g, size+2*g, rad+g)
		p.flat(rgba(0, 0, 0, 0.10))
	}

	if w.lastArt != nil && w.lastArt.img != nil {
		clip()
		p.picture(w.lastArt.img, x, y, 1)
	} else {
		clip()
		p.linear(x, y, x+size, y+size,
			scaleAlpha(premul(accent), 0.40), scaleAlpha(premul(accent), 0.15))
		r := size * 0.26
		p.begin(x+size/2-r, y+size/2-r, r*2, r*2)
		p.circle(x+size/2, y+size/2, r)
		p.flat(rgba(255, 255, 255, 0.20))
	}
	coverEdge(p, x, y, size, rad) // same outline as the volume card's cover

	if w.coverHot {
		p.begin(x, y, size, size)
		p.roundRect(x, y, size, size, rad)
		p.roundRectRev(x+1.5, y+1.5, size-3, size-3, rad-1.5)
		p.flat(rgba(255, 255, 255, 0.55))
	}
}

// drawClose is the dismiss button: a ring that fills in on hover, with an X.
func (w *LyricsWindow) drawClose(cx, cy, r, a float64) {
	p := w.paint
	col := colLyrClose
	if w.closeHot {
		p.begin(cx-r, cy-r, r*2, r*2)
		p.circle(cx, cy, r)
		p.flat(scaleAlpha(rgba(255, 255, 255, 0.12), a))
		col = colText
	}
	col = scaleAlpha(col, a)

	// Two bars crossed at 45 degrees, drawn as quads so they stay crisp at
	// the size this renders.
	arm := r * 0.46
	half := math.Max(w.px(0.85), 1)
	for _, sign := range []float64{1, -1} {
		dx, dy := arm/math.Sqrt2, sign*arm/math.Sqrt2
		nx, ny := -dy/arm*half, dx/arm*half
		p.begin(cx-r, cy-r, r*2, r*2)
		p.polygon(
			cx-dx+nx, cy-dy+ny,
			cx+dx+nx, cy+dy+ny,
			cx+dx-nx, cy+dy-ny,
			cx-dx-nx, cy-dy-ny,
		)
		p.flat(col)
	}
}

func (w *LyricsWindow) drawBody(accent color.RGBA) {
	bx, by, bw, bh := w.bodyRect()
	if bw <= 0 || bh <= 0 {
		return
	}
	if w.state != docReady || w.doc == nil || len(w.para) == 0 {
		w.drawPlaceholder(bx, by, bw, bh, accent)
		return
	}
	if w.doc.Instrumental {
		w.drawCentred(bx, by, bw, bh, "Instrumental", "No words in this one")
		return
	}

	clip := clipTo(w.paint.dst, bx, by, bw, bh)
	if clip == nil {
		return
	}
	face := w.fonts.face(semibold, w.px(lyrLineSize))
	fade := w.lineH * lyrFadeLines
	synced := w.doc.Synced
	now := time.Now()
	// The middle of a one-row line sitting at the reading anchor - where
	// anchorFor parks the active line, and so where the focus falloff below
	// is measured from.
	focusY := by + bh*lyrAnchor + w.lineH*0.5

	// Freshly opened, the whole body fades in from nothing over lyrOpenFade
	// rather than the usual per-line edge fade doing that work - it has
	// already snapped straight to the right scroll position (see open()),
	// so there is no motion to hide, just an appearance to soften.
	openFade := 1.0
	if !w.openedAt.IsZero() && !w.calm() {
		if t := now.Sub(w.openedAt); t < lyrOpenFade {
			openFade = clamp01(float64(t) / float64(lyrOpenFade))
		}
	}

	// During the intro nothing is highlighted yet, which on its own reads as
	// a panel waiting on something. The same breathing dots that mark a rest
	// between verses sit just above the first line instead, and fade away
	// over the last moment before it is sung.
	if synced && w.active < 0 && len(w.para) > 0 {
		if a := w.introDots(now); a > 0.01 {
			y := by - w.scroll + w.para[0].top - w.lineH*0.7
			w.drawRest(bx, y, accent, a*openFade)
		}
	}

	for i := range w.para {
		para := &w.para[i]
		top := by - w.scroll + para.top
		if top+para.h < by-w.lineH || top > by+bh+w.lineH {
			continue // off the visible strip
		}

		alpha := openFade
		base := colLyrPlain
		pushT := 0.0
		// enter is how far the active line is into taking over from the one
		// before it: 1 once settled, which is also what it is when there was
		// no line before it to hand over from.
		enter := 1.0
		if synced {
			switch {
			case i == w.active:
				base = colLyrActive
			case i < w.active:
				base = colLyrPast
			default:
				base = colLyrNext
			}
			// A hand-over between two lines is one motion seen from both
			// ends, over the same lyrPushDur and the same curve: the line
			// that was active settles into its new look while the new one
			// brightens into its own, instead of one easing out and the
			// other switching on at full brightness in a single frame.
			if w.prevActive >= 0 && !w.calm() {
				if d := now.Sub(w.prevActiveAt); d < lyrPushDur {
					raw := clamp01(float64(d) / float64(lyrPushDur))
					t := 1 - (1-raw)*(1-raw)*(1-raw) // ease-out cubic
					switch i {
					case w.prevActive:
						pushT = t
						base = lerpColor(colLyrActive, base, t)
					case w.active:
						enter = t
						base = lerpColor(colLyrNext, colLyrActive, t)
					}
				}
			}
		}
		// Fade toward both edges so lines dissolve instead of being cut.
		mid := top + para.h/2
		if d := mid - by; d < fade {
			alpha *= clamp01(d / fade)
		}
		if d := by + bh - mid; d < fade {
			alpha *= clamp01(d / fade)
		}
		// Depth of field: every line other than the one being sung dims the
		// further it sits from the reading anchor, so the eye lands on the
		// active line and the one or two around it instead of a uniform
		// wall of text. Measured from where the line is drawn rather than
		// its index, so the falloff glides along with the scroll instead of
		// stepping when the highlight moves.
		if synced && i != w.active {
			d := math.Abs(mid-focusY) / bh
			alpha *= 1 - 0.55*smoothstep(0.05, 0.55, d)
		}
		// Paused, the words step back - the sung line least - so the panel
		// visibly rests rather than looking stuck mid-song.
		if i == w.active {
			alpha *= 1 - 0.22*w.pauseLevel
		} else {
			alpha *= 1 - 0.38*w.pauseLevel
		}
		if alpha <= 0.01 {
			continue
		}

		if para.blank {
			if synced && i == w.active {
				w.drawRest(bx, top+para.h/2, accent, alpha)
			}
			continue
		}

		if synced && i == w.active {
			// A short accent bar in the left gutter, the one piece of colour
			// in the body. It marks the line without recolouring the words,
			// and when the song is paused it splits into a pause sign.
			w.drawActiveMark(bx-w.px(15), top+w.px(3), para.h-w.px(6),
				top+w.lineH*0.5, scaleAlpha(premul(accent), alpha*0.95*enter))
		}

		// A brief upward nudge for the line just settling out of its active
		// look - "pushed away" by the one that replaced it - rather than a
		// standing offset: it rises and returns to its ordinary position
		// within the same lyrPushDur its colour takes to settle.
		lift := 0.0
		if pushT > 0 && pushT < 1 {
			lift = -w.px(6) * math.Sin(math.Pi*pushT)
		}

		// The active line is one flat bright tone, same as every other line
		// just a different one - not a per-word wipe. LRCLIB only times whole
		// lines; a word's own moment is an estimate (see timeWords), good
		// enough to click on but not honest enough to animate a highlight
		// against, so nothing here claims otherwise.
		col := scaleAlpha(base, alpha)
		for r, row := range para.rows {
			baseline := top + lift + w.lineH*0.74 + float64(r)*w.lineH
			for _, wd := range row.words {
				drawText(clip, face, col, bx+wd.x, baseline, wd.text)
			}
		}
	}
}

// drawRest is the three-dot marker shown during an instrumental gap, pulsing
// so a long break does not look like the panel has frozen.
func (w *LyricsWindow) drawRest(x, y float64, accent color.RGBA, alpha float64) {
	p := w.paint
	r := w.px(3)
	gap := w.px(11)
	phase := float64(time.Now().UnixMilli()%1800) / 1800
	for i := 0; i < 3; i++ {
		// Each dot peaks a third of a cycle after the one before it.
		t := math.Mod(phase-float64(i)*0.18+1, 1)
		lift := 0.45 + 0.55*math.Max(0, math.Cos(2*math.Pi*t))
		if w.calm() {
			lift = 0.75 // still dots, no breathing
		}
		cx := x + float64(i)*gap + r
		p.begin(cx-r, y-r, r*2, r*2)
		p.circle(cx, y, r)
		p.flat(scaleAlpha(premul(accent), alpha*lift))
	}
}

func (w *LyricsWindow) drawPlaceholder(bx, by, bw, bh float64, accent color.RGBA) {
	switch w.state {
	case docLoading:
		w.drawLoading(bx, by, bw, bh, accent)
	case docMissing:
		w.drawCentred(bx, by, bw, bh, "No lyrics for this track",
			"LRCLIB has nothing filed for this recording")
	case docFailed:
		w.drawCentred(bx, by, bw, bh, "Could not reach LRCLIB",
			"Check the connection and press Ctrl + knob again")
	default:
		w.drawCentred(bx, by, bw, bh, "Nothing playing", "")
	}
}

func (w *LyricsWindow) drawLoading(bx, by, bw, bh float64, accent color.RGBA) {
	p := w.paint
	cy := by + bh*0.42
	r := w.px(4)
	gap := w.px(16)
	total := gap*2 + r*2
	x := bx + (bw-total)/2

	phase := float64(time.Now().UnixMilli()%1200) / 1200
	for i := 0; i < 3; i++ {
		t := math.Mod(phase-float64(i)*0.16+1, 1)
		lift := 0.3 + 0.7*math.Max(0, math.Cos(2*math.Pi*t))
		cx := x + float64(i)*gap + r
		p.begin(cx-r, cy-r, r*2, r*2)
		p.circle(cx, cy, r)
		p.flat(scaleAlpha(premul(accent), lift))
	}

	face := w.fonts.face(regular, w.px(12.5))
	label := "Looking for lyrics…"
	drawText(p.dst, face, colTextMuted, bx+(bw-measure(face, label))/2, cy+w.px(34), label)
}

func (w *LyricsWindow) drawCentred(bx, by, bw, bh float64, title, sub string) {
	p := w.paint
	titleFace := w.fonts.face(semibold, w.px(15))
	subFace := w.fonts.face(regular, w.px(11.5))

	y := by + bh*0.42
	drawText(p.dst, titleFace, rgba(255, 255, 255, 0.80),
		bx+(bw-measure(titleFace, truncate(titleFace, title, bw)))/2, y,
		truncate(titleFace, title, bw))
	if sub != "" {
		s := truncate(subFace, sub, bw)
		drawText(p.dst, subFace, colTextMuted, bx+(bw-measure(subFace, s))/2, y+w.px(22), s)
	}
}

// footerMetrics is the geometry of the progress row, computed once and used
// by both the painter and the hit test - the rail you can grab is then exactly
// the rail you can see, including as the clock digits change width.
func (w *LyricsWindow) footerMetrics() (railX, railW, midY, colW float64, known bool) {
	face := w.fonts.face(regular, w.px(10.5))
	m := w.px(lyrMargin)
	cx, cw := m, float64(w.win.w)-2*m
	cardBottom := float64(w.win.h) - m

	total := w.track.Duration
	known = total > 0
	colW = measure(face, "0:00")
	if known {
		colW = math.Max(colW, math.Max(
			measure(face, formatClock(w.position(time.Now()))),
			measure(face, formatClock(total))))
	}

	pad, gap := w.px(22), w.px(11)
	midY = cardBottom - w.px(20)
	railX = cx + pad + colW + gap
	railW = cx + cw - pad - colW - gap - railX
	return railX, railW, midY, colW, known
}

// drawFooter is the same progress row the overlay card uses, so the two
// surfaces agree on what a playhead looks like. Unlike the card's, this one is
// a control: hovering thickens it and dragging scrubs the track.
func (w *LyricsWindow) drawFooter(cx, cardBottom, cw float64, accent color.RGBA) {
	p := w.paint
	face := w.fonts.face(regular, w.px(10.5))
	total := w.track.Duration
	elapsed := w.position(time.Now())

	railX, railW, midY, _, known := w.footerMetrics()
	pad := w.px(22)

	if known {
		el, tot := formatClock(elapsed), formatClock(total)
		// The elapsed clock reads the scrub target while dragging, which is
		// what makes the rail usable: you can see where you are about to land.
		col := colTextMuted
		if w.scrubbing {
			col = colText
		} else if w.pauseLevel > 0 {
			blink := lerpColor(colTextMuted, colText, 0.4) // a touch brighter, then blinking
			col = lerpColor(col, scaleAlpha(blink, w.pauseBlink(time.Now())), w.pauseLevel)
		}
		baseline := midY + w.px(3.8)
		drawText(p.dst, face, col, cx+pad, baseline, el)
		drawText(p.dst, face, colTextMuted, cx+cw-pad-measure(face, tot), baseline, tot)
	}

	// The rail grows under the pointer. It is the only affordance saying this
	// row can be dragged, so it has to be felt before it is understood.
	h := w.px(4)
	if w.railHot || w.scrubbing {
		h = w.px(6)
	}
	rad := h / 2
	y := midY - h/2
	if railW <= h {
		return
	}

	p.begin(railX, y, railW, h)
	p.roundRect(railX, y, railW, h, rad)
	p.flat(colProgress)
	if !known {
		return
	}

	frac := clamp01(float64(elapsed) / float64(total))
	fw := math.Max(railW*frac, h)
	p.begin(railX, y, fw, h)
	p.roundRect(railX, y, fw, h, rad)
	p.linear(railX, 0, railX+railW, 0,
		scaleAlpha(premul(accent), 0.7-0.25*w.pauseLevel), scaleAlpha(premul(lighten(accent, 0.25)), 1-0.35*w.pauseLevel))

	capR := w.px(3.6)
	if w.railHot || w.scrubbing {
		capR = w.px(5.4)
	}
	capX := math.Min(math.Max(railX+fw, railX+capR), railX+railW-capR)
	glowR := capR * 2.8
	p.begin(capX-glowR, midY-glowR, glowR*2, glowR*2)
	p.circle(capX, midY, glowR)
	p.radial(capX, midY, glowR, scaleAlpha(premul(accent), 0.55))
	p.begin(capX-capR, midY-capR, capR*2, capR*2)
	p.circle(capX, midY, capR)
	p.flat(colText)
}

// drawGrip is the resize affordance: three diagonal dashes in the corner.
func (w *LyricsWindow) drawGrip(right, bottom float64) {
	p := w.paint
	step := w.px(4.5)
	th := math.Max(w.px(1.4), 1)
	for i := 1; i <= 3; i++ {
		l := float64(i) * step * 1.5
		x0, y0 := right-w.px(7)-l, bottom-w.px(7)
		x1, y1 := right-w.px(7), bottom-w.px(7)-l
		p.begin(x0-th, y1-th, l+2*th, l+2*th)
		p.polygon(x0, y0, x0+th, y0+th, x1+th, y1+th, x1, y1)
		p.flat(scaleAlpha(colLyrGrip, (1-0.22*float64(i-1))*w.chromeLevel))
	}
}

// ---------------------------------------------------------------------------
// Input

// hitZone maps a point in client coordinates onto what is there.
func (w *LyricsWindow) hitZone(x, y int) zone {
	fx, fy := float64(x), float64(y)
	W, H := float64(w.win.w), float64(w.win.h)
	m := w.px(lyrMargin)
	edge := w.px(lyrEdge)
	grip := w.px(lyrGripSize)

	if w.strip || !w.morphAt.IsZero() {
		// Folded, the whole strip is a handle: it drags, and a double-click
		// unfolds it. The close button is the only control on it.
		sx, sy, sr := w.stripClose()
		if math.Hypot(fx-sx, fy-sy) <= sr+w.px(4) {
			return zoneClose
		}
		return zoneHeader
	}

	switch {
	case fx > W-m-grip && fy > H-m-grip:
		return zoneGripCorner
	case fy > H-m-edge && fx > m && fx < W-m:
		return zoneGripBottom
	case fx > W-m-edge && fy > m && fy < H-m:
		return zoneGripCorner // the right edge resizes width the same way
	}

	closeX, closeY, closeR, openX, sliderX, sliderW, sliderY := w.headerMetrics()
	if math.Hypot(fx-closeX, fy-closeY) <= closeR+w.px(4) {
		return zoneClose
	}
	if w.track.URI != "" && math.Hypot(fx-openX, fy-closeY) <= closeR+w.px(4) {
		return zoneOpenSpotify
	}
	if ax, ay, asize := w.coverRect(); fx >= ax && fx <= ax+asize && fy >= ay && fy <= ay+asize {
		return zoneAmbient
	}
	// The slider's grab band reaches past both ends and well above and below
	// the 3px track, which is far too thin to aim at.
	if fy > sliderY-w.px(10) && fy < sliderY+w.px(10) &&
		fx > sliderX-w.px(12) && fx < sliderX+sliderW+w.px(8) {
		return zoneOpacity
	}

	// The rail is a thin thing to hit, so the grab band is much taller than
	// the rail is drawn, and reaches a little past both ends.
	if railX, railW, midY, _, known := w.footerMetrics(); known && railW > 0 {
		grab := w.px(11)
		if fy > midY-grab && fy < midY+grab &&
			fx > railX-w.px(6) && fx < railX+railW+w.px(6) {
			return zoneRail
		}
	}

	if fy < m+w.px(lyrHeaderH) {
		return zoneHeader
	}
	return zoneBody
}

func (w *LyricsWindow) onMouseDown(x, y int) {
	if !w.win.visible {
		return
	}
	z := w.hitZone(x, y)

	if z == zoneBody {
		if wd, ok := w.wordAt(x, y); ok {
			w.seekTo(wd.at)
			return
		}
		if w.handleLineClick(x, y, time.Now()) {
			return // a double-click on a lyric line seeked; nothing to drag
		}
	}

	sx, sy := cursorPos()

	switch z {
	case zoneClose:
		w.close()
		return
	case zoneOpenSpotify:
		w.openTrack()
		return
	case zoneAmbient:
		w.ambientOn = !w.ambientOn
		w.dirty = true
		return
	case zoneGripCorner, zoneGripBottom:
		w.drag = dragResize
	case zoneRail:
		// Pressing anywhere on the rail jumps there immediately rather than
		// waiting for a drag; a click is just a drag of zero length.
		w.drag = dragSeek
		w.scrubbing = true
		w.scrubTo(x)
		w.dirty = true
	case zoneOpacity:
		w.drag = dragOpacity
		w.sliding = true
		w.slideTo(x)
	case zoneHeader:
		// A double-click on the header folds the panel to a single line, or
		// unfolds it; a press that turns into a drag never counts toward one.
		now := time.Now()
		if !w.headerDownAt.IsZero() && now.Sub(w.headerDownAt) < lyrDoubleClickWindow {
			w.toggleStrip(now)
			return
		}
		w.headerDownAt = now
		w.drag = dragMove
	default:
		w.drag = dragScroll
	}
	w.pointer = z
	w.dragX, w.dragY = sx, sy
	w.dragW, w.dragH = w.win.w, w.win.h
	captureMouse(w.win.hwnd)
}

// openTrack fires the "Open in Spotify" callback. It is a no-op, not a
// crash, when there is nothing playing or the caller never wired the
// callback up (the standalone lyrics preview does not touch Spotify at all).
func (w *LyricsWindow) openTrack() {
	if w.track.URI == "" || w.opts.OnOpenSpotify == nil {
		return
	}
	uri := w.track.URI
	go w.opts.OnOpenSpotify(uri)
}

// lineAt is the paragraph under a client-coordinate y, or -1 for none. Only
// synced lyrics have a paragraph worth seeking to, so an unsynced or absent
// doc always misses.
func (w *LyricsWindow) lineAt(y int) int {
	if w.doc == nil || !w.doc.Synced || len(w.para) == 0 {
		return -1
	}
	_, by, _, bh := w.bodyRect()
	fy := float64(y)
	if fy < by || fy > by+bh {
		return -1
	}
	for i := range w.para {
		top := by - w.scroll + w.para[i].top
		if fy >= top && fy < top+w.para[i].h {
			return i
		}
	}
	return -1
}

// wordAt is the word under a client-coordinate point, or ok=false. Only
// synced lyrics have anything worth seeking to, same gate as lineAt.
func (w *LyricsWindow) wordAt(x, y int) (ws wordSpan, ok bool) {
	if w.doc == nil || !w.doc.Synced || len(w.para) == 0 {
		return wordSpan{}, false
	}
	bx, by, _, bh := w.bodyRect()
	fx, fy := float64(x), float64(y)
	if fy < by || fy > by+bh {
		return wordSpan{}, false
	}

	for i := range w.para {
		para := &w.para[i]
		if para.blank {
			continue
		}
		top := by - w.scroll + para.top
		if fy < top || fy >= top+para.h {
			continue
		}
		row := int((fy - top) / w.lineH)
		if row < 0 || row >= len(para.rows) {
			return wordSpan{}, false
		}
		// A generous horizontal pad: words are a thin target, and the pad
		// matters more than it would collide, since two words on the same
		// row are rarely closer together than this.
		pad := w.px(3)
		rx := fx - bx
		for _, wd := range para.rows[row].words {
			if rx >= wd.x-pad && rx <= wd.x+wd.w+pad {
				return wd, true
			}
		}
		return wordSpan{}, false
	}
	return wordSpan{}, false
}

// handleLineClick tracks clicks on lyric lines and seeks when two land on
// the same line inside lyrDoubleClickWindow. now is a parameter rather than
// time.Now() so the pairing logic can be driven by a test clock.
//
// A track of unknown length has no rail to seek with either, so the same
// gate applies here: double-click seeking only exists where there is
// something to seek within.
func (w *LyricsWindow) handleLineClick(x, y int, now time.Time) bool {
	if w.track.Duration <= 0 {
		return false
	}
	idx := w.lineAt(y)

	double := idx >= 0 && idx == w.lastClickIdx && now.Sub(w.lastClickAt) <= lyrDoubleClickWindow
	if !double {
		w.lastClickAt, w.lastClickIdx = now, idx
		return false
	}
	// Consumed: a third click right behind a completed pair starts fresh
	// rather than re-triggering, the same way a real double-click does not
	// chain into a seek on every subsequent click.
	w.lastClickAt, w.lastClickIdx = time.Time{}, -1

	if w.doc == nil || idx >= len(w.doc.Lines) {
		return false
	}
	w.seekTo(w.doc.Lines[idx].At)
	return true
}

func (w *LyricsWindow) onMouseMove(x, y int) {
	if !w.win.visible {
		return
	}
	z := w.hitZone(x, y)
	if hot := z == zoneClose; hot != w.closeHot {
		w.closeHot = hot
		w.dirty = true
	}
	if hot := z == zoneRail; hot != w.railHot {
		w.railHot = hot
		w.dirty = true
	}
	if hot := z == zoneOpacity; hot != w.sliderHot {
		w.sliderHot = hot
		w.dirty = true
	}
	if hot := z == zoneOpenSpotify; hot != w.openHot {
		w.openHot = hot
		w.dirty = true
	}
	if hot := z == zoneAmbient; hot != w.coverHot {
		w.coverHot = hot
		w.dirty = true
	}
	if w.drag == dragNone {
		w.hover = z
		return
	}

	sx, sy := cursorPos()
	dx, dy := sx-w.dragX, sy-w.dragY

	switch w.drag {
	case dragMove:
		// Position is applied by the next present rather than by SetWindowPos,
		// so the move and the repaint land in the same compositor update and
		// the panel never tears against its own content.
		w.win.x += dx
		w.win.y += dy
		w.dragX, w.dragY = sx, sy
		if dx != 0 || dy != 0 {
			w.headerDownAt = time.Time{} // a drag, not half of a double-click
		}
		w.clampToScreen()
		w.dirty = true

	case dragResize:
		nw := clampi(w.dragW+dx, int(w.px(lyrMinW)), int(w.px(lyrMaxW)))
		nh := clampi(w.dragH+dy, int(w.px(lyrMinH)), int(w.px(lyrMaxH)))
		if w.pointer == zoneGripBottom {
			nw = w.win.w
		}
		if nw != w.win.w || nh != w.win.h {
			w.win.w, w.win.h = nw, nh
			w.wrapKey = "" // width changed: the text has to be re-wrapped
			w.dirty = true
		}

	case dragSeek:
		w.scrubTo(x)
		w.dirty = true

	case dragOpacity:
		w.slideTo(x)

	case dragScroll:
		if dy != 0 {
			w.scrollTo = w.clampScroll(w.scrollTo - float64(dy))
			w.manualTil = time.Now().Add(lyrManualHold)
			w.dragX, w.dragY = sx, sy
			w.dirty = true
		}
	}
}

func (w *LyricsWindow) onMouseUp() {
	if w.drag == dragNone {
		return
	}
	mode := w.drag
	w.drag = dragNone
	releaseMouse()

	switch mode {
	case dragMove, dragResize:
		if w.opts.OnGeometry != nil {
			w.opts.OnGeometry(w.win.x, w.win.y, w.win.w, w.savedH())
		}
	case dragSeek:
		w.commitSeek()
	case dragOpacity:
		w.sliding = false
		// Leave the percentage up for a moment: it is the confirmation that
		// the value you let go of is the value that stuck.
		w.sliderShow = time.Now().Add(1500 * time.Millisecond)
		w.dirty = true
		if w.opts.OnOpacity != nil {
			v := w.opts.Opacity
			go w.opts.OnOpacity(v)
		}
	}
}

// slideTo sets the panel's opacity from a pointer position on the slider.
// The change is live: the next frame is composed at the new value, which is
// the only honest way to pick a transparency.
func (w *LyricsWindow) slideTo(x int) {
	_, _, _, _, sliderX, sliderW, _ := w.headerMetrics()
	w.opts.Opacity = opacityAt(float64(x), sliderX, sliderW)
	w.dirty = true
}

// scrubTo moves the handle to a pointer position, in client coordinates.
func (w *LyricsWindow) scrubTo(x int) {
	railX, railW, _, _, known := w.footerMetrics()
	if !known {
		return
	}
	w.scrubPos = seekTarget(float64(x), railX, railW, w.track.Duration)
}

// commitSeek hands the dropped position to the daemon and adopts it locally,
// so the rail stays where it was let go instead of springing back while the
// request is in flight.
func (w *LyricsWindow) commitSeek() {
	if !w.scrubbing {
		return
	}
	pos := w.scrubPos
	w.scrubbing = false
	w.seekTo(pos)
}

// seekTo adopts pos as the playhead locally and reports it upstream. Both
// letting go of the rail's handle and double-clicking a lyric line land
// here, so a seek behaves identically no matter which one triggered it.
func (w *LyricsWindow) seekTo(pos time.Duration) {
	w.track.Position = pos
	w.track.PositionAt = time.Now()
	w.seekHold = time.Now().Add(seekHoldFor)
	w.manualTil = time.Time{} // let the highlight snap to the new spot
	w.dirty = true

	if w.opts.OnSeek != nil {
		go w.opts.OnSeek(pos)
	}
}

func (w *LyricsWindow) onWheel(notches float64) {
	if !w.win.visible {
		return
	}
	w.scrollTo = w.clampScroll(w.scrollTo - notches*w.px(lyrWheelStep))
	w.manualTil = time.Now().Add(lyrManualHold)
	w.dirty = true
}

// applyCursor gives each zone its own pointer. Returning true tells Windows
// the message is handled and its default arrow should not be restored.
func (w *LyricsWindow) applyCursor() bool {
	if !w.win.visible {
		return false
	}
	switch w.hover {
	case zoneGripCorner:
		setCursorShape(cursorSizeNWSE)
	case zoneGripBottom:
		setCursorShape(cursorSizeNS)
	case zoneClose, zoneRail, zoneOpacity, zoneOpenSpotify, zoneAmbient:
		setCursorShape(cursorHand)
	default:
		setCursorShape(cursorArrow)
	}
	return true
}

// clampToScreen keeps at least a corner of the panel reachable, so a panel
// dragged off the edge can always be dragged back.
func (w *LyricsWindow) clampToScreen() {
	vw, vh := virtualScreen()
	keep := int(w.px(60))
	if w.win.x > vw-keep {
		w.win.x = vw - keep
	}
	if w.win.y > vh-keep {
		w.win.y = vh - keep
	}
	if w.win.x+w.win.w < keep {
		w.win.x = keep - w.win.w
	}
	if w.win.y < 0 {
		w.win.y = 0
	}
}

// drawActiveMark is the bar beside the line being sung: one slim accent bar
// running the height of the line while the song plays, and two short bars -
// a pause sign - centred on the line's first row while it is paused. The
// one becomes the other: the bar shortens toward the row's middle as it
// splits in two, following pauseLevel, so pausing reads as the mark itself
// changing rather than an icon swapped in.
func (w *LyricsWindow) drawActiveMark(x, top, h, rowMid float64, col color.RGBA) {
	p := w.paint
	pl := w.pauseLevel
	barW := w.px(lyrActiveBarW)
	ph := w.px(12)
	split := w.px(2.6) * pl

	bh := h + (ph-h)*pl
	mid := top + h/2 + (rowMid-(top+h/2))*pl
	y := mid - bh/2
	x0, x1 := x-split, x+split

	p.begin(x0, y, x1-x0+barW, bh)
	p.roundRect(x0, y, barW, bh, barW/2)
	if split > 0.05 {
		p.roundRect(x1, y, barW, bh, barW/2)
	}
	p.flat(col)
}

// pauseBlink is the paused elapsed clock's brightness: a slow fade in and
// out, the way a CD player's display blinks its time while paused. Steady
// and dimmed instead when motion is off.
func (w *LyricsWindow) pauseBlink(now time.Time) float64 {
	if w.calm() {
		return 0.55
	}
	t := float64(now.UnixMilli()%1600) / 1600
	return 0.38 + 0.62*(0.5+0.5*math.Cos(2*math.Pi*t))
}

// stripClose places strip mode's close button: right end, vertically centred.
func (w *LyricsWindow) stripClose() (x, y, r float64) {
	m := w.px(lyrMargin)
	cw := float64(w.win.w) - 2*m
	r = w.px(10)
	return m + cw - w.px(14) - r, m + w.px(lyrStripH)/2, r
}

// drawStrip is the panel folded to one line, for keeping the words in the
// corner of your eye while a game or a document has the rest of the screen.
//
// It is built around one object rather than a row of indicators: the cover
// becomes a small record that turns while the song plays and stops when it
// is paused, with the song's progress as a thin ring around it. Beside it,
// the line being sung fills with light as it goes, and the next line waits
// underneath, small and dim, rising into place when its turn comes.
func (w *LyricsWindow) drawStrip(cx, cy, cw, ch float64, accent color.RGBA) {
	pos := w.position(time.Now())
	midY := cy + ch/2

	// Sized to the strip itself, not to a window still unfolding.
	d := math.Min(ch, w.px(lyrStripH)) - w.px(22)
	discX := cx + w.px(15)
	w.drawDisc(discX+d/2, midY, d/2, pos, accent)

	textX := discX + d + w.px(16)
	closeX, closeY, closeR := w.stripClose()
	textR := closeX - closeR - w.px(10)

	if la := 1 - w.volLevel; la > 0.004 {
		// The words give way to the volume while it shows.
		w.drawStripLine(textX, textR, cy, ch, pos, accent, la)
	}
	if w.volLevel > 0.004 {
		w.drawVolumeLine(textX, midY, textR, accent)
	}
	if ca := w.chromeLevel * (1 - w.volLevel); ca > 0.004 {
		w.drawClose(closeX, closeY, closeR, ca)
	}
}

// discPeriod is one turn of the strip's record. Slow enough to read as
// turning rather than spinning, so it stays in the corner of the eye.
const discPeriod = 9 * time.Second

// drawDisc is strip mode's record: the cover, cut round, turning with the
// playhead - so it stops exactly when the song does, and a seek turns it -
// with a spindle at its centre and a gloss that stays put while the record
// turns under it, which is what makes the turning visible. The song's
// progress runs as a ring around it. Paused, the record darkens a little
// and a pause sign settles on it.
func (w *LyricsWindow) drawDisc(cx, cy, r float64, pos time.Duration, accent color.RGBA) {
	p := w.paint
	pl := w.pauseLevel

	// The ring: a faint full track and the played arc from twelve o'clock.
	rr := r + w.px(4.5)
	th := math.Max(w.px(1.1), 0.8)
	p.begin(cx-rr-th, cy-rr-th, 2*(rr+th), 2*(rr+th))
	p.circle(cx, cy, rr+th)
	p.circleRev(cx, cy, rr-th)
	p.flat(rgba(255, 255, 255, 0.09))
	if dur := w.track.Duration; dur > 0 {
		frac := clamp01(float64(pos) / float64(dur))
		if frac > 0.002 {
			p.begin(cx-rr-th, cy-rr-th, 2*(rr+th), 2*(rr+th))
			arcSpan(p, cx, cy, rr, th, -math.Pi/2, -math.Pi/2+2*math.Pi*frac)
			p.flat(lerpColor(premul(accent), rgba(255, 255, 255, 0.40), pl))
		}
	}

	// The record itself.
	angle := 2 * math.Pi * float64(pos%discPeriod) / float64(discPeriod)
	if w.calm() {
		angle = 0
	}
	disc := w.discImage(r, angle, accent)
	p.begin(cx-r, cy-r, 2*r, 2*r)
	p.roundRect(cx-r, cy-r, 2*r, 2*r, 0)
	p.picture(disc, math.Floor(cx-r), math.Floor(cy-r), 1)

	// Gloss: a soft light from the upper left that does not turn.
	p.begin(cx-r, cy-r, 2*r, 2*r)
	p.circle(cx, cy, r)
	p.linear(cx-r, cy-r, cx+r*0.4, cy+r*0.4, rgba(255, 255, 255, 0.16), color.RGBA{})

	// Rim and spindle.
	p.begin(cx-r, cy-r, 2*r, 2*r)
	p.circle(cx, cy, r)
	p.circleRev(cx, cy, r-1)
	p.flat(rgba(255, 255, 255, 0.14))
	hole := r * 0.2
	p.begin(cx-hole, cy-hole, 2*hole, 2*hole)
	p.circle(cx, cy, hole)
	p.flat(rgba(16, 16, 20, 0.96))
	dot := hole * 0.42
	p.begin(cx-dot, cy-dot, 2*dot, 2*dot)
	p.circle(cx, cy, dot)
	p.flat(scaleAlpha(premul(accent), 1-pl))

	if pl > 0.01 {
		p.begin(cx-r, cy-r, 2*r, 2*r)
		p.circle(cx, cy, r)
		p.flat(rgba(0, 0, 0, 0.42*pl))
		bw, bh, gap := w.px(3), r*0.62, w.px(3.2)
		p.begin(cx-gap-bw, cy-bh/2, 2*(gap+bw), bh)
		p.roundRect(cx-gap/2-bw, cy-bh/2, bw, bh, bw/2)
		p.roundRect(cx+gap/2, cy-bh/2, bw, bh, bw/2)
		p.flat(rgba(255, 255, 255, 0.92*pl))
	}
}

// discImage renders the cover cut round and turned by angle, antialiased at
// the rim, into a scratch image 2r across.
func (w *LyricsWindow) discImage(r, angle float64, accent color.RGBA) *image.RGBA {
	n := int(math.Ceil(2*r)) + 1
	var src *image.RGBA
	if w.lastArt != nil && w.lastArt.img != nil {
		src = w.lastArt.img
	}
	key := discKey{r: r, src: src, accent: accent}
	if src != nil {
		// A placeholder looks the same at every angle; a cover is redrawn
		// only once it has turned a visible step.
		key.step = int(math.Round(angle / (2 * math.Pi) * 1440))
	}
	if w.discLayer != nil && w.discKey == key {
		return w.discLayer
	}
	w.discKey = key
	if w.discLayer == nil || w.discLayer.Bounds().Dx() != n {
		w.discLayer = image.NewRGBA(image.Rect(0, 0, n, n))
	}
	dst := w.discLayer
	c := float64(n) / 2
	sn, cs := math.Sincos(-angle)
	var sw, sh, k float64
	if src != nil {
		sw, sh = float64(src.Bounds().Dx()), float64(src.Bounds().Dy())
		k = math.Min(sw, sh) / (2 * r)
	}
	base := premul(accent)
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			i := y*dst.Stride + x*4
			dx, dy := float64(x)+0.5-c, float64(y)+0.5-c
			cov := clamp01(r - math.Hypot(dx, dy) + 0.5)
			if cov <= 0 {
				dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = 0, 0, 0, 0
				continue
			}
			var cr, cg, cb float64
			if src != nil {
				sx := sw/2 + (dx*cs-dy*sn)*k - 0.5
				sy := sh/2 + (dx*sn+dy*cs)*k - 0.5
				cr, cg, cb = bilinearRGB(src, sx, sy)
			} else {
				// No cover yet: an accent-tinted record with faint grooves.
				g := 0.30 + 0.06*math.Sin(math.Hypot(dx, dy)*1.7)
				cr = 22 + float64(base.R)*g
				cg = 22 + float64(base.G)*g
				cb = 26 + float64(base.B)*g
			}
			dst.Pix[i] = clampByte(cr * cov)
			dst.Pix[i+1] = clampByte(cg * cov)
			dst.Pix[i+2] = clampByte(cb * cov)
			dst.Pix[i+3] = clampByte(255 * cov)
		}
	}
	return dst
}

// discKey is what the strip's record image depends on.
type discKey struct {
	r      float64
	src    *image.RGBA
	accent color.RGBA
	step   int
}

// bilinearRGB samples an opaque image at a fractional position, clamped to
// its edges.
func bilinearRGB(img *image.RGBA, x, y float64) (r, g, b float64) {
	bw, bh := img.Bounds().Dx(), img.Bounds().Dy()
	x0, y0 := math.Floor(x), math.Floor(y)
	fx, fy := x-x0, y-y0
	at := func(xi, yi int) (float64, float64, float64) {
		xi = min(max(xi, 0), bw-1)
		yi = min(max(yi, 0), bh-1)
		i := yi*img.Stride + xi*4
		return float64(img.Pix[i]), float64(img.Pix[i+1]), float64(img.Pix[i+2])
	}
	ix, iy := int(x0), int(y0)
	r00, g00, b00 := at(ix, iy)
	r10, g10, b10 := at(ix+1, iy)
	r01, g01, b01 := at(ix, iy+1)
	r11, g11, b11 := at(ix+1, iy+1)
	lerp := func(a, b, c, d float64) float64 {
		top := a + (b-a)*fx
		bot := c + (d-c)*fx
		return top + (bot-top)*fy
	}
	return lerp(r00, r10, r01, r11), lerp(g00, g10, g01, g11), lerp(b00, b10, b01, b11)
}

// arcSpan adds an arc of thickness 2*th along radius r from angle a0 to a1
// (radians, clockwise on screen) to the current path, with round ends.
func arcSpan(p *painter, cx, cy, r, th, a0, a1 float64) {
	steps := max(4, int(math.Abs(a1-a0)*r/3))
	pts := make([]float64, 0, (steps+1)*4)
	for k := 0; k <= steps; k++ {
		t := a0 + (a1-a0)*float64(k)/float64(steps)
		pts = append(pts, cx+(r+th)*math.Cos(t), cy+(r+th)*math.Sin(t))
	}
	for k := steps; k >= 0; k-- {
		t := a0 + (a1-a0)*float64(k)/float64(steps)
		pts = append(pts, cx+(r-th)*math.Cos(t), cy+(r-th)*math.Sin(t))
	}
	p.polygon(pts...)
	for _, t := range []float64{a0, a1} {
		p.circle(cx+r*math.Cos(t), cy+r*math.Sin(t), th)
	}
}

// drawStripLine is strip mode's words: the line being sung, filling with
// light as it goes, and the next one waiting underneath.
//
// The fill is a wide, soft brightening driven by the line's own timing -
// LRCLIB times lines, not words - so its edge is deliberately blurred over
// a few letters rather than snapping word to word: it says how far through
// the line the singer is, without claiming which syllable.
func (w *LyricsWindow) drawStripLine(x, right, cy, ch float64, pos time.Duration, accent color.RGBA, a float64) {
	now := time.Now()
	midY := cy + ch/2
	areaW := right - x

	if w.state != docReady || w.doc == nil || !w.doc.Synced || len(w.doc.Lines) == 0 || w.doc.Instrumental {
		// Not following a synced song: title over artist, like the header.
		tf := w.fonts.face(semibold, w.px(14.5))
		af := w.fonts.face(regular, w.px(11.5))
		title := w.track.Title
		if title == "" {
			title = "Nothing playing"
		}
		p := w.paint
		drawText(p.dst, tf, scaleAlpha(colText, a), x, midY-w.px(1.5), truncate(tf, title, areaW))
		if w.track.Artist != "" {
			drawText(p.dst, af, scaleAlpha(colTextMuted, a), x, midY+w.px(14), truncate(af, w.track.Artist, areaW))
		}
		return
	}

	main := w.fonts.face(semibold, w.px(15.5))
	sub := w.fonts.face(regular, w.px(11.5))
	mainY, subY := midY+w.px(0.5), midY+w.px(16)
	dim := 1 - 0.22*w.pauseLevel

	// What sits in the main slot for line i: its words, or for the intro and
	// rests, the breathing dots. And what waits under it.
	slot := func(i int) (text string, dots bool, next string) {
		switch {
		case i < 0:
			return "", true, nextWords(w.doc.Lines, 0)
		case strings.TrimSpace(w.doc.Lines[i].Text) == "":
			return "", true, nextWords(w.doc.Lines, i+1)
		default:
			return w.doc.Lines[i].Text, false, nextWords(w.doc.Lines, i+1)
		}
	}

	drawMain := func(i int, dy, alpha float64) {
		if alpha <= 0.01 {
			return
		}
		text, dots, _ := slot(i)
		if dots {
			w.drawRest(x+w.px(1), mainY-w.px(5)+dy, accent, alpha*a)
			return
		}
		lp := w.lineProgress(i, pos)
		tw := measure(main, text)
		offset := 0.0
		if over := tw - areaW; over > 0 {
			// Too long for the strip: pan along it as it is sung.
			offset = over * smoothstep(0.1, 0.9, lp)
		}
		tx := x - offset
		soft := w.px(34)
		edge := tx - soft + (tw+soft*2)*lp // the fill's leading edge
		fadeL, fadeR := offset > 0.5, tw-offset > areaW+0.5
		ramp := w.px(18)
		mask := func(px float64) float64 {
			f := 1.0
			if fadeL {
				f = math.Min(f, smoothstep(x, x+ramp, px))
			}
			if fadeR {
				f = math.Min(f, 1-smoothstep(right-ramp, right, px))
			}
			return f
		}
		// Unsung first, then the sung part over it.
		w.drawTextMasked(main, scaleAlpha(colLyrNext, alpha*a*dim), x, right, mainY+dy, tx, text, mask)
		lit := lerpColor(colLyrActive, rgba(255, 255, 255, 0.80), w.pauseLevel)
		w.drawTextMasked(main, scaleAlpha(lit, alpha*a), x, right, mainY+dy, tx, text,
			func(px float64) float64 { return mask(px) * (1 - smoothstep(edge-soft, edge+soft, px)) })
	}
	drawSub := func(text string, dy, alpha float64) {
		if text == "" || alpha <= 0.01 {
			return
		}
		drawText(w.paint.dst, sub, scaleAlpha(rgba(255, 255, 255, 0.36), alpha*a*dim), x, subY+dy,
			truncate(sub, text, areaW))
	}

	cur := w.active
	_, _, next := slot(cur)
	if w.prevActive >= 0 && !w.calm() {
		if d := now.Sub(w.prevActiveAt); d < lyrPushDur+120*time.Millisecond {
			// The hand-over: the sung line lifts away, the waiting line rises
			// from below into the main slot, and the one after it fades in
			// underneath.
			t := easeOutCubic(float64(d) / float64(lyrPushDur+120*time.Millisecond))
			rise := subY - mainY
			drawMain(w.prevActive, -w.px(16)*t, (1-t)*(1-t)*(1-t))
			drawMain(cur, rise*(1-t), t)
			drawSub(next, w.px(8)*(1-t), t)
			return
		}
	}
	drawMain(cur, 0, 1)
	drawSub(next, 0, 1)
}

// nextWords is the text of the first non-blank line at or after i.
func nextWords(lines []LyricLine, i int) string {
	for ; i >= 0 && i < len(lines); i++ {
		if t := strings.TrimSpace(lines[i].Text); t != "" {
			return t
		}
	}
	return ""
}

// drawVolumeLine is the knob's volume inside the panel: a speaker, the same
// twenty-segment meter as the volume card, and the reading - one row in the
// text column, centred on midY. In the full panel it stands in for the
// artist line under the title; folded, for the line of lyrics. Being the
// card's own meter rather than a chip of its own is what makes it read as
// part of the panel: the same object wherever the volume shows.
//
// It rises a few pixels into place as it fades in, and the card's click cues
// run on it too: the segment that just lit flashes, one that just went out
// leaves a ghost, the reading rolls, and the top of the dial warms to amber.
func (w *LyricsWindow) drawVolumeLine(x, midY, right float64, accent color.RGBA) {
	p := w.paint
	a := w.volLevel
	e := 1 - (1-a)*(1-a)*(1-a)
	midY += w.px(5) * (1 - e)
	v := w.volValue
	muted := v <= 0

	// Speaker: waves light with the level, the rest stay as faint ghosts so
	// the icon keeps one shape. Muted, a cross instead.
	s := w.px(13)
	iy := midY - s/2
	iw := s*speakerAspect + w.px(3)
	p.begin(x, iy, iw, s)
	speakerBody(p, x, iy, s)
	p.flat(scaleAlpha(colText, a))
	if muted {
		p.begin(x, iy, iw, s)
		speakerCross(p, x, iy, s)
		p.flat(scaleAlpha(colTextMuted, a))
	} else {
		waves := 1
		if v >= 34 {
			waves = 2
		}
		if v >= 67 {
			waves = 3
		}
		p.begin(x, iy, iw, s)
		speakerWaves(p, x, iy, s, 0, waves)
		p.flat(scaleAlpha(colText, a))
		if waves < 3 {
			p.begin(x, iy, iw, s)
			speakerWaves(p, x, iy, s, waves, 3)
			p.flat(scaleAlpha(rgba(255, 255, 255, 0.18), a))
		}
	}

	// The reading, right-aligned in a slot sized for "100%".
	face := w.fonts.face(semibold, w.px(13))
	slot := measureTabular(face, "100%")
	roll, from := 1.0, v
	if !w.volChangedAt.IsZero() && !w.calm() {
		if t := float64(time.Since(w.volChangedAt)) / float64(rollDur); t < 1 {
			roll, from = t, w.volFrom
		}
	}
	col := colText
	if muted {
		col = colTextMuted
	}
	drawRollingReading(p.dst, face, scaleAlpha(col, a), right, midY+w.px(4.6), from, v, roll)

	// The meter between them.
	const n = 20
	mx := x + iw + w.px(9)
	mw := right - slot - w.px(12) - mx
	if mw < n*w.px(3) {
		return
	}
	gap := w.px(2.4)
	segW := (mw - gap*(n-1)) / n
	segH := w.px(7)
	segY := midY - segH/2
	litFor := func(v int) int {
		l := int(clamp01(float64(v)/100)*n + 0.5)
		if v > 0 && l == 0 {
			l = 1
		}
		return l
	}
	lit := litFor(v)

	flash, up, lo, hi := 0.0, false, 0, 0
	if !w.volChangedAt.IsZero() && !w.calm() {
		if t := float64(time.Since(w.volChangedAt)) / float64(lyrVolFlash); t < 1 {
			flash = (1 - t) * (1 - t)
			f := litFor(w.volFrom)
			up = lit > f
			lo, hi = min(f, lit), max(f, lit)
		}
	}

	track := rgba(255, 255, 255, 0.13)
	if muted {
		track = rgba(255, 255, 255, 0.07)
	}
	for i := 0; i < n; i++ {
		sx := mx + float64(i)*(segW+gap)
		heat := segHeat(i, n)
		flashing := flash > 0 && i >= lo && i < hi
		seg := func() {
			p.begin(sx, segY, segW, segH)
			p.roundRect(sx, segY, segW, segH, w.px(1.5))
		}
		seg()
		switch {
		case i < lit:
			p.linear(mx, 0, mx+mw, 0, scaleAlpha(premul(accent), a), scaleAlpha(premul(lighten(accent, 0.3)), a))
			if heat > 0 {
				seg()
				p.flat(scaleAlpha(colHot, (0.25+0.6*heat)*a))
			}
			if flashing && up {
				seg()
				p.flat(scaleAlpha(rgba(255, 255, 255, 0.6*flash), a))
			}
		case flashing:
			p.flat(scaleAlpha(lerpColor(track, scaleAlpha(premul(accent), 0.55), flash), a))
		default:
			p.flat(scaleAlpha(track, a))
			if heat > 0 && !muted {
				seg()
				p.flat(scaleAlpha(colHot, (0.05+0.05*heat)*a))
			}
		}
	}
}

// drawTextMasked draws text at textX on baseline, shown only between left
// and right and scaled at each column by mask(x). The text goes onto a
// scratch layer first, the mask is applied to that layer, and the layer is
// laid onto the frame - so only the words fade, never the card behind them.
func (w *LyricsWindow) drawTextMasked(face font.Face, col color.RGBA, left, right, baseline, textX float64, text string, mask func(x float64) float64) {
	m := face.Metrics()
	top := baseline - float64(m.Ascent)/64 - 2
	h := float64(m.Ascent+m.Descent)/64 + 4
	iw, ih := int(math.Ceil(right-left))+1, int(math.Ceil(h))+1
	if iw <= 0 || ih <= 0 {
		return
	}
	if w.fadeLayer == nil || w.fadeLayer.Bounds().Dx() < iw || w.fadeLayer.Bounds().Dy() < ih {
		w.fadeLayer = image.NewRGBA(image.Rect(0, 0, iw+64, ih+16))
	}
	layer := w.fadeLayer.SubImage(image.Rect(0, 0, iw, ih)).(*image.RGBA)
	for y := 0; y < ih; y++ {
		row := layer.Pix[y*layer.Stride : y*layer.Stride+iw*4]
		for i := range row {
			row[i] = 0
		}
	}
	ox, oy := math.Floor(left), math.Floor(top)
	drawText(layer, face, col, textX-ox, baseline-oy, text)

	for x := 0; x < iw; x++ {
		f := clamp01(mask(ox + float64(x) + 0.5))
		if f >= 1 {
			continue
		}
		for y := 0; y < ih; y++ {
			i := y*layer.Stride + x*4
			for k := 0; k < 4; k++ {
				layer.Pix[i+k] = uint8(float64(layer.Pix[i+k]) * f)
			}
		}
	}
	p := w.paint
	p.begin(ox, oy, float64(iw), float64(ih))
	p.roundRect(ox, oy, float64(iw), float64(ih), 0)
	p.picture(layer, ox, oy, 1)
}
