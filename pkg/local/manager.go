// Package local serves wingman-engine checkpoints on demand, like Ollama or
// LM Studio. Image generators reserve memory only while processing requests.
// Other models can stay loaded between requests.
package local

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	engine "github.com/adrianliechti/wingman-engine"
	enginelocal "github.com/adrianliechti/wingman-engine/server/local"
	"github.com/adrianliechti/wingman/pkg/provider"
)

type State string

const (
	StateUnloaded  State = "unloaded"
	StateLoading   State = "loading"
	StateReady     State = "ready"
	StateUnloading State = "unloading"
	StateError     State = "error"
)

var (
	ErrBusy      = errors.New("model is serving requests")
	ErrRemoved   = errors.New("model was removed")
	ErrUnknown   = errors.New("unknown model")
	ErrNoPreload = errors.New("image models only load during generation")
)

// Engine is the part of *engine.Engine the manager uses.
type Engine interface {
	enginelocal.Generator
	StreamsThinking() bool
	Synthesize(context.Context, engine.SpeechRequest) (engine.SpeechResult, error)
	SynthesizeStream(context.Context, engine.SpeechRequest) iter.Seq2[engine.SpeechResult, error]
	TranscribeStream(context.Context, engine.TranscribeRequest, iter.Seq2[[]float32, error]) iter.Seq2[string, error]
	Embed(context.Context, engine.EmbedRequest) (engine.EmbedResult, error)
	Rerank(context.Context, engine.RerankRequest) (engine.RerankResult, error)
	Decide(context.Context, engine.DecisionRequest) (engine.DecisionResult, error)
	Transcribe(context.Context, engine.TranscribeRequest) (engine.Transcription, error)
	Close()
}

// Opener opens a checkpoint. It defaults to engine.Open.
type Opener func(dir string, opts engine.Options) (Engine, error)

type Config struct {
	Model                  string
	Path                   string
	LinkTarget             string
	WeightLayout           string
	Options                engine.Options
	Vision                 bool
	Task                   string // engine operation, defaults to generate
	StreamingTranscription bool
	Voices                 []string
	MemoryBytes            int64 // estimated weights and context cache, zero if unknown

	// IdleTimeout unloads the model after this long without requests;
	// zero keeps it loaded.
	IdleTimeout time.Duration

	// AutoContext picks the context length at load when Options.Context
	// is zero. It may return zero for the engine default.
	AutoContext func() int
}

type Status struct {
	Model string `json:"model"`
	Path  string `json:"path"`
	State State  `json:"state"`
	Error string `json:"error,omitempty"`

	Backend     string `json:"backend,omitempty"`
	MemoryBytes int64  `json:"memory_bytes,omitempty"`

	// Active counts requests currently using the model.
	Active int `json:"active"`

	LoadedAt *time.Time `json:"loaded_at,omitempty"`
	LastUsed *time.Time `json:"last_used,omitempty"`

	// UnloadAt is when an idle model will be released.
	UnloadAt *time.Time `json:"unload_at,omitempty"`

	// LoadSeconds is how long the last successful load took.
	LoadSeconds float64 `json:"load_seconds,omitempty"`

	// Context is the context length of the loaded engine.
	Context int `json:"context,omitempty"`

	IdleTimeout float64 `json:"idle_timeout"`
}

type Manager struct {
	open Opener
	now  func() time.Time

	mu          sync.Mutex
	order       []string
	models      map[string]*Model
	retiring    []*Model // removed or reconfigured, still holding memory
	removing    string   // folder reserved for removal, including assistant weights
	budget      int64
	calibration int64 // decoder reserved by an offline precision search
	changed     chan struct{}
	closed      bool

	stop chan struct{}
	done chan struct{}
}

func NewManager(open Opener) *Manager {
	if open == nil {
		open = func(dir string, opts engine.Options) (Engine, error) {
			return engine.Open(dir, opts)
		}
	}

	m := &Manager{
		open:    open,
		now:     time.Now,
		models:  map[string]*Model{},
		changed: make(chan struct{}),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}

	go m.reap()

	return m
}

// Changed returns a channel that is closed on the next state change.
func (m *Manager) Changed() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.changed
}

func (m *Manager) notifyLocked() {
	close(m.changed)
	m.changed = make(chan struct{})
}

// Sync replaces the model set and memory budget in bytes. Reconfigured
// and removed models are released once idle.
func (m *Manager) Sync(budget int64, configs []Config) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// With unknown physical memory, give each model the whole budget.
	m.budget = max(1, budget)

	next := map[string]*Model{}
	order := make([]string, 0, len(configs))

	for _, cfg := range configs {
		if _, dup := next[cfg.Model]; dup {
			continue
		}
		order = append(order, cfg.Model)

		switch cfg.Task {
		case "":
			cfg.Task = "generate"
		case "speech", "transcribe", "embed", "rerank":
			// A folder previously configured as a chat model may still
			// have stale decoder, KV or predictor options.
			cfg.Options = engine.Options{Backend: cfg.Options.Backend}
			cfg.AutoContext = nil
		}

		if cur, ok := m.models[cfg.Model]; ok && sameEngine(cur.cfg, cfg) {
			cur.cfg.IdleTimeout = cfg.IdleTimeout
			cur.cfg.AutoContext = cfg.AutoContext
			cur.cfg.MemoryBytes = cfg.MemoryBytes
			next[cfg.Model] = cur
			continue
		}

		lm := &Model{m: m, cfg: cfg, state: StateUnloaded}
		if cfg.Task == "image" {
			lm.renderer = enginelocal.NewRenderer(cfg.Path, cfg.Options.Backend, cfg.Options.Bits)
		}
		next[cfg.Model] = lm
	}

	for id, cur := range m.models {
		if next[id] == cur {
			continue
		}
		cur.removed = true
		m.retireLocked(cur)
	}

	m.models = next
	m.order = order
	m.makeRoomLocked(0)
	m.notifyLocked()
}

func sameEngine(a, b Config) bool {
	return a.Path == b.Path && a.LinkTarget == b.LinkTarget && a.WeightLayout == b.WeightLayout && a.Options == b.Options &&
		a.Task == b.Task && a.Vision == b.Vision &&
		a.StreamingTranscription == b.StreamingTranscription && slices.Equal(a.Voices, b.Voices)
}

// retireLocked releases a removed model as soon as nothing uses it.
func (m *Manager) retireLocked(lm *Model) {
	switch lm.state {
	case StateReady:
		m.retiring = append(m.retiring, lm)
		if lm.refs == 0 {
			m.unloadLocked(lm)
		}
	case StateLoading, StateUnloading:
		m.retiring = append(m.retiring, lm)
	}
}

// Model returns a configured model.
func (m *Manager) Model(id string) (*Model, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lm, ok := m.models[id]
	return lm, ok
}

func (m *Manager) Statuses() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()

	result := make([]Status, 0, len(m.order))
	for _, id := range m.order {
		result = append(result, m.models[id].statusLocked())
	}
	return result
}

// Load starts loading a model without serving a request.
func (m *Manager) Load(id string) error {
	lm, ok := m.Model(id)
	if !ok {
		return ErrUnknown
	}
	if lm.renderer != nil {
		return ErrNoPreload
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if err := lm.acquire(ctx); err != nil {
			slog.Warn("load failed", "model", id, "error", err)
			return
		}
		lm.release()
	}()

	return nil
}

// Unload releases an idle model.
func (m *Manager) Unload(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	lm, ok := m.models[id]
	if !ok {
		return ErrUnknown
	}

	switch lm.state {
	case StateReady:
		if lm.busyLocked() {
			return ErrBusy
		}
		m.unloadLocked(lm)
	case StateError:
		lm.state, lm.err = StateUnloaded, nil
		m.notifyLocked()
	}

	return nil
}

func (lm *Model) usesFolder(dir string) bool {
	return dir != "" && (filepath.Clean(lm.cfg.Path) == dir ||
		(lm.cfg.Options.DFlash2 != "" && filepath.Clean(lm.cfg.Options.DFlash2) == dir))
}

// ReserveRemoval keeps new requests out until the caller has moved the files
// and updated the gateway. Allow idle engines to close their mapped weights.
func (m *Manager) ReserveRemoval(ctx context.Context, dir string) (release func(), err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.removing != "" || m.closed {
		return nil, errors.New("local models are busy")
	}
	dir = filepath.Clean(dir)
	var affected []*Model
	for _, lm := range m.models {
		if lm.usesFolder(dir) {
			affected = append(affected, lm)
		}
	}
	for _, lm := range m.retiring {
		if lm.usesFolder(dir) {
			affected = append(affected, lm)
		}
	}
	for _, lm := range affected {
		if lm.busyLocked() || lm.state == StateLoading {
			return nil, fmt.Errorf("%s is in use. Try again when it is idle", lm.cfg.Model)
		}
	}
	m.removing = dir
	for _, lm := range affected {
		if lm.state == StateReady {
			m.unloadLocked(lm)
		}
		for lm.state == StateUnloading {
			if err := m.waitLocked(ctx, m.changed); err != nil {
				m.removing = ""
				return nil, err
			}
		}
	}
	return func() {
		m.mu.Lock()
		m.removing = ""
		m.mu.Unlock()
	}, nil
}

// Close unloads every model, waiting at most until ctx ends.
func (m *Manager) Close(ctx context.Context) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.stop)

	for _, lm := range m.models {
		lm.removed = true
		m.retireLocked(lm)
	}
	m.models, m.order = map[string]*Model{}, nil
	m.notifyLocked()
	m.mu.Unlock()

	<-m.done

	for {
		m.mu.Lock()
		pending, wait := len(m.retiring), m.changed
		m.mu.Unlock()

		if pending == 0 {
			return
		}

		select {
		case <-wait:
		case <-ctx.Done():
			return
		}
	}
}

func (m *Manager) reap() {
	defer close(m.done)

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
		}

		m.mu.Lock()
		now := m.now()
		for _, lm := range m.models {
			if lm.state == StateReady && !lm.busyLocked() && lm.cfg.IdleTimeout > 0 && now.Sub(lm.lastUsed) >= lm.cfg.IdleTimeout {
				slog.Info("unloading idle model", "model", lm.cfg.Model)
				m.unloadLocked(lm)
			}
		}
		m.mu.Unlock()
	}
}

// Models with unknown estimates or larger than the budget run alone. Even
// an oversized model can make progress once the other engines have closed.
func (lm *Model) reservationLocked() int64 {
	if n := lm.cfg.MemoryBytes; n > 0 {
		return min(n, lm.m.budget)
	}
	return lm.m.budget
}

// ReserveCalibration accounts for the temporary INT8 reference like another
// model load. A search can wait for active requests, or be cancelled.
func (m *Manager) ReserveCalibration(ctx context.Context, bytes int64) (func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if m.closed {
			return nil, errors.New("local models are shutting down")
		}
		if m.calibration == 0 && m.makeRoomLocked(min(m.budget, bytes)) {
			m.calibration = bytes
			return sync.OnceFunc(func() {
				m.mu.Lock()
				defer m.mu.Unlock()
				m.calibration = 0
				m.notifyLocked()
			}), nil
		}
		if err := m.waitLocked(ctx, m.changed); err != nil {
			return nil, err
		}
	}
}

// makeRoomLocked evicts only enough idle models to fit the request. Close
// is asynchronous: count those bytes until the engine actually releases
// them, without evicting more models on each intervening state change.
// A zero request trims idle models after a budget reduction.
func (m *Manager) makeRoomLocked(need int64) bool {
	free := m.budget - min(m.budget, m.calibration)
	var releasing, idle int64
	for _, lm := range m.models {
		switch lm.state {
		case StateLoading, StateReady, StateUnloading:
			n := lm.reservationLocked()
			free -= n
			if lm.state == StateUnloading {
				releasing += n
			} else if lm.state == StateReady && !lm.busyLocked() {
				idle += n
			}
		}
	}
	for _, lm := range m.retiring {
		n := lm.reservationLocked()
		free -= n
		if lm.state == StateUnloading {
			releasing += n
		}
	}
	if free >= need {
		return true
	}
	// If active requests alone would prevent this load, wait for them
	// without disturbing reusable idle models.
	if need > 0 && free+releasing+idle < need {
		return false
	}
	for free+releasing < need {
		victim := m.idleVictimLocked()
		if victim == nil {
			break
		}
		releasing += victim.reservationLocked()
		slog.Info("freeing memory", "model", victim.cfg.Model)
		m.unloadLocked(victim)
	}
	return false
}

// idleVictimLocked picks the least recently used idle model to evict.
func (m *Manager) idleVictimLocked() *Model {
	var victim *Model
	for _, lm := range m.models {
		if lm.state != StateReady || lm.busyLocked() {
			continue
		}
		if victim == nil || lm.lastUsed.Before(victim.lastUsed) {
			victim = lm
		}
	}
	return victim
}

func (m *Manager) unloadLocked(lm *Model) {
	e := lm.engine
	lm.engine = nil
	lm.state = StateUnloading
	m.notifyLocked()

	go func() {
		if e != nil {
			e.Close()
		}
		// Return the freed weights and buffers to the OS right away.
		debug.FreeOSMemory()

		m.mu.Lock()
		defer m.mu.Unlock()
		lm.state = StateUnloaded
		lm.loadedAt = time.Time{}
		m.dropRetiringLocked(lm)
		m.notifyLocked()
	}()
}

func (m *Manager) dropRetiringLocked(lm *Model) {
	m.retiring = slices.DeleteFunc(m.retiring, func(r *Model) bool { return r == lm })
}

func (m *Manager) loadLocked(lm *Model) *loadAttempt {
	attempt := &loadAttempt{done: make(chan struct{})}
	lm.state = StateLoading
	lm.err = nil
	lm.attempt = attempt
	m.notifyLocked()

	cfg := lm.cfg

	go func() {
		start := time.Now()

		opts := cfg.Options
		if opts.Context == 0 && cfg.AutoContext != nil {
			opts.Context = cfg.AutoContext()
		}
		slog.Info("loading model", "model", cfg.Model, "path", cfg.Path, "backend", opts.Backend, "context", opts.Context)

		e, err := m.safeOpen(cfg.Path, opts)

		m.mu.Lock()
		defer m.mu.Unlock()

		attempt.err = err
		lm.attempt = nil

		switch {
		case err != nil:
			slog.Error("loading model failed", "model", cfg.Model, "error", err)
			lm.state, lm.err = StateError, err
			m.dropRetiringLocked(lm)

		case lm.removed:
			attempt.err = ErrRemoved
			lm.engine = e
			m.unloadLocked(lm)

		default:
			slog.Info("model loaded", "model", cfg.Model, "duration", time.Since(start).Round(time.Millisecond))
			now := m.now()
			lm.state = StateReady
			lm.engine = e
			lm.loadedAt, lm.lastUsed = now, now
			lm.loadTime = time.Since(start)
			lm.context = opts.Context
		}

		close(attempt.done)
		m.notifyLocked()
	}()

	return attempt
}

func (m *Manager) safeOpen(path string, opts engine.Options) (e Engine, err error) {
	defer func() {
		if r := recover(); r != nil {
			e, err = nil, fmt.Errorf("engine panic: %v", r)
		}
	}()
	return m.open(path, opts)
}

type loadAttempt struct {
	done chan struct{}
	err  error
}

// Model is a configured local checkpoint. All tasks share one memory budget.
type Model struct {
	m        *Manager
	cfg      Config
	renderer provider.Renderer

	state    State
	err      error
	engine   Engine
	attempt  *loadAttempt
	refs     int
	waiters  int // requests awaiting this load, before they can take a reference
	removed  bool
	lastUsed time.Time
	loadedAt time.Time
	loadTime time.Duration
	context  int
}

func (lm *Model) busyLocked() bool { return lm.refs > 0 || lm.waiters > 0 }

var _ provider.Completer = (*Model)(nil)
var _ provider.Renderer = (*Model)(nil)

func (lm *Model) ID() string {
	return lm.cfg.Model
}

func (lm *Model) Complete(ctx context.Context, messages []provider.Message, options *provider.CompleteOptions) iter.Seq2[*provider.Completion, error] {
	return func(yield func(*provider.Completion, error) bool) {
		if lm.cfg.Task != "generate" {
			yield(nil, errors.New("model does not generate chat completions"))
			return
		}
		if err := lm.acquire(ctx); err != nil {
			yield(nil, err)
			return
		}
		defer lm.release()

		c := &enginelocal.Completer{Model: lm.cfg.Model, Engine: lm.engine}

		for completion, err := range c.Complete(ctx, messages, options) {
			if !yield(completion, err) {
				return
			}
		}
	}
}

func (lm *Model) Render(ctx context.Context, prompt string, opts *provider.RenderOptions) (*provider.Rendering, error) {
	if lm.renderer == nil {
		return nil, errors.New("model does not generate images")
	}
	if err := lm.acquire(ctx); err != nil {
		return nil, err
	}
	defer lm.release()
	return lm.renderer.Render(ctx, prompt, opts)
}

// acquire reserves memory and loads the engine if needed. It
// cannot be unloaded while a request holds a reference.
func (lm *Model) acquire(ctx context.Context) error {
	m := lm.m

	m.mu.Lock()
	defer m.mu.Unlock()

	var waited *loadAttempt

	for {
		if lm.removed || lm.usesFolder(m.removing) {
			return ErrRemoved
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		switch lm.state {
		case StateReady:
			lm.refs++
			lm.lastUsed = m.now()
			m.notifyLocked()
			return nil

		case StateLoading:
			waited = lm.attempt
			lm.waiters++
			err := m.waitLocked(ctx, waited.done)
			lm.waiters--
			if lm.waiters == 0 && lm.state == StateReady {
				// An interrupted waiter can leave a just-loaded engine idle.
				m.notifyLocked()
			}
			if err != nil {
				return err
			}
			if waited.err != nil {
				return waited.err
			}
			continue

		case StateError:
			// The request that triggered the failed load reports its error;
			// later requests try again.
			if waited != nil {
				return lm.err
			}
			fallthrough

		case StateUnloaded:
			if !m.makeRoomLocked(lm.reservationLocked()) {
				if err := m.waitLocked(ctx, m.changed); err != nil {
					return err
				}
				continue
			}
			if lm.renderer != nil {
				// The renderer serializes requests and opens its own weights
				// for each call. There is no text engine to preload or cache.
				lm.state, lm.refs = StateReady, 1
				lm.loadedAt = m.now()
				lm.lastUsed = lm.loadedAt
				m.notifyLocked()
				return nil
			}
			waited = m.loadLocked(lm)

		case StateUnloading:
			if err := m.waitLocked(ctx, m.changed); err != nil {
				return err
			}
		}
	}
}

// waitLocked releases the lock until ch closes or ctx ends.
func (m *Manager) waitLocked(ctx context.Context, ch <-chan struct{}) error {
	m.mu.Unlock()
	defer m.mu.Lock()

	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (lm *Model) release() {
	m := lm.m

	m.mu.Lock()
	defer m.mu.Unlock()

	lm.refs--
	lm.lastUsed = m.now()

	if lm.refs == 0 && (lm.removed || lm.renderer != nil) && lm.state == StateReady {
		m.unloadLocked(lm)
		return
	}

	if lm.refs == 0 {
		m.makeRoomLocked(0)
	}
	m.notifyLocked()
}

func (lm *Model) statusLocked() Status {
	s := Status{
		Model:       lm.cfg.Model,
		Path:        lm.cfg.Path,
		State:       lm.state,
		Backend:     lm.cfg.Options.Backend,
		MemoryBytes: lm.cfg.MemoryBytes,
		Active:      lm.refs,
		IdleTimeout: lm.cfg.IdleTimeout.Seconds(),
	}

	if s.Backend == "" {
		s.Backend = "cpu"
	}

	if lm.err != nil {
		s.Error = lm.err.Error()
	}

	if !lm.lastUsed.IsZero() {
		t := lm.lastUsed
		s.LastUsed = &t
	}

	if lm.state == StateReady {
		t := lm.loadedAt
		s.LoadedAt = &t
		s.LoadSeconds = lm.loadTime.Seconds()
		s.Context = lm.context

		if lm.refs == 0 && lm.cfg.IdleTimeout > 0 {
			u := lm.lastUsed.Add(lm.cfg.IdleTimeout)
			s.UnloadAt = &u
		}
	}

	return s
}
