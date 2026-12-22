package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/adrianliechti/wingman-companion/pkg/download"
	"github.com/adrianliechti/wingman-companion/pkg/settings"
)

func TestRemoveDownloadRejectsPathsAndForeignFolders(t *testing.T) {
	s, _ := newTestServer(t)
	s.opts.Downloads = download.New(s.opts.Models.Dir, nil)
	defer s.opts.Downloads.Close()
	s.opts.Trash = func(string) error {
		t.Fatal("unexpected trash operation")
		return nil
	}
	id := s.opts.Downloads.List()[0].ID
	if err := os.Mkdir(filepath.Join(s.opts.Models.Dir, id), 0700); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{
		"unknown/files":         http.StatusNotFound,
		"..%2F" + id + "/files": http.StatusNotFound,
		id + "/files":           http.StatusConflict,
		id:                      http.StatusConflict,
	} {
		code, body := call(t, s, "DELETE", "/api/local/downloads/"+path, "")
		if code != want {
			t.Errorf("%s: %d %s", path, code, body)
		}
	}
}

func TestRemoveDownloadRefreshesGatewayAndSettings(t *testing.T) {
	s, store := newTestServer(t)
	dir := s.opts.Models.Dir
	base := filepath.Join(dir, "model")
	assistant := base + "-assistant"
	for _, path := range []string{base, assistant} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := settings.Default()
	cfg.Server.Address = "127.0.0.1:0"
	cfg.Providers = []settings.Provider{
		{ID: "custom", Type: settings.TypeLocal, Local: &settings.Local{Model: "renamed", Path: base, Assistant: assistant}},
		{ID: "cloud", Type: settings.TypeOpenAI, Token: "unchanged", Models: []string{"gpt-6-luna"}},
	}
	saved, err := store.Save(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.opts.Apply(saved); err != nil {
		t.Fatal(err)
	}
	if err := s.removeDownload(t.Context(), base, func() error { return errors.New("trash unavailable") }); err == nil {
		t.Fatal("ignored failed trash operation")
	}
	if len(store.Get().Providers) != 2 || len(s.opts.Gateway.Status().Models) != 2 {
		t.Fatal("failed removal changed settings or gateway")
	}
	trash := t.TempDir()
	remove := func(path string) error {
		return s.removeDownload(t.Context(), path, func() error {
			return os.Rename(path, filepath.Join(trash, filepath.Base(path)))
		})
	}
	if err := remove(assistant); err != nil {
		t.Fatal(err)
	}
	if p, ok := store.Get().Provider("custom"); !ok || p.Local.Assistant != "" || p.Local.Model != "renamed" {
		t.Fatalf("after removing assistant: %+v", p)
	}
	if err := remove(base); err != nil {
		t.Fatal(err)
	}
	if got := s.opts.Gateway.Status().Models; len(got) != 1 || got[0].ID != "gpt-6-luna" {
		t.Fatalf("after removing model: %+v", got)
	}
	reopened, err := settings.Open(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Get().Providers; len(got) != 1 || got[0].ID != "cloud" || got[0].Token != "unchanged" {
		t.Fatal("unrelated settings changed or dangling model persisted")
	}
}
