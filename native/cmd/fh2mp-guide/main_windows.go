//go:build windows

// fh2mp-guide is the Guide: a native overlay that stands in for the Xbox shell. First piece: the invite picker.
// -png renders one frame to a file (no window); without it the picker opens as a topmost layered window.
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	user32 = syscall.NewLazyDLL("user32.dll")
	gdi32  = syscall.NewLazyDLL("gdi32.dll")
	xinput = syscall.NewLazyDLL("xinput1_4.dll")
)

func demoFriends() []Friend {
	return []Friend{
		{Tag: "PixelWolf21378", Presence: "Forza Horizon 2 - Free Roam", Status: Online, Joinable: true},
		{Tag: "MapleFox21378", Presence: "Forza Horizon 2 - Car Meet", Status: Online, Joinable: false},
		{Tag: "NightRider", Presence: "Forza Horizon 2 - In a Race", Status: Busy, Joinable: false},
		{Tag: "TurboTina", Presence: "Away", Status: Away, Joinable: false},
		{Tag: "DriftKing90", Presence: "Online", Status: Online, Joinable: false},
		{Tag: "Rustbucket", Presence: "Last seen yesterday", Status: Offline, Joinable: false},
		{Tag: "ZeroGrip", Presence: "Last seen 3 days ago", Status: Offline, Joinable: false},
		{Tag: "Apex_Hunter", Presence: "Last seen last week", Status: Offline, Joinable: false},
	}
}

func main() {
	png := flag.String("png", "", "render one frame to this PNG and exit")
	screen := flag.String("screen", "friends", "friends or options (with -png)")
	msg := flag.String("msg", "", "message text to show (with -png)")
	voice := flag.Bool("voice", false, "show an attached voice message (with -png)")
	pick := flag.Int("pick", 0, "friend position to select (with -png)")
	bin := flag.String("bin", os.Getenv("FH2MP_GUIDE_BIN"), "the Azimuth folder's data\bin, where the launcher wrote the session; empty = demo friends")
	flag.Parse()

	friends := demoFriends()
	var cl *Client
	if *bin != "" && *png == "" {
		var err error
		if cl, err = LoadSession(*bin); err == nil {
			friends, err = cl.Friends()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "fh2mp-guide:", err)
			os.Exit(1)
		}
	}
	g := NewGuide("Invite to Game", "Forza Horizon 2", friends)
	g.Cursor, g.Message, g.Voice = *pick, *msg, *voice
	if cl != nil {
		g.Send = func(r Result) error { return cl.Invite(r.Xuid, r.Message) }
	}
	gdipStart()
	if *png != "" {
		switch *screen {
		case "options":
			g.Screen = ScreenOptions
		case "text":
			g.Screen, g.Draft = ScreenText, *msg
		case "notice", "error":
			g.Screen, g.NoticeOK = ScreenNotice, *screen == "notice"
			g.Notice = "Game invite sent to " + g.Selected().Tag + "."
			if *screen == "error" {
				g.Notice = "Start or join a game first, then invite your friends."
			}
		}
		w, h := 1280, 720
		bmp, c := newBitmap(w, h)
		drawGuide(c, g)
		ok := savePNG(bmp, *png)
		c.free(bmp)
		if !ok {
			fmt.Fprintln(os.Stderr, "fh2mp-guide: could not write", *png)
			os.Exit(1)
		}
		return
	}
	runWindow(g)
	if g.Out != nil {
		fmt.Printf("%s %s\n", g.Out.Kind, g.Out.Tag)
	}
}

// ---- window ----

type wndClassEx struct {
	Size       uint32
	Style      uint32
	Proc       uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      pointI
	_       uint32
}

type blend struct{ Op, Flags, Alpha, Format uint8 }
type xState struct {
	Packet  uint32
	Buttons uint16
	LT, RT  uint8
	Thumbs  [4]int16
}

var (
	theGuide *Guide
	theWnd   uintptr
	sw, sh   int
	lastBtn  uint16
)

func call(p *syscall.LazyProc, a ...uintptr) uintptr { r, _, _ := p.Call(a...); return r }

func present() {
	bmp, c := newBitmap(sw, sh)
	drawGuide(c, theGuide)
	var hbm uintptr
	gp("GdipCreateHBITMAPFromBitmap", bmp, uintptr(unsafe.Pointer(&hbm)), 0)
	c.free(bmp)
	screenDC := call(user32.NewProc("GetDC"), 0)
	memDC := call(gdi32.NewProc("CreateCompatibleDC"), screenDC)
	old := call(gdi32.NewProc("SelectObject"), memDC, hbm)
	size := pointI{int32(sw), int32(sh)}
	src := pointI{}
	bf := blend{0, 0, 255, 1}
	call(user32.NewProc("UpdateLayeredWindow"), theWnd, screenDC, 0, uintptr(unsafe.Pointer(&size)), memDC, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&bf)), 2)
	call(gdi32.NewProc("SelectObject"), memDC, old)
	call(gdi32.NewProc("DeleteObject"), hbm)
	call(gdi32.NewProc("DeleteDC"), memDC)
	call(user32.NewProc("ReleaseDC"), 0, screenDC)
}

func press(k Key) {
	theGuide.Press(k)
	if theGuide.Done {
		call(user32.NewProc("PostQuitMessage"), 0)
		return
	}
	present()
}

func wndProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case 0x0102: // WM_CHAR
		if theGuide.Typing() {
			theGuide.Type(rune(wp))
			present()
		}
		return 0
	case 0x0100: // WM_KEYDOWN
		if theGuide.Typing() {
			switch wp {
			case 0x0D:
				press(KeyA)
			case 0x1B:
				press(KeyB)
			case 0x08:
				theGuide.Backspace()
				present()
			}
			return 0
		}
		switch wp {
		case 0x26:
			press(KeyUp)
		case 0x28:
			press(KeyDown)
		case 0x0D, 0x20:
			press(KeyA)
		case 0x1B, 0x08:
			press(KeyB)
		case 'X':
			press(KeyX)
		case 'Y':
			press(KeyY)
		}
		return 0
	case 0x0113: // WM_TIMER: poll the first gamepad
		var st xState
		if call(xinput.NewProc("XInputGetState"), 0, uintptr(unsafe.Pointer(&st))) == 0 {
			down := st.Buttons &^ lastBtn
			lastBtn = st.Buttons
			for _, m := range []struct {
				bit uint16
				k   Key
			}{{0x1, KeyUp}, {0x2, KeyDown}, {0x1000, KeyA}, {0x2000, KeyB}, {0x4000, KeyX}, {0x8000, KeyY}} {
				if down&m.bit != 0 {
					press(m.k)
				}
			}
		}
		return 0
	case 0x0002: // WM_DESTROY
		call(user32.NewProc("PostQuitMessage"), 0)
		return 0
	}
	return call(user32.NewProc("DefWindowProcW"), hwnd, msg, wp, lp)
}

func runWindow(g *Guide) {
	runtime.LockOSThread()
	theGuide = g
	call(user32.NewProc("SetProcessDPIAware"))
	sw = int(call(user32.NewProc("GetSystemMetrics"), 0))
	sh = int(call(user32.NewProc("GetSystemMetrics"), 1))
	name, _ := syscall.UTF16PtrFromString("FH2MPGuide")
	cls := wndClassEx{Proc: syscall.NewCallback(wndProc), ClassName: name}
	cls.Size = uint32(unsafe.Sizeof(cls))
	call(user32.NewProc("RegisterClassExW"), uintptr(unsafe.Pointer(&cls)))
	const exStyle = 0x80000 | 0x8 | 0x80 // layered, topmost, tool window
	theWnd = call(user32.NewProc("CreateWindowExW"), exStyle, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)), 0x80000000, 0, 0, uintptr(sw), uintptr(sh), 0, 0, 0, 0)
	if theWnd == 0 {
		fmt.Fprintln(os.Stderr, "fh2mp-guide: could not create the window")
		return
	}
	call(user32.NewProc("ShowWindow"), theWnd, 5)
	call(user32.NewProc("SetForegroundWindow"), theWnd)
	call(user32.NewProc("SetTimer"), theWnd, 1, 16, 0)
	present()
	var m winMsg
	for call(user32.NewProc("GetMessageW"), uintptr(unsafe.Pointer(&m)), 0, 0, 0) > 0 {
		call(user32.NewProc("TranslateMessage"), uintptr(unsafe.Pointer(&m)))
		call(user32.NewProc("DispatchMessageW"), uintptr(unsafe.Pointer(&m)))
	}
	call(user32.NewProc("DestroyWindow"), theWnd)
}
