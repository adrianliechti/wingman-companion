package download

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKnownSnapshots(t *testing.T) {
	m := New(t.TempDir(), nil)
	known := map[string]bool{}
	for _, s := range m.snapshots {
		if known[s.id()] || len(s.revision) != 40 || s.size < 1e9 {
			t.Fatalf("invalid snapshot %s", s.id())
		}
		known[s.id()] = true
		files := map[string]bool{}
		for _, f := range s.files {
			if !filepath.IsLocal(f.name) || files[f.name] {
				t.Fatalf("%s: invalid path %s", s.id(), f.name)
			}
			files[f.name] = true
		}
		switch {
		case strings.Contains(s.repo, "Qwen-Image"):
			if !files["transformer/config.json"] || !files["model_index.json"] {
				t.Errorf("missing Diffusers tree in %s", s.id())
			}
		case s.id() == "Qwen4-35B-A3B":
			if !files["tokenizer.json"] || !files["chat_template.jinja"] {
				t.Error("Qwen4 compatibility tokenizer not flattened")
			}
		}
	}
	if len(known) != 9 {
		t.Fatalf("known snapshots: %v", known)
	}
	if !errors.Is(m.Start("../other"), ErrUnknown) {
		t.Error("accepted a path")
	}
	if err := m.Start("Muse-Glimmer-1.5-30B-INT4-assistant"); err == nil {
		t.Error("assistant without a model")
	}
}

func smallSnapshot(t *testing.T) snapshot {
	t.Helper()
	body := fmt.Sprintf("Qwen/Qwen-Image-test revision\n2 model_index.json %x\n6 vae/weights %x\n", sha256.Sum256([]byte("{}")), sha256.Sum256([]byte("abcdef")))
	s, err := parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func waitFor(t *testing.T, m *Manager, state string, size int64) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if got := m.List()[0]; got.State == state && got.Bytes == size {
			return
		}
	}
	t.Fatalf("waiting for %s at %d, got %+v", state, size, m.List())
}

func TestPauseResumeAndPublish(t *testing.T) {
	s := smallSnapshot(t)
	dir := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Qwen/Qwen-Image-test/resolve/revision/model_index.json":
			fmt.Fprint(w, "{}")
		case "/Qwen/Qwen-Image-test/resolve/revision/vae/weights":
			if r.Header.Get("Range") == "" {
				fmt.Fprint(w, "abc")
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				return
			}
			if got := r.Header.Get("Range"); got != "bytes=3-" {
				t.Errorf("range = %q", got)
			}
			w.Header().Set("Content-Range", "bytes 3-5/6")
			w.WriteHeader(http.StatusPartialContent)
			fmt.Fprint(w, "def")
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	installed := make(chan struct{})
	open := func() *Manager {
		m := New(dir, func() { close(installed) })
		m.snapshots = []snapshot{s}
		m.baseURL = srv.URL
		return m
	}
	m := open()
	defer m.Close()
	if err := m.Start(s.id()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, m, "downloading", 5)
	if err := m.Start(s.id()); err == nil {
		t.Fatal("accepted simultaneous downloads")
	}
	if _, err := os.Stat(filepath.Join(dir, s.id())); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("incomplete model is visible")
	}
	if err := m.Pause(s.id()); err != nil {
		t.Fatal(err)
	}
	m.Close()

	resumed := open()
	defer resumed.Close()
	waitFor(t, resumed, "paused", 5)
	if err := resumed.Start(s.id()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, resumed, "installed", 8)
	select {
	case <-installed:
	case <-time.After(2 * time.Second):
		t.Fatal("missing rescan")
	}
	got, err := os.ReadFile(filepath.Join(dir, s.id(), "vae", "weights"))
	if err != nil || string(got) != "abcdef" {
		t.Fatalf("weights: %q, %v", got, err)
	}
	if err := resumed.Start(s.id()); err == nil {
		t.Error("would replace existing snapshot")
	}
}

func TestFailedVerificationAndRetry(t *testing.T) {
	s := smallSnapshot(t)
	dir := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "model_index.json") {
			fmt.Fprint(w, "{}")
			return
		}
		if r.Header.Get("Range") == "" {
			fmt.Fprint(w, "broken")
			return
		}
		// A server ignoring Range must not cause an append.
		fmt.Fprint(w, "abcdef")
	}))
	defer srv.Close()
	m := New(dir, nil)
	defer m.Close()
	m.snapshots = []snapshot{s}
	m.baseURL = srv.URL
	if err := m.Start(s.id()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, m, "failed", 2)
	if !strings.Contains(m.List()[0].Error, "SHA-256") {
		t.Fatal(m.List())
	}
	if _, err := os.Stat(filepath.Join(dir, s.id())); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("corrupt model is visible")
	}
	if err := os.WriteFile(filepath.Join(dir, s.staging(), "vae", "weights"), []byte("ab"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(s.id()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, m, "installed", 8)
}
