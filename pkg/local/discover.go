package local

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/adrianliechti/wingman-companion/pkg/settings"
)

// Found is a model folder discovered in the models directory.
type Found struct {
	Inspection

	Name       string `json:"name"` // folder name
	Error      string `json:"error,omitempty"`
	LinkTarget string `json:"-"` // detect a replacement without changing the configured path
}

// Scanner finds model folders in a directory. Inspections are cached until
// a folder's config changes.
type Scanner struct {
	Dir string

	mu    sync.Mutex
	cache map[string]scanEntry
}

type scanEntry struct {
	sig   signature
	found Found
}

// signature changes whenever a file in the folder is added, removed or
// written, so a folder that is still being copied is inspected again.
type signature struct {
	linkTarget string
	files      int
	size       int64
	mod        time.Time
	assistant  bool
}

func NewScanner(dir string) *Scanner {
	return &Scanner{Dir: dir, cache: map[string]scanEntry{}}
}

// Scan lists the model folders, sorted by name. Muse DFlash-2 assistant
// folders ("<model>-assistant") belong to their model and are skipped.
func (s *Scanner) Scan() []Found {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil
	}

	names := map[string]bool{}
	for _, e := range entries {
		if isDir(s.Dir, e) {
			names[e.Name()] = true
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var result []Found
	seen := map[string]bool{}

	for _, e := range entries {
		name := e.Name()
		if !names[name] || strings.HasPrefix(name, ".") {
			continue
		}
		// A Muse assistant can remain installed after its base is trashed.
		if base, ok := strings.CutSuffix(name, "-assistant"); ok && (names[base] || strings.HasPrefix(base, "Muse-Glimmer-")) {
			continue
		}

		dir := filepath.Join(s.Dir, name)
		sig, ok := folderSignature(dir)
		if !ok {
			continue
		}
		sig.assistant = names[name+"-assistant"]
		if e.Type()&os.ModeSymlink != 0 {
			sig.linkTarget, err = filepath.EvalSymlinks(dir)
			if err != nil {
				continue
			}
		}
		seen[dir] = true

		if c, ok := s.cache[dir]; ok && c.sig == sig {
			result = append(result, c.found)
			continue
		}

		f := Found{Name: name, LinkTarget: sig.linkTarget}
		if i, err := Inspect(dir); err != nil {
			f.Path = dir
			f.SuggestedModel = SuggestModelID(name)
			f.Error = err.Error()
		} else {
			f.Inspection = *i
		}

		s.cache[dir] = scanEntry{sig: sig, found: f}
		result = append(result, f)
	}

	for dir := range s.cache {
		if !seen[dir] {
			delete(s.cache, dir)
		}
	}

	slices.SortFunc(result, func(a, b Found) int { return strings.Compare(a.Name, b.Name) })
	return result
}

// isDir follows symlinks, so linked model folders are found too.
func isDir(dir string, e os.DirEntry) bool {
	if e.IsDir() {
		return true
	}
	if e.Type()&os.ModeSymlink == 0 {
		return false
	}
	info, err := os.Stat(filepath.Join(dir, e.Name()))
	return err == nil && info.IsDir()
}

// folderSignature reports false for folders without a model marker.
func folderSignature(dir string) (signature, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return signature{}, false
	}

	var sig signature
	config := false

	add := func(e os.DirEntry) {
		info, err := e.Info()
		if err != nil || info.IsDir() {
			return
		}
		sig.files++
		sig.size += info.Size()
		if info.ModTime().After(sig.mod) {
			sig.mod = info.ModTime()
		}
	}

	diffusers := false
	for _, e := range entries {
		if slices.Contains(modelMarkers, e.Name()) {
			config = true
		}
		if e.Name() == "model_index.json" {
			diffusers = true
		}
		add(e)
	}
	// Diffusers puts the weights and configs one level below the index.
	// Recheck incomplete snapshots as their components finish copying.
	if diffusers {
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				files, _ := os.ReadDir(filepath.Join(dir, e.Name()))
				for _, file := range files {
					add(file)
				}
			}
		}
	}

	return sig, config
}

// AutoID is the provider ID of a model served from the models directory
// without an entry in the settings.
func AutoID(name string) string {
	return "auto-" + name
}

// DefaultLocal keeps fixed layouts intact. Ordinary language models use
// 4-bit weights and an FP32 KV cache.
func DefaultLocal(f Found) settings.Local {
	l := settings.Local{
		Model:        f.SuggestedModel,
		Path:         f.Path,
		Architecture: f.Architecture,
		Backend:      settings.DefaultBackend(),
	}
	if !f.ImageGeneration {
		l.IdleTimeout = DefaultIdleTimeout
		if !f.SpeechGeneration && !f.Transcription {
			l.KVBits = 32
			if !f.FixedWeights() {
				l.Bits = 4
			}
		}
	}
	return l
}

// DefaultIdleTimeout unloads idle models after five minutes, like Ollama.
const DefaultIdleTimeout = 300

// Configured keeps overrides for missing folders or disconnected symlinks
// in settings but out of the live model list. Older external entries are
// independent of the scan and remain editable.
func (s *Scanner) Configured(st settings.Settings, found []Found) (settings.Settings, []string) {
	present := make(map[string]bool, len(found))
	for _, f := range found {
		present[filepath.Clean(f.Path)] = true
	}
	root := filepath.Clean(s.Dir)
	external := []string{}
	active := make([]settings.Provider, 0, len(st.Providers))
	for _, p := range st.Providers {
		if p.Type == settings.TypeLocal && p.Local != nil {
			dir := filepath.Clean(p.Local.Path)
			if filepath.Dir(dir) != root {
				external = append(external, p.ID)
			} else if !present[dir] {
				continue
			}
		}
		active = append(active, p)
	}
	st.Providers = active
	return st, external
}

// WithDiscovered adds the supported models of the models directory that
// the settings neither configure (by folder) nor shadow (by model ID).
// A configured but disabled folder stays hidden.
func WithDiscovered(s settings.Settings, found []Found) settings.Settings {
	s = s.Clone()

	paths := map[string]bool{}
	ids := map[string]bool{}

	for _, p := range s.Providers {
		if p.Type == settings.TypeLocal && p.Local != nil {
			paths[filepath.Clean(p.Local.Path)] = true
		}
		if !p.Disabled {
			for _, id := range p.ModelIDs() {
				ids[id] = true
			}
		}
	}

	for _, f := range found {
		if !f.Supported || f.SuggestedModel == "" || paths[filepath.Clean(f.Path)] || ids[f.SuggestedModel] {
			continue
		}
		ids[f.SuggestedModel] = true

		l := DefaultLocal(f)
		s.Providers = append(s.Providers, settings.Provider{
			ID:    AutoID(f.Name),
			Type:  settings.TypeLocal,
			Local: &l,
		})
	}

	return s
}
