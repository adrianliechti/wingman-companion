package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/png"
	"math"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	shell "github.com/adrianliechti/go-shell"
	"github.com/adrianliechti/wingman-companion/pkg/gateway"
)

const (
	promptWidth  = 640
	promptHeight = 192
	maxCapture   = 20 << 20
	pngPrefix    = "data:image/png;base64,"
)

type promptWindow interface {
	Show() error
	Hide() error
	Visible() bool
	SetBounds(shell.Rect) error
}

type quickEntry struct {
	mu      sync.Mutex
	window  promptWindow
	dismiss *time.Timer
	busy    bool
	pending *delivery
	capture func(context.Context) ([]byte, error)
	chat    func(map[string]string) error
}

func (q *quickEntry) show() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.busy {
		return nil
	}
	q.cancelDismiss()
	if q.window == nil {
		window, err := shell.NewWindow(shell.WindowOptions{
			Title: "Quick Entry", Params: map[string]string{"view": "quick"},
			Auxiliary: true, Hidden: true, AlwaysOnTop: true, SkipTaskbar: true, HideOnClose: true,
			Width: promptWidth, Height: promptHeight, MinWidth: 460, MinHeight: 180,
			OnFocusChange: q.focusChanged,
		})
		if err != nil {
			return err
		}
		configurePrompt(window.Handle())
		q.window = window
	}
	if !q.window.Visible() {
		if p, err := shell.CursorPosition(); err == nil {
			if display, err := shell.DisplayAt(p); err == nil {
				q.window.SetBounds(promptBounds(display))
			}
		}
	}
	return q.window.Show()
}

// Window activation and the region picker can generate a quick loss and
// regain of focus. Only dismiss if focus actually stays elsewhere.
func (q *quickEntry) focusChanged(focused bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cancelDismiss()
	if focused || q.busy || q.window == nil || !q.window.Visible() {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(150*time.Millisecond, func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.dismiss == timer {
			q.dismiss = nil
			q.window.Hide()
		}
	})
	q.dismiss = timer
}

func (q *quickEntry) cancelDismiss() {
	if q.dismiss != nil {
		q.dismiss.Stop()
		q.dismiss = nil
	}
}

// Bounds use points on macOS and physical pixels on Windows.
func promptBounds(display shell.Display) shell.Rect {
	work := display.WorkArea
	scale := 1.0
	if runtime.GOOS == "windows" && display.Scale > 0 {
		scale = display.Scale
	}
	w := min(work.Width, int(math.Round(promptWidth*scale)))
	h := min(work.Height, int(math.Round(promptHeight*scale)))
	return shell.Rect{X: work.X + (work.Width-w)/2, Y: work.Y + (work.Height-h)/3, Width: w, Height: h}
}

func (q *quickEntry) hide() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cancelDismiss()
	if q.window == nil || q.busy || !q.window.Visible() {
		return nil
	}
	return q.window.Hide()
}

// Keep focus changes and repeated shortcut presses from putting Wingman
// back over the selection or opening two chats for one submission.
func (q *quickEntry) begin(d *delivery) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.busy || q.window == nil || !q.window.Visible() {
		return errors.New("Open Quick Entry and try again.")
	}
	q.cancelDismiss()
	if err := q.window.Hide(); err != nil {
		return err
	}
	q.busy = true
	q.pending = d
	return nil
}

func (q *quickEntry) finish(restore bool) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.busy = false
	q.pending = nil
	if restore {
		return q.window.Show()
	}
	return nil
}

func (q *quickEntry) handleCapture(w http.ResponseWriter, r *http.Request) {
	if err := q.begin(nil); err != nil {
		respond(w, nil, err)
		return
	}
	data, err := q.capture(r.Context())
	if showErr := q.finish(true); err == nil {
		err = showErr
	}
	if err != nil || data == nil {
		respond(w, nil, err) // Escape cancels without changing the draft.
		return
	}
	if err := checkScreenshot(data); err != nil {
		respond(w, nil, err)
		return
	}
	respond(w, pngPrefix+base64.StdEncoding.EncodeToString(data), nil)
}

// Inspect the dimensions and PNG end marker without allocating a full pixel
// buffer. The web view decodes the image before replacing the current preview.
func checkScreenshot(data []byte) error {
	if len(data) > maxCapture {
		return errors.New("Select a smaller area. Screenshots can be up to 20 MB.")
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || !bytes.HasSuffix(data, []byte("\x00\x00\x00\x00IEND\xae\x42\x60\x82")) {
		return errors.New("Could not read the screenshot. Select the area again.")
	}
	if config.Width > 32768 || config.Height > 32768 || config.Width > (64<<20)/config.Height {
		return errors.New("The screenshot is too large. Select a smaller area.")
	}
	return nil
}

type entry struct {
	Model gateway.Model `json:"model"`
	Text  string        `json:"text"`
	Image string        `json:"image,omitempty"`
}

// Only the new Chat gets this random, single-use ticket. Neither the text
// nor the screenshot belongs in a URL, a settings file or browser storage.
type delivery struct {
	id      string
	entry   entry
	claimed chan error
}

func (q *quickEntry) handleChat(w http.ResponseWriter, r *http.Request) {
	d := &delivery{id: rand.Text(), claimed: make(chan error, 1)}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 28<<20)).Decode(&d.entry); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			respond(w, nil, errors.New("This message is too large. Shorten the prompt or select a smaller area."))
			return
		}
		respond(w, nil, errors.New("Could not read the Quick Entry message."))
		return
	}
	e := d.entry
	if e.Model.Type != "completer" || e.Model.ID == "" || strings.TrimSpace(e.Text) == "" && e.Image == "" {
		respond(w, nil, errors.New("Choose a chat model and enter a message."))
		return
	}
	if e.Image != "" {
		if !e.Model.Vision && e.Model.Kind != "remote" {
			respond(w, nil, errors.New("Choose a model that accepts images."))
			return
		}
		encoded, ok := strings.CutPrefix(e.Image, pngPrefix)
		if !ok || len(encoded) > base64.StdEncoding.EncodedLen(maxCapture) {
			respond(w, nil, errors.New("Replace the screenshot with a valid selection up to 20 MB."))
			return
		}
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			respond(w, nil, errors.New("Could not read the screenshot. Select the area again."))
			return
		}
		if err := checkScreenshot(data); err != nil {
			respond(w, nil, err)
			return
		}
	}
	if err := q.begin(d); err != nil {
		respond(w, nil, err)
		return
	}
	err := q.chat(map[string]string{"view": "chat", "entry": d.id})
	if err == nil {
		select {
		case err = <-d.claimed:
		case <-time.After(30 * time.Second):
			err = errors.New("Chat did not load. Try again.")
		case <-r.Context().Done():
			err = r.Context().Err()
		}
	}
	q.finish(err != nil)
	respond(w, nil, err)
}

func (q *quickEntry) handleClaim(w http.ResponseWriter, r *http.Request) {
	q.mu.Lock()
	d := q.pending
	if d == nil || d.id != r.PathValue("id") {
		q.mu.Unlock()
		respond(w, nil, errors.New("This Quick Entry message has expired."))
		return
	}
	q.pending = nil
	q.mu.Unlock()
	d.claimed <- respond(w, d.entry, nil)
}
