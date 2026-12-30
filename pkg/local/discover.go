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
	fileSignature
	linkTarget string
	assistant  fileSignature
}

type fileSignature struct {
	files int
	size  int64
	mod   time.Time
}

func (s *fileSignature) add(dir string, e os.DirEntry) {
	info, err := e.Info()
	// Hub snapshots link to blobs. A blob can appear or disappear without
	// the link's own length or modification time changing.
	if e.Type()&os.ModeSymlink != 0 {
		info, err = os.Stat(filepath.Join(dir, e.Name()))
	}
	if err != nil || info.IsDir() {
		return
	}
	s.files++
	s.size += info.Size()
	if info.ModTime().After(s.mod) {
		s.mod = info.ModTime()
	}
}

func directoryFiles(dir string) fileSignature {
	var sig fileSignature
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		sig.add(dir, entry)
	}
	return sig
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
		if names[name+"-assistant"] {
			sig.assistant = directoryFiles(dir + "-assistant")
		}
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

	diffusers := false
	for _, e := range entries {
		if slices.Contains(modelMarkers, e.Name()) {
			config = true
		}
		if e.Name() == "model_index.json" {
			diffusers = true
		}
		sig.add(dir, e)
	}
	// Check the nested parts of Diffusers, Voxtral and Jina snapshots
	// while they are copied. Do not walk arbitrary directories or links.
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || !(diffusers || e.Name() == "voice_embedding" || e.Name() == "adapters") {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		files, _ := os.ReadDir(sub)
		for _, file := range files {
			if e.Name() == "adapters" && file.IsDir() {
				adapterDir := filepath.Join(sub, file.Name())
				adapter, _ := os.ReadDir(adapterDir)
				for _, part := range adapter {
					sig.add(adapterDir, part)
				}
			} else {
				sig.add(sub, file)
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

	budget := SystemMemory(s.Engine.MemoryPercent()).Budget
	for _, f := range found {
		if !f.Supported || f.SuggestedModel == "" || paths[filepath.Clean(f.Path)] || ids[f.SuggestedModel] {
			continue
		}
		ids[f.SuggestedModel] = true

		l := DefaultLocal(f, budget)
		s.Providers = append(s.Providers, settings.Provider{
			ID:    AutoID(f.Name),
			Type:  settings.TypeLocal,
			Local: &l,
		})
	}

	return s
}
