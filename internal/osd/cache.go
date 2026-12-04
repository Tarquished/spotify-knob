package osd

import (
	"image"
	"image/color"
	"math"

	"golang.org/x/image/vector"
)

// Blurring is by far the most expensive thing in a frame, and the shapes
// being blurred barely move: the shadow is fixed for the life of a card, and
// the bar's bloom only changes while the volume is gliding. Caching the
// blurred masks turns a per-frame cost into a per-change one.

type maskKey struct{ a, b, c, d, e int32 }

// newMaskKey quantises to half-pixel steps: finer than the eye can resolve
// through a blur, coarse enough that sub-pixel jitter does not defeat the
// cache.
func newMaskKey(v ...float64) maskKey {
	var k [5]int32
	for i := 0; i < len(v) && i < 5; i++ {
		k[i] = int32(math.Round(v[i] * 2))
	}
	return maskKey{k[0], k[1], k[2], k[3], k[4]}
}

type maskCache struct {
	key   maskKey
	value *image.Alpha
	valid bool
}

func (m *maskCache) get(key maskKey, build func() *image.Alpha) *image.Alpha {
	if m.valid && m.key == key {
		return m.value
	}
	m.key = key
	m.value = build()
	m.valid = true
	return m.value
}

func (o *OSD) shadowMask(x, y, w, h, rad float64) *image.Alpha {
	l := o.layout
	return o.shadow.get(newMaskKey(x, y, w, h, rad), func() *image.Alpha {
		spread := l.shadowBlur*3 + 2
		bounds := image.Rect(
			int(x)-spread, int(y)-spread,
			int(x+w)+spread, int(y+h)+spread,
		).Intersect(image.Rect(0, 0, int(l.canvasW), int(l.canvasH)))

		return blurredMask(bounds, l.shadowBlur, func(r *vector.Rasterizer, ox, oy float32) {
			roundRect(r, float32(x)-ox, float32(y)-oy, float32(w), float32(h), float32(rad))
		})
	})
}

func (o *OSD) barGlowMask(x, y, w, h, rad float64) *image.Alpha {
	l := o.layout
	radius := int(l.px(5))
	return o.barGlow.get(newMaskKey(x, y, w, h, rad), func() *image.Alpha {
		spread := radius*3 + 2
		bounds := image.Rect(
			int(x)-spread, int(y)-spread,
			int(x+w)+spread, int(y+h)+spread,
		).Intersect(image.Rect(0, 0, int(l.canvasW), int(l.canvasH)))

		return blurredMask(bounds, radius, func(r *vector.Rasterizer, ox, oy float32) {
			roundRect(r, float32(x)-ox, float32(y)-oy, float32(w), float32(h), float32(rad))
		})
	})
}

// artShadowMask is the soft shadow under the cover, the same treatment the
// lyrics panel gives its thumbnail so the two read as one design.
func (o *OSD) artShadowMask(x, y, size, rad float64) *image.Alpha {
	l := o.layout
	radius := max(1, int(l.px(5)))
	return o.artShadow.get(newMaskKey(x, y, size, rad), func() *image.Alpha {
		spread := radius*3 + 2
		bounds := image.Rect(
			int(x)-spread, int(y)-spread,
			int(x+size)+spread, int(y+size)+spread,
		).Intersect(image.Rect(0, 0, int(l.canvasW), int(l.canvasH)))

		return blurredMask(bounds, radius, func(r *vector.Rasterizer, ox, oy float32) {
			roundRect(r, float32(x)-ox, float32(y)-oy, float32(size), float32(size), float32(rad))
		})
	})
}

// placeholderCache keeps the record-shaped placeholder cover as an image, so
// it can slide and be clipped exactly like a real cover. Two entries are
// enough: a hand-over involves at most an outgoing and an incoming one.
type placeholderCache struct {
	entries [2]struct {
		size   int
		accent color.RGBA
		img    *image.RGBA
	}
	next int
}

func (c *placeholderCache) get(size int, accent color.RGBA) *image.RGBA {
	for _, e := range c.entries {
		if e.img != nil && e.size == size && e.accent == accent {
			return e.img
		}
	}
	p := newPainter(size, size)
	s := float64(size)
	p.begin(0, 0, s, s)
	p.roundRect(0, 0, s, s, 0)
	p.flat(rgba(22, 22, 26, 1))
	drawPlaceholder(p, 0, 0, s, accent)

	e := &c.entries[c.next]
	e.size, e.accent, e.img = size, accent, p.dst
	c.next = (c.next + 1) % len(c.entries)
	return p.dst
}

// drawPlaceholder paints the accent plate with a vinyl motif that stands in
// for a cover still on its way.
func drawPlaceholder(p *painter, x, y, size float64, accent color.RGBA) {
	p.begin(x, y, size, size)
	p.roundRect(x, y, size, size, 0)
	p.linear(x, y, x+size, y+size,
		scaleAlpha(premul(accent), 0.42), scaleAlpha(premul(accent), 0.16))

	r := size * 0.27
	p.begin(x+size/2-r, y+size/2-r, r*2, r*2)
	p.circle(x+size/2, y+size/2, r)
	p.flat(rgba(255, 255, 255, 0.22))

	hr := size * 0.085
	p.begin(x+size/2-hr, y+size/2-hr, hr*2, hr*2)
	p.circle(x+size/2, y+size/2, hr)
	p.flat(colCardBottom)
}
