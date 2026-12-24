package download

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Model struct {
	ID    string `json:"id"`
	Repo  string `json:"repo"`
	Size  int64  `json:"size"`
	Bytes int64  `json:"bytes"`
	State string `json:"state"` // available, downloading, paused, failed, installed, external, blocked
	Error string `json:"error,omitempty"`

	// Approximate smaller weight layouts before the model is installed.
	WeightBytes    int64 `json:"weight_bytes,omitempty"`
	GPUWeightBytes int64 `json:"gpu_weight_bytes,omitempty"` // diffusion packing
}

// Manager owns the transfer independently of the settings window. A single
// writer keeps downloads from competing for bandwidth or the same files.
type Manager struct {
	dir       string
	snapshots []snapshot
	client    *http.Client
	baseURL   string
	onInstall func()

	mu       sync.Mutex
	active   string
	cancel   context.CancelFunc
	done     chan struct{}
	closed   bool
	failures map[string]string
}

func New(dir string, onInstall func()) *Manager {
	return &Manager{
		dir: dir, snapshots: catalog(), onInstall: onInstall, failures: make(map[string]string),
		baseURL: "https://huggingface.co", client: &http.Client{Timeout: 6 * time.Hour},
	}
}

func (m *Manager) List() []Model {
	m.mu.Lock()
	defer m.mu.Unlock()
	var result []Model
	for _, s := range m.snapshots {
		id := s.id()
		model := Model{ID: id, Repo: s.repo, Size: s.size, State: "available"}
		model.WeightBytes, model.GPUWeightBytes = s.weightSizes()
		dir := filepath.Join(m.dir, id)
		if _, err := os.Lstat(dir); err == nil {
			if s.matches(dir) {
				model.State = "installed"
				model.Bytes = model.Size
			} else {
				model.State = "external"
			}
		} else if m.active == id {
			model.State = "downloading"
		} else if msg := m.failures[id]; msg != "" {
			model.State, model.Error = "failed", msg
		} else if m.needsBase(id) {
			model.State = "blocked"
		}
		stage := filepath.Join(m.dir, s.staging())
		if info, err := os.Lstat(stage); err == nil && info.IsDir() && model.State != "installed" && model.State != "external" {
			for _, f := range s.files {
				if st, err := os.Stat(filepath.Join(stage, f.name)); err == nil {
					model.Bytes += min(st.Size(), f.size)
				}
			}
			if model.State == "available" {
				model.State = "paused"
			}
		}
		result = append(result, model)
	}
	return result
}

func (m *Manager) needsBase(id string) bool {
	base, assistant := strings.CutSuffix(id, "-assistant")
	if !assistant {
		return false
	}
	info, err := os.Stat(filepath.Join(m.dir, base, "config.json"))
	return err != nil || !info.Mode().IsRegular()
}

var ErrUnknown = errors.New("unknown model")

func (m *Manager) Active() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active != ""
}

func (m *Manager) Start(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("downloader is shutting down")
	}
	if m.active != "" {
		return errors.New("a download is already running")
	}
	for _, s := range m.snapshots {
		if s.id() != id {
			continue
		}
		if err := m.checkDestination(id); err != nil {
			return err
		}
		if m.needsBase(id) {
			return errors.New("download the matching Muse model first")
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		m.active, m.cancel, m.done = id, cancel, done
		delete(m.failures, id)
		go func() {
			defer close(done)
			defer cancel()
			err := m.install(ctx, s)
			if err == nil && m.onInstall != nil {
				m.onInstall()
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if err != nil && !errors.Is(err, context.Canceled) {
				m.failures[id] = err.Error()
			}
			m.active, m.cancel = "", nil
		}()
		return nil
	}
	return ErrUnknown
}

func (m *Manager) checkDestination(id string) error {
	_, err := os.Lstat(filepath.Join(m.dir, id))
	if err == nil {
		return fmt.Errorf("the folder %s already exists", id)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (m *Manager) Pause(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != id || m.cancel == nil {
		return errors.New("download is not running")
	}
	m.cancel()
	return nil
}

// InstalledPath only resolves catalog IDs, never user-supplied paths.
func (m *Manager) InstalledPath(id string) (string, error) {
	for _, s := range m.snapshots {
		if s.id() != id {
			continue
		}
		dir := filepath.Join(m.dir, s.id())
		if !s.matches(dir) {
			return "", errors.New("the folder no longer matches this download. Manage it on disk instead")
		}
		return dir, nil
	}
	return "", ErrUnknown
}

// Remove serializes uninstalling with downloads. Recheck the files because
// the user may have changed them during confirmation or engine shutdown.
func (m *Manager) Remove(id string, trash func(string) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("downloader is shutting down")
	}
	if m.active != "" {
		return errors.New("pause the current download first")
	}
	dir, err := m.InstalledPath(id)
	if err != nil {
		return err
	}
	if err := trash(dir); err != nil {
		return err
	}
	delete(m.failures, id)
	return nil
}

func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	if m.cancel != nil {
		m.cancel()
	}
	done := m.done
	m.mu.Unlock()
	if done != nil {
		<-done
	}
}
