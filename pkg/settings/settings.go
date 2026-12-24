// Package settings persists the desktop configuration: the gateway listener,
// the local engine and the configured providers.
package settings

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"

	engine "github.com/adrianliechti/wingman-engine"
)

const DefaultAddress = "127.0.0.1:4242"

type ProviderType string

const (
	TypeLocal     ProviderType = "local"
	TypeOpenAI    ProviderType = "openai"
	TypeAnthropic ProviderType = "anthropic"
	TypeGemini    ProviderType = "gemini"
)

func (t ProviderType) Remote() bool {
	return t == TypeOpenAI || t == TypeAnthropic || t == TypeGemini
}

type Settings struct {
	Server    Server     `json:"server"`
	Engine    Engine     `json:"engine"`
	Providers []Provider `json:"providers"`
}

// Server retains the address format of existing settings files. Only the
// port is configurable. Never resolve or bind a host from the file.
type Server struct {
	Address string `json:"address"`
}

func (s Server) LocalAddress() (string, error) {
	addr := strings.TrimSpace(s.Address)
	if addr == "" {
		return DefaultAddress, nil
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("server address %q: expected host:port", addr)
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return "", fmt.Errorf("invalid server port %q", port)
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(int(n))), nil
}

// Engine configures how local models share the machine.
type Engine struct {
	// MaxMemory is the percentage of physical memory shared by local models
	// and their context caches. Zero uses DefaultMaxMemory.
	MaxMemory int `json:"max_memory,omitempty"`
}

// DefaultMaxMemory leaves a quarter of physical memory to the system and
// other apps.
const DefaultMaxMemory = 75

// MemoryPercent is the share of physical memory local models may use.
func (e Engine) MemoryPercent() int {
	if e.MaxMemory == 0 {
		return DefaultMaxMemory
	}
	return e.MaxMemory
}

type Provider struct {
	ID       string       `json:"id"`
	Type     ProviderType `json:"type"`
	Name     string       `json:"name,omitempty"`
	Disabled bool         `json:"disabled,omitempty"`

	// Cloud models come from the provider, never from desktop.json.
	Token  string   `json:"token,omitempty"`
	Models []string `json:"-"`

	// Local model served by wingman-engine
	Local *Local `json:"local,omitempty"`
}

type Local struct {
	Model string `json:"model"` // served model ID
	Path  string `json:"path"`  // Hugging Face snapshot directory

	Architecture string `json:"architecture,omitempty"`

	Backend         string `json:"backend,omitempty"` // cpu, metal or cuda
	Bits            int    `json:"bits"`              // 0 keeps source precision, 4 or 8 packs
	ExpertBits      int    `json:"expert_bits,omitempty"`
	ExpertGroupSize int    `json:"expert_group_size,omitempty"`
	ExpertCacheMiB  int64  `json:"expert_cache_mib,omitempty"` // GPU expert storage, 0 keeps all resident
	KVBits          int    `json:"kv_bits,omitempty"`          // 0/32, 8 or 4
	Context         int    `json:"context,omitempty"`          // 0 uses the engine default

	MTP       bool   `json:"mtp,omitempty"`       // Qwen4 / Mistral 5 predictor
	Assistant string `json:"assistant,omitempty"` // Muse DFlash-2 assistant directory

	// IdleTimeout unloads the model after this many seconds without
	// requests. Zero keeps it loaded until the app quits.
	IdleTimeout int `json:"idle_timeout"`
}

// ModelIDs lists the model IDs the provider exposes.
func (p Provider) ModelIDs() []string {
	if p.Type == TypeLocal {
		if p.Local == nil {
			return nil
		}
		return []string{p.Local.Model}
	}
	return p.Models
}

func Default() Settings {
	return Settings{
		Server: Server{Address: DefaultAddress},
	}
}

func DefaultBackend() string {
	if runtime.GOOS == "darwin" {
		return "metal"
	}
	return "cpu"
}

// Keep rolling aliases and dated snapshots out of cached catalogs.
var snapshotID = regexp.MustCompile(`(?i)(^|[-_.:])(latest|20\d{2}[-_.]?\d{2}[-_.]?\d{2}|\d{2}-20\d{2}|\d{4})([-_.:]|$)`)

// Normalize fills defaults and assigns IDs to new providers.
func (s *Settings) Normalize() {
	if addr, err := s.Server.LocalAddress(); err == nil {
		s.Server.Address = addr
	}

	for i := range s.Providers {
		p := &s.Providers[i]
		if p.ID == "" {
			p.ID = NewID()
		}
		p.Name = strings.TrimSpace(p.Name)
		p.Token = strings.TrimSpace(p.Token)

		var models []string
		seen := map[string]bool{}
		for _, m := range p.Models {
			m = strings.TrimSpace(m)
			if m == "" || seen[m] || snapshotID.MatchString(m) {
				continue
			}
			seen[m] = true
			models = append(models, m)
		}
		p.Models = models

		if p.Type == TypeLocal && p.Local != nil {
			l := p.Local
			l.Model = strings.TrimSpace(l.Model)
			l.Path = ExpandHome(l.Path)
			l.Assistant = ExpandHome(l.Assistant)
			if l.Backend == "" {
				l.Backend = DefaultBackend()
			}
			if l.KVBits == 0 {
				l.KVBits = 32
			}
			if l.IdleTimeout < 0 {
				l.IdleTimeout = 0
			}
		}
		if p.Type != TypeLocal {
			p.Local = nil
		}
		if !p.Type.Remote() {
			p.Token, p.Models = "", nil
		}
	}
}

func (s Settings) Validate() error {
	if _, err := s.Server.LocalAddress(); err != nil {
		return err
	}
	if m := s.Engine.MaxMemory; m != 0 && (m < 25 || m > 95) {
		return fmt.Errorf("maximum memory %d%%: expected 25 to 95", m)
	}

	ids := map[string]bool{}
	models := map[string]string{}

	for _, p := range s.Providers {
		label := p.Label()
		if ids[p.ID] {
			return fmt.Errorf("duplicate provider id %q", p.ID)
		}
		ids[p.ID] = true

		switch {
		case p.Type == TypeLocal:
			l := p.Local
			if l == nil || l.Path == "" {
				return fmt.Errorf("%s: model folder is required", label)
			}
			if l.Model == "" {
				return fmt.Errorf("%s: model id is required", label)
			}
			switch l.Backend {
			case "cpu", "metal", "cuda":
			default:
				return fmt.Errorf("%s: unknown backend %q", label, l.Backend)
			}
			if l.Bits != 0 && l.Bits != 4 && l.Bits != 8 {
				return fmt.Errorf("%s: bits must be 0, 4 or 8", label)
			}
			if l.ExpertBits != 0 && l.ExpertBits != 4 && l.ExpertBits != 8 {
				return fmt.Errorf("%s: expert bits must be 0, 4 or 8", label)
			}
			if g := l.ExpertGroupSize; g != 0 && ((g != 32 && g != 64) || !(l.ExpertBits == 4 || l.ExpertBits == 0 && l.Bits == 4)) {
				return fmt.Errorf("%s: groups of 32 or 64 require 4-bit routed experts", label)
			}
			if l.KVBits != 32 && l.KVBits != 8 && l.KVBits != 4 {
				return fmt.Errorf("%s: KV bits must be 32, 8 or 4", label)
			}
			if l.ExpertCacheMiB < 0 || l.ExpertCacheMiB > (1<<43)-1 || l.ExpertCacheMiB > 0 && l.Backend == "cpu" {
				return fmt.Errorf("%s: expert cache must be a nonnegative GPU memory limit in MiB", label)
			}
			if l.Context < 0 {
				return fmt.Errorf("%s: context must not be negative", label)
			}

		case p.Type.Remote():
			if p.Token == "" {
				return fmt.Errorf("%s: API key is required", label)
			}
			if !validToken(p.Token) {
				return fmt.Errorf("%s: API key contains unsupported characters", label)
			}

		default:
			return fmt.Errorf("unknown provider type %q", p.Type)
		}

		if p.Disabled {
			continue
		}

		for _, m := range p.ModelIDs() {
			if !validModelID(m) {
				return fmt.Errorf("%s: invalid model id %q", label, m)
			}
			if other, ok := models[m]; ok {
				return fmt.Errorf("model %q is provided by both %s and %s", m, other, label)
			}
			models[m] = label
		}
	}

	return nil
}

func (p Provider) Label() string {
	if p.Name != "" {
		return p.Name
	}
	switch p.Type {
	case TypeOpenAI:
		return "OpenAI"
	case TypeAnthropic:
		return "Anthropic"
	case TypeGemini:
		return "Gemini"
	case TypeLocal:
		if p.Local != nil && p.Local.Model != "" {
			return p.Local.Model
		}
		return "Local model"
	}
	return string(p.Type)
}

// API keys are inserted into the generated gateway configuration, so they
// are limited to printable ASCII without quotes, escapes or variables.
func validToken(s string) bool {
	for _, r := range s {
		if r <= ' ' || r > '~' || r == '"' || r == '\\' || r == '$' {
			return false
		}
	}
	return true
}

func validModelID(s string) bool {
	if s == "" || len(s) > 256 {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r > '~' || r == '"' || r == '\\' || r == '$' || r == '#' {
			return false
		}
	}
	return true
}

func NewID() string {
	return strings.ToLower(rand.Text()[:10])
}

// Store keeps the settings in a JSON file readable only by the user.
type Store struct {
	path string

	mu      sync.Mutex
	current Settings
}

// DefaultPath is $WINGMAN_HOME/desktop.json (~/.wingman/desktop.json), next
// to the models folder and wingman-engine's weight cache.
func DefaultPath() (string, error) {
	home, err := engine.HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "desktop.json"), nil
}

func Open(path string) (*Store, error) {
	s := &Store{path: path, current: Default()}

	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}

	var loaded Settings
	if err := json.Unmarshal(data, &loaded); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	s.loadModels(&loaded)
	loaded.Normalize()
	s.current = loaded

	return s, nil
}

func (s *Store) Path() string {
	return s.path
}

// Get returns a copy of the current settings.
func (s *Store) Get() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current.Clone()
}

// Save normalizes, validates and atomically writes the settings.
func (s *Store) Save(next Settings) (Settings, error) {
	next = next.Clone()
	next.Normalize()

	if err := next.Validate(); err != nil {
		return Settings{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := writeJSON(s.path, next); err != nil {
		return Settings{}, err
	}
	s.current = next
	s.cacheModels()
	return next.Clone(), nil
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".settings-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())

	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s Settings) Clone() Settings {
	c := s
	c.Providers = make([]Provider, len(s.Providers))
	for i, p := range s.Providers {
		p.Models = append([]string(nil), p.Models...)
		if p.Local != nil {
			l := *p.Local
			p.Local = &l
		}
		c.Providers[i] = p
	}
	return c
}

// Provider returns the provider with the given ID.
func (s Settings) Provider(id string) (Provider, bool) {
	for _, p := range s.Providers {
		if p.ID == id {
			return p, true
		}
	}
	return Provider{}, false
}

// ModelsDir holds model folders that are served automatically. It is
// wingman-engine's shared directory: $WINGMAN_MODELS, $WINGMAN_HOME/models
// or ~/.wingman/models.
func ModelsDir() string {
	dir, err := engine.ModelsDir()
	if err != nil {
		return filepath.Join(".wingman", "models")
	}
	return dir
}

// ExpandHome trims a path and expands a leading ~ to the home directory.
func ExpandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}
