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
		base, gpu := s.weightSizes()
		if base <= 0 || base > s.size || gpu >= base || (gpu > 0) != strings.HasPrefix(s.id(), "Qwen-Image-") {
			t.Errorf("review the weight estimate for %s at %s: base=%d, gpu=%d", s.repo, s.revision, base, gpu)
		}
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
		case strings.HasPrefix(s.id(), "Qwen4-35B-A3B"):
			if !files["tokenizer.json"] || !files["chat_template.jinja"] {
				t.Error("Qwen4 compatibility tokenizer not flattened")
			}
		case strings.HasPrefix(strings.ToLower(s.id()), "gemma-4-"):
			if !files["config.json"] || !files["tokenizer.json"] || !files["model.safetensors.index.json"] {
				t.Errorf("incomplete Gemma snapshot %s", s.id())
			}
		case s.id() == "chatterbox-turbo":
			const perth = "perth_net_250000.pth.tar"
			if !files["t3_turbo_v1.safetensors"] || !files["conds.pt"] || !files[perth] ||
				s.fileURL("test", perth) != "https://raw.githubusercontent.com/resemble-ai/Perth/ff1c8ac55a976971245cdd53c18d6131ca00d993/src/perth/perth_net/pretrained/implicit/"+perth ||
				s.fileURL("test", "conds.pt") != "test/ResembleAI/chatterbox-turbo/resolve/"+s.revision+"/conds.pt" {
				t.Error("missing Chatterbox weights, built-in voice or pinned Perth checkpoint")
			}
		case s.id() == "whisper-large-v3-turbo":
			if !files["model.safetensors"] || !files["tokenizer.json"] || !files["generation_config.json"] {
				t.Error("missing Whisper weights or configuration")
			}
		}
	}
	if len(known) != 16 || !known["chatterbox-turbo"] || !known["whisper-large-v3-turbo"] {
		t.Fatalf("known snapshots: %v", known)
	}
	for _, id := range []string{"gemma-4-26B-A4B-it", "gemma-4-31B-it", "Gemma-4-26B-A4B-NVFP4", "Gemma-4-31B-IT-NVFP4", "Qwen4-35B-A3B-NVFP4"} {
		if !known[id] {
			t.Errorf("missing snapshot %s", id)
		}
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

func TestRemovalRequiresIntactSnapshot(t *testing.T) {
	s := smallSnapshot(t)
	m := New(t.TempDir(), nil)
	defer m.Close()
	m.snapshots = []snapshot{s}
	dir := filepath.Join(m.dir, s.id())
	trash := filepath.Join(m.dir, ".trash")
	var calls int
	move := func(path string) error {
		calls++
		if path != dir {
			t.Fatalf("unexpected path %q", path)
		}
		return os.Rename(dir, trash)
	}
	for _, id := range []string{"", "../" + s.id(), "unknown", s.id()} {
		if err := m.Remove(id, move); err == nil {
			t.Fatalf("removed missing or invalid model %q", id)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "vae"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	protected := func() {
		t.Helper()
		if state := m.List()[0].State; state != "external" {
			t.Fatalf("unsafe folder marked %s", state)
		}
		before := calls
		if err := m.Remove(s.id(), move); err == nil || calls != before {
			t.Fatal("attempted to remove an unsafe folder")
		}
	}
	write("model_index.json", "{}")
	protected() // missing shard
	write("vae/weights", "short")
	protected()
	write("vae/weights", "abcdef")
	write(".DS_Store", "Finder metadata")
	waitFor(t, m, "installed", 8)
	// A file added while the confirmation was open must be protected.
	write("vae/notes.txt", "mine")
	protected()
	if err := os.Remove(filepath.Join(dir, "vae", "notes.txt")); err != nil {
		t.Fatal(err)
	}
	m.active = "another model"
	if err := m.Remove(s.id(), move); err == nil || calls != 0 {
		t.Fatal("removed during a transfer")
	}
	m.active = ""
	if err := m.Pause(s.id()); err == nil {
		t.Fatal("late pause succeeded")
	}
	waitFor(t, m, "installed", 8)
	if err := m.Remove(s.id(), move); err != nil {
		t.Fatal(err)
	}
	waitFor(t, m, "available", 0)
	if err := m.Remove(s.id(), move); err == nil || calls != 1 {
		t.Fatal("repeated removal")
	}
	if err := os.Symlink(trash, dir); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	protected()
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write("model_index.json", "{}")
	if err := os.Symlink(filepath.Join(trash, "vae"), filepath.Join(dir, "vae")); err != nil {
		t.Fatal(err)
	}
	protected()
	if data, err := os.ReadFile(filepath.Join(trash, "vae", "weights")); err != nil || string(data) != "abcdef" {
		t.Fatal("modified linked files")
	}
}
