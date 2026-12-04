package osd

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"golang.org/x/image/vector"
)

// The panel's outer chrome - the three shadow rings, the border ring, the
// card's own background, the header's accent bloom - only changes shape on
// a resize, and only changes colour when the track's accent, ambient mode or
// the pulse changes. Rebuilding it through the vector rasteriser from
// scratch was, measured, about 85% of a frame's cost: geometry that is
// almost always identical to the frame before it, redone anyway.
//
// This is the same fix the overlay card already applies to its own shadow
// and its bar glow (see cache.go): rasterise once, cache the result, and
// blit it on every later frame instead. It is what turns the pulse from a
// feature that would have made the panel noticeably heavier to keep open
// into one that costs nothing extra once the shape is drawn the first time.
type lyricsCache struct {
	shadowRings [3]maskCache
	border      maskCache
	bloom       maskCache

	bgImg *image.RGBA
	bgKey string

	// The card background with the instrumental wash baked over it. See
	// backdrop.
	washImg *image.RGBA
	washKey string
}

// washStep is how often the instrumental wash is rebuilt while it drifts.
// Its orbit takes about two minutes, so ten positions a second is already
// far finer than any movement the eye can pick out.
const washStep = 100 * time.Millisecond

// backdrop is the card's fill for this frame: the cached background, with
// the instrumental wash baked over it while one is showing (see inLongGap
// and restLevel).
//
// The wash used to be painted straight onto the frame as two full-card
// radial gradients - a square root per pixel, twice, every frame - which
// measured at about 3.4ms a frame on its own and pushed the panel past its
// 144fps budget for as long as an intro lasted. It drifts far too slowly to
// need that: it is now rebuilt at most every washStep, from a small
// low-resolution version scaled up (it is a soft blur either way, so the
// low resolution is invisible), and every frame in between just reuses it.
// No corner clipping is needed here: the card's own rounded path clips this
// image like it clips the plain background.
func (w *LyricsWindow) backdrop(cw, ch int, accent color.RGBA) *image.RGBA {
	bg := w.cardBackground(cw, ch)
	if bg == nil || w.restLevel <= 0.004 {
		return bg
	}
	pos := w.position(time.Now())
	level := math.Round(w.restLevel*32) / 32
	key := fmt.Sprintf("%s|%d|%.3f|%v", w.lc.bgKey, pos/washStep, level, accent)
	if key == w.lc.washKey && w.lc.washImg != nil {
		return w.lc.washImg
	}

	img := w.lc.washImg
	if img == nil || img.Bounds() != bg.Bounds() {
		img = image.NewRGBA(bg.Bounds())
	}
	copy(img.Pix, bg.Pix)
	small := buildWash(cw, ch, float64(pos)/float64(time.Second), level, accent)
	upscaleOver(img, small, washScale)

	w.lc.washImg, w.lc.washKey = img, key
	return img
}

// washScale is how much smaller than the card the wash is computed before
// being scaled up over it.
const washScale = 8

// upscaleOver bilinearly scales src up by an integer factor and composites
// it source-over onto dst, both premultiplied, src's pixel (x, y) covering
// dst's block starting at (x*factor, y*factor) and centred at its middle.
//
// A general-purpose scaler did this job first and was most of a rebuild's
// cost - about 5ms for a full card. This one knows its inputs: integer
// factor, RGBA both sides, so per row it only blends two precomputed source
// rows and per pixel only two neighbours, in fixed point.
func upscaleOver(dst, src *image.RGBA, factor int) {
	db, sb := dst.Bounds(), src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw < 2 || sh < 2 || factor < 1 {
		return
	}
	// Source coordinate of each destination column, in 8.8 fixed point,
	// sampling at pixel centres.
	xs := make([]int32, db.Dx())
	for x := range xs {
		f := (float64(x)+0.5)/float64(factor) - 0.5
		f = math.Max(0, math.Min(f, float64(sw-1)-1e-6))
		xs[x] = int32(f * 256)
	}
	row := make([]uint32, sw*4) // the two source rows blended vertically
	for y := 0; y < db.Dy(); y++ {
		fy := (float64(y)+0.5)/float64(factor) - 0.5
		fy = math.Max(0, math.Min(fy, float64(sh-1)-1e-6))
		y0 := int(fy)
		wy := uint32((fy - float64(y0)) * 256)
		r0 := src.Pix[src.PixOffset(sb.Min.X, sb.Min.Y+y0):]
		r1 := src.Pix[src.PixOffset(sb.Min.X, sb.Min.Y+y0+1):]
		for i := range row {
			row[i] = uint32(r0[i])*(256-wy) + uint32(r1[i])*wy // 16.8
		}
		di := dst.PixOffset(db.Min.X, db.Min.Y+y)
		for x := 0; x < db.Dx(); x++ {
			fx := xs[x]
			x0 := int(fx >> 8)
			wx := uint32(fx & 0xff)
			x1 := x0 + 1
			if x1 >= sw {
				x1 = sw - 1
			}
			a := (row[x0*4+3]*(256-wx) + row[x1*4+3]*wx) >> 16
			if a == 0 {
				di += 4
				continue
			}
			r := (row[x0*4+0]*(256-wx) + row[x1*4+0]*wx) >> 16
			g := (row[x0*4+1]*(256-wx) + row[x1*4+1]*wx) >> 16
			b := (row[x0*4+2]*(256-wx) + row[x1*4+2]*wx) >> 16
			keep := 255 - a
			dst.Pix[di+0] = uint8(r + uint32(dst.Pix[di+0])*keep/255)
			dst.Pix[di+1] = uint8(g + uint32(dst.Pix[di+1])*keep/255)
			dst.Pix[di+2] = uint8(b + uint32(dst.Pix[di+2])*keep/255)
			dst.Pix[di+3] = uint8(a + uint32(dst.Pix[di+3])*keep/255)
			di += 4
		}
	}
}

// buildWash renders the instrumental wash - two soft blobs in the accent's
// colour on a slow orbit - at 1/washScale of the card's size, as a
// premultiplied image ready to be scaled up over the background. t is the
// playhead in seconds: the orbit follows the song, not the wall clock, so a
// paused track holds it still. level fades the whole thing in and out.
func buildWash(cw, ch int, t, level float64, accent color.RGBA) *image.RGBA {
	sw, sh := cw/washScale+2, ch/washScale+2
	img := image.NewRGBA(image.Rect(0, 0, sw, sh))
	fw, fh := float64(cw), float64(ch)
	short := math.Min(fw, fh)
	base := 0.16 * level

	type blob struct {
		x, y, r float64
		col     color.RGBA
	}
	a1 := t * 0.05
	a2 := t*-0.037 + 2.1
	blobs := [2]blob{
		{fw*0.55 + math.Cos(a1)*fw*0.22, fh*0.40 + math.Sin(a1*0.83)*fh*0.20, short * 0.55,
			scaleAlpha(premul(accent), base)},
		{fw*0.42 + math.Cos(a2)*fw*0.26, fh*0.62 + math.Sin(a2*1.1)*fh*0.22, short * 0.45,
			scaleAlpha(premul(lighten(accent, 0.22)), base*0.8)},
	}

	for y := 0; y < sh; y++ {
		py := (float64(y) + 0.5) * washScale
		for x := 0; x < sw; x++ {
			px := (float64(x) + 0.5) * washScale
			var r, g, b, a float64
			for _, bl := range blobs {
				d := math.Hypot(px-bl.x, py-bl.y) / bl.r
				if d >= 1 {
					continue
				}
				f := (1 - d) * (1 - d) // painter.radial's own falloff
				// Premultiplied source-over: the second blob over the first.
				sa := float64(bl.col.A) * f / 255
				keep := 1 - sa
				r = float64(bl.col.R)*f + r*keep
				g = float64(bl.col.G)*f + g*keep
				b = float64(bl.col.B)*f + b*keep
				a = sa + a*keep
			}
			i := img.PixOffset(x, y)
			img.Pix[i+0] = uint8(math.Min(r, 255))
			img.Pix[i+1] = uint8(math.Min(g, 255))
			img.Pix[i+2] = uint8(math.Min(b, 255))
			img.Pix[i+3] = uint8(math.Min(a*255, 255))
		}
	}
	return img
}

// shadowRingMask is the f-th of the three nested rings, f=1..3.
func (w *LyricsWindow) shadowRingMask(f, cx, cy, cw, ch, rad float64) *image.Alpha {
	x, y := cx-f, cy-f
	ww, hh := cw+2*f, ch+2*f
	r := rad + f
	bounds := image.Rect(int(x)-1, int(y)-1, int(x+ww)+2, int(y+hh)+2).
		Intersect(image.Rect(0, 0, w.paint.w, w.paint.h))

	idx := int(f) - 1
	return w.lc.shadowRings[idx].get(newMaskKey(x, y, ww, hh, r), func() *image.Alpha {
		return blurredMask(bounds, 0, func(rr *vector.Rasterizer, ox, oy float32) {
			roundRect(rr, float32(x)-ox, float32(y)-oy, float32(ww), float32(hh), float32(r))
			roundRectRev(rr, float32(x+1)-ox, float32(y+1)-oy, float32(ww-2), float32(hh-2), float32(r-1))
		})
	})
}

// borderRingMask is the hairline ring separating the card from whatever is
// behind it.
func (w *LyricsWindow) borderRingMask(cx, cy, cw, ch, rad float64) *image.Alpha {
	bounds := image.Rect(int(cx)-1, int(cy)-1, int(cx+cw)+2, int(cy+ch)+2).
		Intersect(image.Rect(0, 0, w.paint.w, w.paint.h))
	return w.lc.border.get(newMaskKey(cx, cy, cw, ch, rad), func() *image.Alpha {
		return blurredMask(bounds, 0, func(r *vector.Rasterizer, ox, oy float32) {
			roundRect(r, float32(cx)-ox, float32(cy)-oy, float32(cw), float32(ch), float32(rad))
			roundRectRev(r, float32(cx+1)-ox, float32(cy+1)-oy, float32(cw-2), float32(ch-2), float32(rad-1))
		})
	})
}

// bloomMask is the header's accent glow, cached as its falloff shape
// intersected with the card's own rounded silhouette - geometry only, not
// colour, so the same mask serves every frame regardless of what the pulse's
// brightness is doing that frame.
//
// The falloff alone is not enough: painter.radial used to be clipped to the
// card by being drawn through the same roundRect path the card itself uses,
// and losing that when this became a cached mask let the glow bleed straight
// past the card's rounded top-left corner into the transparent margin around
// it - a visibly square patch where the corner should curve. Clipping the
// mask to the card's rounded rectangle here restores that.
func (w *LyricsWindow) bloomMask(cx, cy, rad, cardX, cardY, cardW, cardH, cardRad float64) *image.Alpha {
	bounds := image.Rect(int(cx-rad), int(cy-rad), int(cx+rad)+1, int(cy+rad)+1).
		Intersect(image.Rect(0, 0, w.paint.w, w.paint.h))
	return w.lc.bloom.get(newMaskKey(cx, cy, rad, cardW, cardH), func() *image.Alpha {
		m := radialFalloffMask(cx, cy, rad, bounds)
		clipToRoundRect(m, cardX, cardY, cardW, cardH, cardRad)
		return m
	})
}

// clipToRoundRect zeroes m's alpha outside a rounded rectangle. A plain
// rectangular bound agrees with a rounded one everywhere except the four
// corners, so only pixels inside a corner's own radius need the distance
// check; everything else is a cheap axis-aligned test.
func clipToRoundRect(m *image.Alpha, x, y, w, h, rad float64) {
	x0, y0, x1, y1 := x, y, x+w, y+h
	b := m.Bounds()
	for py := b.Min.Y; py < b.Max.Y; py++ {
		fy := float64(py) + 0.5
		for px := b.Min.X; px < b.Max.X; px++ {
			fx := float64(px) + 0.5
			if !insideRoundRect(fx, fy, x0, y0, x1, y1, rad) {
				m.SetAlpha(px, py, color.Alpha{})
			}
		}
	}
}

func insideRoundRect(px, py, x0, y0, x1, y1, rad float64) bool {
	if px < x0 || px > x1 || py < y0 || py > y1 {
		return false
	}
	cx, cy := px, py
	switch {
	case px < x0+rad && py < y0+rad:
		cx, cy = x0+rad, y0+rad
	case px > x1-rad && py < y0+rad:
		cx, cy = x1-rad, y0+rad
	case px < x0+rad && py > y1-rad:
		cx, cy = x0+rad, y1-rad
	case px > x1-rad && py > y1-rad:
		cx, cy = x1-rad, y1-rad
	default:
		return true // not within a corner's own radius: the plain box already agrees
	}
	dx, dy := px-cx, py-cy
	return dx*dx+dy*dy <= rad*rad
}

// radialFalloffMask bakes painter.radial's own squared falloff into an alpha
// mask once, so a pulsing glow is a cached lookup and a blit rather than the
// same per-pixel distance-and-falloff math redone on every one of its frames.
func radialFalloffMask(cx, cy, rad float64, bounds image.Rectangle) *image.Alpha {
	m := image.NewAlpha(bounds)
	if rad <= 0 {
		return m
	}
	inv := 1 / rad
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		dy := float64(y) - cy
		dy2 := dy * dy
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			dx := float64(x) - cx
			d := math.Sqrt(dx*dx+dy2) * inv
			a := 0.0
			if d < 1 {
				f := 1 - d
				a = f * f
			}
			m.SetAlpha(x, y, color.Alpha{A: uint8(a*255 + 0.5)})
		}
	}
	return m
}

// cardBackground is the card's fill: the flat gradient normally, or the
// blurred cover with its scrim already baked in when ambient mode is on.
// Cached on whichever inputs can change it, so a resize, a new cover or
// toggling ambient mode rebuilds it once rather than every frame.
func (w *LyricsWindow) cardBackground(cw, ch int) *image.RGBA {
	if w.ambientOn && w.lastArt != nil && w.lastArt.img != nil {
		key := fmt.Sprintf("amb|%s|%d|%d", w.artURL, cw, ch)
		if key == w.lc.bgKey {
			return w.lc.bgImg
		}
		img := buildAmbientBackground(w.lastArt.img, cw, ch)
		// buildAmbientBackground already brings every backdrop down to the
		// same low brightness, so this scrim is only a light, even veil that
		// keeps the darkest and brightest patches closer together; a heavy
		// one on top of that crushed the colour back out to near black.
		// Baked in once here rather than drawn as a separate flat() every
		// frame.
		applyScrim(img, rgba(8, 8, 10, 0.25))
		w.lc.bgImg, w.lc.bgKey = img, key
		return img
	}

	key := fmt.Sprintf("flat|%d|%d", cw, ch)
	if key == w.lc.bgKey {
		return w.lc.bgImg
	}
	img := buildCardGradient(cw, ch)
	w.lc.bgImg, w.lc.bgKey = img, key
	return img
}

// buildCardGradient is the same top-to-bottom graphite fill the card always
// used, precomputed as a plain rectangular tile; the rounded-corner clip is
// still applied fresh each frame when it is blitted in, which costs nothing
// next to the per-pixel gradient math this replaces.
func buildCardGradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	if w <= 0 || h <= 0 {
		return img
	}
	fr, fg, fb, fa := float64(colCardTop.R), float64(colCardTop.G), float64(colCardTop.B), float64(colCardTop.A)
	dr := float64(colCardBottom.R) - fr
	dg := float64(colCardBottom.G) - fg
	db := float64(colCardBottom.B) - fb
	da := float64(colCardBottom.A) - fa

	for y := 0; y < h; y++ {
		t := 0.0
		if h > 1 {
			t = float64(y) / float64(h-1)
		}
		r := uint8(fr + dr*t)
		g := uint8(fg + dg*t)
		b := uint8(fb + db*t)
		a := uint8(fa + da*t)
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < w; x++ {
			row[x*4+0], row[x*4+1], row[x*4+2], row[x*4+3] = r, g, b, a
		}
	}
	return img
}

// applyScrim darkens img in place with a flat premultiplied colour, source
// over. Used once when an ambient background is built rather than as a
// separate full-card flat() every frame.
func applyScrim(img *image.RGBA, col color.RGBA) {
	if img == nil {
		return
	}
	sr, sg, sb, sa := uint32(col.R), uint32(col.G), uint32(col.B), uint32(col.A)
	ia := 255 - sa
	for i := 0; i+3 < len(img.Pix); i += 4 {
		img.Pix[i+0] = uint8(sr + uint32(img.Pix[i+0])*ia/255)
		img.Pix[i+1] = uint8(sg + uint32(img.Pix[i+1])*ia/255)
		img.Pix[i+2] = uint8(sb + uint32(img.Pix[i+2])*ia/255)
		img.Pix[i+3] = uint8(sa + uint32(img.Pix[i+3])*ia/255)
	}
}
