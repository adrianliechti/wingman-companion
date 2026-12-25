package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/adrianliechti/wingman-companion/pkg/app"
	"github.com/adrianliechti/wingman-companion/pkg/server"
	"github.com/adrianliechti/wingman-companion/pkg/settings"
)

func testSettings(t *testing.T) *settings.Store {
	t.Helper()
	store, err := settings.Open(filepath.Join(t.TempDir(), "desktop.json"))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestShortcutReplacement(t *testing.T) {
	store := testSettings(t)
	var events []string
	b := shortcutBinding{store: store, register: func(key string) (func() error, error) {
		events = append(events, "+"+key)
		if key == "Ctrl+X" {
			return nil, errors.New("in use")
		}
		return func() error {
			events = append(events, "-"+key)
			return nil
		}, nil
	}}
	b.restore()
	if b.prefs.Enabled || b.problem != nil || len(events) > 0 {
		t.Fatal("first launch must leave all keys available")
	}
	first := settings.Shortcut{Enabled: true, Shortcut: "Alt+Space"}
	second := settings.Shortcut{Enabled: true, Shortcut: "Ctrl+Alt+Shift+K"}
	for _, next := range []settings.Shortcut{first, first, second} {
		if err := b.apply(next, true); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"Ctrl+X", "Space", "Q", "Shift+A", "Alt+Alt+X", "Win+Shift", "Ctrl+F21"} {
		if b.apply(settings.Shortcut{Enabled: true, Shortcut: key}, true) == nil {
			t.Errorf("accepted %s", key)
		}
	}
	if !slices.Equal(events, []string{"+Alt+Space", "+Ctrl+Alt+Shift+K", "-Alt+Space", "+Ctrl+X"}) {
		t.Fatalf("registration sequence: %v", events)
	}

	// Provider updates must not reset a shortcut, or vice versa.
	if _, err := store.Save(settings.Default()); err != nil {
		t.Fatal(err)
	}
	if saved, err := store.QuickEntry(); err != nil || saved != second || b.prefs != second {
		t.Fatalf("lost working shortcut: saved=%+v active=%+v err=%v", saved, b.prefs, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(filepath.Dir(store.Path()), "quick-entry.json"))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("shortcut file permissions: %v %v", info, err)
		}
	}
	second.Enabled = false
	if err := b.apply(second, true); err != nil || b.unregister != nil || events[len(events)-1] != "-Ctrl+Alt+Shift+K" {
		t.Fatalf("disable: %v %v", events, err)
	}
	if saved, err := store.QuickEntry(); err != nil || saved != second {
		t.Fatalf("disabled preference: %+v %v", saved, err)
	}
}

func TestShortcutRestoreAndRollback(t *testing.T) {
	store := testSettings(t)
	first := settings.Shortcut{Enabled: true, Shortcut: "Win+Shift+F8"}
	if err := store.SaveQuickEntry(first); err != nil {
		t.Fatal(err)
	}
	var released []string
	b := shortcutBinding{store: store, register: func(s string) (func() error, error) {
		return func() error { released = append(released, s); return nil }, nil
	}}
	b.restore()
	if b.prefs != first || b.problem != nil || b.unregister == nil {
		t.Fatalf("startup failed: %+v %v", b.prefs, b.problem)
	}
	// A directory at the target makes the atomic rename fail.
	path := filepath.Join(filepath.Dir(store.Path()), "quick-entry.json")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := b.apply(settings.Shortcut{Enabled: true, Shortcut: "Alt+Space"}, true); err == nil {
		t.Fatal("failed save should be reported")
	}
	if !slices.Equal(released, []string{"Alt+Space"}) || b.prefs != first {
		t.Fatalf("active %+v, released %v", b.prefs, released)
	}
}

func TestPrivateDesktopRoutes(t *testing.T) {
	store := testSettings(t)
	ui := server.New(server.Options{Settings: store})
	desktop := desktopUI(&app.App{Settings: store, UI: ui})
	for _, tc := range []struct {
		handler              http.Handler
		method, path, origin string
		want                 int
	}{
		{ui, "GET", "shortcut", "", 404},
		{ui, "POST", "capture", "", 404},
		{desktop, "GET", "shortcut", "", 200},
		{desktop, "PUT", "shortcut", "", 400},
		{desktop, "POST", "capture", "", 400}, // no visible prompt
		{desktop, "POST", "capture", "https://other.example", 403},
		{desktop, "POST", "chat", "https://other.example", 403},
	} {
		r := httptest.NewRequest(tc.method, "/api/quick-entry/"+tc.path, strings.NewReader("{}"))
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		tc.handler.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %s from %s: got %d, want %d", tc.method, tc.path, tc.origin, w.Code, tc.want)
		}
	}
}
