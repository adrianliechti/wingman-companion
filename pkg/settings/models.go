package settings

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A cache is optional. A missing, unreadable or incomplete file must never
// prevent startup or a settings change.
func (s *Store) modelsPath() string {
	name := strings.TrimSuffix(filepath.Base(s.path), ".json")
	return filepath.Join(filepath.Dir(s.path), "cache", name+"-models.json")
}

// Bind the cache to the provider and key, including for hand-written configs
// without provider IDs. The cache never contains the key itself.
func (p Provider) cacheKey() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(string(p.Type)+"\x00"+strings.TrimSpace(p.Token))))
}

func (s *Store) loadModels(st *Settings) {
	data, err := os.ReadFile(s.modelsPath())
	var cache map[string][]string
	if err != nil || json.Unmarshal(data, &cache) != nil {
		return
	}
	for i, p := range st.Providers {
		if p.Type.Remote() {
			ids := cache[p.cacheKey()]
			if !slices.ContainsFunc(ids, func(id string) bool { return !validModelID(id) }) {
				st.Providers[i].Models = ids
			}
		}
	}
}

// Called under the store lock.
func (s *Store) cacheModels() {
	cache := make(map[string][]string)
	for _, p := range s.current.Providers {
		if p.Type.Remote() && len(p.Models) > 0 {
			cache[p.cacheKey()] = p.Models
		}
	}
	if len(cache) == 0 {
		os.Remove(s.modelsPath())
		return
	}
	if err := writeJSON(s.modelsPath(), cache); err != nil {
		slog.Warn("saving model catalog cache", "error", err)
	}
}

// UpdateModels merges a background lookup without rewriting desktop.json.
// Ignore lookup results after a key change, manual refresh or disable.
func (s *Store) UpdateModels(previous Provider, ids []string) (Settings, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, p := range s.current.Providers {
		if p.ID != previous.ID {
			continue
		}
		if p.Disabled || p.Type != previous.Type || p.Token != previous.Token ||
			!slices.Equal(p.Models, previous.Models) || len(ids) == 0 || slices.Equal(p.Models, ids) {
			break
		}
		next := s.current.Clone()
		next.Providers[i].Models = ids
		next.Normalize()
		if err := next.Validate(); err != nil {
			return Settings{}, false, err
		}
		s.current = next
		s.cacheModels()
		return next.Clone(), true, nil
	}
	return Settings{}, false, nil
}
