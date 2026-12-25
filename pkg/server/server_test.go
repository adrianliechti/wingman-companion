package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/adrianliechti/wingman-companion/pkg/activity"
	"github.com/adrianliechti/wingman-companion/pkg/catalog"
	"github.com/adrianliechti/wingman-companion/pkg/gateway"
	"github.com/adrianliechti/wingman-companion/pkg/local"
	"github.com/adrianliechti/wingman-companion/pkg/settings"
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

func TestAdviceInputs(t *testing.T) {
	s, store := newTestServer(t)
	for _, percent := range []int{50, 90} {
		st := store.Get()
		st.Engine.MaxMemory = percent
		if _, err := store.Save(st); err != nil {
			t.Fatal(err)
		}
		var info struct {
			Memory local.Memory
			GPU    *local.GPU
		}
		code, body := call(t, s, "GET", "/api/info", "")
		if code != 200 || json.Unmarshal([]byte(body), &info) != nil || info.Memory != local.SystemMemory(percent) {
			t.Fatalf("memory at %d%%: %s", percent, body)
		}
		if gpu := local.SystemGPU(); (gpu == nil) != (info.GPU == nil) || gpu != nil && *gpu != *info.GPU {
			t.Fatalf("GPU capabilities: %s", body)
		}
	}
	var list struct {
		Free *int64 `json:"free_bytes"`
	}
	code, body := call(t, s, "GET", "/api/local/discovered", "")
	if code != 200 || json.Unmarshal([]byte(body), &list) != nil || list.Free == nil || *list.Free < -1 {
		t.Fatalf("models volume: %s", body)
	}
}

func mockOpenAI(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer empty":
			w.Write([]byte(`{"data":[{"id":"chat-latest"}]}`))
		case "Bearer invalid":
			http.Error(w, "bad key", http.StatusUnauthorized)
		default:
			w.Write([]byte(`{"data":[{"id":"gpt-6-luna"},{"id":"gpt-realtime-2.1"},{"id":"gpt-6-luna-2026-12-01"},{"id":"chat-latest"}]}`))
		}
	}))
	old := catalog.OpenAIURL
	catalog.OpenAIURL = srv.URL
	t.Cleanup(func() { catalog.OpenAIURL = old; srv.Close() })
}

func TestSettingsHideAndKeepAPIKeys(t *testing.T) {
	mockOpenAI(t)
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
	if p.ID == "" || p.TokenHint != "••••abcd" || p.Token != "" || !slices.Equal(p.Models, []string{"gpt-6-luna", "gpt-realtime-2.1"}) {
		t.Fatalf("provider view: %+v", p)
	}

	// Saving the view back, without a key, keeps the stored key.
	p.Models = append(p.Models, "gpt-6.2-sol")
	data, _ := json.Marshal(settingsView{Server: view.Server, Engine: view.Engine, Providers: []providerView{p}})
	if code, body := call(t, s, "PUT", "/api/settings", string(data)); code != 200 {
		t.Fatalf("resave: %d %s", code, body)
	}

	stored, _ := store.Get().Provider(p.ID)
	if stored.Token != "sk-secret-abcd" || !slices.Equal(stored.Models, []string{"gpt-6-luna", "gpt-realtime-2.1"}) {
		t.Fatalf("stored: %+v", stored)
	}

	if _, body := call(t, s, "GET", "/api/settings", ""); strings.Contains(body, "sk-secret") {
		t.Fatalf("GET returned the key: %s", body)
	}
}

func TestSettingsValidation(t *testing.T) {
	mockOpenAI(t)
	s, _ := newTestServer(t)

	for name, body := range map[string]string{
		"missing key":     `{"server":{"address":"127.0.0.1:0"},"providers":[{"type":"anthropic","models":["claude-opus-5-5"]}]}`,
		"duplicate model": `{"server":{"address":"127.0.0.1:0"},"providers":[{"type":"openai","token":"a","models":["m"]},{"type":"openai","token":"b","models":["m"]}]}`,
		"bad address":     `{"server":{"address":"nope"},"providers":[]}`,
		"missing port":    `{"server":{"address":"127.0.0.1:"}}`,
		"named port":      `{"server":{"address":"localhost:http"}}`,
		"port too large":  `{"server":{"address":"0.0.0.0:65536"}}`,
		"quoted key":      `{"server":{"address":"127.0.0.1:0"},"providers":[{"type":"openai","token":"a\"b","models":["m"]}]}`,
	} {
		if code, resp := call(t, s, "PUT", "/api/settings", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, code, resp)
		}
	}
}

func TestSettingsCannotEnableSharingOrRequireGatewayKey(t *testing.T) {
	s, store := newTestServer(t)
	code, body := call(t, s, "PUT", "/api/settings", `{"server":{"address":"0.0.0.0:0","token":"old-key"}}`)
	if code != http.StatusOK || strings.Contains(body, "token") || strings.Contains(body, "old-key") {
		t.Fatalf("save: %d %s", code, body)
	}
	if got := store.Get().Server.Address; got != "127.0.0.1:0" {
		t.Fatalf("saved address = %q", got)
	}
	status := s.opts.Gateway.Status()
	if !status.Listening || !strings.HasPrefix(status.Address, "127.0.0.1:") {
		t.Fatalf("status = %+v", status)
	}
	resp, err := http.Get(status.URL + "/models")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("local request without a key: %s", resp.Status)
	}
}

func TestUnknownModelControl(t *testing.T) {
	s, _ := newTestServer(t)

	if code, _ := call(t, s, "POST", "/api/local/models/nope/load", ""); code != http.StatusNotFound {
		t.Fatalf("load unknown: %d", code)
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
	for _, view := range []string{"chat", "general", "chat", "models", "desktop", "activity"} {
		status, body := call(t, s, "POST", "/api/window", `{"view":"`+view+`"}`)
		if status != http.StatusNoContent {
			t.Fatalf("open %s: %d %s", view, status, body)
		}
		select {
		case got := <-navigation:
			if view == "activity" {
				view = "general"
			}
			if view == "chat" || got != view {
				t.Fatalf("opening %s navigated Settings to %s", view, got)
			}
		default:
			if view != "chat" {
				t.Fatalf("missing navigation to %s", view)
			}
		}
	}
	if strings.Join(chats, ",") != "chat,chat" || strings.Join(settingsViews, ",") != "general,models,desktop,general" {
		t.Fatalf("new chats %v, shared Settings %v", chats, settingsViews)
	}
}

func TestRefreshReplacesOldSelectionAndPreservesWorkingKeyOnFailure(t *testing.T) {
	mockOpenAI(t)
	server, store := newTestServer(t)
	initial := settings.Default()
	initial.Server.Address = "127.0.0.1:0"
	initial.Providers = []settings.Provider{{ID: "account", Type: settings.TypeOpenAI, Token: "original", Models: []string{"gpt-4o", "chat-latest", "gpt-4o-2026-02-12"}}}
	if _, err := store.Save(initial); err != nil {
		t.Fatal(err)
	}
	if got := store.Get().Providers[0].Models; !slices.Equal(got, []string{"gpt-4o"}) {
		t.Fatalf("legacy cache: %v", got)
	}
	for _, tc := range []struct {
		key    string
		status int
	}{
		{"invalid", http.StatusBadGateway},
		{"empty", http.StatusUnprocessableEntity},
		{"", http.StatusOK},
	} {
		v := view(store.Get())
		v.Providers[0].Token = tc.key
		v.Providers[0].RefreshModels = true
		body, _ := json.Marshal(v)
		if code, msg := call(t, server, "PUT", "/api/settings", string(body)); code != tc.status {
			t.Fatalf("status %d %s", code, msg)
		}
		got := store.Get().Providers[0]
		want := []string{"gpt-4o"}
		if tc.status == 200 {
			want = []string{"gpt-6-luna", "gpt-realtime-2.1"}
		}
		if got.Token != "original" || !slices.Equal(got.Models, want) {
			t.Fatalf("unexpected provider: %+v", got)
		}
	}
}

func TestCatalogRefreshPreservesCacheAndSkipsEdits(t *testing.T) {
	mockOpenAI(t)
	s, store := newTestServer(t)
	initial := settings.Default()
	initial.Server.Address = "127.0.0.1:0"
	initial.Providers = []settings.Provider{
		{ID: "invalid", Type: settings.TypeOpenAI, Token: "invalid", Models: []string{"gpt-4o"}},
		{ID: "empty", Type: settings.TypeOpenAI, Token: "empty", Models: []string{"gpt-4o-mini"}},
		{ID: "off", Type: settings.TypeOpenAI, Token: "original", Disabled: true},
		{ID: "active", Type: settings.TypeOpenAI, Token: "original", Models: []string{"gpt-6-luna"}},
	}
	if _, err := store.Save(initial); err != nil {
		t.Fatal(err)
	}
	s.RefreshCatalogs(t.Context())
	got := store.Get()
	for i := range 3 {
		if !slices.Equal(got.Providers[i].Models, initial.Providers[i].Models) {
			t.Errorf("unexpected change to %s", got.Providers[i].ID)
		}
	}
	if !slices.Equal(got.Providers[3].Models, []string{"gpt-6-luna", "gpt-realtime-2.1"}) {
		t.Fatal("other providers blocked a successful refresh")
	}
	// Simulate stale results arriving after another refresh, key change,
	// or disabling the provider. None may replace the current list.
	for _, previous := range []settings.Provider{
		initial.Providers[3],
		{ID: "active", Type: settings.TypeOpenAI, Token: "old", Models: got.Providers[3].Models},
		{ID: "off", Type: settings.TypeOpenAI, Token: "original"},
	} {
		s.updateModels(t.Context(), previous, []string{"stale"})
	}
	after := store.Get()
	for i, p := range got.Providers {
		if !slices.Equal(after.Providers[i].Models, p.Models) {
			t.Errorf("stale result applied to %s", p.ID)
		}
	}
}

func TestReenableRefreshesOrKeepsSavedModels(t *testing.T) {
	mockOpenAI(t)
	for _, token := range []string{"original", "invalid", "empty"} {
		t.Run(token, func(t *testing.T) {
			s, store := newTestServer(t)
			initial := settings.Default()
			initial.Server.Address = "127.0.0.1:0"
			initial.Providers = []settings.Provider{{ID: "off", Type: settings.TypeOpenAI, Token: token, Disabled: true, Models: []string{"gpt-4o"}}}
			if _, err := store.Save(initial); err != nil {
				t.Fatal(err)
			}
			v := view(store.Get())
			v.Providers[0].Disabled = false
			v.Providers[0].Models = []string{"client-supplied"}
			body, _ := json.Marshal(v)
			if code, msg := call(t, s, "PUT", "/api/settings", string(body)); code != http.StatusOK {
				t.Fatalf("enable: %d %s", code, msg)
			}
			want := []string{"gpt-4o"}
			if token == "original" {
				want = []string{"gpt-6-luna", "gpt-realtime-2.1"}
			}
			if p := store.Get().Providers[0]; p.Disabled || !slices.Equal(p.Models, want) {
				t.Fatalf("unexpected provider after enabling: %+v", p)
			}
		})
	}
}
