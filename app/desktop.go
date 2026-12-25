package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"sync"

	shell "github.com/adrianliechti/go-shell"
	"github.com/adrianliechti/wingman-companion/pkg/app"
	"github.com/adrianliechti/wingman-companion/pkg/settings"
)

// Keep native capabilities behind the shell session, out of wingmand and
// the model gateway. The tray loads at launch, once the UI loop is running.
func desktopUI(a *app.App) http.Handler {
	q := &quickEntry{capture: captureRegion, chat: newChat}
	binding := &shortcutBinding{store: a.Settings, register: func(key string) (func() error, error) {
		h, err := shell.RegisterHotkey(key, func() {
			if err := q.show(); err != nil {
				log.Printf("Quick Entry: %v", err)
			}
		})
		if err != nil {
			return nil, err
		}
		return h.Unregister, nil
	}}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/quick-entry/shortcut", binding.handle)
	mux.HandleFunc("PUT /api/quick-entry/shortcut", binding.handle)
	mux.HandleFunc("POST /api/quick-entry/show", func(w http.ResponseWriter, r *http.Request) {
		respond(w, nil, q.show())
	})
	mux.HandleFunc("POST /api/quick-entry/hide", func(w http.ResponseWriter, r *http.Request) {
		respond(w, nil, q.hide())
	})
	mux.HandleFunc("POST /api/quick-entry/capture", q.handleCapture)
	mux.HandleFunc("POST /api/quick-entry/chat", q.handleChat)
	mux.HandleFunc("POST /api/quick-entry/chat/{id}", q.handleClaim)
	mux.Handle("/", a.UI)

	restore := sync.OnceFunc(binding.restore)
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		restore()
		mux.ServeHTTP(w, r)
	}))
}

func respond(w http.ResponseWriter, value any, err error) error {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		value = map[string]string{"error": err.Error()}
	} else if value == nil {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	return json.NewEncoder(w).Encode(value)
}

type shortcutBinding struct {
	mu         sync.Mutex
	store      *settings.Store
	register   func(string) (func() error, error)
	unregister func() error
	prefs      settings.Shortcut
	problem    error
}

// Never steal plain typing keys system-wide, even with hand-edited settings.
var shortcutPattern = regexp.MustCompile(`^(Ctrl\+(Alt\+)?(Win\+)?|Alt\+(Win\+)?|Win\+)(Shift\+)?([A-Z0-9]|Space|F([1-9]|1[0-9]|20))$`)

func (b *shortcutBinding) restore() {
	b.prefs, b.problem = b.store.QuickEntry()
	if b.problem == nil && b.prefs.Enabled {
		b.problem = b.apply(b.prefs, false)
	}
	if b.problem != nil {
		log.Printf("Quick Entry shortcut: %v", b.problem)
	}
}

func (b *shortcutBinding) handle(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if r.Method == http.MethodPut {
		var prefs settings.Shortcut
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&prefs); err != nil {
			respond(w, nil, errors.New("Invalid shortcut settings."))
			return
		}
		if err := b.apply(prefs, true); err != nil {
			respond(w, nil, err)
			return
		}
		b.problem = nil
	}
	result := struct {
		settings.Shortcut
		Error string `json:"error,omitempty"`
	}{Shortcut: b.prefs}
	if b.problem != nil {
		result.Error = b.problem.Error()
	}
	respond(w, result, nil)
}

// Acquire the new combination before giving the old one back. A conflict
// or a failed write leaves both the previous registration and file intact.
func (b *shortcutBinding) apply(next settings.Shortcut, save bool) error {
	if !shortcutPattern.MatchString(next.Shortcut) {
		return errors.New("Choose a modifier with a letter, number, function key or Space.")
	}
	if b.prefs == next && b.unregister != nil {
		return nil
	}
	var release func() error
	if next.Enabled {
		var err error
		release, err = b.register(next.Shortcut)
		if err != nil {
			return errors.New("This shortcut is unavailable. Choose a different combination.")
		}
	}
	if save {
		if err := b.store.SaveQuickEntry(next); err != nil {
			if release != nil {
				release()
			}
			return errors.New("Could not save the Quick Entry shortcut.")
		}
	}
	if b.unregister != nil {
		if err := b.unregister(); err != nil {
			log.Printf("Releasing Quick Entry shortcut: %v", err)
		}
	}
	b.prefs, b.unregister = next, release
	return nil
}
