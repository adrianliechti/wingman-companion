package main

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	shell "github.com/adrianliechti/go-shell"
)

type testWindow struct {
	visible bool
	shows   int
}

func (w *testWindow) Visible() bool              { return w.visible }
func (w *testWindow) SetBounds(shell.Rect) error { return nil }
func (w *testWindow) Hide() error                { w.visible = false; return nil }
func (w *testWindow) Show() error                { w.visible = true; w.shows++; return nil }

func TestQuickEntryPlacement(t *testing.T) {
	display := shell.Display{WorkArea: shell.Rect{X: -1600, Y: -160, Width: 1600, Height: 930}, Scale: 1.5}
	want := shell.Rect{X: -1120, Y: 86, Width: 640, Height: 192}
	if runtime.GOOS == "windows" {
		want = shell.Rect{X: -1280, Y: 54, Width: 960, Height: 288}
	}
	if got := promptBounds(display); got != want {
		t.Fatalf("placement %+v, want %+v", got, want)
	}
	small := shell.Display{WorkArea: shell.Rect{X: 10, Y: 25, Width: 520, Height: 185}}
	if got := promptBounds(small); got != small.WorkArea {
		t.Fatalf("small display: %+v", got)
	}
}

func TestPromptFocus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		win := &testWindow{visible: true}
		q := &quickEntry{window: win}
		q.focusChanged(false)
		time.Sleep(30 * time.Millisecond)
		q.focusChanged(true)
		time.Sleep(time.Second)
		synctest.Wait()
		if !win.visible {
			t.Fatal("transient loss of focus hid the prompt")
		}
		q.focusChanged(false)
		time.Sleep(time.Second)
		synctest.Wait()
		if win.visible {
			t.Fatal("clicking away did not dismiss the prompt")
		}
	})
}

const testPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

func TestRegionSelection(t *testing.T) {
	pixels, err := base64.StdEncoding.DecodeString(testPNG)
	if err != nil {
		t.Fatal(err)
	}
	// Change just the IHDR and checksum to test the pixel limit without
	// allocating a full desktop image.
	huge := append([]byte(nil), pixels...)
	binary.BigEndian.PutUint32(huge[16:20], 8192)
	binary.BigEndian.PutUint32(huge[20:24], 8193)
	binary.BigEndian.PutUint32(huge[29:33], crc32.ChecksumIEEE(huge[12:29]))
	for _, tc := range []struct {
		name string
		data []byte
		err  error
		want int
	}{
		{"selection", pixels, nil, 200},
		{"invalid", []byte("not a png"), nil, 400},
		{"empty", []byte{}, nil, 400},
		{"truncated", pixels[:len(pixels)-12], nil, 400},
		{"too many pixels", huge, nil, 400},
		{"cancel", nil, nil, 204},
		{"denied", nil, errors.New("permission denied"), 400},
		{"oversize", make([]byte, maxCapture+1), nil, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			win := &testWindow{visible: true}
			q := &quickEntry{window: win}
			q.capture = func(context.Context) ([]byte, error) {
				if win.visible {
					t.Fatal("prompt would be in the screenshot")
				}
				if err := q.show(); err != nil || win.visible {
					t.Fatal("shortcut interrupted the picker")
				}
				if err := q.begin(nil); err == nil {
					t.Fatal("second selection accepted")
				}
				return tc.data, tc.err
			}
			w := httptest.NewRecorder()
			q.handleCapture(w, httptest.NewRequest("POST", "/", nil))
			if w.Code != tc.want || !win.visible || win.shows != 1 || q.busy {
				t.Fatalf("response %d, prompt %+v", w.Code, win)
			}
			if w.Code == 200 && (w.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(w.Body.String()) != `"`+pngPrefix+testPNG+`"`) {
				t.Fatalf("bad screenshot response: %s", w.Body.String())
			}
		})
	}
}

const testEntry = `{"model":{"type":"completer","id":"v","kind":"local","vision":true},"text":"private message","image":"` + pngPrefix + testPNG + `"}`

func claim(t *testing.T, q *quickEntry, id string, want int) entry {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.SetPathValue("id", id)
	w := httptest.NewRecorder()
	q.handleClaim(w, r)
	if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("claim: %d %s", w.Code, w.Body.String())
	}
	var got entry
	if want == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
	}
	return got
}

func TestQuickEntryDelivery(t *testing.T) {
	win := &testWindow{visible: true}
	q := &quickEntry{window: win}
	q.chat = func(params map[string]string) error {
		id := params["entry"]
		if len(params) != 2 || params["view"] != "chat" || id == "" || strings.Contains(id, "private") || win.visible {
			t.Fatalf("chat parameters %v, prompt %+v", params, win)
		}
		claim(t, q, "wrong", 400)
		got := claim(t, q, id, 200)
		if got.Text != "private message" || got.Image != pngPrefix+testPNG || got.Model.ID != "v" {
			t.Fatal("incomplete delivery")
		}
		claim(t, q, id, 400)
		return nil
	}
	w := httptest.NewRecorder()
	q.handleChat(w, httptest.NewRequest("POST", "/", strings.NewReader(testEntry)))
	if w.Code != 204 || win.visible || q.pending != nil || q.busy {
		t.Fatalf("submission: %d %+v", w.Code, win)
	}
}

func TestFailedDeliveryRestoresPrompt(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		win := &testWindow{visible: true}
		ctx, cancel := context.WithCancel(t.Context())
		var id string
		q := &quickEntry{window: win, chat: func(params map[string]string) error {
			id = params["entry"]
			if cancelled {
				cancel()
				return nil
			}
			return errors.New("cannot create Chat")
		}}
		w := httptest.NewRecorder()
		q.handleChat(w, httptest.NewRequestWithContext(ctx, "POST", "/", strings.NewReader(testEntry)))
		cancel()
		if w.Code != 400 || !win.visible || q.busy || id == "" {
			t.Fatalf("failed chat: %d %+v", w.Code, win)
		}
		claim(t, q, id, 400)
	}
}

func TestInvalidDeliveryNeverStartsChat(t *testing.T) {
	for _, body := range []string{
		"{}",
		`{"model":{"type":"completer","id":"x"},"text":" "}`,
		strings.Replace(testEntry, "completer", "renderer", 1),
		strings.Replace(testEntry, "true", "false", 1),
		strings.Replace(testEntry, testPNG, "cG5n", 1),
		strings.Replace(testEntry, testPNG, testPNG[:64]+"!!!!", 1),
		strings.Replace(testEntry, testPNG, testPNG[:64], 1),
		strings.Replace(testEntry, testPNG, "", 1),
		strings.Replace(testEntry, "data:image/png;base64,", "https://example.com/", 1),
	} {
		win := &testWindow{visible: true}
		q := &quickEntry{window: win}
		w := httptest.NewRecorder()
		q.handleChat(w, httptest.NewRequest("POST", "/", strings.NewReader(body)))
		if w.Code != 400 || !win.visible || win.shows != 0 {
			t.Fatalf("invalid message accepted: %s", body)
		}
	}
}
