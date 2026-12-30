package main

import (
	"image"
	"image/color"
	"image/png"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/jezek/xgb/xproto"
)

func TestTileUpdates(t *testing.T) {
	frame := image.NewRGBA(image.Rect(0, 0, 259, 193))
	h := &tileHandler{capture: func() (*image.RGBA, error) { return frame, nil }}
	request := func(base, wantRev, wantTiles string, width, height int) image.Image {
		t.Helper()
		h.next = time.Time{}
		r := httptest.NewRequest("GET", "/desk-tiles?base="+base, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if got := w.Header().Get("X-Desk-Revision"); got != wantRev {
			t.Fatalf("revision %q, want %q", got, wantRev)
		}
		if wantTiles == "" {
			if w.Code != 204 || w.Body.Len() != 0 {
				t.Fatalf("unchanged frame returned %d with %d bytes", w.Code, w.Body.Len())
			}
			return nil
		}
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" ||
			w.Header().Get("X-Desk-Width") != strconv.Itoa(frame.Rect.Dx()) ||
			w.Header().Get("X-Desk-Height") != strconv.Itoa(frame.Rect.Dy()) ||
			w.Header().Get("X-Desk-Tiles") != wantTiles {
			t.Fatalf("unexpected response %d %v", w.Code, w.Header())
		}
		img, err := png.Decode(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		if img.Bounds() != image.Rect(0, 0, width, height) {
			t.Fatalf("wrong image size %v", img.Bounds())
		}
		return img
	}
	request("0", "1", "all", 259, 193)
	request("1", "1", "", 0, 0)
	frame = image.NewRGBA(frame.Rect)
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	frame.SetRGBA(64, 63, red)
	frame.SetRGBA(258, 192, blue)
	img := request("1", "2", "1,19", 128, 64)
	if color.RGBAModel.Convert(img.At(0, 63)) != red || color.RGBAModel.Convert(img.At(66, 0)) != blue {
		t.Fatal("wrong tile placement")
	}
	request("1", "2", "all", 259, 193)
	request("2", "2", "", 0, 0)
	frame = image.NewRGBA(image.Rect(0, 0, 512, 128))
	request("2", "3", "all", 512, 128)
	frame = image.NewRGBA(frame.Rect)
	for x := 0; x < 512; x += 64 {
		frame.SetRGBA(x, 64, blue)
	}
	request("3", "4", "all", 512, 128)
}

func TestTileAtlasWrap(t *testing.T) {
	frame := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	for i := 0; i < 17; i++ {
		frame.SetRGBA(i*64, 0, color.RGBA{byte(i), 0, 0, 255})
	}
	atlas, indices := packTiles(frame, changedTiles(image.NewRGBA(frame.Rect), frame))
	if indices != "0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16" ||
		atlas.Rect != image.Rect(0, 0, 1024, 128) || atlas.RGBAAt(0, 64).R != 16 {
		t.Fatalf("wrong second row %v %s", atlas.Rect, indices)
	}
}

func TestTileErrors(t *testing.T) {
	h := newTileHandler("remote:0").(*tileHandler)
	check := func(method, base string, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, "/desk-tiles?base="+base, nil))
		if w.Code != status {
			t.Fatalf("got %d, want %d", w.Code, status)
		}
	}
	check("POST", "0", 405)
	check("GET", "-1", 400)
	check("GET", "0", 503)
	h.next = time.Now().Add(time.Minute)
	check("GET", "0", 429)
	h.next = time.Time{}
	h.mu.Lock()
	defer h.mu.Unlock()
	check("GET", "0", 429)
}

func TestSupportedScreen(t *testing.T) {
	setup := &xproto.SetupInfo{ImageByteOrder: xproto.ImageOrderLSBFirst, PixmapFormats: []xproto.Format{{Depth: 24, BitsPerPixel: 32}}}
	screen := &xproto.ScreenInfo{
		RootDepth: 24, WidthInPixels: 4096, HeightInPixels: 2160,
		AllowedDepths: []xproto.DepthInfo{{Depth: 24, Visuals: []xproto.VisualInfo{{
			Class: xproto.VisualClassTrueColor, RedMask: 0xff0000, GreenMask: 0xff00, BlueMask: 0xff,
		}}}},
	}
	if !supportedScreen(setup, screen) {
		t.Fatal("rejected a 4K screen")
	}
	screen.HeightInPixels++
	if supportedScreen(setup, screen) {
		t.Fatal("accepted an oversized frame")
	}
	screen.HeightInPixels--
	screen.AllowedDepths[0].Visuals[0].RedMask = 0xff
	if supportedScreen(setup, screen) {
		t.Fatal("accepted a different channel order")
	}
}
