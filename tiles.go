package main

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

const tileSize = 64

type tileHandler struct {
	mu       sync.Mutex
	next     time.Time
	capture  func() (*image.RGBA, error)
	last     *image.RGBA
	revision uint64
}

func newTileHandler(display string) http.Handler {
	return &tileHandler{capture: func() (*image.RGBA, error) { return captureX11(display) }}
}

func (h *tileHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	raw := r.URL.Query().Get("base")
	base, err := strconv.ParseUint(raw, 10, 64)
	if raw != "" && err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !h.mu.TryLock() {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	defer h.mu.Unlock()
	if time.Now().Before(h.next) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	h.next = time.Now().Add(250 * time.Millisecond)
	frame, err := h.capture()
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	out, tiles := frame, "all"
	changed := true
	if h.last != nil && h.last.Rect == frame.Rect {
		changes := changedTiles(h.last, frame)
		changed = len(changes) > 0
		if !changed && base == h.revision {
			w.Header().Set("X-Desk-Revision", strconv.FormatUint(h.revision, 10))
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Keep the index header under 3 KiB. Dense changes compress better as a full image.
		if base == h.revision && len(changes) <= 512 && len(changes)*tileSize*tileSize < frame.Rect.Dx()*frame.Rect.Dy()/2 {
			out, tiles = packTiles(frame, changes)
		}
	}
	if changed {
		h.last = frame
		h.revision++
	}
	w.Header().Set("X-Desk-Width", strconv.Itoa(frame.Rect.Dx()))
	w.Header().Set("X-Desk-Height", strconv.Itoa(frame.Rect.Dy()))
	w.Header().Set("X-Desk-Revision", strconv.FormatUint(h.revision, 10))
	w.Header().Set("X-Desk-Tiles", tiles)
	w.Header().Set("Content-Type", "image/png")
	// Stream the bounded image instead of buffering another full frame.
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(w, out); err != nil {
		panic(http.ErrAbortHandler)
	}
}

func changedTiles(old, frame *image.RGBA) []int {
	var changes []int
	width, height := frame.Rect.Dx(), frame.Rect.Dy()
	n := 0
	for y := 0; y < height; y += tileSize {
		for x := 0; x < width; x += tileSize {
			for row := y; row < min(y+tileSize, height); row++ {
				start := frame.PixOffset(x, row)
				end := start + 4*min(tileSize, width-x)
				if !bytes.Equal(frame.Pix[start:end], old.Pix[start:end]) {
					changes = append(changes, n)
					break
				}
			}
			n++
		}
	}
	return changes
}

func packTiles(frame *image.RGBA, changes []int) (*image.RGBA, string) {
	cols := min(16, len(changes))
	rows := (len(changes) + cols - 1) / cols
	atlas := image.NewRGBA(image.Rect(0, 0, cols*tileSize, rows*tileSize))
	stride := (frame.Rect.Dx() + tileSize - 1) / tileSize
	indices := make([]string, len(changes))
	for i, n := range changes {
		src := image.Pt(n%stride, n/stride).Mul(tileSize)
		dst := image.Pt(i%cols, i/cols).Mul(tileSize)
		draw.Draw(atlas, image.Rect(0, 0, tileSize, tileSize).Add(dst), frame, src, draw.Src)
		indices[i] = strconv.Itoa(n)
	}
	return atlas, strings.Join(indices, ",")
}

var localDisplay = regexp.MustCompile(`^:[0-9]+(\.[0-9]+)?$`)
var unsupportedX11 = errors.New("unsupported X11 display")

func captureX11(display string) (*image.RGBA, error) {
	// An empty name would make xgb use $DISPLAY, and a hostname would use TCP.
	if !localDisplay.MatchString(display) {
		return nil, unsupportedX11
	}
	conn, err := xgb.NewConnDisplay(display)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	setup := xproto.Setup(conn)
	if conn.DefaultScreen >= len(setup.Roots) {
		return nil, unsupportedX11
	}
	screen := setup.DefaultScreen(conn)
	w, h := int(screen.WidthInPixels), int(screen.HeightInPixels)
	if !supportedScreen(setup, screen) {
		return nil, unsupportedX11
	}
	reply, err := xproto.GetImage(conn, xproto.ImageFormatZPixmap, xproto.Drawable(screen.Root), 0, 0,
		screen.WidthInPixels, screen.HeightInPixels, 0xffffff).Reply()
	if err != nil || reply == nil || reply.Depth != 24 || len(reply.Data) != w*h*4 {
		return nil, unsupportedX11
	}
	// Reuse the X reply as the next comparison frame.
	p := reply.Data
	for i := 0; i < len(p); i += 4 {
		p[i], p[i+2], p[i+3] = p[i+2], p[i], 255
	}
	return &image.RGBA{Pix: p, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}, nil
}

func supportedScreen(setup *xproto.SetupInfo, screen *xproto.ScreenInfo) bool {
	w, h := int(screen.WidthInPixels), int(screen.HeightInPixels)
	if w == 0 || h == 0 || max(w, h) > 4096 || w*h > 4096*2160 {
		return false
	}
	if setup.ImageByteOrder != xproto.ImageOrderLSBFirst || screen.RootDepth != 24 {
		return false
	}
	for _, format := range setup.PixmapFormats {
		if format.Depth != 24 || format.BitsPerPixel != 32 {
			continue
		}
		for _, depth := range screen.AllowedDepths {
			for _, v := range depth.Visuals {
				if v.VisualId == screen.RootVisual {
					return v.Class == xproto.VisualClassTrueColor && v.RedMask == 0xff0000 && v.GreenMask == 0xff00 && v.BlueMask == 0xff
				}
			}
		}
	}
	return false
}
