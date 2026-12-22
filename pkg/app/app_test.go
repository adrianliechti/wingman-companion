package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/adrianliechti/wingman-companion/pkg/catalog"
	"github.com/adrianliechti/wingman-companion/pkg/settings"
)

func TestRepointedModelLinkReplacesEngine(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "linked")
	// Keep all file metadata identical so only the link target changes.
	point := func() {
		t.Helper()
		target := t.TempDir()
		config := filepath.Join(target, "config.json")
		if err := os.WriteFile(config, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		stamp := time.Unix(1700000000, 0)
		if err := os.Chtimes(config, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	point()
	path := filepath.Join(t.TempDir(), "desktop.json")
	store, err := settings.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s := settings.Default()
	s.Server.Address = "127.0.0.1:0"
	s.Providers = []settings.Provider{{
		ID: "custom", Type: settings.TypeLocal, Local: &settings.Local{Model: "renamed", Path: link},
	}}
	if _, err := store.Save(s); err != nil {
		t.Fatal(err)
	}
	a, err := Start(Options{SettingsPath: path, ModelsDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	first, ok := a.Locals.Model("renamed")
	if !ok {
		t.Fatal("missing configured model")
	}
	a.rescan()
	if same, _ := a.Locals.Model("renamed"); same != first {
		t.Fatal("unchanged link replaced the engine")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	point()
	a.rescan()
	if next, ok := a.Locals.Model("renamed"); !ok || next == first {
		t.Fatal("changing the link target should replace the engine and keep the model ID")
	}
}

// An upgraded installation can have just the four previously selected chat
// models. Serve those immediately, then publish the complete catalog in place.
func TestStartupRefreshesSavedModels(t *testing.T) {
	requested := make(chan struct{}, 1)
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer original-key" {
			t.Error("unexpected provider lookup")
			http.Error(w, "unexpected key", http.StatusUnauthorized)
			return
		}
		requested <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Write([]byte(`{"data":[
			{"id":"gpt-6.3-astra"},{"id":"gpt-6.2-sol"},{"id":"gpt-6.1-terra"},{"id":"gpt-6-luna"},
			{"id":"gpt-realtime-2.1"},{"id":"gpt-realtime-whisper"},{"id":"gpt-transcribe"},
			{"id":"gpt-image-2.6-sunburst"},{"id":"gpt-realtime-latest"},{"id":"gpt-realtime-2026-01-01"}
		]}`))
	}))
	defer upstream.Close()
	old := catalog.OpenAIURL
	catalog.OpenAIURL = upstream.URL
	defer func() { catalog.OpenAIURL = old }()

	path := filepath.Join(t.TempDir(), "desktop.json")
	store, err := settings.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cached := []string{"gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.1-terra", "gpt-6-luna"}
	s := settings.Default()
	s.Server.Address = "127.0.0.1:0"
	s.Providers = []settings.Provider{
		{ID: "active", Type: settings.TypeOpenAI, Token: "original-key", Models: cached},
		{ID: "off", Type: settings.TypeOpenAI, Token: "disabled-key", Disabled: true},
	}
	if _, err := store.Save(s); err != nil {
		t.Fatal(err)
	}

	a, err := Start(Options{SettingsPath: path, ModelsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	select {
	case <-requested:
	case <-time.After(5 * time.Second):
		t.Fatal("startup did not request a catalog")
	}
	changed := a.Gateway.Changed()
	url := a.Gateway.Status().URL + "/models"
	checkGateway := func(want []string) {
		t.Helper()
		resp, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var list struct{ Data []struct{ ID string } }
		if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range list.Data {
			got = append(got, m.ID)
		}
		slices.Sort(got)
		if !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Fatalf("served models = %v, want %v", got, want)
		}
	}
	checkGateway(cached)
	close(release)
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("missing status change after catalog refresh")
	}
	want := append(cached, "gpt-realtime-2.1", "gpt-realtime-whisper", "gpt-transcribe", "gpt-image-2.6-sunburst")
	checkGateway(want)
	rec := httptest.NewRecorder()
	a.UI.ServeHTTP(rec, httptest.NewRequest("GET", "/api/settings", nil))
	if !strings.Contains(rec.Body.String(), "gpt-realtime-2.1") || strings.Contains(rec.Body.String(), "original-key") {
		t.Fatal("UI did not receive the updated, redacted settings")
	}
	reloaded, err := settings.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Get().Providers[0].Models; !slices.Equal(got, want) {
		t.Fatalf("saved models = %v", got)
	}
}
