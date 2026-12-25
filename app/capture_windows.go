package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"runtime"
	"unsafe"

	shell "github.com/adrianliechti/go-shell"
	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")
	dwm    = windows.NewLazySystemDLL("dwmapi.dll")
)

func captureRegion(ctx context.Context) ([]byte, error) {
	displays, err := shell.Displays()
	if err != nil {
		return nil, err
	}
	var desktop image.Rectangle
	for _, display := range displays {
		b := display.Bounds
		desktop = desktop.Union(image.Rect(b.X, b.Y, b.X+b.Width, b.Y+b.Height))
	}
	if desktop.Empty() {
		return nil, errors.New("No display is available for selection.")
	}

	r, err := pickRegion(ctx, desktop)
	if err != nil || r.Empty() {
		return nil, err
	}
	// Wait for the picker to leave the composition before reading pixels.
	dwm.NewProc("DwmFlush").Call()
	return capturePixels(r)
}

// A translucent black window covers the virtual desktop. Cut the drag
// rectangle out of it, keeping mouse capture even over the hole.
func pickRegion(ctx context.Context, desktop image.Rectangle) (image.Rectangle, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const (
		overlay = 0x00080000 | 0x00000080 | 0x00000008 // WS_EX_LAYERED | TOOLWINDOW | TOPMOST
		style   = 0x80000000 | 0x100 | 4               // WS_POPUP | SS_NOTIFY | SS_BLACKRECT
	)
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, err := user32.NewProc("CreateWindowExW").Call(overlay, uintptr(unsafe.Pointer(class)), 0, style,
		uintptr(desktop.Min.X), uintptr(desktop.Min.Y), uintptr(desktop.Dx()), uintptr(desktop.Dy()), 0, 0, 0, 0)
	if hwnd == 0 {
		return image.Rectangle{}, err
	}
	defer user32.NewProc("DestroyWindow").Call(hwnd)
	if ok, _, err := user32.NewProc("SetLayeredWindowAttributes").Call(hwnd, 0, 96, 2); ok == 0 {
		return image.Rectangle{}, err
	}
	cursor, _, _ := user32.NewProc("LoadCursorW").Call(0, 32515) // IDC_CROSS
	user32.NewProc("ShowWindow").Call(hwnd, 5)
	user32.NewProc("SetForegroundWindow").Call(hwnd)
	user32.NewProc("SetFocus").Call(hwnd)
	// Wake even when the pointer is still to detect cancellation or a
	// switch to another app. DestroyWindow removes the timer.
	if id, _, err := user32.NewProc("SetTimer").Call(hwnd, 1, 100, 0); id == 0 {
		return image.Rectangle{}, err
	}

	var msg struct {
		hwnd    uintptr
		message uint32
		wParam  uintptr
		lParam  uintptr
		time    uint32
		x, y    int32
		private uint32
	}
	getMessage := user32.NewProc("GetMessageW")
	dispatch := user32.NewProc("DispatchMessageW")
	setCursor := user32.NewProc("SetCursor")
	foreground := user32.NewProc("GetForegroundWindow")
	mouseCapture := user32.NewProc("GetCapture")
	setCursor.Call(cursor)
	var start image.Point
	var dragging bool
	for {
		ok, _, err := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ok) == -1 {
			return image.Rectangle{}, err
		}
		top, _, _ := foreground.Call()
		if ok == 0 || top != hwnd || ctx.Err() != nil {
			return image.Rectangle{}, ctx.Err()
		}
		if dragging {
			if held, _, _ := mouseCapture.Call(); held != hwnd {
				return image.Rectangle{}, nil
			}
		}
		end := image.Pt(int(msg.x), int(msg.y))
		box := image.Rectangle{Min: start, Max: end}.Canon().Intersect(desktop)
		switch msg.message {
		case 0x0100: // WM_KEYDOWN
			if msg.wParam == 27 {
				return image.Rectangle{}, nil
			}
		case 0x0010, 0x0204, 0x0104: // WM_CLOSE, right-click or system shortcut
			return image.Rectangle{}, nil
		case 0x0201: // WM_LBUTTONDOWN
			if dragging {
				continue
			}
			user32.NewProc("SetCapture").Call(hwnd)
			defer user32.NewProc("ReleaseCapture").Call()
			start, dragging = end, true
		case 0x0200: // WM_MOUSEMOVE
			setCursor.Call(cursor)
			if dragging {
				cutOut(hwnd, desktop, box)
			}
		case 0x0202: // WM_LBUTTONUP
			if dragging {
				return box, nil
			}
		default:
			dispatch.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
}

func cutOut(hwnd uintptr, desktop, box image.Rectangle) {
	rect := gdi32.NewProc("CreateRectRgn")
	mask, _, _ := rect.Call(0, 0, uintptr(desktop.Dx()), uintptr(desktop.Dy()))
	box = box.Sub(desktop.Min)
	hole, _, _ := rect.Call(uintptr(box.Min.X), uintptr(box.Min.Y), uintptr(box.Max.X), uintptr(box.Max.Y))
	gdi32.NewProc("CombineRgn").Call(mask, mask, hole, 4) // RGN_DIFF
	gdi32.NewProc("DeleteObject").Call(hole)
	// On success the system takes ownership of mask.
	if ok, _, _ := user32.NewProc("SetWindowRgn").Call(hwnd, mask, 1); ok == 0 {
		gdi32.NewProc("DeleteObject").Call(mask)
	}
}

// Read only the chosen region, in screen pixels, without touching the clipboard.
func capturePixels(r image.Rectangle) ([]byte, error) {
	if int64(r.Dx())*int64(r.Dy()) > 40_000_000 {
		return nil, errors.New("Select a smaller screen area.")
	}
	screen, _, err := user32.NewProc("GetDC").Call(0)
	if screen == 0 {
		return nil, err
	}
	defer user32.NewProc("ReleaseDC").Call(0, screen)
	dc, _, err := gdi32.NewProc("CreateCompatibleDC").Call(screen)
	if dc == 0 {
		return nil, err
	}
	defer gdi32.NewProc("DeleteDC").Call(dc)

	// A top-down 32-bit BITMAPINFOHEADER. The screen DC uses BGRX.
	header := struct {
		size          uint32
		width, height int32
		planes, bits  uint16
		unused        [6]uint32
	}{40, int32(r.Dx()), -int32(r.Dy()), 1, 32, [6]uint32{}}
	var pixels *byte
	bmp, _, err := gdi32.NewProc("CreateDIBSection").Call(screen, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&pixels)), 0, 0)
	if bmp == 0 {
		return nil, err
	}
	defer gdi32.NewProc("DeleteObject").Call(bmp)
	old, _, err := gdi32.NewProc("SelectObject").Call(dc, bmp)
	if old == 0 {
		return nil, err
	}
	defer gdi32.NewProc("SelectObject").Call(dc, old)
	const copyScreen = 0x00CC0020 | 0x40000000 // SRCCOPY | CAPTUREBLT
	if ok, _, err := gdi32.NewProc("BitBlt").Call(dc, 0, 0, uintptr(r.Dx()), uintptr(r.Dy()), screen, uintptr(r.Min.X), uintptr(r.Min.Y), copyScreen); ok == 0 {
		return nil, err
	}
	gdi32.NewProc("GdiFlush").Call()
	buf := unsafe.Slice(pixels, r.Dx()*r.Dy()*4)
	for i := 0; i < len(buf); i += 4 {
		buf[i], buf[i+2], buf[i+3] = buf[i+2], buf[i], 255
	}
	var out bytes.Buffer
	err = png.Encode(&out, &image.RGBA{Pix: buf, Stride: r.Dx() * 4, Rect: r.Sub(r.Min)})
	return out.Bytes(), err
}
