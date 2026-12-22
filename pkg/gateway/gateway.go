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

	"github.com/adrianliechti/wingman-desktop/pkg/activity"
	"github.com/adrianliechti/wingman-desktop/pkg/local"
	"github.com/adrianliechti/wingman-desktop/pkg/settings"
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
	Secured   bool    `json:"secured"`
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
	loopback        bool
	token           bool
	defaultRealtime string
}

// Route an omitted model through the same instrumented provider as an
// explicit one. Wingman stores a separate reference to the original default.
func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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

	s = local.WithDiscovered(s, found)
	inspections := make(map[string]*local.Inspection, len(found))
	for i := range found {
		inspections[found[i].Path] = &found[i].Inspection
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
			report := inspections[filepath.Clean(l.Path)]
			if report == nil {
				report, _ = local.Inspect(l.Path)
			}
			context, memory := report.Estimate(l, budget)
			locals = append(locals, local.Config{
				Model:           l.Model,
				Path:            l.Path,
				MemoryBytes:     memory,
				Vision:          report != nil && report.Vision,
				ImageGeneration: report != nil && report.ImageGeneration,
				Options: engine.Options{
					Backend:    l.Backend,
					Bits:       l.Bits,
					ExpertBits: l.ExpertBits,
					KVBits:     l.KVBits,
					Context:    context,
					MTP:        l.MTP,
					DFlash2:    l.Assistant,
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
			case config.ModelTypeRealtime, config.ModelTypeTranscriber:
				// OpenAI also registers file transcription models for realtime.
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
		if l.ImageGeneration {
			t = config.ModelTypeRenderer
			cfg.RegisterRenderer(l.Model, g.hub.Renderer(l.Model, "Local", m))
		} else {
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
		loopback:        isLoopback(s.Server.Address),
		token:           s.Server.Token != "",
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
	g.status.Secured = s.Server.Token != ""

	g.listenLocked(s.Server.Address)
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
	g.status.URL = baseURL(addr)
	g.status.Listening = false

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		slog.Error("gateway listen failed", "address", addr, "error", err)
		g.status.Error = err.Error()
		return
	}

	srv := &http.Server{
		Handler:           http.HandlerFunc(g.serve),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	g.srv = srv
	g.status.Listening = true
	g.status.URL = baseURL(ln.Addr().String())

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
	h := g.handler.Load()

	if !allowed(r, h) {
		http.Error(w, "Forbidden: requests from web pages need a local origin or a server token", http.StatusForbidden)
		return
	}

	if r.URL.Path == "/" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("Wingman is running\n"))
		return
	}

	bearer(r)
	h.ServeHTTP(w, r)
}

// ServeApp serves the API to the app's own pages, which run on another
// origin than the gateway: it skips the origin check but sends the server
// token, if one is set, like any client.
func (g *Gateway) ServeApp(w http.ResponseWriter, r *http.Request, token string) {
	r.Header.Del("Origin")
	r.Header.Del("Authorization")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}

	g.handler.Load().ServeHTTP(w, r)
}

// bearer passes the key Anthropic and Gemini clients send in their own
// headers (or Gemini's key parameter) as the bearer token Wingman checks.
func bearer(r *http.Request) {
	if r.Header.Get("Authorization") != "" {
		return
	}
	for _, key := range []string{r.Header.Get("X-Api-Key"), r.Header.Get("X-Goog-Api-Key"), r.URL.Query().Get("key")} {
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
			return
		}
	}
}

// allowed blocks web pages on other origins from using the local gateway
// (and the API keys behind it) unless clients must present a token, and
// rejects DNS rebinding on a loopback listener.
func allowed(r *http.Request, h *handler) bool {
	if h.loopback && !loopbackHost(r.Host) {
		return false
	}

	origin := r.Header.Get("Origin")
	if origin == "" || h.token {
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

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "" {
		return false
	}
	return loopbackHost(host)
}

func baseURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/v1"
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
