package osd

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"log/slog"
	"math"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/image/font"
)

// The lyrics panel: a floating, always-on-top window that follows the
// playhead line by line.
//
// It is deliberately a separate window from the overlay card rather than
// another card kind. The card is a notification - it appears, says one thing
// and leaves, and must never take a click. This is a companion the user
// leaves open, moves where they want it and resizes; the two have opposite
// requirements almost everywhere they touch the window manager.

// LyricLine is one line of a song and the moment it begins.
type LyricLine struct {
	At   time.Duration
	Text string
}

// LyricDoc is a whole song's words, as handed to the panel.
type LyricDoc struct {
	Lines        []LyricLine
	Synced       bool
	Instrumental bool
	Source       string
}

// LyricsTrack is what the panel needs to know about the current track.
type LyricsTrack struct {
	Title      string
	Artist     string
	URI        string
	ArtURL     string
	Duration   time.Duration
	Position   time.Duration
	PositionAt time.Time
	Playing    bool
}

// docState is what the body shows when there is no text to show.
type docState int

const (
	docIdle    docState = iota // nothing asked for yet
	docLoading                 // a lookup is in flight
	docReady                   // Lines are worth drawing
	docMissing                 // looked, found nothing
	docFailed                  // the lookup itself broke
)

// LyricsOptions configures the panel.
type LyricsOptions struct {
	Enabled bool
	Opacity float64 // whole-window alpha, 0.5-1
	Scale   float64 // display scale; 0 asks the system
	FPS     int     // 0 follows the monitor

	// Geometry in physical pixels. Zero width or height means "pick a
	// sensible default on the monitor under the mouse".
	X, Y, W, H int

	// OnGeometry is called after the user finishes a move or resize, so the
	// caller can remember where the panel was left.
	OnGeometry func(x, y, w, h int)

	// OnSeek is called when the user drops the progress rail's handle, with
	// the position they dropped it at. It may block: the panel calls it on
	// its own goroutine.
	OnSeek func(pos time.Duration)

	// OnOpacity is called when the user lets go of the opacity slider, so the
	// caller can remember how see-through they wanted the panel.
	OnOpacity func(v float64)

	// OnOpenSpotify is called with the current track's URI when the user
	// presses the "Open in Spotify" button. It may block: the panel calls it
	// on its own goroutine.
	OnOpenSpotify func(uri string)

	// ReduceMotion turns off everything the panel does purely for feel: the
	// header glow's pulse, the accent's drift across the cover, the
	// instrumental wash, the line push and the open fade. What is left is
	// the plain panel - lyrics, highlight, scroll and controls all still
	// work. Phrased as an opt-out so the zero value keeps the full panel.
	//
	// Windows' own "Animation effects" setting is deliberately not consulted:
	// plenty of people switch it off to make the desktop feel snappier, not
	// to ask every app to go still, and following it silently turned this
	// panel's effects off on exactly such a machine. The config is the one
	// switch.
	ReduceMotion bool
}

// Lyrics panel geometry, in logical pixels before the display scale.
const (
	lyrDefaultW = 430
	lyrDefaultH = 540
	lyrMinW     = 300
	lyrMinH     = 220
	lyrMaxW     = 900
	lyrMaxH     = 1100

	lyrMargin   = 5 // transparent gutter for the outer ring
	lyrRadius   = 20
	lyrHeaderH  = 76
	lyrFooterH  = 44
	lyrBodyPadX = 26
	lyrThumb    = 46
	lyrGripSize = 22
	lyrEdge     = 7 // grab band along the right and bottom edges

	// The opacity slider lives in the header, under the close button.
	lyrSliderW    = 80
	lyrSliderH    = 3
	lyrSliderKnob = 5.5
	// Below this the panel stops being readable over a bright background, so
	// the slider will not go there and neither will the config.
	lyrOpacityMin = 0.40

	// lyrDoubleClickWindow is how close two clicks on the same lyric line
	// have to land to count as a double-click and seek there. Windows' own
	// GetDoubleClickTime defaults to 500ms; this stays a little under it so
	// the panel never feels slower to react than the desktop around it.
	lyrDoubleClickWindow = 400 * time.Millisecond

	lyrLineSize    = 19
	lyrLineGap     = 11   // between wrapped paragraphs
	lyrLineLead    = 1.28 // multiple of the font size, within a paragraph
	lyrActiveBarW  = 3
	lyrFadeLines   = 1.6 // how many line heights the top/bottom fade covers
	lyrAnchor      = 0.36
	lyrScrollTau   = 150 * time.Millisecond
	lyrManualHold  = 5 * time.Second
	lyrWheelStep   = 54
	lyrIdleGap     = 60 * time.Millisecond
	lyrTopmostFreq = 2 * time.Second

	// lyrOpenFade is how long the body takes to fade in when the panel opens,
	// once it has already snapped straight to the right scroll position - see
	// open(). Short enough to read as an appearance, not an animation.
	lyrOpenFade = 200 * time.Millisecond

	// lyrPushDur is how long the line that just stopped being active takes to
	// settle from its active look into its ordinary past-line one - a brief
	// nudge, not a standing offset. See drawBody.
	lyrPushDur = 320 * time.Millisecond

	// lyrLongGap is how far apart two lines (or the start/end of the track
	// and the nearest line) have to be before the gap counts as instrumental
	// rather than an ordinary breath between lines. See inLongGap.
	lyrLongGap = 8 * time.Second

	// lyrChromeLinger is how long the header's controls stay up after the
	// pointer leaves the panel, so they do not vanish the instant the mouse
	// slips past an edge on its way to them. lyrChromeTau is how quickly
	// they fade either way.
	lyrChromeLinger = 900 * time.Millisecond
	lyrChromeTau    = 120 * time.Millisecond

	// lyrChromeIntro is how long the controls show on their own when the
	// panel opens, so it is clear they exist before anyone hovers.
	lyrChromeIntro = 1500 * time.Millisecond

	// lyrVolHold is how long the header's volume pill stays after the last
	// knob click, lyrVolTau how quickly it eases in and out, and lyrVolFlash
	// how long a click's direction cue lasts on its meter.
	lyrVolHold  = 1500 * time.Millisecond
	lyrVolTau   = 90 * time.Millisecond
	lyrVolFlash = 420 * time.Millisecond

	// lyrVolBars is how many bars the pill's meter has.
	lyrVolBars = 12

	// lyrStripH is the card height of strip mode, the panel folded down to
	// one line. lyrMorphDur is the fold either way.
	lyrStripH   = 62
	lyrMorphDur = 440 * time.Millisecond

	// lyrPauseTau is how quickly the panel settles into, and out of, its
	// paused look.
	lyrPauseTau = 160 * time.Millisecond
)

// zone is what the pointer is over.
type zone int

const (
	zoneNone zone = iota
	zoneHeader
	zoneBody
	zoneClose
	zoneGripCorner
	zoneGripBottom
	zoneRail
	zoneOpacity
	zoneOpenSpotify
	zoneAmbient
)

// dragMode is what a held mouse button is currently doing.
type dragMode int

const (
	dragNone dragMode = iota
	dragMove
	dragResize
	dragScroll
	dragSeek
	dragOpacity
)

type lyricsCmdKind int

const (
	lcToggle lyricsCmdKind = iota
	lcShow
	lcHide
	lcTrack
	lcDoc
	lcConfig
	lcVolume
)

type lyricsCmd struct {
	kind   lyricsCmdKind
	track  LyricsTrack
	doc    *LyricDoc
	key    string // track URI the doc belongs to
	state  docState
	opts   LyricsOptions
	volume int
}

// LyricsWindow is the panel. Everything except the command channel is touched
// only by the goroutine running Run.
type LyricsWindow struct {
	log    *slog.Logger
	events chan lyricsCmd

	opts   LyricsOptions
	scale  float64
	fonts  *fontSet
	paint  *painter
	art    *artCache
	win    *lyricsWin
	visibl atomic.Bool

	track   LyricsTrack
	doc     *LyricDoc
	docKey  string
	state   docState
	accent  color.RGBA
	artURL  string
	lastArt *artwork

	// Layout of the wrapped text, rebuilt when the doc or the width changes.
	para      []paragraph
	wrapW     float64
	wrapKey   string
	contentH  float64
	lineH     float64
	scroll    float64
	scrollTo  float64
	manualTil time.Time
	active    int

	// Scrubbing the progress rail. seekHold is how long the position the user
	// dropped the handle at outranks whatever the daemon reports: a poll can
	// still be carrying the pre-seek playhead, and letting it win would snap
	// the rail back under the cursor.
	scrubbing bool
	scrubPos  time.Duration
	seekHold  time.Time
	railHot   bool

	// The opacity slider. sliderShow keeps the percentage readout up for a
	// moment after the drag ends, so the number does not vanish the instant
	// you let go of it.
	sliderHot  bool
	sliding    bool
	sliderShow time.Time

	// The "Open in Spotify" button.
	openHot bool

	// Ambient mode: the card's background becomes the blurred cover instead
	// of the flat gradient. Toggled by clicking the cover itself, which is
	// why coverHot exists - the same hover language as every other control.
	ambientOn bool
	coverHot  bool

	// The header glow's gentle pulse. Zero means there is nothing honest to
	// derive a rate from (see pulsePeriodFor), and the glow just stays put.
	pulsePeriod   time.Duration
	lastPulseTick time.Time

	// openedAt marks the moment the panel was last shown, so the body can
	// fade in over lyrOpenFade instead of appearing mid-scroll-animation.
	// See open().
	openedAt time.Time

	// The previous active line, and when it stopped being active. Kept
	// briefly so drawBody can animate it settling into place instead of
	// recolouring it instantly - see lyrPushDur.
	prevActive   int
	prevActiveAt time.Time

	// restLevel eases toward 1 while the playhead sits in a long
	// instrumental gap and back to 0 once lyrics resume, so the background
	// wash in render() fades rather than snapping. See inLongGap.
	restLevel float64

	// snapScroll asks the next advance to jump straight to its scroll
	// target instead of easing there - set when a new song's words arrive,
	// so they appear in place rather than visibly sliding into it.
	snapScroll bool

	// The header's controls and the resize grip only show while the pointer
	// is over the panel. hovering is read from the real cursor once a frame
	// in Run (kept out of advance so tests can set it), lastHover is the
	// last moment it was true, and chromeLevel eases toward showing (1) or
	// hidden (0) from there - see lyrChromeLinger.
	hovering    bool
	lastHover   time.Time
	chromeLevel float64

	// The header's volume pill: while the panel is open the knob's volume
	// shows here instead of in a second overlay at the bottom of the screen.
	// volLevel eases toward 1 for lyrVolHold after the last click; volFrom
	// and volChangedAt drive that click's direction cue.
	volValue     int
	volFrom      int
	volAt        time.Time
	volChangedAt time.Time
	volLevel     float64

	// Strip mode: the panel folded to a single line. strip is the mode
	// being shown or moved toward; fullH is the full height to unfold back
	// to. A fold in progress runs from morphFromH to morphToH starting at
	// morphAt (zero when not folding).
	strip      bool
	fullH      int
	morphAt    time.Time
	morphFromH int
	morphToH   int

	// headerDownAt is the last press on the header that has not turned into
	// a drag, for spotting a double-click that folds or unfolds the panel.
	headerDownAt time.Time

	// pauseLevel eases toward 1 while the track is paused, driving the
	// panel's paused look.
	pauseLevel float64

	// fadeLayer is scratch space for text that fades at its edges.
	fadeLayer *image.RGBA

	// discLayer is strip mode's turning record, redrawn only when discKey -
	// its size, picture and angle - changes.
	discLayer *image.RGBA
	discKey   discKey

	// Cached rasterisation of the panel's mostly-static chrome. See
	// lyricscache.go.
	lc lyricsCache

	// Double-click detection on a lyric line. A click records which
	// paragraph it landed on; a second click on the *same* paragraph inside
	// lyrDoubleClickWindow seeks there. lastClickIdx starts at -1 so the very
	// first click in a session can never accidentally pair with anything.
	lastClickAt  time.Time
	lastClickIdx int

	// Input state.
	drag        dragMode
	dragX       int
	dragY       int
	dragW       int
	dragH       int
	hover       zone
	pointer     zone
	closeHot    bool
	lastPresent time.Time
	lastTopmost time.Time
	frameDur    time.Duration
	dirty       bool
}

// paragraph is one lyric line after wrapping, with its own vertical extent.
type paragraph struct {
	at    time.Duration
	rows  []wordRow
	top   float64
	h     float64
	blank bool
}

// wordSpan is one word of a lyric line: its estimated moment and how long it
// takes to sing, plus where it sits within the row it wrapped onto.
//
// LRCLIB - like almost every lyrics source - times whole lines, not words.
// at and dur are interpolated across the line's own window, weighted by each
// word's length, the way karaoke tools reach for when nothing more precise
// is available. It is a good enough estimate to click on; it is not a claim
// of measured precision, which is why nothing in the UI badges it as exact.
type wordSpan struct {
	text string
	at   time.Duration
	dur  time.Duration
	x, w float64 // position within the row, row-local
}

// wordRow is one visual row of a wrapped paragraph.
type wordRow struct {
	words []wordSpan
}

// NewLyrics builds the panel. It does nothing until Run is called.
func NewLyrics(opts LyricsOptions, log *slog.Logger) *LyricsWindow {
	return &LyricsWindow{
		log:          log,
		opts:         opts,
		events:       make(chan lyricsCmd, 32),
		state:        docIdle,
		active:       -1,
		prevActive:   -1,
		lastClickIdx: -1,
	}
}

// Toggle opens the panel, or closes it if it is already open.
func (w *LyricsWindow) Toggle() { w.push(lyricsCmd{kind: lcToggle}) }

// Show opens the panel.
func (w *LyricsWindow) Show() { w.push(lyricsCmd{kind: lcShow}) }

// Hide closes it.
func (w *LyricsWindow) Hide() { w.push(lyricsCmd{kind: lcHide}) }

// Visible reports whether the panel is on screen. It is safe from any
// goroutine, which is what lets the fetcher decide whether to bother.
func (w *LyricsWindow) Visible() bool { return w.visibl.Load() }

// SetTrack tells the panel what is playing and where the playhead is.
func (w *LyricsWindow) SetTrack(t LyricsTrack) {
	w.push(lyricsCmd{kind: lcTrack, track: t})
}

// SetDoc hands over the words for a track, or the reason there are none.
// key must be the track the lyrics belong to; a doc that arrives after the
// song has moved on is dropped rather than shown against the wrong track.
func (w *LyricsWindow) SetDoc(key string, doc *LyricDoc, state docState) {
	w.push(lyricsCmd{kind: lcDoc, key: key, doc: doc, state: state})
}

// Loading marks the panel as waiting on a lookup for key.
func (w *LyricsWindow) Loading(key string) { w.SetDoc(key, nil, docLoading) }

// Ready marks lyrics as available.
func (w *LyricsWindow) Ready(key string, doc *LyricDoc) { w.SetDoc(key, doc, docReady) }

// Missing marks a track as having no lyrics.
func (w *LyricsWindow) Missing(key string) { w.SetDoc(key, nil, docMissing) }

// Failed marks a lookup that broke, as opposed to one that found nothing.
func (w *LyricsWindow) Failed(key string) { w.SetDoc(key, nil, docFailed) }

// ShowVolume shows the knob's volume in the panel's header, for a moment.
// The daemon routes volume here instead of to the volume card while the
// panel is open, so turning the knob does not stack a second overlay on the
// screen under the one already showing the song.
func (w *LyricsWindow) ShowVolume(volume int) {
	w.push(lyricsCmd{kind: lcVolume, volume: volume})
}

// Reconfigure adopts a reloaded config.
func (w *LyricsWindow) Reconfigure(opts LyricsOptions) {
	w.push(lyricsCmd{kind: lcConfig, opts: opts})
}

func (w *LyricsWindow) push(c lyricsCmd) {
	select {
	case w.events <- c:
	default:
		// Never block a caller on the panel; a dropped repaint request is
		// invisible, and the next one is 60ms away.
	}
}

// Run owns the panel's window and message pump until ctx is cancelled.
func (w *LyricsWindow) Run(ctx context.Context) error {
	if !w.opts.Enabled {
		<-ctx.Done()
		return nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	w.scale = w.opts.Scale
	if w.scale <= 0 {
		w.scale = displayScale()
	}
	w.fonts = newFontSet()
	w.frameDur = w.frameInterval()

	maxW, maxH := int(w.px(lyrMaxW)), int(w.px(lyrMaxH))
	w.paint = newPainter(maxW, maxH)
	w.art = newArtCache(int(w.px(lyrThumb)), int(w.px(lyrThumb)))

	x, y, ww, hh := w.startGeometry()
	win, err := newLyricsWin(maxW, maxH, ww, hh, x, y)
	if err != nil {
		return err
	}
	w.win = win
	lyricsOwner = w
	defer func() {
		lyricsOwner = nil
		win.destroy()
	}()

	w.log.Info("lyrics panel ready",
		"scale", w.scale, "size", [2]int{ww, hh}, "at", [2]int{x, y},
		"fps", int(time.Second/w.frameDur))

	for {
		if !w.win.visible {
			select {
			case <-ctx.Done():
				return nil
			case c := <-w.events:
				w.apply(ctx, c)
			case <-time.After(lyrIdleGap):
				w.win.pump()
			}
			continue
		}

		for drained := false; !drained; {
			select {
			case c := <-w.events:
				w.apply(ctx, c)
			default:
				drained = true
			}
		}

		// One of those events may have closed the panel. Falling through would
		// render and present a frame, and present shows the window as part of
		// putting pixels in it - painting the panel straight back onto the
		// screen the user just dismissed it from.
		if !w.win.visible {
			continue
		}
		w.win.pump()

		select {
		case <-ctx.Done():
			return nil
		default:
		}

		now := time.Now()
		w.hovering = w.pointerOver()
		w.advance(now)
		if w.dirty {
			w.render()
			if err := w.win.present(w.paint.dst, w.opacity()); err != nil {
				w.log.Debug("lyrics present failed", "err", err)
			}
			w.dirty = false
		}
		if now.Sub(w.lastTopmost) > lyrTopmostFreq {
			w.lastTopmost = now
			w.win.reassertTopmost()
		}

		if sleep := w.frameDur - time.Since(now); sleep > 0 {
			time.Sleep(sleep)
		}
	}
}

func (w *LyricsWindow) px(v float64) float64 { return v * w.scale }

// calm reports whether decorative motion is off. See ReduceMotion.
func (w *LyricsWindow) calm() bool { return w.opts.ReduceMotion }

func (w *LyricsWindow) opacity() float64 {
	o := w.opts.Opacity
	if o <= 0 {
		return 0.95
	}
	return clampOpacity(o)
}

// clampOpacity keeps a value inside the range the slider offers, so a config
// file and a dragged handle cannot disagree about what is possible.
func clampOpacity(v float64) float64 {
	return math.Min(1, math.Max(lyrOpacityMin, v))
}

// opacityAt maps a pointer position along the slider onto an opacity, and
// opacityFraction is its inverse for drawing the fill. Both are free functions
// so the mapping can be tested without a window.
func opacityAt(x, sliderX, sliderW float64) float64 {
	if sliderW <= 0 {
		return 1
	}
	f := (x - sliderX) / sliderW
	if f < 0 {
		f = 0
	} else if f > 1 {
		f = 1
	}
	return lyrOpacityMin + f*(1-lyrOpacityMin)
}

func opacityFraction(v float64) float64 {
	return (clampOpacity(v) - lyrOpacityMin) / (1 - lyrOpacityMin)
}

func (w *LyricsWindow) frameInterval() time.Duration {
	fps := w.opts.FPS
	if fps <= 0 {
		fps = refreshRate()
	}
	if fps < 24 {
		fps = 24
	}
	if fps > 144 {
		fps = 144
	}
	return time.Second / time.Duration(fps)
}

// startGeometry is where the panel opens: whatever was saved, otherwise the
// right-hand side of the monitor under the pointer, clear of the taskbar.
func (w *LyricsWindow) startGeometry() (x, y, ww, hh int) {
	ww, hh = w.opts.W, w.opts.H
	if ww <= 0 || hh <= 0 {
		ww, hh = int(w.px(lyrDefaultW)), int(w.px(lyrDefaultH))
	}
	ww = clampi(ww, int(w.px(lyrMinW)), int(w.px(lyrMaxW)))
	hh = clampi(hh, int(w.px(lyrMinH)), int(w.px(lyrMaxH)))

	if w.opts.W > 0 && w.opts.H > 0 {
		x, y = w.opts.X, w.opts.Y
		return x, y, ww, hh
	}
	cx, cy := cursorPos()
	l, t, r, b := workAreaAt(cx, cy)
	x = r - ww - int(w.px(32))
	y = t + (b-t-hh)/2
	if x < l {
		x = l
	}
	return x, y, ww, hh
}

func (w *LyricsWindow) apply(ctx context.Context, c lyricsCmd) {
	switch c.kind {
	case lcToggle:
		if w.win.visible {
			w.close()
		} else {
			w.open()
		}
	case lcShow:
		w.open()
	case lcHide:
		w.close()
	case lcConfig:
		keep := w.opts
		w.opts = c.opts
		w.opts.X, w.opts.Y, w.opts.W, w.opts.H = keep.X, keep.Y, keep.W, keep.H
		w.opts.OnGeometry = keep.OnGeometry
		if w.opts.OnSeek == nil {
			w.opts.OnSeek = keep.OnSeek
		}
		w.frameDur = w.frameInterval()
		w.dirty = true
	case lcVolume:
		w.setVolume(time.Now(), c.volume)
	case lcTrack:
		w.setTrack(ctx, c.track)
	case lcDoc:
		if c.key != "" && w.track.URI != "" && c.key != w.track.URI {
			return // the song moved on while the lookup was in flight
		}
		w.doc, w.docKey, w.state = c.doc, c.key, c.state
		w.wrapKey = ""
		w.scroll, w.scrollTo, w.active = 0, 0, -1
		w.manualTil = time.Time{}
		// A stale paragraph index from the previous song must never pair up
		// with a click on the new one, animate as if it were "pushed" by a
		// line of a completely different song, or leave a stale instrumental
		// wash showing over lyrics that just loaded.
		w.lastClickIdx = -1
		w.prevActive, w.prevActiveAt = -1, time.Time{}
		w.restLevel = 0
		// Fresh words land already in place rather than sliding down from
		// the top to the reading anchor - see snapScroll.
		w.snapScroll = true
		w.pulsePeriod = 0
		if w.doc != nil && w.doc.Synced {
			w.pulsePeriod = pulsePeriodFor(w.doc.Lines)
		}
		w.dirty = true
	}
}

func (w *LyricsWindow) open() {
	w.visibl.Store(true)
	w.dirty = true
	w.lastTopmost = time.Time{}
	w.resume(time.Now())

	// A present is what actually shows the window; showing first would put an
	// uninitialised black rectangle on screen for a frame.
	w.render()
	if err := w.win.present(w.paint.dst, w.opacity()); err != nil {
		w.log.Warn("lyrics panel could not be shown", "err", err)
	}
	w.win.reassertTopmost()
}

// resume catches the panel up to the song at now, as if it had never
// stopped following along.
//
// While the panel is hidden, advance never runs (see Run), so w.active and
// w.scroll are frozen wherever they were the moment it was last closed -
// stale the instant the song moves on without it. This snaps both straight
// to the right spot, rather than through the usual eased scroll, so the
// panel reads as having been quietly following the whole time instead of
// visibly scrolling to catch up the instant it reappears. openedAt is set
// alongside it so the body can still fade in - see lyrOpenFade - and
// prevActive is cleared: whatever was "active" a moment before the panel
// closed has no business being pushed away from a position it never
// actually held on screen.
func (w *LyricsWindow) resume(now time.Time) {
	if w.doc != nil && w.doc.Synced {
		w.active = indexAt(w.doc.Lines, w.position(now))
	}
	w.prevActive, w.prevActiveAt = -1, time.Time{}
	w.layout()
	w.scrollTo = w.clampScroll(w.anchorFor(w.active))
	w.scroll = w.scrollTo
	w.openedAt = now
	// Show the controls for a moment on opening - lastHover in the future
	// keeps them up for lyrChromeIntro plus the usual linger - so it is
	// clear they exist before anyone thinks to hover.
	w.lastHover = now.Add(lyrChromeIntro)
}

// pointerOver reports whether the cursor is over the panel's window.
func (w *LyricsWindow) pointerOver() bool {
	x, y := cursorPos()
	return x >= w.win.x && x < w.win.x+w.win.w && y >= w.win.y && y < w.win.y+w.win.h
}

func (w *LyricsWindow) close() {
	w.visibl.Store(false)
	w.drag = dragNone
	w.dirty = false
	releaseMouse()
	w.win.hide()
}

func (w *LyricsWindow) setTrack(ctx context.Context, t LyricsTrack) {
	changed := t.URI != w.track.URI || t.Title != w.track.Title

	// A reading that predates the seek the user just made is worse than no
	// reading at all, so keep ours until the write has had time to land.
	if !changed && time.Now().Before(w.seekHold) {
		t.Position, t.PositionAt = w.track.Position, w.track.PositionAt
	}
	w.track = t
	if changed {
		w.doc, w.state = nil, docIdle
		w.wrapKey = ""
		w.scroll, w.scrollTo, w.active = 0, 0, -1
		w.manualTil = time.Time{}
	}
	if t.ArtURL != "" && t.ArtURL != w.artURL {
		w.artURL = t.ArtURL
		if a := w.art.get(t.ArtURL); a != nil {
			w.lastArt, w.accent = a, a.accent
		} else {
			url := t.ArtURL
			w.art.fetch(ctx, url, func(a *artwork) {
				w.push(lyricsCmd{kind: lcTrack, track: w.trackWithArt(url)})
			})
		}
	}
	if a := w.art.get(w.artURL); a != nil {
		w.lastArt, w.accent = a, a.accent
	}
	w.dirty = true
}

// trackWithArt re-sends the current track once its cover has landed, so the
// panel repaints with the real artwork and its accent.
func (w *LyricsWindow) trackWithArt(url string) LyricsTrack {
	t := w.track
	t.ArtURL = url
	return t
}

// seekHoldFor is how long a dropped handle outranks the daemon's reading. It
// covers one poll round-trip with room to spare.
const seekHoldFor = 2500 * time.Millisecond

// position is the live playhead, extrapolated from the last reading. While the
// rail is being dragged it is wherever the handle is, so the highlighted lyric
// follows the scrub instead of the music.
func (w *LyricsWindow) position(now time.Time) time.Duration {
	if w.scrubbing {
		return w.scrubPos
	}
	pos := w.track.Position
	if w.track.Playing && !w.track.PositionAt.IsZero() {
		pos += now.Sub(w.track.PositionAt)
	}
	if w.track.Duration > 0 && pos > w.track.Duration {
		pos = w.track.Duration
	}
	if pos < 0 {
		pos = 0
	}
	return pos
}

// advance moves the highlight and eases the scroll toward it.
func (w *LyricsWindow) advance(now time.Time) {
	pos := w.position(now)

	active := -1
	if w.doc != nil && w.doc.Synced {
		active = indexAt(w.doc.Lines, pos)
	}
	if active != w.active {
		// Remember what was active so drawBody can animate it settling into
		// its past-line look instead of recolouring it on the spot. Only
		// when the old value was a real line - there is nothing to push
		// away from "nothing was active yet".
		if w.active >= 0 {
			w.prevActive, w.prevActiveAt = w.active, now
		}
		w.active = active
		w.dirty = true
	}

	w.layout()

	if w.doc != nil && w.doc.Synced && now.After(w.manualTil) {
		w.scrollTo = w.anchorFor(active)
	}
	w.scrollTo = w.clampScroll(w.scrollTo)
	if w.snapScroll {
		w.snapScroll = false
		w.scroll = w.scrollTo
		w.dirty = true
	}

	dt := now.Sub(w.lastPresent)
	w.lastPresent = now
	if dt <= 0 || dt > 250*time.Millisecond {
		dt = w.frameDur
	}
	if d := w.scrollTo - w.scroll; math.Abs(d) > 0.05 {
		w.scroll += d * (1 - math.Exp(-float64(dt)/float64(lyrScrollTau)))
		w.dirty = true
	} else if w.scroll != w.scrollTo {
		w.scroll = w.scrollTo
		w.dirty = true
	}

	// The instrumental background wash eases in and out rather than
	// snapping, using the same exponential approach as the scroll above so
	// entering and leaving a long gap both read as a fade.
	restTarget := 0.0
	if !w.calm() && w.inLongGap(pos) {
		restTarget = 1
	}
	if d := restTarget - w.restLevel; math.Abs(d) > 0.004 {
		w.restLevel += d * (1 - math.Exp(-float64(dt)/float64(lyrScrollTau)))
		w.dirty = true
	} else if w.restLevel != restTarget {
		w.restLevel = restTarget
		w.dirty = true
	}

	// The header's controls follow the pointer: shown while it is over the
	// panel or something is being dragged, hidden lyrChromeLinger after it
	// leaves.
	if w.hovering || w.drag != dragNone {
		w.lastHover = now
	}
	chromeTarget := 0.0
	if !w.lastHover.IsZero() && now.Sub(w.lastHover) < lyrChromeLinger {
		chromeTarget = 1
	}
	if w.calm() {
		if w.chromeLevel != chromeTarget {
			w.chromeLevel = chromeTarget
			w.dirty = true
		}
	} else if d := chromeTarget - w.chromeLevel; math.Abs(d) > 0.004 {
		w.chromeLevel += d * (1 - math.Exp(-float64(dt)/float64(lyrChromeTau)))
		w.dirty = true
	} else if w.chromeLevel != chromeTarget {
		w.chromeLevel = chromeTarget
		w.dirty = true
	}

	w.easeVolume(now, dt)
	w.easePause(now, dt)
	w.stepMorph(now)

	// Keep repainting for the brief windows where something is animating on
	// its own rather than in response to the playhead: the just-opened
	// body's fade-in, and the previous line settling out of its active look.
	if !w.openedAt.IsZero() && now.Sub(w.openedAt) < lyrOpenFade {
		w.dirty = true
	}
	if w.prevActive >= 0 && now.Sub(w.prevActiveAt) < lyrPushDur {
		w.dirty = true
	}

	// The footer clock ticks once a second even when nothing else moves.
	if w.track.Duration > 0 {
		w.dirty = w.dirty || int(pos/time.Second) != int((pos-w.frameDur)/time.Second)
	}

	// The header glow's breathing and the instrumental wash's drift both
	// move continuously while something is actually playing, throttled well
	// under frame rate - a slow wobble like this is no less smooth at 30fps
	// than at 144, and there is no reason to pay for the difference on every
	// one of the other frames. The wash used to ride on the pulse's ticks
	// alone, so a song with too few timed lines for a pulse moved its wash
	// once a second, in steps.
	// Folded, the record turns and the line fills while the song plays.
	drifting := w.pulsePeriod > 0 || w.restLevel > 0.004 || w.restDotsShowing(now) ||
		(w.strip && w.morphAt.IsZero() && w.track.Playing && !w.calm())
	if drifting && !w.calm() && w.track.Playing && now.Sub(w.lastPulseTick) > 33*time.Millisecond {
		w.lastPulseTick = now
		w.dirty = true
	}
}

// anchorFor is the scroll offset that puts line i at the reading anchor.
//
// Before the first line has started (i < 0, the intro) it anchors on the
// first line anyway, so the words that are about to come sit where the eye
// already is instead of pressed against the top edge, half lost in its fade.
func (w *LyricsWindow) anchorFor(i int) float64 {
	if len(w.para) == 0 {
		return 0
	}
	if i < 0 {
		i = 0
	}
	if i >= len(w.para) {
		return 0
	}
	_, _, _, bodyH := w.bodyRect()
	return w.para[i].top - bodyH*lyrAnchor
}

// clampScroll keeps the scroll inside what is worth showing. The floor is
// negative - the first line is allowed to come down as far as the reading
// anchor - because with a floor of zero the first line could never reach
// it: it sat at the very top of the body, inside the edge fade, and was
// drawn at a fraction of its brightness even while it was the line being
// sung.
func (w *LyricsWindow) clampScroll(v float64) float64 {
	_, _, _, bodyH := w.bodyRect()
	min := 0.0
	if w.doc != nil && w.doc.Synced {
		// Plain-text lyrics have no line being sung, so nothing needs to
		// reach the anchor; they keep starting flush with the top.
		min = -bodyH * lyrAnchor
	}
	max := w.contentH - bodyH*0.75 // let the last line rise clear of the footer
	if max < min {
		max = min
	}
	return math.Min(math.Max(v, min), max)
}

// seekTarget maps a pointer position along the rail onto a position in the
// track. Kept free of the window so the arithmetic can be tested on its own.
func seekTarget(x, railX, railW float64, dur time.Duration) time.Duration {
	if railW <= 0 || dur <= 0 {
		return 0
	}
	f := (x - railX) / railW
	if f < 0 {
		f = 0
	} else if f > 1 {
		f = 1
	}
	return time.Duration(f * float64(dur))
}

// lyrIntroDots is the shortest intro worth marking with dots; anything
// shorter would show them for a blink before the first line arrives.
const lyrIntroDots = 2 * time.Second

// introDots is how visible the intro's breathing dots are at now: 1 through
// the intro, easing to 0 over its last second, and 0 once the first line has
// started, or for an intro too short to bother marking.
func (w *LyricsWindow) introDots(now time.Time) float64 {
	if w.doc == nil || !w.doc.Synced || len(w.doc.Lines) == 0 {
		return 0
	}
	first := w.doc.Lines[0].At
	if first < lyrIntroDots {
		return 0
	}
	left := first - w.position(now)
	if left <= 0 {
		return 0
	}
	return clamp01(float64(left) / float64(time.Second))
}

// restDotsShowing reports whether breathing dots are on screen - over the
// intro, or on a blank rest line that is the active one - so advance keeps
// repainting them. They used to animate only when something else happened
// to trigger a frame.
func (w *LyricsWindow) restDotsShowing(now time.Time) bool {
	if w.introDots(now) > 0.01 {
		return true
	}
	return w.active >= 0 && w.active < len(w.para) && w.para[w.active].blank
}

// inLongGap reports whether pos falls inside a stretch with no lyrics worth
// showing for at least lyrLongGap: before the first line, after the last one
// (only once the track's length is known - an unknown duration never ends),
// or between two lines that are simply timed far apart. It is the trigger
// for the background wash in render(); see restLevel for how that eases in
// and out rather than snapping the moment this flips.
func (w *LyricsWindow) inLongGap(pos time.Duration) bool {
	if w.doc == nil || !w.doc.Synced || len(w.doc.Lines) == 0 {
		return false
	}
	lines := w.doc.Lines
	i := indexAt(lines, pos)

	var start, end time.Duration
	switch {
	case i < 0:
		start, end = 0, lines[0].At
	case i == len(lines)-1:
		if w.track.Duration <= 0 {
			return false
		}
		start, end = lines[i].At, w.track.Duration
	default:
		start, end = lines[i].At, lines[i+1].At
	}
	return end-start >= lyrLongGap
}

func indexAt(lines []LyricLine, pos time.Duration) int {
	lo, hi := 0, len(lines)
	for lo < hi {
		mid := (lo + hi) / 2
		if lines[mid].At <= pos {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo - 1
}

// bodyRect is the scrolling text area, in window coordinates.
func (w *LyricsWindow) bodyRect() (x, y, ww, hh float64) {
	m := w.px(lyrMargin)
	x = m + w.px(lyrBodyPadX)
	y = m + w.px(lyrHeaderH)
	ww = float64(w.win.w) - 2*m - 2*w.px(lyrBodyPadX)
	hh = float64(w.win.h) - m - w.px(lyrHeaderH) - w.px(lyrFooterH) - m
	if hh < 0 {
		hh = 0
	}
	return x, y, ww, hh
}

// layout wraps the lyrics to the current width. It is a no-op unless the doc
// or the width actually changed, so resizing is the only thing that pays.
func (w *LyricsWindow) layout() {
	_, _, bodyW, _ := w.bodyRect()
	key := fmt.Sprintf("%s|%d|%.0f", w.docKey, len(linesOf(w.doc)), bodyW)
	if key == w.wrapKey {
		return
	}
	w.wrapKey = key
	w.wrapW = bodyW
	w.para = w.para[:0]

	face := w.fonts.face(semibold, w.px(lyrLineSize))
	w.lineH = w.px(lyrLineSize * lyrLineLead)
	gap := w.px(lyrLineGap)
	spaceW := measure(face, " ")

	lines := linesOf(w.doc)
	synced := w.doc != nil && w.doc.Synced

	top := 0.0
	for i, ln := range lines {
		p := paragraph{at: ln.At, top: top, blank: strings.TrimSpace(ln.Text) == ""}
		if p.blank {
			// A rest between verses. It still gets a slot so the highlight can
			// sit on it, just a short one.
			p.h = w.lineH * 0.8
		} else {
			fields := strings.Fields(ln.Text)
			var words []wordSpan
			if synced {
				words = timeWords(fields, ln.At, w.estimateLineDur(lines, i))
			} else {
				// Nothing to interpolate from - plain text lyrics render the
				// same as before, just word-by-word instead of one string.
				words = make([]wordSpan, len(fields))
				for j, f := range fields {
					words[j] = wordSpan{text: f}
				}
			}
			p.rows = wrapWords(face, words, bodyW, spaceW)
			p.h = float64(len(p.rows)) * w.lineH
		}
		w.para = append(w.para, p)
		top += p.h + gap
	}
	w.contentH = top
}

// estimateLineDur is the window a line's words are spread across. The line
// after it marks where that window ends; a blank rest line counts too, since
// that is genuinely where the singing stops. For the last line, whatever is
// left of the track stands in.
//
// The window is clamped both ways: never so short that every word of a line
// lands on practically the same instant, and never so long that clicking the
// last word of a line seeks deep into the instrumental gap after it.
func (w *LyricsWindow) estimateLineDur(lines []LyricLine, i int) time.Duration {
	const (
		minWordDur  = 150 * time.Millisecond
		maxLineSpan = 6 * time.Second
	)
	cur := lines[i].At
	next := cur + maxLineSpan
	switch {
	case i+1 < len(lines):
		next = lines[i+1].At
	case w.track.Duration > cur:
		next = w.track.Duration
	}

	d := next - cur
	wc := len(strings.Fields(lines[i].Text))
	if wc == 0 {
		wc = 1
	}
	if min := time.Duration(wc) * minWordDur; d < min {
		d = min
	}
	if d > maxLineSpan {
		d = maxLineSpan
	}
	return d
}

// timeWords spreads a line's window across its words, weighted by rune
// count so a short word does not take as long to "sing" as a long one. The
// +1 per word roughly stands in for the breath after it.
func timeWords(words []string, at, dur time.Duration) []wordSpan {
	spans := make([]wordSpan, len(words))
	if len(words) == 0 {
		return spans
	}
	if dur <= 0 {
		for i, wd := range words {
			spans[i] = wordSpan{text: wd, at: at}
		}
		return spans
	}
	weights := make([]float64, len(words))
	total := 0.0
	for i, wd := range words {
		weights[i] = float64(len([]rune(wd))) + 1
		total += weights[i]
	}
	cum := 0.0
	for i, wd := range words {
		start := at + time.Duration(cum/total*float64(dur))
		cum += weights[i]
		end := at + time.Duration(cum/total*float64(dur))
		spans[i] = wordSpan{text: wd, at: start, dur: end - start}
	}
	return spans
}

// wrapWords packs pre-timed words into rows no wider than maxW. Every word
// keeps its own x position and timing instead of being flattened into one
// string per row, which is what makes clicking a single word to seek to it
// possible.
//
// The rows are balanced rather than filled greedily. Greedy filling packs
// each row as full as it will go and leaves whatever is over for the next,
// which for a line just too long for one row means a full row and then a
// single word on its own - "the bottom of the" over "sea". Instead this
// finds how many rows greedy filling needs, then the narrowest width that
// still fits the line into that many, and wraps at that: the same number of
// rows, but evenly long, the way a typesetter would break them.
//
// A single word wider than maxW is placed on its own row rather than being
// broken mid-word: breaking it would leave two fragments of what has to stay
// one clickable, one seekable word.
func wrapWords(face font.Face, words []wordSpan, maxW, spaceW float64) []wordRow {
	if len(words) == 0 {
		return nil
	}
	if face == nil || maxW <= 0 {
		return []wordRow{{words: words}}
	}

	widths := make([]float64, len(words))
	widest := 0.0
	for i, ws := range words {
		widths[i] = measure(face, ws.text)
		widest = math.Max(widest, widths[i])
	}

	rows := greedyRows(words, widths, maxW, spaceW)
	if n := len(rows); n > 1 && widest < maxW {
		// Binary search the narrowest limit that keeps the row count.
		lo, hi := widest, maxW
		for k := 0; k < 16 && hi-lo > 0.5; k++ {
			mid := (lo + hi) / 2
			if len(greedyRows(words, widths, mid, spaceW)) <= n {
				hi = mid
			} else {
				lo = mid
			}
		}
		rows = greedyRows(words, widths, hi, spaceW)
	}
	if len(rows) == 0 {
		rows = []wordRow{{words: words}}
	}
	return rows
}

// greedyRows fills rows as full as limit allows, using the pre-measured
// widths.
func greedyRows(words []wordSpan, widths []float64, limit, spaceW float64) []wordRow {
	var rows []wordRow
	var row []wordSpan
	x := 0.0
	for i, ws := range words {
		ww := widths[i]
		if len(row) > 0 && x+ww > limit {
			rows = append(rows, wordRow{words: row})
			row, x = nil, 0
		}
		ws.x, ws.w = x, ww
		row = append(row, ws)
		x += ww + spaceW
	}
	if len(row) > 0 {
		rows = append(rows, wordRow{words: row})
	}
	return rows
}

func linesOf(d *LyricDoc) []LyricLine {
	if d == nil {
		return nil
	}
	return d.Lines
}

// clipTo returns the sub-image a drawer may write into, so a scrolling line
// cannot paint over the header or the footer.
func clipTo(dst *image.RGBA, x, y, w, h float64) *image.RGBA {
	r := image.Rect(int(x), int(y), int(math.Ceil(x+w)), int(math.Ceil(y+h))).
		Intersect(dst.Bounds())
	if r.Empty() {
		return nil
	}
	sub, ok := dst.SubImage(r).(*image.RGBA)
	if !ok {
		return dst
	}
	return sub
}

// setVolume takes a knob click's volume. The cue compares against what the
// pill was already showing; a pill that was not up has nothing to compare
// against, so it just appears with the new value.
func (w *LyricsWindow) setVolume(now time.Time, v int) {
	if w.volLevel > 0.01 && v != w.volValue {
		w.volFrom, w.volChangedAt = w.volValue, now
	} else if w.volLevel <= 0.01 {
		w.volFrom, w.volChangedAt = v, time.Time{}
	}
	w.volValue = v
	w.volAt = now
	w.dirty = true
}

// easeVolume moves the pill toward shown or hidden and keeps frames coming
// while it or a click's cue is animating.
func (w *LyricsWindow) easeVolume(now time.Time, dt time.Duration) {
	target := 0.0
	if !w.volAt.IsZero() && now.Sub(w.volAt) < lyrVolHold {
		target = 1
	}
	switch d := target - w.volLevel; {
	case w.calm() || math.Abs(d) <= 0.004:
		if w.volLevel != target {
			w.volLevel = target
			w.dirty = true
		}
	default:
		w.volLevel += d * (1 - math.Exp(-float64(dt)/float64(lyrVolTau)))
		w.dirty = true
	}
	if !w.volChangedAt.IsZero() && now.Sub(w.volChangedAt) < lyrVolFlash {
		w.dirty = true
	}
}

// volBarsLit is how many of the pill's bars a volume lights; a non-zero
// volume always lights one.
func volBarsLit(v int) int {
	lit := int(clamp01(float64(v)/100)*lyrVolBars + 0.5)
	if v > 0 && lit == 0 {
		lit = 1
	}
	return lit
}

// paused reports whether there is a track and it is not playing.
func (w *LyricsWindow) paused() bool {
	return w.track.URI != "" && !w.track.Playing
}

// easePause moves pauseLevel toward the play state, and keeps frames coming
// while paused for the elapsed clock's slow blink.
func (w *LyricsWindow) easePause(now time.Time, dt time.Duration) {
	target := 0.0
	if w.paused() {
		target = 1
	}
	switch d := target - w.pauseLevel; {
	case w.calm() || math.Abs(d) <= 0.004:
		if w.pauseLevel != target {
			w.pauseLevel = target
			w.dirty = true
		}
	default:
		w.pauseLevel += d * (1 - math.Exp(-float64(dt)/float64(lyrPauseTau)))
		w.dirty = true
	}
	if w.pauseLevel > 0.5 && !w.calm() && now.Sub(w.lastPulseTick) > 33*time.Millisecond {
		w.lastPulseTick = now
		w.dirty = true
	}
}

// stripCardH is strip mode's window height.
func (w *LyricsWindow) stripWinH() int {
	return int(w.px(lyrStripH) + 2*w.px(lyrMargin) + 0.5)
}

// toggleStrip folds the panel to a single line, or unfolds it back to the
// height it had.
func (w *LyricsWindow) toggleStrip(now time.Time) {
	if w.morphAt.IsZero() && !w.strip {
		w.fullH = w.win.h
	}
	from := w.win.h
	w.strip = !w.strip
	to := w.fullH
	if w.strip {
		to = w.stripWinH()
	}
	if to <= 0 {
		to = int(w.px(lyrDefaultH))
	}
	w.drag = dragNone
	w.headerDownAt = time.Time{}
	if w.calm() {
		w.setHeight(to)
		w.finishMorph()
		return
	}
	w.morphFromH, w.morphToH, w.morphAt = from, to, now
	w.dirty = true
}

// morphProgress is how far the current fold is, 0..1; 1 when not folding.
func (w *LyricsWindow) morphProgress(now time.Time) float64 {
	if w.morphAt.IsZero() {
		return 1
	}
	return clamp01(float64(now.Sub(w.morphAt)) / float64(lyrMorphDur))
}

// The fold is three beats on one clock: the old layout's content fades out,
// the card changes height with nothing on it, and the new layout fades in.
// Animating the content's layout through every height in between would mean
// a header, body and footer squeezed into a strip mid-fold; a fade around a
// clean resize reads as the card itself changing shape.
const (
	morphOutEnd  = 0.22
	morphInStart = 0.74
)

// morphHeightT is how far the height has travelled at fold progress t.
func morphHeightT(t float64) float64 {
	u := clamp01((t - morphOutEnd*0.8) / (morphInStart + 0.04 - morphOutEnd*0.8))
	// ease in-out cubic: the card gathers, moves, and settles
	if u < 0.5 {
		return 4 * u * u * u
	}
	v := -2*u + 2
	return 1 - v*v*v/2
}

// contentPhase is which layout is on screen during a fold and how visible
// its content is: the outgoing one fading out, then the incoming one fading
// in. Outside a fold it is the current layout, fully shown.
func (w *LyricsWindow) contentPhase(now time.Time) (strip bool, alpha float64) {
	t := w.morphProgress(now)
	switch {
	case w.morphAt.IsZero() || t >= 1:
		return w.strip, 1
	case t < morphOutEnd:
		return !w.strip, 1 - t/morphOutEnd
	case t < morphInStart:
		return w.strip, 0
	default:
		return w.strip, (t - morphInStart) / (1 - morphInStart)
	}
}

func (w *LyricsWindow) stepMorph(now time.Time) {
	if w.morphAt.IsZero() {
		return
	}
	t := w.morphProgress(now)
	h := float64(w.morphFromH) + float64(w.morphToH-w.morphFromH)*morphHeightT(t)
	w.setHeight(int(h + 0.5))
	w.dirty = true
	if t >= 1 {
		w.setHeight(w.morphToH)
		w.finishMorph()
	}
}

// setHeight resizes the window, keeping an unfolding panel on screen: it
// grows downward, so one parked at the bottom edge moves up to make room.
func (w *LyricsWindow) setHeight(h int) {
	w.win.h = h
	if _, vh := virtualScreen(); vh > 0 && w.win.y+h > vh && !w.strip {
		w.win.y = max(0, vh-h)
	}
}

func (w *LyricsWindow) finishMorph() {
	w.morphAt = time.Time{}
	w.dirty = true
	if !w.strip {
		// Back to full height: put the words straight where they belong.
		w.snapScroll = true
	}
	if w.opts.OnGeometry != nil {
		w.opts.OnGeometry(w.win.x, w.win.y, w.win.w, w.savedH())
	}
}

// savedH is the height worth remembering: the full one, even while folded,
// so the panel reopens at the size it was really given.
func (w *LyricsWindow) savedH() int {
	if w.strip && w.fullH > 0 {
		return w.fullH
	}
	return w.win.h
}

// lineProgress is how far the playhead is through line i, from its own
// timestamp to the next one's, 0..1. It is a line-level measure - the only
// timing LRCLIB actually provides - which is why strip mode shows it as a
// bar under the line rather than as words lighting up one by one.
func (w *LyricsWindow) lineProgress(i int, pos time.Duration) float64 {
	if w.doc == nil || !w.doc.Synced || i < 0 || i >= len(w.doc.Lines) {
		return 0
	}
	start := w.doc.Lines[i].At
	dur := w.estimateLineDur(w.doc.Lines, i)
	if dur <= 0 {
		return 0
	}
	return clamp01(float64(pos-start) / float64(dur))
}
