package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/adrianliechti/wingman-desktop/pkg/activity"
	"github.com/adrianliechti/wingman-desktop/pkg/gateway"
	"github.com/adrianliechti/wingman-desktop/pkg/local"
	"github.com/adrianliechti/wingman-desktop/pkg/settings"
)

func newTestServer(t *testing.T) (*Server, *settings.Store) {
	t.Helper()

	store, err := settings.Open(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}

	hub := activity.New(10)
	locals := local.NewManager(nil)
	gw := gateway.New(hub, locals)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		gw.Close(ctx)
		locals.Close(ctx)
	})

	return New(Options{
		Settings: store,
		Gateway:  gw,
		Locals:   locals,
		Activity: hub,
		Models:   local.NewScanner(t.TempDir()),
		Apply:    gw.Apply,
	}), store
}

func call(t *testing.T, s *Server, method, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func TestSettingsHideAndKeepAPIKeys(t *testing.T) {
	s, store := newTestServer(t)

	code, body := call(t, s, "PUT", "/api/settings", `{
		"server": {"address": "127.0.0.1:0"},
		"engine": {"max_loaded": 1},
		"providers": [{"type": "openai", "token": "sk-secret-abcd", "models": ["gpt-6-luna"]}]
	}`)
	if code != 200 {
		t.Fatalf("save: %d %s", code, body)
	}
	if strings.Contains(body, "sk-secret") {
		t.Fatalf("key returned to the page: %s", body)
	}

	var view settingsView
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatal(err)
	}
	p := view.Providers[0]
	if p.ID == "" || p.TokenHint != "••••abcd" || p.Token != "" {
		t.Fatalf("provider view: %+v", p)
	}

	// Saving the view back, without a key, keeps the stored key.
	p.Models = append(p.Models, "gpt-6.2-sol")
	data, _ := json.Marshal(settingsView{Server: view.Server, Engine: view.Engine, Providers: []providerView{p}})
	if code, body := call(t, s, "PUT", "/api/settings", string(data)); code != 200 {
		t.Fatalf("resave: %d %s", code, body)
	}

	stored, _ := store.Get().Provider(p.ID)
	if stored.Token != "sk-secret-abcd" || len(stored.Models) != 2 {
		t.Fatalf("stored: %+v", stored)
	}

	if _, body := call(t, s, "GET", "/api/settings", ""); strings.Contains(body, "sk-secret") {
		t.Fatalf("GET returned the key: %s", body)
	}
}

func TestSettingsValidation(t *testing.T) {
	s, _ := newTestServer(t)

	for name, body := range map[string]string{
		"missing key":     `{"server":{"address":"127.0.0.1:0"},"providers":[{"type":"anthropic","models":["claude-opus-5-5"]}]}`,
		"duplicate model": `{"server":{"address":"127.0.0.1:0"},"providers":[{"type":"openai","token":"a","models":["m"]},{"type":"gemini","token":"b","models":["m"]}]}`,
		"bad address":     `{"server":{"address":"nope"},"providers":[]}`,
		"quoted key":      `{"server":{"address":"127.0.0.1:0"},"providers":[{"type":"openai","token":"a\"b","models":["m"]}]}`,
	} {
		if code, resp := call(t, s, "PUT", "/api/settings", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, code, resp)
		}
	}
}

func TestUnknownModelControl(t *testing.T) {
	s, _ := newTestServer(t)

	if code, _ := call(t, s, "POST", "/api/local/models/nope/load", ""); code != http.StatusNotFound {
		t.Fatalf("load unknown: %d", code)
	}
	if code, _ := call(t, s, "POST", "/api/local/pick", ""); code != http.StatusNotImplemented {
		t.Fatalf("pick without picker: %d", code)
	}
}

func TestChatAndSettingsWindowRouting(t *testing.T) {
	var chats, settingsViews []string
	s := New(Options{
		NewWindow: func(params map[string]string) error {
			chats = append(chats, params["view"])
			return nil
		},
		ShowWindow: func(params map[string]string) error {
			settingsViews = append(settingsViews, params["view"])
			return nil
		},
	})
	navigation, unsubscribe := s.subscribeNavigation()
	defer unsubscribe()
	for _, view := range []string{"chat", "general", "chat", "models", "activity"} {
		status, body := call(t, s, "POST", "/api/window", `{"view":"`+view+`"}`)
		if status != http.StatusNoContent {
			t.Fatalf("open %s: %d %s", view, status, body)
		}
		select {
		case got := <-navigation:
			if view == "chat" || got != view {
				t.Fatalf("opening %s navigated Settings to %s", view, got)
			}
		default:
			if view != "chat" {
				t.Fatalf("missing navigation to %s", view)
			}
		}
	}
	if strings.Join(chats, ",") != "chat,chat" || strings.Join(settingsViews, ",") != "general,models,activity" {
		t.Fatalf("new chats %v, shared Settings %v", chats, settingsViews)
	}
}
