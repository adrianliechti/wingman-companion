// Package gateway serves the configured providers and local models through
// Wingman's OpenAI, Anthropic and Gemini compatible API on one address.
package gateway

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/adrianliechti/wingman-companion/pkg/activity"
	"github.com/adrianliechti/wingman-companion/pkg/local"
	"github.com/adrianliechti/wingman-companion/pkg/settings"
	engine "github.com/adrianliechti/wingman-engine"
	"github.com/adrianliechti/wingman/config"
	"github.com/adrianliechti/wingman/server"
)

type Model struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Provider string `json:"provider"`
	Kind     string `json:"kind"` // local or remote
	Vision   bool   `json:"vision,omitempty"`
}

type Status struct {
	Address   string  `json:"address"`
	URL       string  `json:"url"`
	Listening bool    `json:"listening"`
	Error     string  `json:"error,omitempty"`
	Models    []Model `json:"models"`
}

type Gateway struct {
	hub    *activity.Hub
	locals *local.Manager

	handler atomic.Pointer[handler]

	mu      sync.Mutex
	cfg     *config.Config
	srv     *http.Server
	addr    string
	status  Status
	changed chan struct{}
}

type handler struct {
	http.Handler
	defaultRealtime string
}

// Route an omitted model through the same instrumented provider as an
// explicit one. Wingman stores a separate reference to the original default.
func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/audio/transcriptions" || r.URL.Path == "/v1/audio/speech" {
		// Bound uploads and inline voice references before the provider reads them.
		r.Body = http.MaxBytesReader(w, r.Body, 25<<20)
	}
	if h.defaultRealtime != "" && r.URL.Path == "/v1/realtime" {
		q := r.URL.Query()
		if q.Get("model") == "" && q.Get("intent") != "transcription" {
			q.Set("model", h.defaultRealtime)
			r.URL.RawQuery = q.Encode()
		}
	}
	h.Handler.ServeHTTP(w, r)
}

func New(hub *activity.Hub, locals *local.Manager) *Gateway {
	g := &Gateway{
		hub:     hub,
		locals:  locals,
		changed: make(chan struct{}),
	}

	g.handler.Store(&handler{Handler: http.NotFoundHandler()})

	return g
}

func (g *Gateway) Status() Status {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.status
	s.Models = append([]Model(nil), s.Models...)
	return s
}

// Changed returns a channel that is closed on the next status change.
func (g *Gateway) Changed() <-chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.changed
}

func (g *Gateway) notifyLocked() {
	close(g.changed)
	g.changed = make(chan struct{})
}

// Apply reconfigures the gateway. On error the previous configuration keeps
// serving.
func (g *Gateway) Apply(s settings.Settings) error {
	return g.ApplyWithDiscovered(s, nil)
}

// ApplyWithDiscovered includes the models and capabilities from the last scan.
func (g *Gateway) ApplyWithDiscovered(s settings.Settings, found []local.Found) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	// Enforce loopback even when the caller bypassed settings.Normalize.
	addr, err := s.Server.LocalAddress()
	if err != nil {
		g.status.Error = err.Error()
		g.notifyLocked()
		return err
	}

	s = local.WithDiscovered(s, found)
	scanned := make(map[string]*local.Found, len(found))
	for i := range found {
		scanned[found[i].Path] = &found[i]
	}

	cfg, err := parseConfig(s)
	if err != nil {
		g.status.Error = err.Error()
		g.notifyLocked()
		return err
	}

	var models []Model
	var locals []local.Config
	defaultRealtime, _ := cfg.Realtime("")
	var defaultRealtimeID string
	budget := local.SystemMemory(s.Engine.MemoryPercent()).Budget

	for _, p := range s.Providers {
		if p.Disabled {
			continue
		}

		if p.Type == settings.TypeLocal && p.Local != nil {
			l := *p.Local
			// Use the scanner's report even for renamed models. Only folders
			// outside the models directory need a separate inspection.
			var report *local.Inspection
			var linkTarget string
			if f := scanned[filepath.Clean(l.Path)]; f != nil {
				report, linkTarget = &f.Inspection, f.LinkTarget
			} else {
				report, _ = local.Inspect(l.Path)
			}
			// A saved override can outlive its checkpoint. An incomplete
			// speech model has no capabilities and must not become a chat model.
			if report.IncompleteSpeech(l.Architecture) {
				continue
			}
			// A folder may now hold a package in place of its source.
			// Never apply an old quantization override to fixed weights.
			if report.FixedWeights() {
				l.Bits, l.ExpertBits, l.ExpertGroupSize = 0, 0, 0
				l.Assistant = ""
				l.MTP = l.MTP && report.Predictor
			}
			if report == nil || !report.Routed || l.Backend == "cpu" {
				l.ExpertCacheMiB = 0
			}
			context, memory := report.Estimate(l, budget)
			locals = append(locals, local.Config{
				Model:            l.Model,
				Path:             l.Path,
				LinkTarget:       linkTarget,
				WeightLayout:     report.WeightLayout(),
				MemoryBytes:      memory,
				Vision:           report != nil && report.Vision,
				ImageGeneration:  report != nil && report.ImageGeneration,
				SpeechGeneration: report != nil && report.SpeechGeneration,
				Transcription:    report != nil && report.Transcription,
				Watermark:        report != nil && report.Watermark,
				Options: engine.Options{
					Backend:          l.Backend,
					Bits:             l.Bits,
					ExpertBits:       l.ExpertBits,
					ExpertGroupSize:  l.ExpertGroupSize,
					ExpertCacheBytes: l.ExpertCacheMiB << 20,
					KVBits:           l.KVBits,
					Context:          context,
					MTP:              l.MTP,
					DFlash2:          l.Assistant,
				},
				IdleTimeout: time.Duration(l.IdleTimeout) * time.Second,
				AutoContext: func() int { return local.AutoContext(l, budget) },
			})
			continue
		}

		for _, id := range p.Models {
			t := config.DetectModelType(id)
			if t == config.ModelTypeAuto {
				t = config.ModelTypeCompleter
			}

			switch t {
			case config.ModelTypeCompleter:
				if c, err := cfg.Completer(id); err == nil {
					cfg.RegisterCompleter(id, g.hub.Completer(id, p.Label(), c))
				}
			case config.ModelTypeRenderer:
				if r, err := cfg.Renderer(id); err == nil {
					cfg.RegisterRenderer(id, g.hub.Renderer(id, p.Label(), r))
				}
			case config.ModelTypeSynthesizer:
				if synth, err := cfg.Synthesizer(id); err == nil {
					cfg.RegisterSynthesizer(id, g.hub.Synthesizer(id, p.Label(), synth))
				}
			case config.ModelTypeTranscriber:
				if tr, err := cfg.Transcriber(id); err == nil {
					cfg.RegisterTranscriber(id, g.hub.Transcriber(id, p.Label(), tr))
				}
				// OpenAI also registers file transcription models for realtime.
				fallthrough
			case config.ModelTypeRealtime:
				if rt, err := cfg.Realtime(id); err == nil {
					if rt == defaultRealtime {
						defaultRealtimeID = id
					}
					cfg.RegisterRealtime(id, g.hub.Realtime(id, p.Label(), rt))
				}
			}

			models = append(models, Model{ID: id, Type: string(t), Provider: p.Label(), Kind: "remote"})
		}
	}

	g.locals.Sync(budget, locals)

	for _, l := range locals {
		m, ok := g.locals.Model(l.Model)
		if !ok {
			continue
		}
		t := config.ModelTypeCompleter
		switch {
		case l.ImageGeneration:
			t = config.ModelTypeRenderer
			cfg.RegisterRenderer(l.Model, g.hub.Renderer(l.Model, "Local", m))
		case l.SpeechGeneration:
			t = config.ModelTypeSynthesizer
			cfg.RegisterSynthesizer(l.Model, g.hub.Synthesizer(l.Model, "Local", m))
		case l.Transcription:
			t = config.ModelTypeTranscriber
			cfg.RegisterTranscriber(l.Model, g.hub.Transcriber(l.Model, "Local", m))
		default:
			cfg.RegisterCompleter(l.Model, g.hub.Completer(l.Model, "Local", m))
		}
		models = append(models, Model{ID: l.Model, Type: string(t), Provider: "Local", Kind: "local", Vision: l.Vision})
	}

	srv, err := server.New(cfg)
	if err != nil {
		cfg.Close()
		g.status.Error = err.Error()
		g.notifyLocked()
		return err
	}

	g.handler.Store(&handler{
		Handler:         g.hub.Middleware(srv),
		defaultRealtime: defaultRealtimeID,
	})

	if g.cfg != nil {
		old := g.cfg
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			old.Shutdown(ctx)
		}()
	}
	g.cfg = cfg

	g.status.Error = ""
	g.status.Models = models

	g.listenLocked(addr)
	g.notifyLocked()

	return nil
}

func (g *Gateway) listenLocked(addr string) {
	if g.srv != nil && g.addr == addr {
		return
	}

	if g.srv != nil {
		old := g.srv
		g.srv = nil
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := old.Shutdown(ctx); err != nil {
				old.Close()
			}
		}()
	}

	g.addr = addr
	g.status.Address = addr
	g.status.URL = "http://" + addr + "/v1"
	g.status.Listening = false

	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		slog.Error("gateway listen failed", "address", addr, "error", err)
		g.status.Error = err.Error()
		return
	}

	srv := &http.Server{
		Handler:           LocalOnly(http.HandlerFunc(g.serve)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	g.srv = srv
	g.status.Listening = true
	g.status.Address = ln.Addr().String()
	g.status.URL = "http://" + g.status.Address + "/v1"

	slog.Info("gateway listening", "url", g.status.URL)

	go func() {
		err := srv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			return
		}
		slog.Error("gateway stopped", "error", err)

		g.mu.Lock()
		defer g.mu.Unlock()
		if g.srv == srv {
			g.srv = nil
			g.status.Listening = false
			g.status.Error = err.Error()
			g.notifyLocked()
		}
	}()
}

func (g *Gateway) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("Wingman is running\n"))
		return
	}

	g.handler.Load().ServeHTTP(w, r)
}

// ServeApp serves the desktop's own pages in process, on their native origin.
func (g *Gateway) ServeApp(w http.ResponseWriter, r *http.Request) {
	r.Header.Del("Origin")
	r.Header.Del("Authorization")
	g.handler.Load().ServeHTTP(w, r)
}

// LocalOnly checks Host and browser Origin on loopback listeners, including
// WebSocket upgrades and wingmand's optional development UI.
func LocalOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowed(r) {
			http.Error(w, "Forbidden: requests require a local host and origin", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func allowed(r *http.Request) bool {
	if !loopbackHost(r.Host) {
		return false
	}

	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}

	u, err := url.Parse(origin)
	if err != nil {
		return false
	}

	return loopbackHost(u.Host)
}

func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")

	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return true
	}

	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Close stops the listener, cancelling requests that do not finish in time.
func (g *Gateway) Close(ctx context.Context) {
	g.mu.Lock()
	srv, cfg := g.srv, g.cfg
	g.srv, g.cfg = nil, nil
	g.status.Listening = false
	g.notifyLocked()
	g.mu.Unlock()

	if srv != nil {
		if err := srv.Shutdown(ctx); err != nil {
			srv.Close()
		}
	}

	if cfg != nil {
		cfg.Shutdown(ctx)
	}
}
