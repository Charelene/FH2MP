//go:build windows

package main

import (
	"math"
	"syscall"
	"unsafe"
)

// Thin GDI+ flat-API wrapper. Only integer and pointer arguments are used: syscall cannot pass floats, so
// widths, font sizes and gradients go through the I-variants, LOGFONT and rect structs.

var gdiplus = syscall.NewLazyDLL("gdiplus.dll")
var procs = map[string]*syscall.LazyProc{}

func gp(name string, args ...uintptr) uintptr {
	p := procs[name]
	if p == nil {
		p = gdiplus.NewProc(name)
		procs[name] = p
	}
	r, _, _ := p.Call(args...)
	return r
}

func i32(v int) uintptr { return uintptr(uint32(int32(v))) }

type gdipStartupInput struct {
	Version        uint32
	DebugCallback  uintptr
	NoBackground   int32
	NoExternalCode int32
}

func gdipStart() {
	var token uintptr
	in := gdipStartupInput{Version: 1}
	gp("GdiplusStartup", uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&in)), 0)
}

const (
	pixFmtARGB  = 0x0026200A
	smoothAA    = 4
	textAA      = 4
	fillAlt     = 0
	modeVert    = 1
	trimEllipse = 3
	flagNoWrap  = 0x1000
)

type logFont struct {
	Height, Width, Escapement, Orientation, Weight      int32
	Italic, Underline, StrikeOut, CharSet, OutPrecision uint8
	ClipPrecision, Quality, PitchAndFamily              uint8
	Face                                                [32]uint16
}

type rectF struct{ X, Y, W, H float32 }
type rectI struct{ X, Y, W, H int32 }
type pointI struct{ X, Y int32 }

// canvas draws in a 1280x720 design space scaled to the real size.
type canvas struct {
	g      uintptr
	w, h   int
	s      float64
	fonts  map[[2]int]uintptr
	format [5]uintptr
}

func newBitmap(w, h int) (bmp uintptr, c *canvas) {
	gp("GdipCreateBitmapFromScan0", i32(w), i32(h), 0, pixFmtARGB, 0, uintptr(unsafe.Pointer(&bmp)))
	var g uintptr
	gp("GdipGetImageGraphicsContext", bmp, uintptr(unsafe.Pointer(&g)))
	gp("GdipSetSmoothingMode", g, smoothAA)
	gp("GdipSetTextRenderingHint", g, textAA)
	c = &canvas{g: g, w: w, h: h, s: float64(h) / 720, fonts: map[[2]int]uintptr{}}
	for al := 0; al < 5; al++ {
		var sf uintptr
		gp("GdipCreateStringFormat", 0, 0, uintptr(unsafe.Pointer(&sf)))
		gp("GdipSetStringFormatAlign", sf, uintptr(al%3))
		if al < 3 {
			gp("GdipSetStringFormatLineAlign", sf, 1) // one line, centred vertically
			gp("GdipSetStringFormatFlags", sf, flagNoWrap)
		} else {
			gp("GdipSetStringFormatLineAlign", sf, 0) // wrapped paragraph from the top: 3 = left, 4 = centred
		}
		gp("GdipSetStringFormatTrimming", sf, trimEllipse)
		c.format[al] = sf
	}
	return
}

func (c *canvas) free(bmp uintptr) {
	for _, f := range c.fonts {
		gp("GdipDeleteFont", f)
	}
	for _, sf := range c.format {
		gp("GdipDeleteStringFormat", sf)
	}
	gp("GdipDeleteGraphics", c.g)
	gp("GdipDisposeImage", bmp)
}

func (c *canvas) px(v float64) int { return int(math.Round(v * c.s)) }

func (c *canvas) solid(argb uint32) uintptr {
	var b uintptr
	gp("GdipCreateSolidFill", uintptr(argb), uintptr(unsafe.Pointer(&b)))
	return b
}

func (c *canvas) rect(x, y, w, h float64, argb uint32) {
	b := c.solid(argb)
	gp("GdipFillRectangleI", c.g, b, i32(c.px(x)), i32(c.px(y)), i32(c.px(w)), i32(c.px(h)))
	gp("GdipDeleteBrush", b)
}

func (c *canvas) ellipse(x, y, w, h float64, argb uint32) {
	b := c.solid(argb)
	gp("GdipFillEllipseI", c.g, b, i32(c.px(x)), i32(c.px(y)), i32(c.px(w)), i32(c.px(h)))
	gp("GdipDeleteBrush", b)
}

func (c *canvas) roundPoly(x, y, w, h, r float64) []pointI {
	var pts []pointI
	corners := [4][3]float64{{x + w - r, y + r, 270}, {x + w - r, y + h - r, 0}, {x + r, y + h - r, 90}, {x + r, y + r, 180}}
	for _, cn := range corners {
		for a := 0; a <= 6; a++ {
			t := (cn[2] + float64(a)*15) * math.Pi / 180
			pts = append(pts, pointI{int32(c.px(cn[0] + r*math.Cos(t))), int32(c.px(cn[1] + r*math.Sin(t)))})
		}
	}
	return pts
}

// round fills a rounded rectangle; a non-zero c2 makes it a vertical gradient from c1 to c2.
func (c *canvas) round(x, y, w, h, r float64, c1, c2 uint32) {
	var b uintptr
	if c2 == 0 {
		b = c.solid(c1)
	} else {
		rc := rectI{int32(c.px(x)), int32(c.px(y)), int32(c.px(w)), int32(c.px(h))}
		gp("GdipCreateLineBrushFromRectI", uintptr(unsafe.Pointer(&rc)), uintptr(c1), uintptr(c2), modeVert, 0, uintptr(unsafe.Pointer(&b)))
	}
	pts := c.roundPoly(x, y, w, h, r)
	gp("GdipFillPolygonI", c.g, b, uintptr(unsafe.Pointer(&pts[0])), i32(len(pts)), fillAlt)
	gp("GdipDeleteBrush", b)
}

func (c *canvas) grad(x, y, w, h float64, c1, c2 uint32) { c.round(x, y, w, h, 0.01, c1, c2) }

func (c *canvas) font(size float64, bold bool) uintptr {
	key := [2]int{c.px(size), 0}
	if bold {
		key[1] = 1
	}
	if f, ok := c.fonts[key]; ok {
		return f
	}
	lf := logFont{Height: -int32(key[0]), Weight: 400, CharSet: 1, Quality: 5}
	if bold {
		lf.Weight = 700
	}
	copy(lf.Face[:], syscall.StringToUTF16("Segoe UI"))
	hdc, _, _ := syscall.NewLazyDLL("user32.dll").NewProc("GetDC").Call(0)
	var f uintptr
	gp("GdipCreateFontFromLogfontW", hdc, uintptr(unsafe.Pointer(&lf)), uintptr(unsafe.Pointer(&f)))
	syscall.NewLazyDLL("user32.dll").NewProc("ReleaseDC").Call(0, hdc)
	c.fonts[key] = f
	return f
}

// text draws one line in the box; align 0 left, 1 centre, 2 right.
func (c *canvas) text(s string, x, y, w, h, size float64, bold bool, argb uint32, align int) {
	u, _ := syscall.UTF16FromString(s)
	b := c.solid(argb)
	rc := rectF{float32(c.px(x)), float32(c.px(y)), float32(c.px(w)), float32(c.px(h))}
	gp("GdipDrawString", c.g, uintptr(unsafe.Pointer(&u[0])), ^uintptr(0), c.font(size, bold), uintptr(unsafe.Pointer(&rc)), c.format[align], b)
	gp("GdipDeleteBrush", b)
}

var pngClsid = [16]byte{0x06, 0xF4, 0x7C, 0x55, 0x04, 0x1A, 0xD3, 0x11, 0x9A, 0x73, 0x00, 0x00, 0xF8, 0x1E, 0xF3, 0x2E}

func savePNG(bmp uintptr, path string) bool {
	p, _ := syscall.UTF16PtrFromString(path)
	return gp("GdipSaveImageToFile", bmp, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&pngClsid[0])), 0) == 0
}

// paragraph draws wrapped text from the top of the box; align 0 left, 1 centre.
func (c *canvas) paragraph(s string, x, y, w, h, size float64, argb uint32, align int) {
	u, _ := syscall.UTF16FromString(s)
	b := c.solid(argb)
	rc := rectF{float32(c.px(x)), float32(c.px(y)), float32(c.px(w)), float32(c.px(h))}
	gp("GdipDrawString", c.g, uintptr(unsafe.Pointer(&u[0])), ^uintptr(0), c.font(size, false), uintptr(unsafe.Pointer(&rc)), c.format[3+align], b)
	gp("GdipDeleteBrush", b)
}
